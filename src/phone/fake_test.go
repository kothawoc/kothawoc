package phone

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"personalsync/disk"
	"personalsync/identity"
	"personalsync/pim"
	"personalsync/store"

	"log/slog"
)

// fake has tables like Android's.
type fake struct {
	t       *testing.T
	tables  map[string][]Row
	last    int
	writes  int
	photos  map[string][]byte // in full size, by contact
	before  func()            // once, before the next change
	refused bool
	reading bool
}

func (f *fake) Open() (Info, error) {
	return Info{Allowed: !f.refused, Zone: "Europe/London", Account: "PersonalSync", Type: "personalsync.app"}, nil
}
func (f *fake) Close() error                    { f.tables = map[string][]Row{}; return nil }
func (f *fake) Photo(id string) ([]byte, error) { return f.photos[id], nil }

func (f *fake) table(uri string) string {
	u, err := url.Parse(uri)
	if err == nil && u.RawQuery == "" && f.reading {
		return strings.TrimPrefix(u.Path, "/")
	}
	if err != nil || u.Query().Get("caller_is_syncadapter") != "true" || u.Query().Get("account_type") != "personalsync.app" {
		f.t.Errorf("bad address %s", uri)
	}
	return strings.TrimPrefix(u.Path, "/")
}

func matches(r Row, where string, args []string) bool {
	if where == "" {
		return true
	}
	if l, ok := strings.CutPrefix(where, "raw_contact_id IN ("); ok {
		return strings.Contains(","+strings.TrimSuffix(l, ")")+",", ","+r["raw_contact_id"]+",")
	}
	for i, c := range strings.Split(where, " AND ") {
		k, ok := strings.CutSuffix(c, "=?")
		if !ok {
			panic(where)
		}
		if v := r[k]; v != args[i] && !(v == "" && args[i] == "0") {
			return false
		}
	}
	return true
}

func (f *fake) Query(uri string, cols []string, where string, args []string) (out []Row, err error) {
	f.reading = true
	defer func() { f.reading = false }()
	for _, r := range f.tables[f.table(uri)] {
		if !matches(r, where, args) {
			continue
		}
		q := Row{}
		for _, c := range cols {
			if r[c] != "" {
				q[c] = r[c]
			}
		}
		out = append(out, q)
	}
	return out, nil
}

func (f *fake) Apply(authority string, ops []Op) ([]string, error) {
	if f.before != nil {
		do := f.before
		f.before = nil
		do()
	}
	saved := map[string][]Row{}
	for k, l := range f.tables {
		for _, r := range l {
			c := Row{}
			for a, b := range r {
				c[a] = b
			}
			saved[k] = append(saved[k], c)
		}
	}
	ids := make([]string, len(ops))
	for i, o := range ops {
		if !strings.HasPrefix(o.URI, "content://"+authority+"/") {
			f.t.Errorf("%s in %s", o.URI, authority)
		}
		f.writes++
		t := f.table(o.URI)
		v := Row{}
		for k, x := range o.Values {
			v[k] = x
		}
		for k, n := range o.Back {
			v[k] = ids[n]
		}
		if len(o.Photo) > 0 {
			v["data15"] = base64.StdEncoding.EncodeToString(append([]byte("small"), o.Photo[:min(4, len(o.Photo))]...))
		}
		switch o.Do {
		case "insert":
			if t == "settings" {
				continue
			}
			ids[i] = f.insert(t, v)
		case "update":
			n := 0
			for _, r := range f.tables[t] {
				if matches(r, o.Where, o.Args) {
					for k, x := range v {
						r[k] = x
					}
					n++
				}
			}
			if o.Expect > 0 && n != o.Expect {
				f.tables = saved
				return nil, errors.New("not as expected")
			}
		case "delete":
			f.delete(t, func(r Row) bool { return matches(r, o.Where, o.Args) })
		}
	}
	return ids, nil
}

func (f *fake) insert(t string, v Row) string {
	f.last++
	v["_id"] = strconv.Itoa(f.last)
	if o := v["original_sync_id"]; o != "" && v["original_id"] == "" {
		for _, r := range f.tables[t] {
			if r["_sync_id"] == o && r["calendar_id"] == v["calendar_id"] {
				v["original_id"] = r["_id"]
			}
		}
	}
	f.tables[t] = append(f.tables[t], v)
	return v["_id"]
}

func (f *fake) delete(t string, which func(Row) bool) {
	var keep []Row
	for _, r := range f.tables[t] {
		if !which(r) {
			keep = append(keep, r)
			continue
		}
		id := r["_id"]
		for child, col := range map[string]string{"raw_contacts": "data/raw_contact_id", "events": "reminders/event_id", "groups": "data/data1", "calendars": "events/calendar_id"} {
			if child == t {
				table, c, _ := strings.Cut(col, "/")
				defer f.delete(table, func(r Row) bool { return r[c] == id && (t != "groups" || r["mimetype"] == groupKind) })
			}
		}
		if t == "events" {
			defer f.delete("attendees", func(r Row) bool { return r["event_id"] == id })
			defer f.delete("events", func(r Row) bool { return r["original_id"] == id })
		}
	}
	f.tables[t] = keep
}

type env struct {
	*testing.T
	*fake
	s     *Sync
	other int
}

func start(t *testing.T) *env {
	st, err := store.Open(t.TempDir(), identity.ID{1}, store.Options{Merge: pim.Merger{}})
	if err != nil {
		t.Fatal(err)
	}
	copies, err := disk.Plain(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(); copies.Close() })
	f := &fake{t: t, tables: map[string][]Row{}, photos: map[string][]byte{}}
	return &env{T: t, fake: f, s: &Sync{Store: st, System: f, Copies: copies, Log: slog.New(slog.NewTextHandler(os.Stderr, nil))}}
}

// sync does it twice: the second time there must be nothing left to do.
func (e *env) sync() {
	e.Helper()
	if err := e.s.Once(); err != nil {
		e.Fatal(err)
	}
	was := e.writes
	if err := e.s.Once(); err != nil {
		e.Fatal(err)
	}
	if e.writes != was {
		e.Errorf("%d more changes the second time", e.writes-was)
	}
	n := 0
	for _, r := range append(e.s.Store.List("contacts"), e.s.Store.List("calendars")...) {
		if strings.HasSuffix(r.Path, ".vcf") || strings.HasSuffix(r.Path, ".ics") {
			n++
		}
	}
	if l, _ := e.s.Copies.ReadDir("."); len(l) > n {
		e.Errorf("%d copies of %d files", len(l), n)
	}
}

func (e *env) write(p, s string) {
	e.Helper()
	if _, err := e.s.Store.Write(p, []byte(strings.ReplaceAll(strings.TrimLeft(s, "\n"), "\n", "\r\n")), nil); err != nil {
		e.Fatal(err)
	}
}

func (e *env) read(p string) string {
	e.Helper()
	b, _, err := e.s.Store.Read(p)
	if err != nil {
		e.Fatal(p, err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func (e *env) row(t, k, v string) Row {
	e.Helper()
	for _, r := range e.tables[t] {
		if r[k] == v {
			return r
		}
	}
	e.Fatalf("no %s with %s=%s in %v", t, k, v, e.tables[t])
	return nil
}

func (e *env) has(text string, lines ...string) {
	e.Helper()
	for _, l := range lines {
		if no, ok := strings.CutPrefix(l, "!"); ok {
			if strings.Contains(text, no) {
				e.Errorf("%q is in\n%s", no, text)
			}
		} else if !strings.Contains("\n"+text, "\n"+l+"\n") {
			e.Errorf("no line %q in\n%s", l, text)
		}
	}
}

func at(zone, v string) string {
	l, err := time.LoadLocation(zone)
	if err != nil {
		panic(err)
	}
	t, err := time.ParseInLocation("2006-01-02 15:04", v, l)
	if err != nil {
		panic(err)
	}
	return fmt.Sprint(t.UnixMilli())
}
