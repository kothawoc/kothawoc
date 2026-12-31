package app

import (
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"personalsync/dav"
)

func anEvent(uid, title, start string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:" + start +
		"\r\nDURATION:PT1H\r\nSUMMARY:" + title + "\r\nLOCATION:Town\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
}

func (d *dev) put(p, text string) {
	d.t.Helper()
	time.Sleep(3 * time.Millisecond) // versions are told apart by the millisecond
	_, err := d.files.Write(p, []byte(text), nil)
	ok(d.t, err)
}

func (d *dev) content(p string) string { b, _, _ := d.files.Read(p); return string(b) }

// from finds what somebody shares.
func (d *dev) from(name string) (out []dav.Collection) {
	for _, kind := range []string{dav.Calendars, dav.Contacts} {
		l, _ := dav.Collections(d.files, kind)
		for _, c := range l {
			if c.From == name {
				out = append(out, c)
			}
		}
	}
	return out
}

func (d *dev) titles(dir string) string {
	var out []string
	for _, r := range items(dir, d.files.List(dir)) {
		for l := range strings.SplitSeq(d.content(r.Path), "\r\n") {
			if s, ok := strings.CutPrefix(l, "SUMMARY:"); ok {
				out = append(out, s)
			}
		}
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

func (d *dev) share(with *dev, dir, level string) {
	d.t.Helper()
	d.call(Request{Do: "person.share", ID: with.me().String(), Folder: dir, Kind: level})
}

func TestShareCalendar(t *testing.T) {
	t.Parallel()
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	day := time.Now().UTC().AddDate(0, 0, 3).Format("20060102")
	const work = "calendars/work"
	anna.put(work+"/displayname", "Work\n")
	anna.put(work+"/color", "#8e24aa\n")
	anna.put(work+"/a.ics", anEvent("a", "Secret plan", day+"T100000Z"))
	anna.put(work+"/b.ics", anEvent("b", "Lunch", day+"T120000Z"))
	anna.put("calendars/personal/c.ics", anEvent("c", "Doctor", day+"T150000Z"))
	if _, err := anna.Call(Request{Do: "person.share", ID: ben.me().String(), Folder: work, Kind: dav.Read}); err == nil {
		t.Error("shared with somebody who is no friend")
	}
	befriended(t, anna, ben)
	from := anna.me().String()
	time.Sleep(300 * time.Millisecond)
	if len(ben.from(from)) != 0 {
		t.Fatal("something is shared without having been asked")
	}

	// Only the times.
	anna.share(ben, work, dav.Busy)
	until(t, "times", func() bool { l := ben.from(from); return len(l) == 1 && l[0].Items == 2 })
	c := ben.from(from)[0]
	if c.Name != "Work (Anna)" || c.Color != "#8e24aa" || c.Level != dav.Busy || ben.titles(c.ID) != "Busy,Busy" {
		t.Errorf("%+v %s", c, ben.titles(c.ID))
	}
	for _, dir := range []string{"calendars", "people"} {
		for _, r := range ben.files.List(dir) {
			if s := ben.content(r.Path); strings.Contains(s, "Secret") || strings.Contains(s, "Town") || strings.Contains(s, "UID:a\r") || strings.Contains(s, "Doctor") {
				t.Errorf("%s says too much: %s", r.Path, s)
			}
		}
	}
	anna.put(work+"/a.ics", anEvent("a", "Secret plan", day+"T110000Z")) // now it touches the other
	until(t, "one time", func() bool { return ben.from(from)[0].Items == 1 })

	// All of it, to read. The one with the times goes.
	anna.share(ben, work, dav.Read)
	until(t, "all", func() bool { l := ben.from(from); return len(l) == 1 && ben.titles(l[0].ID) == "Lunch,Secret plan" })
	dir := ben.from(from)[0].ID
	h := (&dav.Server{Store: ben.files}).Handler("x")
	put := func(name, text string) int {
		r, _ := http.NewRequest("PUT", "http://x/me/"+dir+"/"+name, strings.NewReader(text))
		r.Header.Set("Content-Type", "text/calendar")
		r.SetBasicAuth("me", "x")
		w := &answered{h: http.Header{}}
		h.ServeHTTP(w, r)
		return w.code
	}
	if n := put("b.ics", anEvent("b", "Mine", day+"T120000Z")); n != http.StatusForbidden {
		t.Error("changed what is read only:", n)
	}
	ben.put(dir+"/b.ics", anEvent("b", "Mine", day+"T120000Z")) // as by a program that uses the files
	ben.put(dir+"/new.ics", anEvent("new", "New", day+"T120000Z"))
	ok(t, ben.files.Remove(dir+"/a.ics", nil))
	until(t, "taken back", func() bool {
		return strings.HasPrefix(ben.titles(dir), "Lunch,") && strings.HasSuffix(ben.titles(dir), "Secret plan")
	})
	if s := anna.titles(work); s != "Lunch,Secret plan" {
		t.Error("changed at the owner", s)
	}

	// Changes both ways.
	anna.share(ben, work, dav.Full)
	until(t, "full", func() bool { return ben.from(from)[0].Level == dav.Full })
	if n := put("b.ics", anEvent("b", "Dinner", day+"T190000Z")); n >= 300 {
		t.Error(n)
	}
	until(t, "Ben's change", func() bool { return strings.Contains(anna.titles(work), "Dinner") })
	ben.put(dir+"/own.ics", anEvent("own", "By Ben", day+"T080000Z"))
	until(t, "Ben's event", func() bool { return strings.Contains(anna.titles(work), "By Ben") })
	until(t, "settled", func() bool { return !ben.toSend(anna.me()) })
	anna.put(work+"/own.ics", anEvent("own", "By both", day+"T080000Z"))
	until(t, "Anna's change", func() bool { return strings.Contains(ben.titles(dir), "By both") })
	ok(t, ben.files.Remove(dir+"/own.ics", nil))
	until(t, "deleted by Ben", func() bool { return !strings.Contains(anna.titles(work), "By both") })
	if r, _ := anna.files.Last(work + "/own.ics"); !r.Deleted {
		t.Error("still there")
	}

	// Ben removes it from his. Nothing happens to Anna's.
	was := anna.titles(work)
	ben.call(Request{Do: "collection.remove", ID: dir})
	time.Sleep(deleteWait + 1500*time.Millisecond)
	if anna.titles(work) != was || len(ben.from(from)) != 0 {
		t.Error("deleted at the owner's", anna.titles(work), ben.from(from))
	}
	g := ben.friend(t, "Anna").Gets
	if len(g) != 1 || g[0].Shown || g[0].Name != "Work" {
		t.Fatalf("%+v", g)
	}
	ben.call(Request{Do: "person.show", ID: from, Key: g[0].ID, Yes: true})
	until(t, "shown again", func() bool {
		l := ben.from(from)
		return len(l) == 1 && l[0].Name == "Work (Anna)" && ben.titles(l[0].ID) == was
	})
	time.Sleep(deleteWait + time.Second)
	if anna.titles(work) != was {
		t.Error("the old deletions were sent", anna.titles(work))
	}

	// No longer shared: Ben keeps what he has, and hears of nothing new.
	anna.share(ben, work, "")
	until(t, "ended", func() bool { return ben.from(from)[0].Level == dav.Ended })
	anna.put(work+"/later.ics", anEvent("later", "Later", day+"T080000Z"))
	time.Sleep(1500 * time.Millisecond)
	if ben.titles(dir) != was {
		t.Error(ben.titles(dir))
	}
	if n := put("b.ics", anEvent("b", "My own now", day+"T190000Z")); n >= 300 {
		t.Error(n)
	}
	time.Sleep(1500 * time.Millisecond)
	if strings.Contains(anna.titles(work), "My own") {
		t.Error("it still goes to the owner")
	}
}

type answered struct {
	h    http.Header
	code int
}

func (a *answered) Header() http.Header { return a.h }
func (a *answered) WriteHeader(n int)   { a.code = n }
func (a *answered) Write(b []byte) (int, error) {
	if a.code == 0 {
		a.code = 200
	}
	return len(b), nil
}

// Both change the same event while they are not connected.
func TestShareWhileAway(t *testing.T) {
	t.Parallel()
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	const home = "calendars/personal"
	anna.put(home+"/a.ics", anEvent("a", "Tea", "20270101T100000Z"))
	anna.put(home+"/b.ics", anEvent("b", "Cake", "20270102T100000Z"))
	anna.put(home+"/c.ics", anEvent("c", "Milk", "20270102T100000Z"))
	anna.share(ben, home, dav.Full)
	from := anna.me().String()
	until(t, "there", func() bool { l := ben.from(from); return len(l) == 1 && l[0].Items == 3 })
	dir := ben.from(from)[0].ID
	for _, l := range anna.node.Friends() {
		l.Close()
	}
	until(t, "away", func() bool { return len(ben.node.Friends()) == 0 })
	anna.put(home+"/a.ics", strings.Replace(anna.content(home+"/a.ics"), "Town", "Garden", 1))
	ben.put(dir+"/a.ics", strings.Replace(ben.content(dir+"/a.ics"), "Tea", "Green tea", 1))
	anna.put(home+"/b.ics", strings.Replace(anna.content(home+"/b.ics"), "Cake", "Pie", 1))
	ok(t, ben.files.Remove(dir+"/b.ics", nil))
	ok(t, anna.files.Remove(home+"/c.ics", nil))
	ben.put(dir+"/c.ics", strings.Replace(ben.content(dir+"/c.ics"), "Milk", "Oat milk", 1))
	time.Sleep(deleteWait)
	ok(t, dialTo(ben, anna))
	const want = "Green tea,Oat milk,Pie"
	until(t, "the same at both", func() bool { return anna.titles(home) == want && ben.titles(dir) == want && !ben.toSend(anna.me()) })
	if s := anna.content(home + "/a.ics"); !strings.Contains(s, "Garden") || s != ben.content(dir+"/a.ics") {
		t.Error(s)
	}
}

// A friend who can change an address book cannot change who is who, nor reach
// anything else.
func TestShareContacts(t *testing.T) {
	t.Parallel()
	anna, ben, carl := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Carl")
	befriended(t, anna, ben)
	befriended(t, anna, carl)
	const book = "contacts/personal"
	until(t, "Carl's card", func() bool { return len(anna.contacts()) == 3 })
	anna.share(ben, book, dav.Full)
	from := anna.me().String()
	until(t, "there", func() bool { l := ben.from(from); return len(l) == 1 && l[0].Items >= 2 })
	dir := ben.from(from)[0].ID
	if _, known := ben.contacts()[carl.me()]; known {
		t.Error("Carl counts as somebody that Ben has added")
	}
	card := path.Base(anna.contacts()[carl.me()].path)
	until(t, "the card", func() bool { return ben.content(dir+"/"+card) != "" })
	was := anna.content(book + "/" + card)
	ben.put(dir+"/"+card, strings.Replace(was, carl.me().String(), ben.me().String(), -1))
	until(t, "taken back", func() bool { return ben.content(dir+"/"+card) == was && !ben.toSend(anna.me()) })
	if anna.content(book+"/"+card) != was {
		t.Error("Ben took Carl's place")
	}
	ben.put(dir+"/"+card, strings.Replace(was, "FN:Carl", "FN:Karl", 1))
	until(t, "renamed", func() bool { return strings.Contains(anna.content(book+"/"+card), "FN:Karl") })

	id := ben.friend(t, "Anna").Gets[0].ID
	for _, r := range []lendRequest{{ID: id, Name: "../../people/x.vcf"}, {ID: id, Name: "x.txt"}, {ID: id, Name: ".x.vcf"}, {ID: "0", Name: "x.vcf"}} {
		if _, err := anna.takeBack(ben.me(), r, []byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:X\r\nEND:VCARD\r\n")); err == nil {
			t.Errorf("took %+v", r)
		}
	}
	if _, err := anna.takeBack(carl.me(), lendRequest{ID: id, Name: "x.vcf"}, []byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:X\r\nEND:VCARD\r\n")); err == nil {
		t.Error("Carl can use what Ben may")
	}
	if len(carl.friend(t, "Anna").Gets) != 0 {
		t.Error("Carl hears of it")
	}
	// Ben cannot pass it on.
	befriended(t, ben, carl)
	if _, err := ben.Call(Request{Do: "person.share", ID: carl.me().String(), Folder: dir, Kind: dav.Read}); err == nil {
		t.Error("shared what is somebody else's")
	}
	// The end of the friendship ends it.
	anna.call(Request{Do: "person.trust", ID: ben.me().String()})
	if len(anna.friend(t, "Ben").Gives) != 0 {
		t.Error("it would go on when they are friends again")
	}
	ben.call(Request{Do: "person.trust", ID: from})
	if l := ben.from(from); len(l) != 1 || l[0].Level != dav.Ended {
		t.Errorf("%+v", l)
	}
}

// Ben has two devices, and both are connected with Anna. They fetch the same and
// change different things, and nothing clashes.
func TestShareTwoDevices(t *testing.T) {
	t.Parallel()
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	phone := newDev(t, "ben-phone")
	pair(ben, phone)
	until(t, "known", func() bool {
		return len(anna.friend(t, "Ben").Devices) == 2 && phone.state().Me.Confirmed && len(phone.state().People) == 1
	})
	ok(t, dialTo(phone, anna))
	const home = "calendars/personal"
	for i := range 5 {
		anna.put(home+"/"+string(rune('a'+i))+".ics", anEvent(string(rune('a'+i)), "A"+string(rune('0'+i)), "20270101T100000Z"))
	}
	anna.share(ben, home, dav.Full)
	from := anna.me().String()
	until(t, "at both", func() bool {
		for _, d := range []*dev{ben, phone} {
			if l := d.from(from); len(l) != 1 || l[0].Items != 5 {
				return false
			}
		}
		return true
	})
	dir := ben.from(from)[0].ID
	for i := range 5 {
		n := string(rune('0' + i))
		anna.put(home+"/a.ics", anEvent("a", "A"+n, "20270101T100000Z"))
		ben.put(dir+"/b.ics", anEvent("b", "B"+n, "20270101T100000Z"))
		phone.put(dir+"/c.ics", anEvent("c", "C"+n, "20270101T100000Z"))
		time.Sleep(300 * time.Millisecond)
	}
	ok(t, phone.files.Remove(dir+"/d.ics", nil))
	const want = "A4,A4,B4,C4"
	until(t, "all the same", func() bool {
		return anna.titles(home) == want && ben.titles(dir) == want && phone.titles(dir) == want && !ben.toSend(anna.me()) && !phone.toSend(anna.me())
	})
	time.Sleep(time.Second)
	for _, d := range []*dev{anna, ben, phone} {
		if l := d.files.List(".conflicts"); len(l) != 0 {
			t.Error(d.Profile.Name(), "has conflicts", l)
		}
	}
}

// The times of all own calendars together, but not of those that others share.
func TestShareAllCalendars(t *testing.T) {
	anna, ben, carl := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Carl")
	befriended(t, anna, ben)
	befriended(t, anna, carl)
	day := time.Now().UTC().AddDate(0, 0, 3).Format("20060102")
	carl.put("calendars/c/displayname", "Carl's\n")
	carl.put("calendars/c/x.ics", anEvent("x", "Of Carl", day+"T200000Z"))
	carl.share(anna, "calendars/c", dav.Read)
	until(t, "Anna has that of Carl", func() bool { return len(anna.from(carl.me().String())) == 1 })
	anna.put("calendars/personal/a.ics", anEvent("a", "Doctor", day+"T100000Z"))
	anna.put("calendars/work/displayname", "Work\n")
	anna.put("calendars/work/b.ics", anEvent("b", "Plan", day+"T103000Z")) // at the same time in part
	anna.put("calendars/work/c.ics", anEvent("c", "Lunch", day+"T120000Z"))
	if _, err := anna.Call(Request{Do: "person.share", ID: ben.me().String(), Folder: "calendars", Kind: dav.Read}); err == nil {
		t.Error("shared all of all")
	}
	anna.share(ben, "calendars", dav.Busy)
	from := anna.me().String()
	busy := func(n int) func() bool {
		return func() bool { l := ben.from(from); return len(l) == 1 && l[0].Items == n }
	}
	until(t, "two times", busy(2))
	if c := ben.from(from)[0]; c.Name != "All calendars (Anna)" || c.Level != dav.Busy || ben.titles(c.ID) != "Busy,Busy" {
		t.Errorf("%+v", c)
	}
	anna.put("calendars/new/d.ics", anEvent("d", "Dinner", day+"T180000Z"))
	until(t, "a new calendar", busy(3))
	anna.call(Request{Do: "collection.remove", ID: "calendars/work"})
	until(t, "a calendar less", busy(2))
	carl.put("calendars/c/y.ics", anEvent("y", "Of Carl", day+"T220000Z"))
	until(t, "Anna has it", func() bool { return anna.from(carl.me().String())[0].Items == 2 })
	time.Sleep(1500 * time.Millisecond)
	if !busy(2)() {
		t.Error("the times of Carl went to Ben")
	}
}
