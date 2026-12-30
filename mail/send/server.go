package send

import (
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// Serve accepts mail from programs on this device until ln is closed.
func (s *Sender) Serve(ln net.Listener, user, password string) error {
	srv := smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) {
		return &session{s: s, user: user, password: password}, nil
	}))
	srv.Domain = "localhost"
	srv.AllowInsecureAuth = true // it stays on this device
	srv.EnableSMTPUTF8 = true
	srv.MaxMessageBytes = 100 << 20
	srv.MaxRecipients = 1000
	srv.ReadTimeout, srv.WriteTimeout = 5*time.Minute, 5*time.Minute
	return srv.Serve(ln)
}

type session struct {
	s              *Sender
	user, password string
	ok             bool
	from           string
	to             []string
}

var _ smtp.AuthSession = (*session)(nil)

func (c *session) AuthMechanisms() []string { return []string{sasl.Plain} }

func (c *session) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, user, password string) error {
		if user != c.user || subtle.ConstantTimeCompare([]byte(password), []byte(c.password)) != 1 {
			time.Sleep(time.Second)
			return smtp.ErrAuthFailed
		}
		c.ok = true
		return nil
	}), nil
}

func (c *session) Reset() { c.from, c.to = "", nil }

func (c *session) Logout() error { return nil }

func (c *session) Mail(from string, _ *smtp.MailOptions) error {
	if !c.ok {
		return smtp.ErrAuthRequired
	}
	c.from = from
	return nil
}

func (c *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if i := strings.LastIndex(to, "@"); i <= 0 || i == len(to)-1 {
		return &smtp.SMTPError{Code: 553, EnhancedCode: smtp.EnhancedCode{5, 1, 3}, Message: "Not a full mail address"}
	}
	if !slices.Contains(c.to, to) {
		c.to = append(c.to, to)
	}
	return nil
}

func (c *session) Data(r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	it, err := c.s.add(c.from, c.to, b)
	if err != nil {
		c.s.Log.Warn("mail from a program refused", "err", err)
		var e *smtp.SMTPError
		if errors.As(err, &e) {
			return e
		}
		return &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 6, 0}, Message: "Not accepted: " + strings.Join(strings.Fields(err.Error()), " ")}
	}
	c.s.Log.Info("mail to send", "id", it.ID, "recipients", len(it.To))
	return nil
}
