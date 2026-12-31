package app

import (
	"strings"
	"testing"
	"time"

	"personalsync/disk"
	"personalsync/mail/account"
	"personalsync/mail/send"
	"personalsync/phone"
)

func TestInvitationAnswer(t *testing.T) {
	d := somebody(t, "Anna")
	x := account.Account{Name: "home", Protocol: "imap", Server: "127.0.0.1:1", Security: "tls", User: "me", Folders: []account.Folder{{Remote: "INBOX", Local: "Inbox"}}, Addresses: []string{"anna@example.org", "*@example.com"}}
	x.Send.Server, x.Send.Security = "127.0.0.1:1", "tls"
	ok(t, d.outside(func(f disk.FS) error { return account.Save(f, x, "secret") }))
	until(t, "known", func() bool { return len(d.accounts()) == 1 })
	own := d.ownAddresses()
	if !own("Anna@example.org") || !own("anna+work@example.org") || own("olga@example.com") {
		t.Error("whose addresses?")
	}
	a := phone.Answer{To: "olga@example.net", ToName: "Olga", From: "anna@example.org", Name: "Anna", Status: "DECLINED", Title: "T\u00e9a\r\nBcc: x@example.net", Start: time.Now(), Calendar: []byte("BEGIN:VCALENDAR\r\nMETHOD:REPLY\r\nEND:VCALENDAR\r\n")}
	d.answered(a)
	if n := <-d.notes; n.Title != "Olga does not know your answer" || len(send.List(d.files)) > 0 {
		t.Error(n)
	}
	d.call(Request{Do: "phone.answers", Yes: true})
	d.answered(a)
	if n := <-d.notes; n.Title != "Your answer was sent to Olga" {
		t.Error(n)
	}
	m, err := answerMail(a)
	ok(t, err)
	s := string(m)
	for _, w := range []string{"From: \"Anna\" <anna@example.org>\r\n", "Subject: =?utf-8?q?Declined:_T=C3=A9a_", "text/calendar; charset=utf-8; method=REPLY", "METHOD:REPLY\r\n", "Anna has declined: "} {
		if !strings.Contains(s, w) {
			t.Errorf("no %q in\n%s", w, s)
		}
	}
	if strings.Contains(s, "\nBcc:") {
		t.Error("a field was slipped in")
	}
	if l := send.List(d.files); len(l) != 1 || l[0].From != a.From || len(l[0].To) != 1 || l[0].To[0] != a.To {
		t.Error("in the outbox:", l)
	}
	a.To = "a@example.net>, <b@example.net"
	if _, err := answerMail(a); err == nil {
		t.Error("bad address taken")
	}
}
