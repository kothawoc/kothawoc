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

func (p program) DeleteFolder(name string) error {
	return p.do("", func(c *imapclient.Client) error { return c.Delete(name).Wait() })
}

func (p program) View() (out []string, err error) {
	err = p.do("", func(c *imapclient.Client) error {
		list, err := c.List("", "*", nil).Collect()
		if err != nil {
			return err
		}
		for _, f := range list {
			if f.Mailbox == "INBOX" { // as IMAP calls it
				f.Mailbox = "Inbox"
			}
			out = append(out, f.Mailbox)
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
	addr := ln.Addr().(*net.TCPAddr)
	ln.Close()
	s, err := Open(t.TempDir(), addr, password)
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
	s.Serve()

	if c, err := imapclient.DialInsecure(addr.String(), nil); err != nil {
		t.Fatal(err)
	} else {
		if c.Login(User, "wrong password").Wait() == nil {
			t.Error("wrong password accepted")
		}
		c.Close()
	}
	if _, err := Open(t.TempDir(), addr, password); err == nil || !strings.Contains(err.Error(), "only one") {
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
