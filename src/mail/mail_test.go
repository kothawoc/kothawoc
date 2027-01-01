package mail_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"personalsync/disk"
	"personalsync/mail"
	"personalsync/mail/mailtest"
)

func TestMemory(t *testing.T) {
	m := mailtest.NewMemory()
	mailtest.Run(t, m, m)
}

// Devices make random changes, sync now and then, fail now and then, and
// sometimes lose their mail server's store. In the end all show the same, and
// no message is lost that nobody deleted.
func TestRandom(t *testing.T) {
	rounds := 40
	if n, err := strconv.Atoi(os.Getenv("MAIL_ROUNDS")); err == nil {
		rounds = n
	}
	for seed := range rounds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { t.Parallel(); random(t, uint64(seed)) })
	}
}

func random(t *testing.T, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, 1))
	var ds []*mailtest.Device
	mems := map[*mailtest.Device]*mailtest.Memory{}
	renew := func(d *mailtest.Device, i int) {
		m := mailtest.NewMemory()
		m.Fail = func() error {
			if rng.IntN(8) == 0 {
				return errors.New("crash")
			}
			return nil
		}
		mems[d], d.Program = m, m
		d.Use(m, byte(i+1))
	}
	for i := range 3 {
		d := mailtest.NewDevice(t, byte(i+1), mailtest.NewMemory(), nil)
		renew(d, i)
		ds = append(ds, d)
	}
	folders := []string{"Inbox", "Sent", "Work", "Work/A", "B"}
	deleted, added := map[string]bool{}, map[string]bool{}
	pick := func() string { return folders[rng.IntN(len(folders))] }
	for step := range 120 {
		i := rng.IntN(len(ds))
		d := ds[i]
		view, _ := d.View()
		var from, subject string
		if msgs := slices.DeleteFunc(view, func(l string) bool { return !strings.Contains(l, ": ") }); len(msgs) > 0 {
			from, subject, _ = strings.Cut(msgs[rng.IntN(len(msgs))], ": ")
			subject, _, _ = strings.Cut(subject, " ")
		}
		// Errors, such as for a missing folder, are fine here.
		switch n := rng.IntN(20); {
		case n < 5:
			subject = fmt.Sprintf("m%d", step)
			if d.Append(pick(), subject) == nil {
				added[subject] = true
			}
		case n < 8:
			d.Flag(from, subject, []string{`\Seen`, `\Flagged`, "x"}[rng.IntN(3)], rng.IntN(3) > 0)
		case n < 10:
			d.Move(from, subject, pick())
		case n < 11 && subject != "":
			d.Delete(from, subject)
			deleted[subject] = true
		case n < 12:
			d.CreateFolder(pick())
		case n < 13:
			d.RenameFolder(folders[1+rng.IntN(4)], folders[1+rng.IntN(4)])
		case n < 14 && step%3 == 0:
			f := folders[2+rng.IntN(3)]
			if d.DeleteFolder(f) != nil {
				break
			}
			for _, l := range view {
				if s, ok := strings.CutPrefix(l, f+": "); ok {
					s, _, _ = strings.Cut(s, " ")
					deleted[s] = true
				}
			}
		case n < 17:
			d.Sync.Sync()
		case n < 19:
			d.Pull(ds[rng.IntN(len(ds))])
		default:
			if d.Sync.Sync() == nil { // otherwise there may be mail only it has
				renew(d, i)
			}
		}
	}
	for _, m := range mems {
		m.Fail = nil
	}
	mailtest.Settle(t, ds...)
	view := mailtest.Same(t, ds...)
	seen := map[string]int{}
	for _, l := range view {
		if _, s, ok := strings.Cut(l, ": "); ok {
			s, _, _ = strings.Cut(s, " ")
			seen[s]++
		}
		if strings.Contains(l, "damaged") {
			t.Error(l)
		}
	}
	for s := range added {
		if seen[s] == 0 && !deleted[s] {
			t.Errorf("%s is lost", s)
		}
		if seen[s] > 1 {
			t.Errorf("%s is there %d times", s, seen[s])
		}
	}
	for _, d := range ds {
		// If a message is deleted on one device, and changed on another that
		// then loses its server's store, only its state is left.
		n := 0
		for _, r := range d.Files.List(mail.Root + "/state") {
			b, _, _ := d.Files.Read(r.Path)
			var st mail.State
			if err := json.Unmarshal(b, &st); err != nil {
				t.Error(err)
			}
			if _, ok := d.Files.Stat(mail.Root + "/messages/" + st.Message[:2] + "/" + st.Message + ".eml"); ok {
				n++
			}
		}
		if n != len(view)-foldersIn(view) {
			t.Errorf("%d usable state files for %d messages", n, len(view)-foldersIn(view))
		}
		if _, err := os.Stat(filepath.Join(d.Files.Folder(), ".conflicts")); err == nil {
			t.Error("conflict copies made")
		}
	}
}

func foldersIn(view []string) (n int) {
	for _, l := range view {
		if !strings.Contains(l, ": ") {
			n++
		}
	}
	return n
}

func TestMerge(t *testing.T) {
	st := func(folder, flags string) []byte {
		return fmt.Appendf(nil, `{"message":"%064d","folder":%q,"flags":[%s],"received":"2026-01-02T03:04:05Z"}`, 1, folder, flags)
	}
	p := mail.Root + "/state/x.json"
	got, exact, err := mail.Merger{}.Merge(p, st("Inbox", `"a","b"`), st("Inbox", `"b","c"`), st("Work", `"a","b","d"`))
	if err != nil || !exact || !strings.Contains(strings.Join(strings.Fields(string(got)), ""), `"folder":"Work","flags":["b","c","d"]`) {
		t.Errorf("%s %v %v", got, exact, err)
	}
	if _, _, err := (mail.Merger{}).Merge(p, st("Inbox", ""), []byte("{}"), st("Inbox", "")); err == nil {
		t.Error("damaged state accepted")
	}
}

// A message whose content was lost, such as deleted by hand, and that is then
// moved on another device must not keep all other mail from being synced.
func TestLostAndMoved(t *testing.T) {
	m := mailtest.NewMemory()
	d := mailtest.NewDevice(t, 1, m, m)
	for _, s := range []string{"one", "two"} {
		if err := d.Append("Inbox", s); err != nil {
			t.Fatal(err)
		}
	}
	mailtest.Settle(t, d)
	var state mail.Item
	for _, it := range mail.List(d.Files, "Inbox") {
		if b, _ := mail.Content(d.Files, it.Message); strings.Contains(string(b), "one") {
			state = it
		}
	}
	m.UseBodies(func(hash string) (disk.File, error) {
		if hash == state.Message {
			return nil, fs.ErrNotExist
		}
		return mail.OpenBodies(d.Files)(hash)
	})
	if err := os.Remove(filepath.Join(d.Files.Folder(), mail.Root, "messages", state.Message[:2], state.Message+".eml")); err != nil {
		t.Fatal(err)
	}
	if err := d.Files.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	b, _, err := d.Files.Read(state.Key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Files.Write(state.Key, []byte(strings.Replace(string(b), `"Inbox"`, `"Work"`, 1)), nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Append("Inbox", "three"); err != nil {
		t.Fatal(err)
	}
	if err := d.Sync.Sync(); err != nil {
		t.Fatal(err)
	}
	if n := d.Count("messages"); n != 2 {
		t.Error(n, "messages")
	}
}
