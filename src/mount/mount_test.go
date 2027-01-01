//go:build linux && !android

package mount

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"personalsync/disk"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestMain runs the tests where nobody else sees what is mounted.
func TestMain(m *testing.M) {
	if os.Getenv("MOUNT_TEST") == "" {
		c := exec.Command("/proc/self/exe", os.Args[1:]...)
		c.Env = append(os.Environ(), "MOUNT_TEST=1")
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		c.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
			Pdeathsig:   syscall.SIGKILL,
		}
		err := c.Run()
		var e *exec.ExitError
		if errors.As(err, &e) {
			os.Exit(e.ExitCode())
		}
		if err != nil {
			os.Stderr.WriteString("not tested, no namespaces here: " + err.Error() + "\n")
		}
		return
	}
	os.Exit(m.Run())
}

func shownAt(t *testing.T, direct bool) (at string, d disk.FS, f *Folder) {
	t.Helper()
	dir := t.TempDir()
	ok(t, os.Mkdir(dir+"/self", 0o700))
	d, err := (disk.Sealed{Key: bytes.Repeat([]byte{7}, 32)}).Open(dir + "/self")
	ok(t, err)
	t.Cleanup(func() { d.Close() })
	f, err = open(d, dir+"/files", slog.New(slog.NewTextHandler(t.Output(), nil)), direct)
	ok(t, err)
	t.Cleanup(func() { f.Close() })
	return dir + "/files", d, f
}

func has(t *testing.T, d disk.FS, name, want string) {
	t.Helper()
	b, err := disk.ReadFile(d, name)
	if err != nil || string(b) != want {
		t.Fatalf("%s: %q, %v", name, b, err)
	}
}

func TestFolder(t *testing.T) {
	at, d, f := shownAt(t, true)
	ok(t, d.MkdirAll(".sync/tmp"))
	ok(t, d.MkdirAll("secrets"))
	ok(t, os.MkdirAll(at+"/a/b", 0o755))
	ok(t, os.WriteFile(at+"/a/b/one", []byte("first"), 0o644))
	has(t, d, "a/b/one", "first")
	if l, err := os.ReadDir(at); err != nil || len(l) != 1 {
		t.Error("hidden ones are seen", l, err)
	}
	if _, err := os.Stat(at + "/secrets"); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	if err := os.Mkdir(at+"/secrets", 0o700); err == nil {
		t.Error("made a hidden one")
	}
	stored, _ := os.ReadDir(d.Path())
	for _, e := range stored {
		if e.Name() == "a" {
			t.Error("name is not encrypted")
		}
	}

	// Changes in the middle, and at the end.
	w, err := os.OpenFile(at+"/a/b/one", os.O_RDWR, 0)
	ok(t, err)
	_, err = w.WriteAt([]byte("IR"), 1)
	ok(t, err)
	has(t, d, "a/b/one", "first") // nobody sees half of it
	ok(t, w.Sync())
	has(t, d, "a/b/one", "fIRst")
	ok(t, w.Close())
	w, err = os.OpenFile(at+"/a/b/one", os.O_APPEND|os.O_WRONLY, 0)
	ok(t, err)
	_, err = w.WriteString("+more")
	ok(t, errors.Join(err, w.Close()))
	has(t, d, "a/b/one", "fIRst+more")
	ok(t, os.Truncate(at+"/a/b/one", 3))
	has(t, d, "a/b/one", "fIR")

	// As programs save: another name first.
	ok(t, os.WriteFile(at+"/a/new", []byte("second"), 0o600))
	when := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	ok(t, os.Chtimes(at+"/a/new", when, when))
	ok(t, os.Rename(at+"/a/new", at+"/a/b/one"))
	has(t, d, "a/b/one", "second")
	if i, err := os.Stat(at + "/a/b/one"); err != nil || !i.ModTime().Equal(when) || i.Size() != 6 {
		t.Error(i, err)
	}

	// Renamed and deleted while it is open.
	w, err = os.Create(at + "/open")
	ok(t, err)
	w.WriteString("x")
	ok(t, os.Rename(at+"/open", at+"/a/moved"))
	w.WriteString("y")
	ok(t, w.Close())
	has(t, d, "a/moved", "xy")
	if _, err := d.Lstat("open"); err == nil {
		t.Error("the old name is back")
	}
	w, err = os.OpenFile(at+"/a/moved", os.O_RDWR, 0)
	ok(t, err)
	ok(t, os.Remove(at+"/a/moved"))
	w.WriteString("z")
	if i, err := w.Stat(); err != nil || i.Size() != 2 {
		t.Error(i, err)
	}
	ok(t, w.Close())
	if _, err := d.Lstat("a/moved"); err == nil {
		t.Error("deleted file is back")
	}

	if err := os.Remove(at + "/a"); !errors.Is(err, syscall.ENOTEMPTY) {
		t.Error("folder with files:", err)
	}
	if err := os.Symlink("/etc/passwd", at+"/link"); err == nil {
		t.Error("made a link")
	}

	// What another device changes is seen.
	ok(t, disk.Put(d, ".sync/tmp", "a/b/one", []byte("from elsewhere")))
	ok(t, disk.Put(d, ".sync/tmp", "a/late", []byte("new")))
	time.Sleep(1100 * time.Millisecond)
	if b, err := os.ReadFile(at + "/a/b/one"); string(b) != "from elsewhere" {
		t.Errorf("%q %v", b, err)
	}
	if b, err := os.ReadFile(at + "/a/late"); string(b) != "new" {
		t.Errorf("%q %v", b, err)
	}

	// Long names, and taken away while in use.
	long := strings.Repeat("ü", 120)
	w, err = os.Create(at + "/" + long)
	ok(t, err)
	w.WriteString("unsaved")
	ok(t, f.Close())
	has(t, d, long, "unsaved")
	w.Close()
	if l, _ := d.ReadDir(".sync/tmp"); len(l) != 0 {
		t.Error("left behind", l)
	}
	if _, err := os.Lstat(at); !errors.Is(err, fs.ErrNotExist) {
		t.Error("still there", err)
	}
}

// TestRandom does the same to a file here and to an ordinary one.
func TestRandom(t *testing.T) {
	at, _, _ := shownAt(t, true)
	plain := t.TempDir()
	a, err := os.Create(at + "/f")
	ok(t, err)
	b, err := os.Create(plain + "/f")
	ok(t, err)
	both := func(f func(*os.File) error) { t.Helper(); ok(t, errors.Join(f(a), f(b))) }
	for i := range 1500 {
		off, n := rand.Int64N(150000), rand.IntN(20000)
		switch rand.IntN(6) {
		case 0, 1, 2:
			p := make([]byte, n)
			for i := range p {
				p[i] = byte(rand.Uint32())
			}
			both(func(f *os.File) error { _, err := f.WriteAt(p, off); return err })
		case 3:
			both(func(f *os.File) error { return f.Truncate(off) })
		case 4:
			x, y := make([]byte, n), make([]byte, n)
			k, _ := a.ReadAt(x, off)
			l, _ := b.ReadAt(y, off)
			if k != l || !bytes.Equal(x[:k], y[:l]) {
				t.Fatalf("step %d: %d and %d bytes at %d", i, k, l, off)
			}
		case 5:
			if rand.IntN(10) == 0 {
				both((*os.File).Close)
				a, err = os.OpenFile(at+"/f", os.O_RDWR, 0)
				ok(t, err)
				b, err = os.OpenFile(plain+"/f", os.O_RDWR, 0)
				ok(t, err)
			}
		}
	}
	both((*os.File).Close)
	x, err1 := os.ReadFile(at + "/f")
	y, err2 := os.ReadFile(plain + "/f")
	ok(t, errors.Join(err1, err2))
	if !bytes.Equal(x, y) {
		t.Error("different at the end")
	}
}

// TestPrograms uses it as others do.
func TestPrograms(t *testing.T) {
	at, _, _ := shownAt(t, !Possible()) // with the helper, as users have it
	for _, c := range []struct{ need, do string }{
		{"git", "git init -q r && cd r && git config user.name a && git config user.email a@example.com && echo one >f && git add f && git commit -qm one && echo two >>f && git commit -qam two && git fsck --strict && git gc -q && test $(git log --oneline | wc -l) = 2"},
		{"python3", `python3 -I -c "
import sqlite3,mmap
for mode in ('delete','wal'):
    d=sqlite3.connect(mode+'.db'); d.execute('pragma journal_mode='+mode); d.execute('create table t(x)')
    for i in range(20):
        d.execute('insert into t values(?)',('x'*3000,)); d.commit()
    d.close(); d=sqlite3.connect(mode+'.db'); assert d.execute('select count(*) from t').fetchone()[0]==20; assert d.execute('pragma integrity_check').fetchone()[0]=='ok'; d.close()
open('m','wb').write(b'a'*9000); f=open('m','r+b'); m=mmap.mmap(f.fileno(),0); m[5000:5003]=b'xyz'; m.flush(); m.close(); f.close()
assert open('m','rb').read()==b'a'*5000+b'xyz'+b'a'*3997
"`},
		{"tar", "mkdir s && head -c 300000 /dev/urandom >s/x && touch -d 2020-01-01 s/x && tar cf t.tar s && mkdir o && tar xf t.tar -C o && cmp s/x o/s/x && test s/x -ot t.tar && ! test o/s/x -nt s/x && cp -a s s2 && rm -r s && mv s2 s3 && cmp s3/x o/s/x"},
	} {
		if _, err := exec.LookPath(c.need); err != nil {
			t.Log("not here:", c.need)
			continue
		}
		x := exec.Command("sh", "-ec", c.do)
		x.Dir = at
		x.Env = append(os.Environ(), "HOME="+t.TempDir(), "GIT_CONFIG_NOSYSTEM=1")
		if b, err := x.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", c.need, err, b)
		}
	}
	if m, _ := filepath.Glob(at + "/*.db"); len(m) != 2 {
		t.Error(m)
	}
}
