package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"personalsync/dav"
)

func TestShareWithGroup(t *testing.T) {
	anna, ben, carl := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Carl")
	befriended(t, anna, ben)
	befriended(t, anna, carl)
	day := time.Now().UTC().AddDate(0, 0, 3).Format("20060102")
	const work = "calendars/work"
	anna.put(work+"/displayname", "Work\n")
	anna.put(work+"/a.ics", anEvent("a", "Plan", day+"T100000Z"))
	from := anna.me().String()
	has := func(d *dev, level string) func() bool {
		return func() bool {
			now := "" // what has ended may stay as a copy
			for _, c := range d.from(from) {
				if c.Level != dav.Ended {
					now += c.Level
				}
			}
			return now == level
		}
	}
	id := func(l ...*dev) (out []string) {
		for _, d := range l {
			out = append(out, d.me().String())
		}
		return out
	}
	share := func(d *dev, g, dir, level string) error {
		_, err := d.Call(Request{Do: "group.share", ID: g, Folder: dir, Kind: level})
		return err
	}
	public := anna.create(Request{Name: "Open", Kind: "public"})
	if err := share(anna, public, work, dav.Read); err == nil || !strings.Contains(err.Error(), "private") {
		t.Error(err)
	}
	g := anna.create(Request{Name: "Family", Kind: "private", List: id(ben)})
	if share(anna, g, "calendars/none", dav.Read) == nil || share(anna, g, work, "all") == nil {
		t.Error("shared nonsense")
	}
	ok(t, share(anna, g, work, dav.Busy))
	until(t, "Ben has the times", has(ben, dav.Busy))
	time.Sleep(300 * time.Millisecond)
	if !has(carl, "")() {
		t.Error("Carl is no member")
	}
	if f := anna.friend(t, "Ben"); len(f.Gives) > 0 || len(f.Through) != 1 || f.Through[0] != (GroupGift{"Family", work, dav.Busy}) {
		t.Errorf("%+v", f)
	}

	// The one that allows more counts.
	anna.share(ben, work, dav.Read)
	until(t, "Ben may read", has(ben, dav.Read))
	anna.share(ben, work, "")
	until(t, "only the times again", has(ben, dav.Busy))

	// Members come and go in one's own group.
	edit := func(l ...*dev) { anna.call(Request{Do: "group.change", ID: g, List: id(l...)}) }
	edit(ben, carl)
	until(t, "Carl has it too", has(carl, dav.Busy))
	edit(carl)
	until(t, "Ben has it no longer", has(ben, ""))
	if !has(carl, dav.Busy)() {
		t.Error("Carl lost it")
	}
	anna.call(Request{Do: "group.remove", ID: g})
	until(t, "over", has(carl, ""))
}

// In a group of somebody else, new members do not get it by themselves.
func TestShareWithGroupOfAnother(t *testing.T) {
	anna, ben, carl := somebody(t, "Anna"), somebody(t, "Ben"), somebody(t, "Carl")
	befriended(t, anna, ben)
	befriended(t, anna, carl)
	anna.put("contacts/club/displayname", "Club\n")
	anna.put("contacts/club/x.vcf", "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:x\r\nFN:Xaver\r\nEND:VCARD\r\n")
	from := anna.me().String()
	g := ben.create(Request{Name: "Club", Kind: "private", List: []string{from}})
	anna.sees("Club")
	anna.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	until(t, "Anna is in it", func() bool { return anna.groupInfoOf(g).Known })
	anna.call(Request{Do: "group.share", ID: g, Folder: "contacts/club", Kind: dav.Full})
	until(t, "Ben has it", func() bool { l := ben.from(from); return len(l) == 1 && l[0].Level == dav.Full })
	ben.call(Request{Do: "group.change", ID: g, List: []string{from, carl.me().String()}})
	until(t, "Anna is asked", func() bool { return slices.Equal(anna.groupInfoOf(g).Without, []string{"Carl"}) })
	time.Sleep(500 * time.Millisecond)
	if len(carl.from(from)) > 0 {
		t.Error("Ben gave away what Anna shares")
	}
	anna.call(Request{Do: "group.sharemore", ID: g})
	until(t, "Carl has it", func() bool { return len(carl.from(from)) == 1 })
	if l := anna.groupInfoOf(g); len(l.Without) > 0 || l.Gives["contacts/club"] != dav.Full {
		t.Errorf("%+v", l)
	}
	anna.call(Request{Do: "group.subscribe", ID: g})
	until(t, "over", func() bool { l := carl.from(from); return len(l) == 0 || l[0].Level == dav.Ended })
}
