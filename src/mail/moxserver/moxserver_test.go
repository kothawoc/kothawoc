package moxserver

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"personalsync/mail"
	"personalsync/mail/mailtest"
)

const password = "test password"

// program is a mail program connected with IMAP. It connects anew each time,
// so that it never works with old message numbers.
type program struct{ addr string }

func (p program) do(folder string, f func(*imapclient.Client) error) error {
	c, err := imapclient.DialInsecure(p.addr, nil)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Login(User, password).Wait(); err != nil {
		return err
	}
	if folder != "" {
		if _, err := c.Select(folder, nil).Wait(); err != nil {
			return err
		}
	}
	return f(c)
}

func (p program) message(folder, subject string, f func(*imapclient.Client, imap.UIDSet) error) error {
	return p.do(folder, func(c *imapclient.Client) error {
		found, err := c.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: subject}}}, nil).Wait()
		if err != nil {
			return err
		}
		if len(found.AllUIDs()) != 1 {
			return fmt.Errorf("%d messages %q in %q", len(found.AllUIDs()), subject, folder)
		}
		return f(c, imap.UIDSetNum(found.AllUIDs()...))
	})
}

func (p program) Append(folder, subject string, flags ...string) error {
	return p.do("", func(c *imapclient.Client) error {
		o := &imap.AppendOptions{Time: time.Now()}
		for _, f := range flags {
			o.Flags = append(o.Flags, imap.Flag(f))
		}
		text := mailtest.Text(subject)
		cmd := c.Append(folder, int64(len(text)), o)
		_, err1 := cmd.Write([]byte(text))
		err2 := cmd.Close()
		_, err3 := cmd.Wait()
		return errors.Join(err1, err2, err3)
	})
}

func (p program) Flag(folder, subject, flag string, on bool) error {
	return p.message(folder, subject, func(c *imapclient.Client, ids imap.UIDSet) error {
		op := imap.StoreFlagsAdd
		if !on {
			op = imap.StoreFlagsDel
		}
		return c.Store(ids, &imap.StoreFlags{Op: op, Flags: []imap.Flag{imap.Flag(flag)}}, nil).Close()
	})
}

func (p program) Move(folder, subject, to string) error {
	return p.message(folder, subject, func(c *imapclient.Client, ids imap.UIDSet) error {
		_, err := c.Move(ids, to).Wait()
		return err
	})
}

func (p program) Copy(folder, subject, to string) error {
	return p.message(folder, subject, func(c *imapclient.Client, ids imap.UIDSet) error {
		_, err := c.Copy(ids, to).Wait()
		return err
	})
}

func (p program) Delete(folder, subject string) error {
	return p.message(folder, subject, func(c *imapclient.Client, ids imap.UIDSet) error {
		if err := c.Store(ids, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		return c.UIDExpunge(ids).Close()
	})
}

func (p program) CreateFolder(name string) error {
	return p.do("", func(c *imapclient.Client) error { return c.Create(name, nil).Wait() })
}

func (p program) RenameFolder(from, to string) error {
	return p.do("", func(c *imapclient.Client) error { return c.Rename(from, to, nil).Wait() })
}

func (p program) HideFolder(name string, yes bool) error {
	return p.do("", func(c *imapclient.Client) error {
		if yes {
			return c.Unsubscribe(name).Wait()
		}
		return c.Subscribe(name).Wait()
	})
}

func (p program) DeleteFolder(name string) error {
	return p.do("", func(c *imapclient.Client) error { return c.Delete(name).Wait() })
}

func (p program) View() (out []string, err error) {
	err = p.do("", func(c *imapclient.Client) error {
		list, err := c.List("", "*", &imap.ListOptions{ReturnSubscribed: true}).Collect()
		if err != nil {
			return err
		}
		for _, f := range list {
			if f.Mailbox == "INBOX" { // as IMAP calls it
				f.Mailbox = "Inbox"
			}
			if slices.Contains(f.Attrs, imap.MailboxAttrSubscribed) {
				out = append(out, f.Mailbox)
			} else {
				out = append(out, f.Mailbox+" (hidden)")
			}
			sel, err := c.Select(f.Mailbox, &imap.SelectOptions{ReadOnly: true}).Wait()
			if err != nil {
				return err
			}
			if sel.NumMessages == 0 {
				continue
			}
			whole := &imap.FetchItemBodySection{Peek: true}
			msgs, err := c.Fetch(imap.SeqSet{{Start: 1, Stop: 0}}, &imap.FetchOptions{Flags: true, BodySection: []*imap.FetchItemBodySection{whole}}).Collect()
			if err != nil {
				return err
			}
			for _, m := range msgs {
				var flags []string
				for _, f := range m.Flags {
					if f != `\Recent` {
						flags = append(flags, string(f))
					}
				}
				out = append(out, mailtest.Line(f.Mailbox, string(m.FindBodySection(whole)), flags))
			}
		}
		return nil
	})
	slices.Sort(out)
	return out, err
}

func TestServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr()
	dir := t.TempDir()
	s, err := Open(Options{Dir: dir, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.acc.CheckConsistency(); err != nil {
			t.Error("mox finds its store inconsistent:", err)
		}
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	s.Serve(ln)

	if c, err := imapclient.DialInsecure(addr.String(), nil); err != nil {
		t.Fatal(err)
	} else {
		if c.Login(User, "wrong password").Wait() == nil {
			t.Error("wrong password accepted")
		}
		c.Close()
	}
	if _, err := Open(Options{Dir: t.TempDir(), Password: password}); err == nil || !strings.Contains(err.Error(), "only one") {
		t.Error("second server:", err)
	}
	mailtest.Run(t, s, program{addr.String()})

	// A file left over from a crash must not matter.
	left := s.acc.MessagePath(1 << 20)
	if err := errors.Join(os.MkdirAll(filepath.Dir(left), 0o700), os.WriteFile(left, []byte("x"), 0o600)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := (program{addr.String()}).View(); err != nil {
			t.Error(err)
		}
	}
	os.Remove(left)
}

// stored returns how many message files are real ones, and how many links.
func stored(t *testing.T, dir string) (files, links int) {
	t.Helper()
	filepath.WalkDir(filepath.Join(dir, "data", "accounts", "me", "msg"), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files++
		} else if linked(p) != "" {
			links++
		}
		return nil
	})
	return files, links
}

// Each message is stored once, also after starting again, and also if there
// were two copies before.
func TestOneCopy(t *testing.T) {
	dir := t.TempDir()
	open := func() (*Server, program) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		s, err := Open(Options{Dir: dir, Password: password})
		if err != nil {
			t.Fatal(err)
		}
		s.Serve(ln)
		return s, program{ln.Addr().String()}
	}
	s, p := open()
	d := mailtest.NewDevice(t, 1, s, p)
	step := func(what string, err error) {
		t.Helper()
		if err = errors.Join(err, d.Sync.Sync()); err != nil {
			t.Fatal(what, err)
		}
	}
	var want []string
	same := func(what string, links int) {
		t.Helper()
		got, err := d.View()
		if err != nil || want != nil && !slices.Equal(got, want) {
			t.Fatalf("%s: %v\n%v\nwant\n%v", what, err, got, want)
		}
		if f, l := stored(t, dir); f != 0 || l != links {
			t.Errorf("%s: %d messages stored twice, %d links, want %d", what, f, l, links)
		}
	}
	step("start", nil)
	for _, n := range []string{"one", "two", "three"} {
		step("add", d.Append("Inbox", n))
	}
	step("copy", d.Copy("Inbox", "one", "Trash"))
	step("move", d.Move("Inbox", "two", "Sent"))
	same("new", 4)
	want, _ = d.View()

	// Programs that are connected do not keep it from closing.
	c, err := imapclient.DialInsecure(p.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Login(User, password).Wait(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// As an earlier version left it.
	n := 0
	filepath.WalkDir(filepath.Join(dir, "data", "accounts", "me", "msg"), func(p string, _ os.DirEntry, _ error) error {
		if h := linked(p); h != "" {
			b, err := os.ReadFile(filepath.Join(d.Files.Folder(), "mail/main/messages", h[:2], h+".eml"))
			if err = errors.Join(err, os.Remove(p), os.WriteFile(p, b, 0o600)); err != nil {
				t.Fatal(err)
			}
			n++
		}
		return nil
	})
	if f, _ := stored(t, dir); f != n || n != 4 {
		t.Fatal("the test did not make copies")
	}
	// Links need the files, so make them only when those can be read.
	s, err = Open(Options{Dir: dir, Password: password, Bodies: mail.OpenBodies(d.Files)})
	if err != nil {
		t.Fatal(err)
	}
	if f, l := stored(t, dir); f != 0 || l != 4 {
		t.Errorf("after an upgrade: %d stored twice, %d links", f, l)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Serve(ln)
	d.Program = program{ln.Addr().String()}
	d.Use(s, 1)
	step("again", nil)
	same("after an upgrade", 4)

	// Deleting a message file by hand loses that message only.
	os.RemoveAll(filepath.Join(d.Files.Folder(), "mail/main/messages"))
	step("deleted by hand", errors.Join(d.Files.Scan(t.Context()), d.Append("Inbox", "four")))
	if err := (program{ln.Addr().String()}).message("Inbox", "four", func(c *imapclient.Client, ids imap.UIDSet) error { return nil }); err != nil {
		t.Error("a missing message breaks others:", err)
	}
	if err := s.Close(); err != nil {
		t.Error(err)
	}
}
