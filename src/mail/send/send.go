package send

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"mime"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"personalsync/identity"
	"personalsync/mail"
	"personalsync/mail/account"
	"personalsync/mail/sign"
	"personalsync/store"
)

// Sender sends what is in the outbox.
type Sender struct {
	Files *store.Store
	Self  identity.ID
	Sign  func(message []byte) ([]byte, error)
	Log   *slog.Logger
	// Name describes a device to the user.
	Name func(identity.ID) string
	// Gone says whether a device was removed from the group, and Devices are
	// those that are in it, with this one. Without them none is ever gone.
	Gone    func(identity.ID) bool
	Devices func() []identity.ID
	Tor     account.Dialer // for accounts that want it
	// Password returns one that only this device has.
	Password func(account string) (string, error)
	// Friend finds out whether an address is that of a friend who can get mail
	// directly, and Rule is the user's rule for one. The app brings them the mail.
	Friend func(address string) (ToFriend, bool)
	Rule   func(person string) string

	TLS   *tls.Config                   // for tests
	Pause func(tries int) time.Duration // for tests
	// Settle is how long mail from another device is left alone that should have
	// been sent long ago. The user may have let another one send it while
	// this one was off, which it may not know yet.
	Settle time.Duration

	mu   sync.Mutex
	busy map[string]bool      // accounts
	next map[string]attempt   // messages that wait for another try
	seen map[string]time.Time // messages, since when
	kick chan struct{}
}

type attempt struct {
	at      time.Time
	account account.Account // if this changes there is no need to wait
	refused bool            // the login, which is not to be tried more often
}

const (
	giveUp     = 3 * 24 * time.Hour
	unfinished = 10 * time.Minute // enough for adding a message
	tellAfter  = time.Hour        // that something could not be sent yet
)

var errLogin = errors.New("login refused")

func pause(tries int) time.Duration {
	l := []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 2 * time.Hour}
	return l[min(max(tries, 1), len(l))-1]
}

// Run sends until ctx ends.
func (s *Sender) Run(ctx context.Context) {
	s.mu.Lock()
	s.busy, s.next, s.seen = map[string]bool{}, map[string]attempt{}, map[string]time.Time{}
	s.kick = make(chan struct{}, 1)
	s.mu.Unlock()
	if s.Pause == nil {
		s.Pause = pause
	}
	if s.Settle == 0 {
		s.Settle = 3 * time.Minute // links through Tor take a while
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		changed := s.Files.Changed()
		wait := s.look(ctx, &wg)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-changed:
			select { // more often follows
			case <-ctx.Done():
			case <-time.After(50 * time.Millisecond):
			}
		case <-s.kick:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// Again tries what waits for another try now, as when the device wakes up.
func (s *Sender) Again() {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.next, func(_ string, n attempt) bool { return !n.refused })
	select {
	case s.kick <- struct{}{}:
	default: // it does so already, or does not run
	}
}

// look starts what is due, and returns when to look again.
func (s *Sender) look(ctx context.Context, wg *sync.WaitGroup) time.Duration {
	wait := 10 * time.Minute
	s.tidy()
	list := List(s.Files)
	if len(list) == 0 {
		return wait
	}
	accounts := account.All(s.Files, func(string, error) {}) // fetch tells about bad ones
	due := map[string][]Entry{}
	plans := map[string]map[string]Plan{} // by account and message
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range list {
		if _, ok := s.seen[e.ID]; !ok {
			s.seen[e.ID] = time.Now()
		}
		p := e.Plan(accounts, s.Rule)
		if p.Done && !e.Answer.Drop {
			s.Log.Info("mail sent", "id", e.ID, "recipients", len(e.To))
			s.report(e)
			s.done(e.ID)
			continue
		}
		written := e.Device == s.Self
		mine := p.Device == s.Self || p.Device == identity.ID{} && written
		if e.Answer.Drop {
			// Only whoever would send it can be sure that it is not being sent.
			if mine && !s.busy[p.Account.Name] {
				s.Log.Info("mail dropped", "id", e.ID)
				s.done(e.ID)
			}
			continue
		}
		if p.Ask != "" {
			// The device that knows tells the user, on all of them.
			if mine {
				s.ask(e, p)
			}
			continue
		}
		if p.Device != (identity.ID{}) && s.gone(p.Device) {
			// It may have sent it and not been able to tell. That is less bad
			// than mail that nobody sends.
			if p.Account.Holder == p.Device {
				if s.heir(e) {
					p.Ask = fmt.Sprintf("only a device that was removed had the password of account %s. Remove the account and add it again", p.Account.Name)
					s.ask(e, p)
				}
				continue
			}
			if s.heir(e) {
				s.Log.Warn("sending in place of a removed device", "id", e.ID)
				a := Answer{Route: Route{Account: p.Account.Name, Device: s.Self}, Time: time.Now().UTC().Round(0)}
				if _, err := s.Files.Write(path.Join(Outbox, e.ID+".answer"), encode(a), nil); err != nil {
					s.Log.Error("cannot save mail route", "err", err)
				}
			}
			continue // the change brings us back here
		}
		if written && e.Answer.Account == "" && p.Account.Name != "" && !s.busy[p.Account.Name] {
			// Changing it later is only safe if it was for this device to send.
			if want := s.route(p.Account, e.Item); want != e.Route && mine {
				if _, err := s.Files.Write(path.Join(Outbox, e.ID+".route"), encode(want), nil); err != nil {
					s.Log.Error("cannot save mail route", "err", err)
					continue
				}
				p.Device = want.Device
			}
		}
		if !p.Until.IsZero() {
			wait = min(wait, max(time.Until(p.Until), 0)+time.Millisecond)
		}
		if len(p.Provider) == 0 {
			continue // friends get it, or have it
		}
		if p.Device != s.Self {
			if written && time.Since(e.Created) > tellAfter {
				s.tell(e, "late", "Mail is waiting to be sent: "+e.Subject,
					fmt.Sprintf("It is sent by %s, which has not done so yet. It may be switched off.\n\n"+
						"To send it from another device, press \"Send from this device\" there, below Mail, or run:\n\n    personalsync mail take %s\n",
						s.Name(p.Device), e.ID))
			}
			continue
		}
		if a, err := p.Account.Unlock(s.Self, s.Password); err != nil {
			s.Log.Error("cannot send mail", "id", e.ID, "account", a.Name, "err", err)
			continue
		} else {
			p.Account = a
		}
		if !written && e.Answer.Device != s.Self && time.Since(e.Created) > tellAfter {
			if left := s.Settle - time.Since(s.seen[e.ID]); left > 0 {
				wait = min(wait, left)
				continue
			}
		}
		if n, ok := s.next[e.ID]; ok && reflect.DeepEqual(n.account, p.Account) && !e.answered() {
			if left := time.Until(n.at); left > 0 {
				wait = min(wait, left)
				continue
			}
		}
		if !s.busy[p.Account.Name] {
			due[p.Account.Name] = append(due[p.Account.Name], e)
			if plans[p.Account.Name] == nil {
				plans[p.Account.Name] = map[string]Plan{}
			}
			plans[p.Account.Name][e.ID] = p
		}
	}
	for name, l := range due {
		s.busy[name] = true
		wg.Go(func() {
			s.send(ctx, plans[name], l)
			s.mu.Lock()
			s.busy[name] = false
			s.mu.Unlock()
			select {
			case s.kick <- struct{}{}:
			default:
			}
		})
	}
	return wait
}

func (s *Sender) gone(id identity.ID) bool { return s.Gone != nil && id != s.Self && s.Gone(id) }

// route is route, but not by way of a device that was removed.
func (s *Sender) route(a account.Account, it Item) Route {
	if s.gone(a.Send.Device) {
		a.Send.Device = identity.ID{}
	}
	return route(a, it)
}

// heir says whether this device has to send a message in place of one that was
// removed: the one that it was written on or, if that is gone too, one that all
// agree on.
func (s *Sender) heir(e Entry) bool {
	if !s.gone(e.Device) {
		return e.Device == s.Self
	}
	if s.Devices == nil || time.Since(e.Created) < tellAfter { // all should know by then
		return false
	}
	return slices.MinFunc(s.Devices(), func(a, b identity.ID) int { return bytes.Compare(a[:], b[:]) }) == s.Self
}

// send sends messages with one account, over one connection.
func (s *Sender) send(ctx context.Context, plans map[string]Plan, list []Entry) {
	a := plans[list[0].ID].Account
	log := s.Log.With("account", a.Name)
	c, err := s.connect(ctx, a)
	if err == nil {
		defer c.Close()
		defer context.AfterFunc(ctx, func() { c.Close() })()
	}
	for _, e := range list {
		// The outbox may have changed while others were sent.
		now := List(s.Files)
		i := slices.IndexFunc(now, func(n Entry) bool { return n.ID == e.ID })
		if i < 0 || !now[i].Answer.Time.Equal(e.Answer.Time) {
			continue
		}
		to := slices.DeleteFunc(plans[e.ID].Provider, func(r string) bool {
			d, ok := e.Direct[r]
			return ok && now[i].Got[d.Person]
		})
		if len(to) == 0 {
			continue
		}
		waits := append(plans[e.ID].Waits, plans[e.ID].refused...)
		left, refused, serr := to, []string(nil), err
		if err == nil {
			var b []byte
			b, _, serr = s.Files.Read(path.Join(Outbox, e.ID+".eml"))
			if errors.Is(serr, fs.ErrNotExist) {
				continue // still on its way from the other device
			}
			if serr == nil {
				if a.Send.Unsigned {
					b = sign.StripAll(b)
				}
				left, refused, serr = transmit(c, e.Envelope, to, b)
			}
			if serr != nil && c.Reset() != nil {
				err = serr // the connection is of no more use
			}
		}
		if ctx.Err() != nil && len(left) == len(to) {
			return // stopping, not a failure. It is sent after the next start
		}
		if len(left)+len(refused) == 0 {
			log.Info("mail sent", "id", e.ID, "recipients", len(to))
			if len(waits) > 0 {
				st := Status{To: waits, Answer: e.Answer.Time}
				if _, err := s.Files.Write(path.Join(Outbox, e.ID+".status"), encode(st), nil); err != nil {
					log.Error("cannot save mail status", "err", err)
				}
				continue
			}
			s.report(e)
			s.mu.Lock()
			s.done(e.ID)
			s.mu.Unlock()
			continue
		}
		st := Status{To: slices.Concat(refused, left, waits), Tries: e.Status.Tries + 1, Reason: serr.Error(), Answer: e.Answer.Time}
		st.Failed = len(left) == 0 || time.Since(later(e.Created, e.Answer.Time)) > giveUp
		if len(refused) > 0 && len(left) > 0 {
			// Keep trying the others first. The refused ones will be refused again.
			st.Reason = "some recipients were refused: " + st.Reason
		}
		if _, err := s.Files.Write(path.Join(Outbox, e.ID+".status"), encode(st), nil); err != nil {
			log.Error("cannot save mail status", "err", err)
		}
		again := s.Pause(st.Tries)
		if errors.Is(serr, errLogin) {
			again = max(again, s.Pause(4)) // repeated attempts can lock an account
		}
		log.Warn("mail not sent", "id", e.ID, "again", !st.Failed, "err", serr)
		s.mu.Lock()
		s.next[e.ID] = attempt{time.Now().Add(again), a, errors.Is(serr, errLogin)}
		s.mu.Unlock()
		if !st.Failed && (errors.Is(serr, errLogin) || time.Since(e.Created) > tellAfter) {
			s.tell(e, "wait", "Mail is waiting to be sent: "+e.Subject,
				fmt.Sprintf("Account %s: %s\nIt is tried again for up to 3 days.", a.Name, st.Reason))
		}
	}
	if err == nil {
		c.Quit()
	}
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// done removes a message and what the user was told about it. Call with mu
// held.
func (s *Sender) done(id string) {
	delete(s.next, id)
	delete(s.seen, id)
	if err := s.forget(id); err != nil {
		s.Log.Error("cannot remove mail from the outbox", "id", id, "err", err)
	}
	kinds := []string{"late", "wait"}
	for i := range 20 {
		kinds = append(kinds, askKind(i))
	}
	for _, kind := range kinds {
		if key := noticeKey(id, kind); s.exists(key) {
			s.Files.Remove(key, nil)
		}
	}
}

// transmit sends one message. left are the recipients to try again later, and
// refused the ones it is no use for. If both are empty all is done.
func transmit(c *smtp.Client, from string, to []string, message []byte) (left, refused []string, err error) {
	o := &smtp.MailOptions{Size: int64(len(message))}
	if has, _ := c.Extension("8BITMIME"); has && slices.ContainsFunc(message, func(b byte) bool { return b >= 0x80 }) {
		o.Body = smtp.Body8BitMIME
	}
	special := func(s string) bool { return strings.ContainsFunc(s, func(r rune) bool { return r >= 0x80 }) }
	var problems []error
	if o.UTF8 = special(from + strings.Join(to, "")); o.UTF8 {
		if has, _ := c.Extension("SMTPUTF8"); !has {
			// Trying again is no use.
			o.UTF8 = false
			err := errors.New("the provider only takes addresses with plain letters")
			if special(from) {
				return nil, to, fmt.Errorf("%s: %w", from, err)
			}
			var can []string
			for _, r := range to {
				if special(r) {
					refused, problems = append(refused, r), append(problems, fmt.Errorf("%s: %w", r, err))
				} else {
					can = append(can, r)
				}
			}
			if to = can; len(to) == 0 {
				return nil, refused, errors.Join(problems...)
			}
		}
	}
	all := func(err error) ([]string, []string, error) {
		if final(err) {
			return nil, append(refused, to...), errors.Join(append(problems, err)...)
		}
		return to, refused, errors.Join(append(problems, err)...)
	}
	if err := c.Mail(from, o); err != nil {
		return all(err)
	}
	var accepted []string
	for _, r := range to {
		if err := c.Rcpt(r, nil); err == nil {
			accepted = append(accepted, r)
		} else if problems = append(problems, fmt.Errorf("%s: %w", r, err)); final(err) {
			refused = append(refused, r)
		} else {
			left = append(left, r)
		}
	}
	if len(accepted) == 0 {
		return left, refused, errors.Join(problems...)
	}
	w, err := c.Data()
	if err == nil {
		_, err = io.Copy(w, bytes.NewReader(message))
		if err == nil {
			err = w.Close()
		}
		// If writing failed the message must not be ended properly, or half
		// of it would be sent. The connection is closed instead.
		if err != nil {
			var no *smtp.SMTPError
			if !errors.As(err, &no) {
				c.Close()
			}
		}
	}
	if err != nil {
		if final(err) {
			refused = append(refused, accepted...)
		} else {
			left = append(left, accepted...)
		}
		problems = append(problems, err)
	}
	return left, refused, errors.Join(problems...)
}

func final(err error) bool {
	var no *smtp.SMTPError
	return errors.As(err, &no) && no.Code >= 500
}

func (s *Sender) connect(ctx context.Context, a account.Account) (*smtp.Client, error) {
	conn, conf, err := a.Dial(ctx, a.Send.Server, a.Send.Security, s.TLS, s.Tor)
	if err != nil {
		return nil, err
	}
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	var c *smtp.Client
	if a.Send.Security == "starttls" {
		if c, err = smtp.NewClientStartTLS(conn, conf); err != nil {
			conn.Close()
			return nil, err
		}
	} else {
		c = smtp.NewClient(conn)
	}
	var how sasl.Client = sasl.NewPlainClient("", a.User, a.Password)
	if !c.SupportsAuth(sasl.Plain) && c.SupportsAuth(sasl.Login) {
		how = sasl.NewLoginClient(a.User, a.Password)
	}
	if err := c.Auth(how); err != nil {
		c.Close()
		if final(err) {
			// Not the message's fault, so it must not count as final.
			err = fmt.Errorf("%w: %v", errLogin, err)
		}
		return nil, err
	}
	return c, nil
}

// Check logs in without sending anything.
func Check(ctx context.Context, a account.Account, tor account.Dialer) error {
	c, err := (&Sender{Tor: tor}).connect(ctx, a)
	if err != nil {
		return err
	}
	defer c.Close()
	c.Quit() // some servers do not answer
	return nil
}

func (s *Sender) ask(e Entry, p Plan) {
	var b strings.Builder
	fmt.Fprintf(&b, "Reason: %s\nFrom: %s\nTo: %s\nSubject: %s\n\n", p.Ask, e.From, strings.Join(e.Status.To, ", "), e.Subject)
	if e.Status.Failed {
		b.WriteString("To try again, also with another account:\n")
	} else {
		b.WriteString("It has not been sent. To choose the account to send it with:\n")
	}
	likely := p.Likely
	if len(likely) == 0 {
		likely = []string{"ACCOUNT"}
	}
	for _, name := range likely {
		fmt.Fprintf(&b, "\n    personalsync mail send %s %s\n", e.ID, name)
	}
	if !e.Status.Failed {
		b.WriteString("\nAdd -always to use that account for this address from now on.\n")
	}
	fmt.Fprintf(&b, "\nNot to send it at all:\n\n    personalsync mail drop %s\n\nThis works on any of your devices.\n", e.ID)
	s.tell(e, askKind(e.Status.Tries), "Mail not sent: "+e.Subject, b.String())
}

// askKind makes that the user is told again after another try.
func askKind(tries int) string { return fmt.Sprint("ask", tries) }

func (s *Sender) exists(p string) bool { _, ok := s.Files.Stat(p); return ok }

func noticeKey(id, kind string) string {
	return mail.Incoming("personalsync outbox", []byte(id+" "+kind))
}

// tell puts a message for the user in the inbox, once.
func (s *Sender) tell(e Entry, kind, title, text string) {
	key := noticeKey(e.ID, kind)
	if s.Files.Known(key) {
		return
	}
	now := time.Now()
	b := fmt.Sprintf("From: personalsync <me@personalsync>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s.%s@personalsync>\r\n"+
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\nAuto-Submitted: auto-generated\r\n\r\n%s",
		"me@personalsync", mime.QEncoding.Encode("utf-8", title), now.Format(time.RFC1123Z), e.ID, kind,
		strings.ReplaceAll(text, "\n", "\r\n"))
	if _, err := mail.Deliver(s.Files, key, []byte(b), mail.State{Folder: "Inbox", Received: now}); err != nil {
		s.Log.Error("cannot tell the user about mail", "err", err)
	}
	s.Log.Warn("mail held", "id", e.ID, "about", title)
}

func subject(v string) string {
	if d, err := new(mime.WordDecoder).DecodeHeader(v); err == nil {
		v = d
	}
	v = strings.Join(strings.Fields(v), " ")
	if v == "" {
		return "(no subject)"
	}
	return v
}
