package mail_test

import (
	"strings"
	"testing"
	"time"

	"personalsync/mail"
	"personalsync/mail/mailtest"
)

// If the program is stopped between storing a message and marking it, the mark
// must come the next time, but never undo what the user did.
func TestMarksAfterStop(t *testing.T) {
	m := mailtest.NewMemory()
	d := mailtest.NewDevice(t, 1, m, m)
	read := func(key string) string {
		b, _, err := d.Files.Read(key)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	key := mail.Incoming("x", []byte("a"))
	_, err := mail.Deliver(d.Files, key, []byte("Subject: a\r\n\r\n"), mail.State{Folder: "Inbox", Received: time.Unix(1, 0)}) // as if stopped
	check(err)
	plain := read(key)
	check(mail.Mark(d.Files, key, []string{`\Seen`, `\Recent`}))
	if s := read(key); !strings.Contains(s, `\\seen`) || strings.Contains(s, "recent") {
		t.Error(s)
	}
	_, err = d.Files.Write(key, []byte(plain), nil) // the user marks it unread
	check(err)
	check(mail.Mark(d.Files, key, []string{`\Seen`}))
	if read(key) != plain {
		t.Error("undid what the user did")
	}
	check(d.Files.Remove(key, nil))
	check(mail.Mark(d.Files, key, []string{`\Seen`}))
	if d.Files.List(key) != nil && len(d.Files.List(key)) > 0 {
		t.Error("brought back a deleted message")
	}
}
