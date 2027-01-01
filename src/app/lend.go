package app

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-vcard"

	"personalsync/busy"
	"personalsync/dav"
	"personalsync/group"
	"personalsync/identity"
	"personalsync/link"
	"personalsync/people"
	"personalsync/person"
	"personalsync/pim"
	"personalsync/store"
)

// Calendars and address books that friends share. The owner's devices hand them
// out, and say when something is new. At the friend's they are among the others,
// in a folder that says whose it is, and all of the friend's devices have it.
//
// What the friend changes in one goes to a device of the owner, which checks
// whether that is allowed and combines it with other changes. Until then the
// friend's devices keep it: see store.Take.

const (
	lendService = "shared@personalsync.v1"
	givenFile   = "shares.json" // what is shared with a person, by folder
	sharedDir   = "shared"      // what a person shares with the user

	mostItem   = 2 << 20
	mostItems  = 50_000
	busyBefore = 7 // days
	busyAfter  = 100
	// deleteWait is how long a deletion waits, as the user may be deleting all of
	// the collection, which is not meant for the owner.
	deleteWait = 5 * time.Second
)

var shareIDs = regexp.MustCompile(`^[0-9a-f]{24}$`)

// offer is a collection that somebody shares, as the owner tells it.
type offer struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Color      string `json:"color,omitempty"`
	Components string `json:"components,omitempty"`
	Level      string `json:"level"`
	Replaces   string `json:"replaces,omitempty"` // one with only the times, of the same calendar
}

type offers struct {
	Set  int64    `json:"set"` // when the owner has last changed what is shared
	List []offer  `json:"list"`
	Gone []string `json:"gone"` // deleted by the owner
}

type lendRequest struct {
	Do      string `json:"do"` // list, get, put or look
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Seen    int64  `json:"seen,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
	// Version tells a change that follows from another one apart from one that was
	// made separately, as each of the friend's devices may send them.
	Version store.Version `json:"version,omitempty"`
}

// taken is the last change to a file that a friend has sent.
type taken struct {
	version  store.Version
	modified int64 // of the file with it
}

// lentItem is a file: of the owner, or what became of one that was sent there.
type lentItem struct {
	Name     string `json:"name,omitempty"`
	Modified int64  `json:"modified,omitempty"`
	Deleted  bool   `json:"deleted,omitempty"`
	Data     []byte `json:"data,omitempty"`
	Problem  string `json:"problem,omitempty"` // it is refused for good
	End      bool   `json:"end,omitempty"`
}

type haveItem struct {
	Hash string `json:"hash"`
	Seen int64  `json:"seen"`
}

func shareID(owner person.ID, dir string, onlyTimes bool) string {
	h := sha256.Sum256(fmt.Appendf(nil, "personalsync share\n%s\n%s\n%v", owner, dir, onlyTimes))
	return hex.EncodeToString(h[:12])
}

func extension(kind string) string {
	if kind == dav.Contacts {
		return ".vcf"
	}
	return ".ics"
}

// allCalendars stands for all of the user's own calendars together, of which only
// the times can be shared. It is the folder that has them.
const allCalendars = dav.Calendars

func kindOf(dir string) string {
	if dir == allCalendars {
		return dav.Calendars
	}
	return path.Dir(dir)
}

// lentRecords are the files of what is shared, with deleted ones, by collection.
func (a *App) lentRecords(dir string) map[string][]store.Record {
	if dir != allCalendars {
		return map[string][]store.Record{dir: a.files.Records(dir)}
	}
	out := map[string][]store.Record{}
	for _, r := range a.files.Records(dir) {
		out[path.Dir(r.Path)] = append(out[path.Dir(r.Path)], r)
	}
	for c := range out { // what others share is not for the user to give
		if _, shared := dav.SharedIn(a.files, c); shared {
			delete(out, c)
		}
	}
	return out
}

// items are the calendar or contact files of a collection, by name.
func items(dir string, l []store.Record) map[string]store.Record {
	out := map[string]store.Record{}
	ext := extension(path.Dir(dir))
	for _, r := range l {
		if path.Dir(r.Path) == dir && strings.EqualFold(path.Ext(r.Path), ext) {
			out[path.Base(r.Path)] = r
		}
	}
	return out
}

// The owner's side

// given is what the user shares with a person, also as a member of groups, and
// when that was decided.
func (a *App) given(id person.ID) (map[string]string, int64) {
	l, set := a.givenTo(id)
	through, changed := a.throughGroups(id)
	for _, x := range through {
		if slices.Index(levels, x.Level) > slices.Index(levels, l[x.Folder]) {
			l[x.Folder] = x.Level
		}
	}
	return l, max(set, changed)
}

// givenTo is only what is shared with that person alone.
func (a *App) givenTo(id person.ID) (map[string]string, int64) {
	l := map[string]string{}
	p := people.Path(id, givenFile)
	r, ok := a.files.Stat(p)
	if !ok {
		return l, 0
	}
	a.readJSON(p, &l)
	return l, r.Modified
}

// give shares a calendar or address book with somebody, or no longer if level is "".
func (a *App) give(id person.ID, dir, level string) error {
	l, _ := a.givenTo(id)
	if level == "" {
		if _, ok := l[dir]; !ok {
			return nil
		}
		delete(l, dir)
		return a.writeJSON(people.Path(id, givenFile), l)
	}
	if _, ok := a.trustedPerson(id); !ok {
		return errors.New("tick \"Connect directly\" for them first")
	}
	if err := a.mayGive(dir, level); err != nil {
		return err
	}
	l[dir] = level
	return a.writeJSON(people.Path(id, givenFile), l)
}

func (a *App) mayGive(dir, level string) error {
	if dir == allCalendars {
		if level != dav.Busy {
			return errors.New("of all calendars together, only the times can be shared")
		}
		return nil
	}
	kind := path.Dir(dir)
	all, err := dav.Collections(a.files, kind)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(c dav.Collection) bool { return c.ID == dir })
	switch {
	case i < 0:
		return errors.New("there is no such calendar or address book")
	case all[i].Level != "" && all[i].Level != dav.Ended:
		return errors.New("only its owner can share it")
	case level != dav.Read && level != dav.Full && (level != dav.Busy || kind != dav.Calendars):
		return errors.New("choose busy (calendars only), read or full")
	}
	return nil
}

func (a *App) offers(to person.ID) offers {
	l, set := a.given(to)
	out := offers{Set: set, List: []offer{}, Gone: []string{}}
	me, _ := a.group.Person()
	there := map[string]dav.Collection{}
	for _, kind := range []string{dav.Calendars, dav.Contacts} {
		all, _ := dav.Collections(a.files, kind)
		for _, c := range all {
			there[c.ID] = c
		}
	}
	there[allCalendars] = dav.Collection{ID: allCalendars, Name: "All calendars"}
	for _, dir := range slices.Sorted(maps.Keys(l)) {
		level := l[dir]
		c, ok := there[dir]
		id := shareID(me, dir, level == dav.Busy)
		if !ok {
			// A device that is new may only not have it yet.
			if len(a.files.Records(dir)) > 0 {
				out.Gone = append(out.Gone, id)
			}
			continue
		}
		if x, shared := dav.SharedIn(a.files, dir); shared && x.Level != dav.Ended {
			continue
		}
		o := offer{ID: id, Kind: kindOf(dir), Name: c.Name, Color: c.Color, Level: level}
		if level == dav.Busy {
			o.Components = "VEVENT"
		} else {
			if b, _, err := a.files.Read(dir + "/components"); err == nil {
				o.Components = strings.TrimSpace(string(b))
			}
			if o.Kind == dav.Calendars {
				o.Replaces = shareID(me, dir, true)
			}
		}
		out.List = append(out.List, o)
	}
	return out
}

// lent finds what a person asks for.
func (a *App) lent(to person.ID, id string) (dir, level string, ok bool) {
	l, _ := a.given(to)
	me, _ := a.group.Person()
	for dir, level := range l {
		if x, shared := dav.SharedIn(a.files, dir); shared && x.Level != dav.Ended {
			continue
		}
		if shareID(me, dir, level == dav.Busy) == id {
			return dir, level, true
		}
	}
	return "", "", false
}

func newest(l []store.Record) (t int64) {
	for _, r := range l {
		t = max(t, r.Modified)
	}
	return t
}

func today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// busyTimes makes the calendar that has only times.
func (a *App) busyTimes(dir string) (map[string]busy.Period, int64) {
	var files [][]byte
	day := today()
	last := day.UnixMilli()
	for c, l := range a.lentRecords(dir) {
		last = max(last, newest(l))
		for _, r := range items(c, l) {
			if r.Deleted {
				continue
			}
			if b, _, err := a.files.Read(r.Path); err == nil {
				files = append(files, b)
			}
		}
	}
	out := map[string]busy.Period{}
	for _, p := range busy.Of(files, day.AddDate(0, 0, -busyBefore), day.AddDate(0, 0, busyAfter)) {
		out[p.Name()+".ics"] = p
	}
	return out, last
}

func (a *App) lend(l *link.Link, ch link.Channel, extra []byte) {
	defer time.AfterFunc(5*time.Minute, func() { ch.Close() }).Stop()
	var r lendRequest
	who, ok := a.friendOf(l.Peer)
	if !ok || json.Unmarshal(extra, &r) != nil {
		return
	}
	out := json.NewEncoder(ch)
	switch r.Do {
	case "look":
		a.fetchShared(l.Peer)
		fmt.Fprint(ch, "ok")
	case "list":
		out.Encode(a.offers(who))
	case "get":
		have := map[string]haveItem{}
		if json.NewDecoder(io.LimitReader(ch, 20<<20)).Decode(&have) != nil {
			return
		}
		dir, level, ok := a.lent(who, r.ID)
		if !ok {
			return
		}
		if err := a.sendLent(out, dir, level, have); err == nil {
			out.Encode(lentItem{End: true})
		}
	case "put":
		b, err := io.ReadAll(io.LimitReader(ch, mostItem+1))
		if err != nil {
			return
		}
		x, err := a.takeBack(who, r, b)
		if err != nil {
			a.log.Info("a change by a friend is refused", "friend", a.personName(who), "err", err)
			x = lentItem{Problem: clean(err.Error(), 200, false)}
		}
		out.Encode(x)
	}
}

func (a *App) sendLent(out *json.Encoder, dir, level string, have map[string]haveItem) error {
	if level == dav.Busy {
		now, at := a.busyTimes(dir)
		for name := range have {
			if _, ok := now[name]; !ok {
				if err := out.Encode(lentItem{Name: name, Modified: at, Deleted: true}); err != nil {
					return err
				}
			}
		}
		for name, p := range now {
			b := p.Event()
			if h := sha256.Sum256(b); have[name].Hash == hex.EncodeToString(h[:]) {
				continue
			}
			if err := out.Encode(lentItem{Name: name, Modified: at, Data: b}); err != nil {
				return err
			}
		}
		return nil
	}
	for name, r := range items(dir, a.files.Records(dir)) {
		h, has := have[name]
		x := lentItem{Name: name, Modified: r.Modified, Deleted: r.Deleted}
		if r.Deleted {
			if !has {
				continue
			}
		} else {
			if has && h.Hash == hex.EncodeToString(r.Hash[:]) && h.Seen == r.Modified || r.Size > mostItem {
				continue
			}
			b, now, err := a.files.Read(r.Path)
			if err != nil {
				continue // it was deleted just now
			}
			x.Data, x.Modified = b, now.Modified
		}
		if err := out.Encode(x); err != nil {
			return err
		}
	}
	return nil
}

// whoIsIt are the fields of a contact that say which person and devices it is
// about. Only the owner of the address book changes those.
func whoIsIt(b []byte) string {
	c, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
	if err != nil {
		return ""
	}
	var out []string
	for _, name := range []string{group.PersonField, vcard.FieldKey} {
		for _, f := range c[name] {
			out = append(out, name+":"+f.Value)
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// takeBack takes in what a friend has changed.
func (a *App) takeBack(who person.ID, r lendRequest, b []byte) (x lentItem, err error) {
	dir, level, ok := a.lent(who, r.ID)
	if !ok || level != dav.Full {
		return x, errors.New("it is not shared to be changed")
	}
	if err := usableItem(path.Dir(dir), r.Name); err != nil {
		return x, err
	}
	p := path.Join(dir, r.Name)
	if r.Deleted {
		b = nil
	} else {
		if len(b) > mostItem {
			return x, errors.New("it is too large")
		}
		if err := pim.Check(p, b); err != nil {
			return x, err
		}
		if path.Dir(dir) == dav.Contacts {
			var now []byte
			if have, _, err := a.files.Read(p); err == nil {
				now = have
			}
			if whoIsIt(now) != whoIsIt(b) {
				return x, errors.New("only the owner of an address book can change who somebody is")
			}
			if err := a.claimAdded(now, b); err != nil {
				return x, err
			}
		}
	}
	a.takeMu.Lock()
	defer a.takeMu.Unlock()
	key := who.String() + " " + p
	last, had := a.takenBack[key]
	now, _ := a.files.Last(p)
	if had && len(r.Version) > 0 && last.version.Follows(r.Version) {
		return lentItem{Name: r.Name, Modified: max(now.Modified, 1), Deleted: now.Deleted}, nil // it is here already
	}
	seen := r.Seen
	if had && now.Modified == last.modified && r.Version.Follows(last.version) {
		seen = now.Modified
	}
	rec, err := a.files.Combine(p, seen, b)
	if err == nil && len(r.Version) > 0 && len(r.Version) < 1000 {
		if len(a.takenBack) > 10_000 {
			clear(a.takenBack)
		}
		a.takenBack[key] = taken{r.Version, rec.Modified}
	}
	if err != nil && !errors.Is(err, store.ErrNewer) {
		return x, err
	}
	return lentItem{Name: r.Name, Modified: max(rec.Modified, 1), Deleted: rec.Deleted || rec.Path == ""}, nil
}

func usableItem(kind, name string) error {
	if len(name) > 250 || strings.ContainsAny(name, "/\\\x00") || strings.HasPrefix(name, ".") || !strings.EqualFold(path.Ext(name), extension(kind)) {
		return errors.New("unusable name")
	}
	return nil
}

// The friend's side

// borrowed is a collection that somebody shares with the user.
type borrowed struct {
	offer
	Set   int64 `json:"set"`
	Ended bool  `json:"ended,omitempty"`
	Left  bool  `json:"left,omitempty"` // the user does not want to see it
}

func borrowedFile(owner person.ID, id string) string {
	return people.Path(owner, path.Join(sharedDir, id+".json"))
}

func (x borrowed) folder(owner person.ID) string {
	h := sha256.Sum256([]byte(owner.String() + "\n" + x.ID))
	return path.Join(x.Kind, "shared-"+hex.EncodeToString(h[:8]))
}

func (a *App) borrowedFrom(owner person.ID) (out []borrowed) {
	for _, r := range a.files.List(people.Path(owner, sharedDir)) {
		var x borrowed
		a.readJSON(r.Path, &x)
		if x.ID != "" && r.Path == borrowedFile(owner, x.ID) {
			out = append(out, x)
		}
	}
	return out
}

func (a *App) mark(owner person.ID, x borrowed) error {
	level := x.Level
	if x.Ended {
		level = dav.Ended
	}
	dir := x.folder(owner)
	now, ok := dav.SharedIn(a.files, dir)
	if want := (dav.Shared{From: owner.String(), ID: x.ID, Level: level}); !ok || now != want {
		return a.writeJSON(path.Join(dir, dav.SharedFile), want)
	}
	return nil
}

func (a *App) keepBorrowed(owner person.ID, x borrowed) error {
	return a.writeJSON(borrowedFile(owner, x.ID), x)
}

// hasLeft says whether the user has deleted a collection of somebody else. It is
// not deleted at the owner's then.
func (a *App) hasLeft(owner person.ID, x borrowed) bool {
	r, ok := a.files.Last(path.Join(x.folder(owner), dav.SharedFile))
	return ok && r.Deleted
}

func (a *App) checkOffer(o offer) (offer, error) {
	o.Name = cmp.Or(clean(o.Name, 100, false), "Shared")
	if !shareIDs.MatchString(o.ID) || o.Replaces != "" && !shareIDs.MatchString(o.Replaces) {
		return o, errors.New("unusable name")
	}
	switch o.Level {
	case dav.Read, dav.Full:
	case dav.Busy:
		if o.Kind != dav.Calendars {
			return o, errors.New("unknown level")
		}
	default:
		return o, errors.New("unknown level")
	}
	if o.Kind != dav.Calendars && o.Kind != dav.Contacts {
		return o, errors.New("unknown kind")
	}
	if !dav.ValidColor(o.Color) {
		o.Color = ""
	}
	o.Components = clean(o.Components, 60, false)
	return o, nil
}

// fetchShared gets what the owner of a linked device shares, and sends what the
// user has changed in it.
func (a *App) fetchShared(peer identity.ID) {
	a.soon("shared "+peer.Onion(), func() {
		owner, ok := a.friendOf(peer)
		if !ok {
			return
		}
		a.lendMu.Lock()
		defer a.lendMu.Unlock()
		if err := a.fetchOffers(peer, owner); err != nil && !errors.Is(err, errAway) && a.ctx.Err() == nil {
			a.log.Info("cannot fetch what a friend shares", "friend", a.personName(owner), "err", err)
		}
	})
}

// ask opens a channel to a device that shares something.
func (a *App) askLender(peer identity.ID, r lendRequest, body []byte) (link.Channel, func(), error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, nil, err
	}
	ch, err := a.node.Open(peer, lendService, b)
	if errors.Is(err, link.ErrNotLinked) {
		return nil, nil, errAway
	}
	if err != nil {
		return nil, nil, err
	}
	t := time.AfterFunc(5*time.Minute, func() { ch.Close() })
	stop := func() { t.Stop(); ch.Close() }
	if _, err := ch.Write(body); err != nil {
		stop()
		return nil, nil, errAway
	}
	ch.CloseWrite()
	return ch, stop, nil
}

func (a *App) fetchOffers(peer identity.ID, owner person.ID) error {
	ch, stop, err := a.askLender(peer, lendRequest{Do: "list"}, nil)
	if err != nil {
		return err
	}
	var all offers
	err = json.NewDecoder(io.LimitReader(ch, 1<<20)).Decode(&all)
	stop()
	if err != nil || all.Set == 0 {
		return err // 0: nothing was ever shared, or that device does not know yet
	}
	have := map[string]borrowed{}
	for _, x := range a.borrowedFrom(owner) {
		have[x.ID] = x
	}
	offered := map[string]bool{}
	var errs []error
	for _, o := range all.List[:min(len(all.List), 200)] {
		if o, err = a.checkOffer(o); err != nil {
			errs = append(errs, err)
			continue
		}
		offered[o.ID] = true
		old, had := have[o.ID]
		if had && all.Set < old.Set {
			continue // that device does not know the newest
		}
		x := borrowed{offer: o, Set: all.Set, Left: old.Left || had && !old.Ended && a.hasLeft(owner, old)}
		if err := a.borrow(peer, owner, x, old, had); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", o.Name, err))
			if errors.Is(err, errAway) {
				break
			}
			continue
		}
		if y, ok := have[o.Replaces]; ok {
			errs = append(errs, a.forgetBorrowed(owner, y))
			delete(have, o.Replaces)
		}
	}
	for id, x := range have {
		if x.Ended || offered[id] || all.Set <= x.Set && !slices.Contains(all.Gone, id) {
			continue
		}
		x.Set = max(x.Set, all.Set)
		errs = append(errs, a.endBorrowed(owner, x))
	}
	a.changed()
	return errors.Join(errs...)
}

// endBorrowed is for one that is no longer shared. What is there stays.
func (a *App) endBorrowed(owner person.ID, x borrowed) error {
	if x.Left || a.hasLeft(owner, x) {
		return a.forgetBorrowed(owner, x)
	}
	x.Ended = true
	return errors.Join(a.keepBorrowed(owner, x), a.mark(owner, x))
}

func (a *App) forgetBorrowed(owner person.ID, x borrowed) error {
	err := a.files.Remove(borrowedFile(owner, x.ID), nil)
	if len(a.files.List(x.folder(owner))) > 0 {
		err = errors.Join(err, dav.Delete(a.files, x.folder(owner)))
	}
	return err
}

// borrow brings one collection up to date.
func (a *App) borrow(peer identity.ID, owner person.ID, x, old borrowed, had bool) error {
	if !had || x != old {
		if err := a.keepBorrowed(owner, x); err != nil {
			return err
		}
	}
	if x.Left {
		return nil
	}
	dir := x.folder(owner)
	fresh := !had || old.Ended || len(a.files.List(dir)) == 0
	if err := a.mark(owner, x); err != nil {
		return err
	}
	// The user can give it another name or colour. It gets the owner's only when
	// that is new.
	detail := func(name, now, before string) error {
		if now == before && !fresh || now == "" {
			return nil
		}
		_, err := a.files.Write(path.Join(dir, name), []byte(now+"\n"), nil)
		return err
	}
	title := func(s string) string {
		if s == "" {
			return ""
		}
		return s + " (" + a.personName(owner) + ")"
	}
	if err := errors.Join(detail("displayname", title(x.Name), title(old.Name)), detail("color", x.Color, old.Color), detail("components", x.Components, old.Components)); err != nil {
		return err
	}
	if fresh {
		if err := a.settle(dir); err != nil {
			return err
		}
	}
	sent, waits, err := a.sendBack(peer, dir, x)
	if err != nil {
		return err
	}
	return a.fetchItems(peer, dir, x, sent, waits)
}

// settle makes all in a collection count as the owner's. What was deleted here
// with the whole of it is not deleted there.
func (a *App) settle(dir string) error {
	for _, r := range items(dir, a.files.Records(dir)) {
		if err := a.files.Settle(r.Path); err != nil {
			return err
		}
	}
	return nil
}

// sendBack offers the owner what the user has changed. It returns what the owner
// has now taken in, and what still waits.
func (a *App) sendBack(peer identity.ID, dir string, x borrowed) (sent map[string]store.Record, waits map[string]bool, err error) {
	sent, waits = map[string]store.Record{}, map[string]bool{}
	for name, r := range items(dir, a.files.Records(dir)) {
		if r.Theirs() {
			continue
		}
		if x.Level != dav.Full || r.Deleted && r.Seen() == 0 || r.Size > mostItem {
			if err := a.files.Settle(r.Path); err != nil {
				return nil, nil, err
			}
			continue
		}
		if d := time.Until(time.UnixMilli(r.Modified).Add(deleteWait)); r.Deleted && d > 0 {
			waits[name] = true
			time.AfterFunc(min(d, deleteWait), func() { a.fetchShared(peer) })
			continue
		}
		var b []byte
		if !r.Deleted {
			if b, r, err = a.files.Read(r.Path); err != nil {
				waits[name] = true
				continue // changed just now
			}
		}
		ch, stop, err := a.askLender(peer, lendRequest{Do: "put", ID: x.ID, Name: name, Seen: r.Seen(), Deleted: r.Deleted, Version: r.Version}, b)
		if err != nil {
			return nil, nil, err
		}
		var now lentItem
		err = json.NewDecoder(io.LimitReader(ch, 10_000)).Decode(&now)
		stop()
		switch {
		case err != nil:
			waits[name] = true
			a.log.Info("a change was not sent", "err", err)
		case now.Problem != "":
			a.log.Warn("the owner refuses a change, which is taken back", "calendar", x.Name, "reason", clean(now.Problem, 200, false))
			err = a.files.Settle(r.Path)
		case now.Deleted:
			err = a.files.TakeGone(r.Path, now.Modified, &r)
		default:
			sent[name] = r
			err = nil
		}
		if err != nil && !waits[name] {
			return nil, nil, err
		}
	}
	return sent, waits, nil
}

func (a *App) fetchItems(peer identity.ID, dir string, x borrowed, sent map[string]store.Record, waits map[string]bool) error {
	have := map[string]haveItem{}
	for name, r := range items(dir, a.files.Records(dir)) {
		if !r.Deleted && !waits[name] {
			have[name] = haveItem{hex.EncodeToString(r.Hash[:]), r.Seen()}
		}
	}
	b, err := json.Marshal(have)
	if err != nil {
		return err
	}
	ch, stop, err := a.askLender(peer, lendRequest{Do: "get", ID: x.ID}, b)
	if err != nil {
		return err
	}
	defer stop()
	in := link.NewMessages(ch, 2*mostItem)
	var bad error
	for range mostItems {
		var i lentItem
		if err := in.Decode(&i); err != nil {
			return errAway // the rest comes with the next link
		}
		if i.End {
			return bad
		}
		p := path.Join(dir, i.Name)
		err := usableItem(x.Kind, i.Name)
		var was *store.Record
		if r, ok := sent[i.Name]; ok {
			was = &r
		}
		switch {
		case err != nil:
		case i.Deleted:
			err = a.files.TakeGone(p, i.Modified, was)
		case len(i.Data) > mostItem:
			err = errors.New("too large")
		default:
			if err = pim.Check(p, i.Data); err == nil {
				err = a.files.Take(p, i.Data, i.Modified, was)
			}
		}
		if err != nil {
			bad = fmt.Errorf("an entry cannot be used: %w", err)
		}
	}
	return errors.New("there is too much in it")
}

// wantBorrowed shows a collection that the user has deleted before, or hides it.
func (a *App) wantBorrowed(owner person.ID, id string, yes bool) error {
	a.lendMu.Lock()
	defer a.lendMu.Unlock()
	l := a.borrowedFrom(owner)
	i := slices.IndexFunc(l, func(x borrowed) bool { return x.ID == id })
	if i < 0 {
		return errors.New("that is not shared with you")
	}
	x := l[i]
	x.Left = x.Left || a.hasLeft(owner, x)
	if x.Left == !yes {
		return nil
	}
	if x.Left = !yes; x.Ended && !yes {
		return a.forgetBorrowed(owner, x)
	}
	if err := a.keepBorrowed(owner, x); err != nil {
		return err
	}
	if !yes {
		return dav.Delete(a.files, x.folder(owner))
	}
	if err := a.settle(x.folder(owner)); err != nil {
		return err
	}
	if err := a.mark(owner, x); err != nil { // or it would be taken as deleted again
		return err
	}
	// Its name is written as if it was new.
	x.Name, x.Color, x.Components = "", "", ""
	if err := a.keepBorrowed(owner, x); err != nil {
		return err
	}
	for d := range a.friendLinks(a.persons.Get(owner)) {
		a.fetchShared(d)
	}
	return nil
}

// Given and Got are for the user interface.
type Got struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Level string `json:"level"`
	Shown bool   `json:"shown"`
}

func (a *App) got(owner person.ID) []Got {
	out := []Got{}
	for _, x := range a.borrowedFrom(owner) {
		g := Got{ID: x.ID, Name: x.Name, Kind: x.Kind, Level: x.Level, Shown: !x.Left && !a.hasLeft(owner, x)}
		if x.Ended {
			g.Level = dav.Ended
		}
		out = append(out, g)
	}
	return out
}

// stopSharing is when the user no longer wants to be connected to somebody.
func (a *App) stopSharing(id person.ID) error {
	var errs []error
	if l, _ := a.givenTo(id); len(l) > 0 {
		errs = append(errs, a.writeJSON(people.Path(id, givenFile), map[string]string{}))
	}
	a.lendMu.Lock()
	defer a.lendMu.Unlock()
	for _, x := range a.borrowedFrom(id) {
		if !x.Ended {
			errs = append(errs, a.endBorrowed(id, x))
		}
	}
	return errors.Join(errs...)
}

// watchShared tells friends when something is new in what they get, and sends
// what the user has changed in what others share.
func (a *App) watchShared() {
	told := map[person.ID]string{}
	hourly := time.NewTicker(time.Hour) // the times go on by a day
	defer hourly.Stop()
	for {
		c := a.files.Changed() // before looking, so that nothing is missed
		for id := range a.persons.All() {
			p, ok := a.trustedPerson(id)
			if !ok {
				continue
			}
			links := a.friendLinks(p)
			if l, set := a.given(id); set > 0 {
				s := fmt.Sprint(set)
				for _, dir := range slices.Sorted(maps.Keys(l)) {
					n, last := 0, int64(0)
					for _, r := range a.lentRecords(dir) {
						n, last = n+len(r), max(last, newest(r))
					}
					s += fmt.Sprint(" ", dir, n, last)
					if l[dir] == dav.Busy {
						s += today().String()
					}
				}
				if s != told[id] && len(links) > 0 {
					told[id] = s
					for d := range links {
						a.wg.Go(func() { a.tell(d, lendService, lendRequest{Do: "look"}) })
					}
				}
			}
			if a.toSend(id) {
				for d := range links {
					a.fetchShared(d)
					break
				}
			}
		}
		select {
		case <-a.ctx.Done():
			return
		case <-c:
			sleep(a.ctx, time.Second) // more often follows
		case <-hourly.C:
		}
	}
}

func (a *App) toSend(owner person.ID) bool {
	for _, x := range a.borrowedFrom(owner) {
		if x.Ended || x.Left || a.hasLeft(owner, x) {
			continue
		}
		dir := x.folder(owner)
		for _, r := range items(dir, a.files.Records(dir)) {
			if !r.Theirs() {
				return true
			}
		}
	}
	return false
}
