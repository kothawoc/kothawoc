package app

import (
	"bytes"
	"cmp"
	"fmt"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"strings"

	"personalsync/mail/account"
	"personalsync/phone"
)

// ownAddresses returns what knows the user's addresses.
func (a *App) ownAddresses() func(string) bool {
	l := account.All(a.files, func(string, error) {})
	return func(address string) bool { return account.Own(l, address) }
}

// answered passes on what the user said to an invitation in the phone's calendar.
// Mail to others only goes out if the user has chosen that.
func (a *App) answered(x phone.Answer) {
	to := cmp.Or(clean(x.ToName, 60, false), x.To)
	a.mu.Lock()
	yes := a.rules.Answers
	a.mu.Unlock()
	n := Note{ID: "answer " + x.To + x.Title, Title: "Your answer was sent to " + to, Text: clean(x.Title, maxTitle, false)}
	if !yes {
		n.Title = to + " does not know your answer"
		n.Text += "\nIn PersonalSync you can have answers sent by mail: Settings, Calendars and address books."
	} else if err := a.sendAnswer(x); err != nil {
		a.log.Warn("answer to an invitation not sent", "err", err)
		n.Title = "Your answer was not sent to " + to
		n.Text += "\n" + clean(err.Error(), 200, false)
	}
	if a.o.Notify != nil {
		a.o.Notify(n)
	}
}

func (a *App) sendAnswer(x phone.Answer) error {
	m, err := answerMail(x)
	if err == nil {
		_, err = a.sender.Add("", []string{x.To}, m)
	}
	return err
}

// answerMail writes it for programs and for people (RFC 6047).
func answerMail(x phone.Answer) ([]byte, error) {
	for _, s := range []string{x.To, x.From} {
		if p, err := mail.ParseAddress(s); err != nil || p.Address != s {
			return nil, fmt.Errorf("bad address %q", s)
		}
	}
	subject, did := "Accepted", "has accepted"
	switch x.Status {
	case "DECLINED":
		subject, did = "Declined", "has declined"
	case "TENTATIVE":
		subject, did = "Tentative", "may come to"
	}
	title, when := clean(x.Title, maxTitle, false), x.Start.Format("2006-01-02 15:04 MST")
	if x.Day {
		when = x.Start.Format("2006-01-02")
	}
	var b, parts bytes.Buffer
	w := multipart.NewWriter(&parts)
	for _, p := range []struct{ kind, text string }{
		{"text/plain; charset=utf-8", fmt.Sprintf("%s %s: %s (%s)\n", cmp.Or(clean(x.Name, 60, false), x.From), did, title, when)},
		{"text/calendar; charset=utf-8; method=REPLY", string(x.Calendar)},
	} {
		h := textproto.MIMEHeader{"Content-Type": {p.kind}, "Content-Transfer-Encoding": {"8bit"}}
		out, err := w.CreatePart(h)
		if err != nil {
			return nil, err
		}
		out.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(p.text, "\r\n", "\n"), "\n", "\r\n")))
	}
	w.Close()
	from, to := mail.Address{Name: clean(x.Name, 60, false), Address: x.From}, mail.Address{Name: clean(x.ToName, 60, false), Address: x.To}
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n",
		from.String(), to.String(), mime.QEncoding.Encode("utf-8", subject+": "+title), w.Boundary())
	b.Write(parts.Bytes())
	return b.Bytes(), nil
}
