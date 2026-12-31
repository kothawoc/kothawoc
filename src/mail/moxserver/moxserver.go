// Package moxserver is a mail.Server that uses mox's IMAP server and message
// store (github.com/mjl-/mox). Only this package knows about mox and its
// database.
package moxserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/mjl-/mox/config"
	"github.com/mjl-/mox/imapserver"
	"github.com/mjl-/mox/mlog"
	moxconfig "github.com/mjl-/mox/mox-"
	"github.com/mjl-/mox/store"
	"xmjl.nl/bstore"

	"personalsync/mail"
)

const account = "me"

// User is the name to log in with.
const User = account + "@personalsync"

// These are kept in mox's own database, with the mail. The names of the types
// and fields are part of the database.

type personalsyncMessage struct {
	ID     int64  `bstore:"noauto"` // of the message
	Key    string `bstore:"unique"`
	Synced string
}

type personalsyncFolder struct {
	ID     int64 `bstore:"noauto"` // of the mailbox
	Key    string
	Name   string // when it was linked
	Synced string
}

type personalsyncPosition struct {
	ID     int64
	ModSeq store.ModSeq // changes up to here are dealt with
}

// Server is a mox server with one account.
type Server struct {
	log     mlog.Log
	acc     *store.Account
	comm    *store.Comm
	stop    func()
	serving bool
}

var used atomic.Bool

// Open opens or creates the store in dir. mox keeps its settings in global
// variables, so this can only be done once in a process. Nothing can connect
// to addr until Serve is called.
func Open(dir string, addr *net.TCPAddr, password string) (_ *Server, err error) {
	if !used.CompareAndSwap(false, true) {
		return nil, errors.New("only one mail server can run in a process")
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	static := strings.NewReplacer("<user>", fmt.Sprint(os.Getuid()), "<ip>", addr.IP.String(), "<port>", fmt.Sprint(addr.Port)).Replace(staticConfig)
	moxconfig.ConfigStaticPath = filepath.Join(dir, "mox.conf")
	moxconfig.ConfigDynamicPath = filepath.Join(dir, "domains.conf")
	moxconfig.FilesImmediate = true // it does not run as root
	if err := errors.Join(
		os.WriteFile(moxconfig.ConfigStaticPath, []byte(static), 0o600),
		os.WriteFile(moxconfig.ConfigDynamicPath, []byte(dynamicConfig), 0o600),
	); err != nil {
		return nil, err
	}
	// Only meant for mox's own tests, but on unless switched off. It ends the
	// process if a message file is left over from a crash, which is harmless.
	store.CheckConsistencyOnClose = false
	store.MsgFilesPerDirShiftSet(13) // as mox itself does
	log := mlog.New("personalsync", nil)
	ctx := context.Background()
	if errs := moxconfig.LoadConfig(ctx, log, false, false); len(errs) > 0 {
		return nil, fmt.Errorf("mail server settings: %w", errors.Join(errs...))
	}
	store.DBTypes = append(store.DBTypes, personalsyncMessage{}, personalsyncFolder{}, personalsyncPosition{})
	if err := store.Init(ctx); err != nil {
		return nil, fmt.Errorf("mail server store: %w", err)
	}
	s := &Server{log: log, stop: store.Switchboard()}
	s.acc, err = store.OpenAccount(log, account, false)
	if err == nil {
		err = s.acc.SetPassword(log, password)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("mail server store: %w", err), s.Close())
	}
	store.StartAuthCache()
	s.comm = store.RegisterComm(s.acc)
	return s, nil
}

const staticConfig = `DataDir: data
User: <user>
LogLevel: error
Hostname: localhost
Listeners:
	local:
		IPs:
			- <ip>
		IMAP:
			Enabled: true
			Port: <port>
			NoRequireSTARTTLS: true
Postmaster:
	Account: me
	Mailbox: Inbox
`

const dynamicConfig = `Domains:
	personalsync: nil
Accounts:
	me:
		Domain: personalsync
		Destinations:
			me@personalsync: nil
`

// Serve lets mail programs connect. The address must be free, as mox ends the
// whole process if it is not.
func (s *Server) Serve() {
	imapserver.Listen()
	imapserver.Serve()
	s.serving = true
}

func (s *Server) Close() error {
	if s.serving {
		moxconfig.ShutdownCancel() // tells programs that are connected
	}
	if s.comm != nil {
		s.comm.Unregister()
	}
	var err error
	if s.acc != nil {
		err = s.acc.Close()
	}
	s.stop()
	return errors.Join(err, store.Close())
}

func (s *Server) Changed() <-chan struct{} { return s.comm.Pending }

func (s *Server) Update(f func(mail.Tx) error) (err error) {
	// Only used as a sign that something changed.
	_, list := s.comm.Get()
	for _, c := range list {
		if r, ok := c.(store.ChangeRemoveUIDs); ok {
			s.comm.RemovalSeen(r)
		}
	}
	s.acc.WithWLock(func() {
		t := &tx{s: s}
		defer func() {
			if err != nil {
				for _, id := range t.added {
					os.Remove(s.acc.MessagePath(id))
				}
			}
		}()
		err = s.acc.DB.Write(context.Background(), func(b *bstore.Tx) error {
			t.Tx = b
			if err := f(t); err != nil {
				return err
			}
			return t.finish()
		})
		if err == nil && len(t.changes) > 0 {
			store.BroadcastChanges(s.acc, t.changes)
		}
	})
	return err
}

type tx struct {
	*bstore.Tx
	s       *Server
	seq     store.ModSeq // of our changes; 0 if there are none
	last    store.ModSeq // the latest one dealt with
	asked   bool         // Changes was called
	changes []store.Change
	added   []int64
}

func (t *tx) finish() error {
	if !t.asked {
		return nil
	}
	pos := personalsyncPosition{ID: 1}
	err := t.Get(&pos)
	if err != nil && err != bstore.ErrAbsent {
		return err
	}
	// Our own changes need no attention either.
	if seq := max(pos.ModSeq, t.last, t.seq); seq > pos.ModSeq {
		pos.ModSeq = seq
		if err == bstore.ErrAbsent {
			return t.Insert(&pos)
		}
		return t.Tx.Update(&pos)
	}
	return nil
}

func (t *tx) next() (err error) {
	if t.seq == 0 {
		t.seq, err = t.s.acc.NextModSeq(t.Tx)
	}
	return err
}

func (t *tx) mailboxes() (map[int64]store.Mailbox, error) {
	list, err := bstore.QueryTx[store.Mailbox](t.Tx).FilterEqual("Expunged", false).List()
	out := map[int64]store.Mailbox{}
	for _, mb := range list {
		out[mb.ID] = mb
	}
	return out, err
}

func (t *tx) message(m store.Message, folder string) mail.Message {
	return mail.Message{
		ID: m.ID, Gone: m.Expunged,
		State: mail.State{Folder: folder, Flags: append(m.Flags.Strings(), m.Keywords...), Received: m.Received},
	}
}

func (t *tx) Changes() ([]mail.Message, error) {
	pos := personalsyncPosition{ID: 1}
	if err := t.Get(&pos); err != nil && err != bstore.ErrAbsent {
		return nil, err
	}
	t.asked = true
	boxes, err := t.mailboxes()
	if err != nil {
		return nil, err
	}
	list, err := bstore.QueryTx[store.Message](t.Tx).FilterGreater("ModSeq", pos.ModSeq).SortAsc("ModSeq", "ID").List()
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		t.last = max(t.last, m.ModSeq)
	}
	// mox does not mark the messages in a renamed mailbox as changed.
	links, err := bstore.QueryTx[personalsyncFolder](t.Tx).List()
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if mb, ok := boxes[l.ID]; ok && mb.Name != l.Name {
			more, err := bstore.QueryTx[store.Message](t.Tx).FilterNonzero(store.Message{MailboxID: l.ID}).
				FilterEqual("Expunged", false).FilterLessEqual("ModSeq", pos.ModSeq).List()
			if err != nil {
				return nil, err
			}
			list = append(list, more...)
		}
	}
	var out []mail.Message
	for _, m := range list {
		msg := t.message(m, boxes[m.MailboxID].Name)
		l := personalsyncMessage{ID: m.ID}
		if err := t.Get(&l); err == nil {
			msg.Link = mail.Link{Key: l.Key, Synced: l.Synced}
		} else if err != bstore.ErrAbsent {
			return nil, err
		}
		out = append(out, msg)
	}
	return out, nil
}

func (t *tx) Message(key string) (*mail.Message, error) {
	l, err := bstore.QueryTx[personalsyncMessage](t.Tx).FilterNonzero(personalsyncMessage{Key: key}).Get()
	if err == bstore.ErrAbsent {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m, mb, err := t.get(l.ID)
	if err != nil {
		return nil, err
	}
	msg := t.message(m, mb.Name)
	msg.Link = mail.Link{Key: l.Key, Synced: l.Synced}
	return &msg, nil
}

func (t *tx) get(id int64) (m store.Message, mb store.Mailbox, err error) {
	m.ID = id
	if err := t.Get(&m); err != nil {
		return m, mb, fmt.Errorf("message %d: %w", id, err)
	}
	mb.ID = m.MailboxID
	if err := t.Get(&mb); err != nil {
		return m, mb, fmt.Errorf("mailbox %d: %w", mb.ID, err)
	}
	return m, mb, nil
}

func (t *tx) Linked() (keys []string, err error) {
	err = bstore.QueryTx[personalsyncMessage](t.Tx).ForEach(func(l personalsyncMessage) error {
		keys = append(keys, l.Key)
		return nil
	})
	return keys, err
}

func (t *tx) Content(id int64) ([]byte, error) {
	m, _, err := t.get(id)
	if err != nil {
		return nil, err
	}
	r := t.s.acc.MessageReader(m)
	defer r.Close()
	b := make([]byte, m.Size)
	if n, err := r.ReadAt(b, 0); n != len(b) {
		return nil, fmt.Errorf("message %d: read %d of %d bytes: %w", id, n, len(b), err)
	}
	return b, nil
}

func (t *tx) Add(st mail.State, content []byte) (int64, error) {
	if err := t.next(); err != nil {
		return 0, err
	}
	found, err := t.s.acc.MailboxFind(t.Tx, st.Folder)
	if err != nil {
		return 0, err
	}
	if found == nil {
		return 0, fmt.Errorf("no folder %q", st.Folder)
	}
	mb := *found
	flags, keywords := t.flags(st.Flags)
	f, err := store.CreateMessageTemp(t.s.log, "sync")
	if err != nil {
		return 0, err
	}
	defer store.CloseRemoveTempFile(t.s.log, f, "synced message")
	if _, err := f.Write(content); err != nil {
		return 0, err
	}
	m := store.Message{
		Flags: flags, Keywords: keywords, Size: int64(len(content)), Received: st.Received,
		CreateSeq: t.seq, ModSeq: t.seq,
	}
	if err := t.s.acc.MessageAdd(t.s.log, t.Tx, &mb, &m, f, store.AddOpts{SkipTraining: true}); err != nil {
		return 0, err
	}
	t.added = append(t.added, m.ID)
	mb.Keywords, _ = store.MergeKeywords(mb.Keywords, keywords)
	if err := t.Tx.Update(&mb); err != nil {
		return 0, err
	}
	t.changes = append(t.changes, m.ChangeAddUID(mb), mb.ChangeCounts())
	return m.ID, nil
}

// flags leaves out what mox cannot store.
func (t *tx) flags(l []string) (store.Flags, []string) {
	l = slices.DeleteFunc(slices.Clone(l), func(f string) bool {
		_, _, err := store.ParseFlagsKeywords([]string{f})
		return err != nil
	})
	flags, keywords, _ := store.ParseFlagsKeywords(l)
	return flags, keywords
}

func (t *tx) SetFlags(id int64, l []string) error {
	m, mb, err := t.get(id)
	if err != nil {
		return err
	}
	if err := t.next(); err != nil {
		return err
	}
	orig, origBox := m.Flags, mb
	mb.Sub(m.MailboxCounts())
	m.Flags, m.Keywords = t.flags(l)
	m.ModSeq = t.seq
	mb.Add(m.MailboxCounts())
	mb.ModSeq = t.seq
	mb.Keywords, _ = store.MergeKeywords(mb.Keywords, m.Keywords)
	if err := errors.Join(t.Tx.Update(&m), t.Tx.Update(&mb)); err != nil {
		return err
	}
	t.changes = append(t.changes, m.ChangeFlags(orig, mb), mb.ChangeCounts())
	if mb.KeywordsChanged(origBox) {
		t.changes = append(t.changes, mb.ChangeKeywords())
	}
	return nil
}

func (t *tx) Remove(id int64) error {
	m, mb, err := t.get(id)
	if err != nil {
		return err
	}
	if err := t.next(); err != nil {
		return err
	}
	removed, counts, err := t.s.acc.MessageRemove(t.s.log, t.Tx, t.seq, &mb, store.RemoveOpts{}, m)
	if err != nil {
		return err
	}
	t.changes = append(t.changes, removed, counts)
	return t.Tx.Update(&mb)
}

func (t *tx) Link(id int64, key, synced string) error {
	return put(t.Tx, &personalsyncMessage{ID: id}, &personalsyncMessage{ID: id, Key: key, Synced: synced})
}

func put[T any](t *bstore.Tx, old, v *T) error {
	err := t.Get(old)
	if err == bstore.ErrAbsent {
		return t.Insert(v)
	}
	if err != nil {
		return err
	}
	return t.Update(v)
}

func (t *tx) Unlink(key string) error {
	_, err := bstore.QueryTx[personalsyncMessage](t.Tx).FilterNonzero(personalsyncMessage{Key: key}).Delete()
	return err
}

func uses(u *store.SpecialUse) map[string]*bool {
	return map[string]*bool{
		mail.Archive: &u.Archive, mail.Drafts: &u.Draft, mail.Junk: &u.Junk, mail.Sent: &u.Sent, mail.Trash: &u.Trash,
	}
}

func (t *tx) Folders() (out []mail.LocalFolder, err error) {
	boxes, err := t.mailboxes()
	if err != nil {
		return nil, err
	}
	links, err := bstore.QueryTx[personalsyncFolder](t.Tx).List()
	if err != nil {
		return nil, err
	}
	byID := map[int64]mail.Link{}
	for _, l := range links {
		byID[l.ID] = mail.Link{Key: l.Key, Synced: l.Synced}
		if _, ok := boxes[l.ID]; !ok {
			out = append(out, mail.LocalFolder{ID: l.ID, Link: byID[l.ID], Folder: mail.Folder{Name: l.Name}, Gone: true})
		}
	}
	for id, mb := range boxes {
		f := mail.LocalFolder{ID: id, Link: byID[id], Folder: mail.Folder{Name: mb.Name}, Messages: int(mb.MessageCountIMAP())}
		for use, on := range uses(&mb.SpecialUse) {
			if *on {
				f.Folder.Uses = append(f.Folder.Uses, use)
			}
		}
		out = append(out, f)
	}
	return out, nil
}

func (t *tx) AddFolder(f mail.Folder) (int64, error) {
	if name, _, err := config.CheckMailboxName(f.Name, true); err != nil || name != f.Name {
		return 0, fmt.Errorf("%w %q: %v", mail.ErrName, f.Name, err)
	}
	if err := t.next(); err != nil {
		return 0, err
	}
	mb, changes, err := t.s.acc.MailboxEnsure(t.Tx, f.Name, true, store.SpecialUse{}, &t.seq)
	if err != nil {
		return 0, err
	}
	t.changes = append(t.changes, changes...)
	return mb.ID, t.SetUses(mb.ID, f.Uses)
}

func (t *tx) SetUses(id int64, l []string) error {
	mb := store.Mailbox{ID: id}
	if err := t.Get(&mb); err != nil {
		return err
	}
	var want store.SpecialUse
	for use, on := range uses(&want) {
		*on = slices.Contains(l, use)
	}
	if mb.SpecialUse == want {
		return nil
	}
	if err := t.next(); err != nil {
		return err
	}
	mb.SpecialUse, mb.ModSeq = want, t.seq
	t.changes = append(t.changes, mb.ChangeSpecialUse())
	return t.Tx.Update(&mb)
}

func (t *tx) RemoveFolder(id int64) error {
	mb := store.Mailbox{ID: id}
	if err := t.Get(&mb); err != nil {
		return err
	}
	if mb.MessageCountIMAP() > 0 {
		return fmt.Errorf("folder %q is not empty", mb.Name)
	}
	changes, _, err := t.s.acc.MailboxDelete(context.Background(), t.s.log, t.Tx, &mb)
	t.last = max(t.last, mb.ModSeq)
	t.changes = append(t.changes, changes...)
	return err
}

func (t *tx) LinkFolder(id int64, key, synced string) error {
	mb := store.Mailbox{ID: id}
	if err := t.Get(&mb); err != nil {
		return err
	}
	return put(t.Tx, &personalsyncFolder{ID: id}, &personalsyncFolder{ID: id, Key: key, Name: mb.Name, Synced: synced})
}

func (t *tx) UnlinkFolder(id int64) error { return t.Delete(&personalsyncFolder{ID: id}) }
