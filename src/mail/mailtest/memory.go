// Package mailtest checks that a mail.Server works as package mail needs. It
// also has a simple one in memory, to test against.
package mailtest

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"personalsync/mail"
)

// Program does what a mail program does. Subjects identify messages; tests use
// each only once per folder. Folder "Inbox" exists from the start.
type Program interface {
	Append(folder, subject string, flags ...string) error
	Flag(folder, subject, flag string, on bool) error
	Move(folder, subject, to string) error
	Copy(folder, subject, to string) error
	Delete(folder, subject string) error
	CreateFolder(name string) error
	RenameFolder(from, to string) error
	HideFolder(name string, yes bool) error // unsubscribe
	DeleteFolder(name string) error         // with everything in it
	// View lists each folder, with " (hidden)" if it is, and each message as "folder: subject [flags]".
	View() ([]string, error)
}

// Text is the message that Append adds.
func Text(subject string) string {
	return "From: a@example.org\r\nTo: b@example.org\r\nSubject: " + subject +
		"\r\nMessage-Id: <" + strings.ReplaceAll(subject, " ", "-") + "@example.org>\r\nX-Odd:   kept  \r\n\r\nHello.\r\n"
}

type message struct {
	folder   int64
	link     mail.Link
	flags    []string
	received time.Time
	content  string // empty if it is linked
	body     string // its hash then
	gone     bool
	changed  bool
}

type folder struct {
	name, linked string // now, and when it was linked
	link         mail.Link
	uses         []string
	hidden       bool
	gone         bool
}

// Memory is a mail server without a network. It is also a Program.
type Memory struct {
	mu       sync.Mutex
	next     int64
	messages map[int64]message
	folders  map[int64]folder
	changed  chan struct{}
	// Fail, if set, is asked before each Update is completed.
	Fail func() error
	// Bodies, if set, is used for messages that are linked.
	Bodies mail.Bodies
}

func NewMemory() *Memory {
	m := &Memory{messages: map[int64]message{}, folders: map[int64]folder{}, changed: make(chan struct{}, 1)}
	for name, use := range map[string]string{"Inbox": "", "Sent": mail.Sent, "Trash": mail.Trash} {
		f := folder{name: name}
		if use != "" {
			f.uses = []string{use}
		}
		m.folders[m.id()] = f
	}
	return m
}

func (m *Memory) id() int64 { m.next++; return m.next }

// UseBodies sets Bodies.
func (m *Memory) UseBodies(b mail.Bodies) { m.Bodies = b }

func (m *Memory) Changed() <-chan struct{} { return m.changed }
func (m *Memory) Close() error             { return nil }

func (m *Memory) Update(f func(mail.Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	messages, folders := maps.Clone(m.messages), maps.Clone(m.folders)
	asked := false
	err := f(memoryTx{m, &asked})
	if err == nil && m.Fail != nil {
		err = m.Fail()
	}
	if err != nil {
		m.messages, m.folders = messages, folders
	} else if asked {
		for id, v := range m.messages {
			v.changed = false
			m.messages[id] = v
		}
	}
	for id, v := range m.messages {
		if h, e := mail.MessageOf(v.link); err == nil && e == nil && m.Bodies != nil {
			v.content, v.body = "", h
			m.messages[id] = v
		}
	}
	return err
}

type memoryTx struct {
	*Memory
	asked *bool
}

func (t memoryTx) get(id int64) mail.Message {
	v := t.messages[id]
	return mail.Message{ID: id, Link: v.link, Gone: v.gone, State: mail.State{
		Folder: t.folders[v.folder].name, Flags: slices.Clone(v.flags), Received: v.received,
	}}
}

func (t memoryTx) Changes() (out []mail.Message, err error) {
	*t.asked = true
	for id, v := range t.messages {
		f := t.folders[v.folder]
		if v.changed || !v.gone && f.link.Key != "" && f.name != f.linked {
			out = append(out, t.get(id))
		}
	}
	return out, nil
}

func (t memoryTx) Message(key string) (*mail.Message, error) {
	for id, v := range t.messages {
		if v.link.Key == key {
			m := t.get(id)
			return &m, nil
		}
	}
	return nil, nil
}

func (t memoryTx) Linked() (out []string, err error) {
	for _, v := range t.messages {
		if v.link.Key != "" {
			out = append(out, v.link.Key)
		}
	}
	return out, nil
}

func (t memoryTx) Folders() (out []mail.LocalFolder, err error) {
	for id, f := range t.folders {
		if f.gone && f.link.Key == "" {
			continue
		}
		l := mail.LocalFolder{ID: id, Link: f.link, Gone: f.gone, Folder: mail.Folder{Name: f.name, Uses: slices.Clone(f.uses), Hidden: f.hidden}}
		for _, v := range t.messages {
			if v.folder == id && !v.gone {
				l.Messages++
			}
		}
		out = append(out, l)
	}
	return out, nil
}

func (t memoryTx) Content(id int64) ([]byte, error) {
	return t.text(t.messages[id])
}

func (m *Memory) text(v message) ([]byte, error) {
	if v.body == "" {
		return []byte(v.content), nil
	}
	f, err := m.Bodies(v.body)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func (m *Memory) show(v message) string {
	b, err := m.text(v)
	if err != nil {
		return "Subject: " + err.Error()
	}
	return string(b)
}

func (t memoryTx) Add(s mail.State, content []byte) (int64, error) {
	f, ok := t.folder(s.Folder)
	if !ok {
		return 0, fmt.Errorf("no folder %q", s.Folder)
	}
	id := t.id()
	t.messages[id] = message{folder: f, flags: slices.Clone(s.Flags), received: s.Received, content: string(content)}
	return id, nil
}

func (t memoryTx) SetFlags(id int64, flags []string) error {
	v := t.messages[id]
	v.flags = slices.Clone(flags)
	t.messages[id] = v
	return nil
}

func (t memoryTx) Remove(id int64) error {
	v, ok := t.messages[id]
	if !ok || v.gone {
		return errors.New("no such message")
	}
	v.gone = true
	t.messages[id] = v
	return nil
}

func (t memoryTx) Link(id int64, key, synced string) error {
	v := t.messages[id]
	v.link = mail.Link{Key: key, Synced: synced}
	t.messages[id] = v
	return nil
}

func (t memoryTx) Unlink(key string) error {
	for id, v := range t.messages {
		if v.link.Key == key {
			v.link = mail.Link{}
			t.messages[id] = v
		}
	}
	return nil
}

func (t memoryTx) AddFolder(f mail.Folder) (int64, error) {
	id := t.ensure(f.Name)
	return id, t.SetFolder(id, f)
}

func (t memoryTx) SetFolder(id int64, to mail.Folder) error {
	f := t.folders[id]
	f.uses, f.hidden = slices.Clone(to.Uses), to.Hidden
	t.folders[id] = f
	return nil
}

func (t memoryTx) RemoveFolder(id int64) error {
	f := t.folders[id]
	f.gone = true
	t.folders[id] = f
	for _, v := range t.messages {
		if v.folder == id && !v.gone {
			return errors.New("folder is not empty")
		}
	}
	return nil
}

func (t memoryTx) LinkFolder(id int64, key, synced string) error {
	f := t.folders[id]
	f.link, f.linked = mail.Link{Key: key, Synced: synced}, f.name
	t.folders[id] = f
	return nil
}

func (t memoryTx) UnlinkFolder(id int64) error {
	f := t.folders[id]
	f.link = mail.Link{}
	t.folders[id] = f
	return nil
}

func (m *Memory) folder(name string) (int64, bool) {
	for id, f := range m.folders {
		if f.name == name && !f.gone {
			return id, true
		}
	}
	return 0, false
}

func (m *Memory) ensure(name string) (id int64) {
	for i, c := range name + "/" {
		if c != '/' {
			continue
		}
		var ok bool
		if id, ok = m.folder(name[:i]); !ok {
			id = m.id()
			m.folders[id] = folder{name: name[:i]}
		}
	}
	return id
}

// What programs do.

func (m *Memory) program(f func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := f()
	select {
	case m.changed <- struct{}{}:
	default:
	}
	return err
}

func (m *Memory) find(name, subject string) (int64, message, error) {
	f, _ := m.folder(name)
	for id, v := range m.messages {
		if v.folder == f && !v.gone && m.show(v) == Text(subject) {
			return id, v, nil
		}
	}
	return 0, message{}, fmt.Errorf("no message %q in %q", subject, name)
}

func (m *Memory) Append(name, subject string, flags ...string) error {
	return m.program(func() error {
		f, ok := m.folder(name)
		if !ok {
			return errors.New("no such folder")
		}
		m.messages[m.id()] = message{folder: f, flags: flags, received: time.Now(), content: Text(subject), changed: true}
		return nil
	})
}

func (m *Memory) change(name, subject string, f func(id int64, v message) error) error {
	return m.program(func() error {
		id, v, err := m.find(name, subject)
		if err != nil {
			return err
		}
		v.changed = true
		return f(id, v)
	})
}

func (m *Memory) Flag(name, subject, flag string, on bool) error {
	return m.change(name, subject, func(id int64, v message) error {
		v.flags = slices.DeleteFunc(slices.Clone(v.flags), func(f string) bool { return strings.EqualFold(f, flag) })
		if on {
			v.flags = append(v.flags, flag)
		}
		m.messages[id] = v
		return nil
	})
}

func (m *Memory) Move(name, subject, to string) error {
	return m.change(name, subject, func(id int64, v message) (err error) {
		var ok bool
		if v.folder, ok = m.folder(to); !ok {
			return errors.New("no such folder")
		}
		m.messages[id] = v
		return nil
	})
}

func (m *Memory) Copy(name, subject, to string) error {
	return m.change(name, subject, func(_ int64, v message) error {
		var ok bool
		if v.folder, ok = m.folder(to); !ok {
			return errors.New("no such folder")
		}
		v.link = mail.Link{}
		m.messages[m.id()] = v
		return nil
	})
}

func (m *Memory) Delete(name, subject string) error {
	return m.change(name, subject, func(id int64, v message) error {
		v.gone = true
		m.messages[id] = v
		return nil
	})
}

func (m *Memory) CreateFolder(name string) error {
	return m.program(func() error { m.ensure(name); return nil })
}

func (m *Memory) HideFolder(name string, yes bool) error {
	return m.program(func() error {
		id, ok := m.folder(name)
		if !ok {
			return errors.New("no such folder")
		}
		f := m.folders[id]
		f.hidden = yes
		m.folders[id] = f
		return nil
	})
}

func (m *Memory) RenameFolder(from, to string) error {
	return m.program(func() error {
		id, ok := m.folder(from)
		if _, exists := m.folder(to); !ok || exists {
			return errors.New("cannot rename folder")
		}
		if i := strings.LastIndex(to, "/"); i > 0 {
			if strings.HasPrefix(to, from+"/") {
				return errors.New("not supported here")
			}
			m.ensure(to[:i])
		}
		for i, f := range m.folders {
			if rest, below := strings.CutPrefix(f.name, from+"/"); below && !f.gone {
				f.name = to + "/" + rest
				m.folders[i] = f
			}
		}
		f := m.folders[id]
		f.name = to
		m.folders[id] = f
		return nil
	})
}

func (m *Memory) DeleteFolder(name string) error {
	return m.program(func() error {
		id, ok := m.folder(name)
		if !ok {
			return errors.New("no such folder")
		}
		for _, f := range m.folders {
			if !f.gone && strings.HasPrefix(f.name, name+"/") {
				return errors.New("has folders in it")
			}
		}
		f := m.folders[id]
		f.gone = true
		m.folders[id] = f
		for i, v := range m.messages {
			if v.folder == id && !v.gone {
				v.gone, v.changed = true, true
				m.messages[i] = v
			}
		}
		return nil
	})
}

func (m *Memory) View() (out []string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, f := range m.folders {
		if f.gone {
			continue
		}
		if f.hidden {
			out = append(out, f.name+" (hidden)")
		} else {
			out = append(out, f.name)
		}
		for _, v := range m.messages {
			if v.folder == id && !v.gone {
				out = append(out, Line(f.name, m.show(v), v.flags))
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

// Line is how View shows a message.
func Line(folder, content string, flags []string) string {
	_, s, _ := strings.Cut(content, "Subject: ")
	s, _, _ = strings.Cut(s, "\r\n")
	if content != Text(s) {
		s += " (damaged)"
	}
	low := strings.Fields(strings.ToLower(strings.Join(flags, " ")))
	slices.Sort(low)
	return fmt.Sprintf("%s: %s %v", folder, s, low)
}
