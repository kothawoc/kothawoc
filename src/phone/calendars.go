package phone

import (
	"encoding/hex"
	"errors"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"personalsync/dav"
	"personalsync/store"
)

const calendarAuthority = "com.android.calendar"

func (s *Sync) detail(dir, name string) string {
	b, _, err := s.Store.Read(dir + "/" + name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// calendars syncs each folder in calendars/ that can have events.
func (s *Sync) calendars() error {
	uri := s.uri(calendarAuthority + "/calendars")
	want := map[string]Row{}
	for _, r := range s.Store.List("calendars") {
		parts := strings.Split(r.Path, "/")
		dir := path.Join(parts[:min(2, len(parts))]...)
		if len(parts) < 3 || parts[1][0] == '.' || want[parts[1]] != nil {
			continue
		}
		if c := s.detail(dir, "components"); c != "" && !strings.Contains(c, "VEVENT") {
			continue
		}
		want[parts[1]] = s.calendarRow(dir, parts[1])
	}
	own := false
	for name := range want {
		_, shared := dav.SharedIn(s.Store, "calendars/"+name)
		own = own || !shared
	}
	if !own && want["personal"] == nil {
		// As in dav, so that there is one to add events to.
		want["personal"] = s.calendarRow("calendars/personal", "personal")
	}
	columns := []string{"_id", "_sync_id"}
	columns = append(columns, slices.Sorted(maps.Keys(want[slices.Sorted(maps.Keys(want))[0]]))...)
	have, err := s.System.Query(uri, slices.Compact(slices.Sorted(slices.Values(columns))), "account_name=? AND account_type=?", s.mine())
	if err != nil {
		return err
	}
	ids := map[string]string{}
	var errs []error
	for _, r := range have {
		w := want[r["_sync_id"]]
		if w == nil || ids[r["_sync_id"]] != "" {
			// Its files are gone. What is new in it was not synced yet.
			l, err := s.System.Query(s.uri(calendarAuthority+"/events"), []string{"_id", "dirty"}, "calendar_id=?", []string{r["_id"]})
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if !slices.ContainsFunc(l, func(e Row) bool { return e["dirty"] != "" && e["dirty"] != "0" }) {
				_, err = s.System.Apply(calendarAuthority, []Op{{Do: "delete", URI: uri, Where: "_id=?", Args: []string{r["_id"]}}})
				errs = append(errs, err)
				continue
			}
			ids[r["_sync_id"]] = r["_id"]
			continue
		}
		ids[r["_sync_id"]] = r["_id"]
		if !same(w, project(r, w)) {
			_, err := s.System.Apply(calendarAuthority, []Op{{Do: "update", URI: uri, Values: w, Where: "_id=?", Args: []string{r["_id"]}}})
			errs = append(errs, err)
		}
	}
	for name, w := range want {
		if ids[name] != "" {
			continue
		}
		v := maps.Clone(w)
		// Only at the start: the user can choose to hide it.
		v["visible"], v["sync_events"] = "1", "1"
		v["account_name"], v["account_type"] = s.info.Account, s.info.Type
		got, err := s.System.Apply(calendarAuthority, []Op{{Do: "insert", URI: uri, Values: v}})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		ids[name] = got[0]
	}
	files := s.files("calendars", ".ics")
	for name, id := range ids {
		mine := map[string]store.Record{}
		for p, f := range files {
			if strings.HasPrefix(p, "calendars/"+name+"/") {
				mine[p] = f
			}
		}
		errs = append(errs, s.events(name, id, mine))
	}
	return errors.Join(errs...)
}

func project(r, like Row) Row {
	out := Row{}
	for k := range like {
		if r[k] != "" {
			out[k] = r[k]
		}
	}
	return out
}

func (s *Sync) calendarRow(dir, name string) Row {
	title := s.detail(dir, "displayname")
	if title == "" {
		title = name
		if name == "personal" {
			title = "Personal"
		}
	}
	color := int64(0x3f51b5)
	if c := s.detail(dir, "color"); len(c) >= 7 && c[0] == '#' {
		if n, err := strconv.ParseInt(c[1:7], 16, 64); err == nil {
			color = n
		}
	}
	level := "700" // the owner's
	if dav.ReadOnly(s.Store, dir) {
		level = "200"
	}
	return Row{
		"_sync_id": name, "name": name, "calendar_displayName": title, "ownerAccount": s.info.Account,
		"calendar_color":        strconv.FormatInt(int64(int32(uint32(0xff000000|color))), 10),
		"calendar_access_level": level,
		"allowedReminders":      "0,1", "allowedAttendeeTypes": "0,1,2,3",
	}
}

// events syncs one calendar.
func (s *Sync) events(name, calendar string, files map[string]store.Record) error {
	uri := s.uri(calendarAuthority + "/events")
	rows, err := s.System.Query(uri, []string{"_id", "_sync_id", "sync_data1", "dirty", "deleted", "original_id", "original_sync_id"}, "calendar_id=?", []string{calendar})
	if err != nil {
		return err
	}
	var errs []error
	marked := func(r Row) bool { return r["deleted"] == "1" || r["dirty"] != "" && r["dirty"] != "0" }
	masters := map[string]Row{} // by id
	bySync := map[string]Row{}
	edited := map[string]bool{} // ids of masters
	for _, r := range rows {
		if r["original_id"] == "" && r["original_sync_id"] == "" {
			masters[r["_id"]] = r
			if r["_sync_id"] != "" {
				bySync[r["_sync_id"]] = r
			}
			edited[r["_id"]] = marked(r)
		}
	}
	for _, r := range rows {
		if r["original_id"] == "" && r["original_sync_id"] == "" {
			continue
		}
		m := masters[r["original_id"]]
		if m == nil {
			m = bySync[r["original_sync_id"]]
		}
		if m != nil && marked(r) {
			edited[m["_id"]] = true
		}
	}
	at := func(id string) string { return "calendars/" + name + "/" + id }

	// From the phone.
	for id, r := range masters {
		if !edited[id] {
			continue
		}
		file, mark := r["_sync_id"], r["sync_data1"]
		if r["deleted"] == "1" {
			err := error(nil)
			if file != "" {
				err = s.remove(at(file), mark)
			}
			if err == nil {
				_, err = s.System.Apply(calendarAuthority, []Op{{Do: "delete", URI: uri, Where: "_id=?", Args: []string{id}}})
			}
			if err == nil {
				delete(masters, id)
				delete(bySync, file)
			}
			errs = append(errs, err)
			continue
		}
		mine := Row{"dirty": "2"}
		if file == "" {
			file = newID() + ".ics"
			mine["_sync_id"] = file
		}
		_, err := s.System.Apply(calendarAuthority, []Op{{Do: "update", URI: uri, Values: mine, Where: "_id=?", Args: []string{id}, Expect: 1}})
		if err == nil {
			err = s.saveEvent(uri, at(file), id, mark)
		}
		if err != nil {
			errs = append(errs, err)
			delete(masters, id)
		}
		r["_sync_id"], r["sync_data1"], r["dirty"] = file, "", "2"
		bySync[file] = r
	}

	// To the phone.
	for _, p := range slices.Collect(maps.Keys(files)) {
		if _, ok := s.Store.Stat(p); !ok {
			delete(files, p)
		}
	}
	for file := range bySync { // those that were just made
		if r, ok := s.Store.Stat(at(file)); ok {
			files[at(file)] = r
		}
	}
	var groups []group
	have := map[string]bool{}
	gone := func(id string) {
		groups = append(groups, group{ops: []Op{{Do: "delete", URI: uri, Where: "_id=? AND dirty=?", Args: []string{id, "0"}}}})
	}
	for id, r := range masters {
		p := at(r["_sync_id"])
		f, ok := files[p]
		if !ok || have[p] {
			gone(id)
			continue
		}
		have[p] = true
		if r["sync_data1"] == remembered(f.Hash) {
			s.used[hex.EncodeToString(f.Hash[:])] = true
		} else if g, ok := s.eventGroup(calendar, f, id, r["dirty"]); ok {
			groups = append(groups, g)
		} else if r["dirty"] != "2" {
			gone(id)
		}
	}
	for p, f := range files {
		if !have[p] && bySync[path.Base(p)] == nil && s.bad[p] != f.Hash {
			if g, ok := s.eventGroup(calendar, f, "", ""); ok {
				groups = append(groups, g)
			}
		}
	}
	return errors.Join(append(errs, s.apply(calendarAuthority, groups))...)
}

// readEvents returns an event and its changed instances as the phone has them.
func (s *Sync) readEvents(uri, id string) (master event, instances []event, err error) {
	cols := append([]string{"_id", "deleted", "originalInstanceTime"}, eventColumns...)
	l, err := s.System.Query(uri, cols, "_id=?", []string{id})
	if err != nil {
		return event{}, nil, err
	}
	if len(l) != 1 {
		return event{}, nil, errChanged
	}
	more, err := s.System.Query(uri, cols, "original_id=?", []string{id})
	if err != nil {
		return event{}, nil, err
	}
	for i, r := range append(l, more...) {
		e := event{values: canonical(r)}
		for _, k := range []string{"rdate", "exdate"} {
			d, err := androidDates(e.values[k])
			if err != nil {
				return event{}, nil, err
			}
			if delete(e.values, k); len(d) > 0 {
				e.values[k] = strings.Join(d, ",")
			}
		}
		if e.reminders, e.people, err = s.belongings(r["_id"]); err != nil {
			return event{}, nil, err
		}
		if i == 0 {
			master = e
			continue
		}
		if e.at, err = strconv.ParseInt(r["originalInstanceTime"], 10, 64); err != nil {
			continue
		}
		if r["deleted"] == "1" {
			e.values["eventStatus"] = "2"
		}
		instances = append(instances, e)
	}
	return master, instances, nil
}

func (s *Sync) belongings(id string) (reminders []int, people []person, err error) {
	l, err := s.System.Query(s.uri(calendarAuthority+"/reminders"), []string{"_id", "minutes"}, "event_id=?", []string{id})
	if err != nil {
		return nil, nil, err
	}
	for _, r := range l {
		m, err := strconv.Atoi(r["minutes"])
		if err == nil && m < 0 {
			m = 10 // "the usual"
		}
		if err == nil && !slices.Contains(reminders, m) {
			reminders = append(reminders, m)
		}
	}
	slices.Sort(reminders)
	l, err = s.System.Query(s.uri(calendarAuthority+"/attendees"), []string{"_id", "attendeeName", "attendeeEmail", "attendeeStatus", "attendeeType", "attendeeRelationship"}, "event_id=?", []string{id})
	for _, r := range l {
		// The account stands for the user, see unmask.
		if strings.Contains(r["attendeeEmail"], "@") || r["attendeeEmail"] == s.info.Account {
			people = append(people, person{r["attendeeName"], r["attendeeEmail"], r["attendeeStatus"], r["attendeeType"]})
		}
	}
	return reminders, people, err
}

func (s *Sync) saveEvent(uri, p, id, mark string) error {
	master, instances, err := s.readEvents(uri, id)
	if err != nil {
		return err
	}
	var answers []Answer
	err = s.save(p, mark, func(base []byte) ([]byte, error) {
		now := time.Now()
		c := newSeries(strings.TrimSuffix(path.Base(p), ".ics"), s.zone, now)
		if base != nil {
			if c, err = readSeries(base, s.zone); err != nil {
				return nil, err
			}
		}
		var b []byte
		b, answers, err = s.edit(c, master, instances, now)
		return b, err
	})
	if err == nil && s.Answered != nil {
		for _, a := range answers {
			s.Answered(a)
		}
	}
	return err
}

// eventGroup makes the changes that give a row the content of a file. id is
// empty for a new one.
func (s *Sync) eventGroup(calendar string, f store.Record, id, dirty string) (group, bool) {
	b, now, err := s.Store.Read(f.Path)
	if err != nil {
		return group{}, false
	}
	c, err := readSeries(b, s.zone)
	if err != nil {
		s.skip(now, err)
		return group{}, false
	}
	uri, file := s.uri(calendarAuthority+"/events"), path.Base(f.Path)
	var ops []Op
	// add has the row, unless it is there, and all that belongs to it.
	add := func(e event, extra Row, id string) {
		v := maps.Clone(e.values)
		maps.Copy(v, extra)
		v["calendar_id"], v["dirty"], v["hasAttendeeData"] = calendar, "0", "1"
		v["hasAlarm"] = "0"
		if len(e.reminders) > 0 {
			v["hasAlarm"] = "1"
		}
		// The calendar app of Android itself crashes if these are NULL.
		var empty []string
		for _, k := range []string{"title", "description", "eventLocation"} {
			if v[k] == "" {
				empty = append(empty, k)
			}
		}
		// Else the user would seem to be the one who invites.
		me := s.invited(e)
		if v["organizer"] = s.info.Account; me >= 0 {
			v["organizer"] = e.organizer.mail
		}
		at := len(ops)
		if id == "" {
			ops = append(ops, Op{Do: "insert", URI: uri, Values: v, Empty: empty})
		} else {
			for _, k := range eventColumns { // empty what the event no longer has
				v[k] = v[k] + ""
			}
			if dirty == "" {
				dirty = "0"
			}
			ops = append(ops, Op{Do: "update", URI: uri, Values: v, Empty: empty, Where: "_id=? AND dirty=?", Args: []string{id, dirty}, Expect: 1})
			for _, t := range []string{"reminders", "attendees"} {
				ops = append(ops, Op{Do: "delete", URI: s.uri(calendarAuthority + "/" + t), Where: "event_id=?", Args: []string{id}})
			}
			ops = append(ops, Op{Do: "delete", URI: uri, Where: "original_id=?", Args: []string{id}})
		}
		child := func(table string, v Row) {
			o := Op{Do: "insert", URI: s.uri(calendarAuthority + "/" + table), Values: v}
			if id == "" {
				o.Back = map[string]int{"event_id": at}
			} else {
				v["event_id"] = id
			}
			ops = append(ops, o)
		}
		for _, m := range e.reminders {
			child("reminders", Row{"minutes": strconv.Itoa(m), "method": "1"})
		}
		for i, p := range e.people {
			if i == me {
				p.mail = s.info.Account
			}
			child("attendees", Row{"attendeeName": p.name, "attendeeEmail": p.mail, "attendeeStatus": p.status, "attendeeType": p.kind, "attendeeRelationship": "1"})
		}
	}
	add(c.event, Row{"_sync_id": file, "sync_data1": remembered(now.Hash)}, id)
	for at, e := range c.events {
		add(e, Row{"_sync_id": file + "#" + strconv.FormatInt(at, 10), "original_sync_id": file,
			"originalInstanceTime": strconv.FormatInt(at, 10), "originalAllDay": c.event.values["allDay"]}, "")
	}
	if err := s.keepCopy(now.Hash, b); err != nil {
		s.Log.Warn("cannot keep a copy", "err", err)
	}
	return group{ops: ops}, true
}
