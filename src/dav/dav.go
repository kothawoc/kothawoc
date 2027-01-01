// Package dav lets ordinary calendar and contact programs use the store, over
// CalDAV and CardDAV. Events, todos and notes are .ics files in
// calendars/<collection>/, and contacts are .vcf files in contacts/<collection>/.
//
// The layout and structure follow tokidoki. go-webdav provides the protocol,
// and collection.go adds what it lacks for managing collections.
package dav

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"kothawoc/disk"
	"kothawoc/store"
)

const (
	User      = "me"
	principal = "/" + User + "/"
	maxBody   = 10 << 20
)

// kind is one of the two sorts of collection.
type kind struct {
	dir, ext string
}

var (
	calendars = kind{"calendars", ".ics"}
	contacts  = kind{"contacts", ".vcf"}
)

func (k kind) home() string { return principal + k.dir + "/" }

type Server struct {
	Store *store.Store
	// Folder, if set, is made available at Files.
	Folder disk.FS
	Log    *slog.Logger
}

type calBackend struct{ *Server }
type cardBackend struct{ *Server }

// Handler returns the web handler. Every request needs the password.
func (s *Server) Handler(password string) http.Handler {
	if s.Log == nil {
		s.Log = slog.New(slog.DiscardHandler)
	}
	cal := &caldav.Handler{Backend: calBackend{s}}
	card := &carddav.Handler{Backend: cardBackend{s}}
	var files http.Handler
	if s.Folder != nil {
		files = filesHandler(s.Folder)
	}
	want := sha256.Sum256([]byte(User + ":" + password))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, _ := r.BasicAuth()
		if got := sha256.Sum256([]byte(u + ":" + p)); subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="kothawoc", charset="UTF-8"`)
			http.Error(w, "wrong user name or password", http.StatusUnauthorized)
			return
		}
		if files != nil && strings.HasPrefix(r.URL.Path+"/", Files) {
			files.ServeHTTP(w, r)
			return
		}
		if r.Method == "PROPFIND" && r.ContentLength == 0 { // means this, which the library does not always know
			r.Body = io.NopCloser(strings.NewReader(`<propfind xmlns="DAV:"><allprop/></propfind>`))
			r.Header.Set("Content-Type", "application/xml")
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		// The library does not pass this on when deleting.
		r = r.WithContext(context.WithValue(r.Context(), ifMatchKey{}, r.Header.Get("If-Match")))
		switch p := path.Clean(r.URL.Path); {
		case p == "/.well-known/caldav" || p == "/.well-known/carddav":
			http.Redirect(w, r, principal, http.StatusPermanentRedirect)
		case p == "/" || p == path.Clean(principal):
			webdav.ServePrincipal(w, r, &webdav.ServePrincipalOptions{
				CurrentUserPrincipalPath: principal,
				HomeSets: []webdav.BackendSuppliedHomeSet{
					caldav.NewCalendarHomeSet(calendars.home()), carddav.NewAddressBookHomeSet(contacts.home()),
				},
				Capabilities: []webdav.Capability{caldav.CapabilityCalendar, carddav.CapabilityAddressBook},
			})
		case s.manageCollection(w, r):
		case strings.HasPrefix(p+"/", calendars.home()):
			cal.ServeHTTP(w, r)
		case strings.HasPrefix(p+"/", contacts.home()):
			card.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

type ifMatchKey struct{}

func (s *Server) CurrentUserPrincipal(context.Context) (string, error) { return principal, nil }

var errNotFound = webdav.NewHTTPError(http.StatusNotFound, errors.New("not found"))

// Characters that some systems do not allow in file names.
const unsafe = `<>:"|?*\%`

// toFile turns a name from a URL into a file name, and fromFile turns it back.
func toFile(name string) (string, error) {
	if name == "" || name[0] == '.' || strings.Contains(name, "/") {
		return "", errNotFound
	}
	var b strings.Builder
	for i := range len(name) {
		if c := name[i]; c < 0x20 || c == 0x7f || strings.IndexByte(unsafe, c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	if b.Len() > 255 { // no file can have that name; without an answer that says so, programs try for ever
		return "", webdav.NewHTTPError(http.StatusRequestURITooLong, errors.New("the name is too long"))
	}
	return b.String(), nil
}

func fromFile(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		if name[i] == '%' && i+2 < len(name) {
			if x, err := hex.DecodeString(name[i+1 : i+3]); err == nil {
				b.WriteByte(x[0])
				i += 2
				continue
			}
		}
		b.WriteByte(name[i])
	}
	return b.String()
}

// collection finds the folder for a collection URL or one inside it.
func (k kind) collection(url string) (string, error) {
	rest, ok := strings.CutPrefix(path.Clean(url)+"/", k.home())
	if !ok {
		return "", errNotFound
	}
	name, _, _ := strings.Cut(rest, "/")
	f, err := toFile(name)
	return path.Join(k.dir, f), err
}

func (k kind) object(url string) (string, error) {
	dir, err := k.collection(url)
	if err != nil {
		return "", err
	}
	clean := path.Clean(url)
	name, err := toFile(path.Base(clean))
	if err != nil {
		return "", err
	}
	if strings.Count(clean, "/") != 4 || path.Dir(clean) != principal+k.dir+"/"+fromFile(path.Base(dir)) {
		return "", errNotFound
	}
	if !strings.EqualFold(path.Ext(name), k.ext) {
		return "", webdav.NewHTTPError(http.StatusForbidden, fmt.Errorf("names must end in %s", k.ext))
	}
	return path.Join(dir, name), nil
}

func (k kind) url(file string) string {
	parts := strings.Split(strings.TrimPrefix(file, k.dir+"/"), "/")
	for i := range parts {
		parts[i] = fromFile(parts[i])
	}
	return k.home() + strings.Join(parts, "/")
}

func etag(r store.Record) string { return hex.EncodeToString(r.Hash[:]) }

var errChanged = errors.New("changed by someone else")

// madeFrom returns the version that a program changed.
func madeFrom(match webdav.ConditionalMatch) (h store.Hash, ok bool) {
	if !match.IsSet() || match.IsWildcard() {
		return h, false
	}
	tag, err := match.ETag()
	if err != nil {
		return h, false
	}
	b, err := hex.DecodeString(tag)
	if err != nil || len(b) != len(h) {
		return h, false
	}
	return store.Hash(b), true
}

// allow checks the conditions a program set, so that it does not overwrite a
// change it has not seen.
func allow(match, noneMatch webdav.ConditionalMatch) func(*store.Record) error {
	refuse := webdav.NewHTTPError(http.StatusPreconditionFailed, errChanged)
	return func(cur *store.Record) error {
		tag := ""
		if cur != nil {
			tag = etag(*cur)
		}
		if noneMatch.IsSet() {
			if ok, err := noneMatch.MatchETag(tag); err != nil {
				return webdav.NewHTTPError(http.StatusBadRequest, err)
			} else if ok {
				return refuse
			}
		}
		if match.IsSet() {
			if ok, err := match.MatchETag(tag); err != nil {
				return webdav.NewHTTPError(http.StatusBadRequest, err)
			} else if !ok {
				return refuse
			}
		}
		return nil
	}
}

func (s *Server) read(k kind, url string) ([]byte, store.Record, error) {
	p, err := k.object(url)
	if err != nil {
		return nil, store.Record{}, err
	}
	b, r, err := s.Store.Read(p)
	if errors.Is(err, fs.ErrNotExist) {
		err = errNotFound
	}
	return b, r, err
}

// put also returns the ETag to answer with. It is empty if the result is not what the
// program sent, so that it fetches that.
func (s *Server) put(k kind, url string, b []byte, match, noneMatch webdav.ConditionalMatch) (store.Record, string, error) {
	p, err := k.object(url)
	if err != nil {
		return store.Record{}, "", err
	}
	if !s.exists(k, path.Dir(p)) {
		return store.Record{}, "", webdav.NewHTTPError(http.StatusConflict, errors.New("no such collection"))
	}
	if ReadOnly(s.Store, path.Dir(p)) {
		return store.Record{}, "", errReadOnly
	}
	r, err := s.Store.Write(p, b, allow(match, noneMatch))
	if err == nil {
		return r, etag(r), nil
	}
	// Some programs drop the user's change without a word if it is refused.
	if seen, ok := madeFrom(match); ok && !noneMatch.IsSet() && errors.Is(err, errChanged) {
		r, aerr := s.Store.Amend(p, b, seen)
		if aerr == nil {
			return r, "", nil
		}
		if !errors.Is(aerr, store.ErrNewer) {
			err = aerr
		}
	}
	return store.Record{}, "", err
}

func (s *Server) delete(ctx context.Context, k kind, url string) error {
	p, err := k.object(url)
	if err != nil {
		return err
	}
	if ReadOnly(s.Store, path.Dir(p)) {
		return errReadOnly
	}
	match, _ := ctx.Value(ifMatchKey{}).(string)
	err = s.Store.Remove(p, func(cur *store.Record) error {
		if cur == nil {
			return errNotFound
		}
		return allow(webdav.ConditionalMatch(match), "")(cur)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return errNotFound
	}
	return err
}

// each calls f for every object in a collection, passing over any it cannot
// use, so that one bad file does not hide the rest.
func (s *Server) each(k kind, url string, f func(url string, b []byte, r store.Record) error) error {
	dir, err := k.collection(url)
	if err != nil {
		return err
	}
	if !s.exists(k, dir) {
		return errNotFound
	}
	for _, r := range s.Store.List(dir) {
		if path.Dir(r.Path) != dir || !strings.EqualFold(path.Ext(r.Path), k.ext) {
			continue
		}
		b, r, err := s.Store.Read(r.Path)
		if err == nil {
			err = f(k.url(r.Path), b, r)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.Log.Warn("skipping unusable file", "path", r.Path, "reason", err)
		}
	}
	return nil
}

// Calendars

func calObject(url string, b []byte, r store.Record) (*caldav.CalendarObject, error) {
	c, err := ical.NewDecoder(bytes.NewReader(b)).Decode()
	if err != nil {
		return nil, err
	}
	// The library encodes this when it answers, and must not fail then.
	if err := ical.NewEncoder(&bytes.Buffer{}).Encode(c); err != nil {
		return nil, err
	}
	return &caldav.CalendarObject{Path: url, ModTime: time.UnixMilli(r.Modified), ETag: etag(r), Data: c}, nil
}

func (s calBackend) CalendarHomeSetPath(context.Context) (string, error) {
	return calendars.home(), nil
}

func (s calBackend) ListCalendars(context.Context) ([]caldav.Calendar, error) {
	var out []caldav.Calendar
	for _, dir := range s.collections(calendars) {
		out = append(out, s.calendar(dir))
	}
	return out, nil
}

func (s calBackend) calendar(dir string) caldav.Calendar {
	i := s.info(dir)
	if i.color == "" {
		i.color = "#3f51b5" // what the application and the phone show then; some programs take any, even white
	}
	return caldav.Calendar{
		Path: calendars.url(dir) + "/", Name: i.name, Description: i.description, Color: i.color,
		SupportedComponentSet: i.components, MaxResourceSize: maxBody, ReadOnly: ReadOnly(s.Store, dir),
	}
}

func (s calBackend) GetCalendar(_ context.Context, url string) (*caldav.Calendar, error) {
	dir, err := calendars.collection(url)
	if err != nil {
		return nil, err
	}
	if !s.exists(calendars, dir) {
		return nil, errNotFound
	}
	c := s.calendar(dir)
	return &c, nil
}

func (s calBackend) CreateCalendar(context.Context, *caldav.Calendar) error {
	return webdav.NewHTTPError(http.StatusForbidden, errors.New("not here")) // see manageCollection
}

func (s calBackend) GetCalendarObject(_ context.Context, url string, _ *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	b, r, err := s.read(calendars, url)
	if err != nil {
		return nil, err
	}
	return calObject(url, b, r)
}

func (s calBackend) ListCalendarObjects(_ context.Context, url string, _ *caldav.CalendarCompRequest) (out []caldav.CalendarObject, err error) {
	err = s.each(calendars, url, func(u string, b []byte, r store.Record) error {
		o, err := calObject(u, b, r)
		if err == nil {
			out = append(out, *o)
		}
		return err
	})
	return out, err
}

func (s calBackend) QueryCalendarObjects(ctx context.Context, url string, q *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	all, err := s.ListCalendarObjects(ctx, url, &q.CompRequest)
	if err != nil {
		return nil, err
	}
	near, anyTime := widen(q.CompFilter, false), widen(q.CompFilter, true)
	var out []caldav.CalendarObject
	for _, o := range all {
		filter := near
		if repeats(o.Data) {
			filter = anyTime
		}
		if matchComp(filter, o.Data.Component) {
			out = append(out, o)
		}
	}
	return out, nil
}

// widen loosens the dates of a filter where the library would leave out things
// that match. Programs check dates themselves, so sending extra does no harm.
func widen(f caldav.CompFilter, anyTime bool) caldav.CompFilter {
	switch {
	case anyTime || f.Name != ical.CompEvent: // it only handles dates of events
		f.Start, f.End = time.Time{}, time.Time{}
	case f.Start.IsZero():
		f.End = time.Time{} // it ignores an end without a start
	default: // a day covers all-day events and other time zones
		f.Start = f.Start.AddDate(0, 0, -1)
		if !f.End.IsZero() {
			f.End = f.End.AddDate(0, 0, 1)
		}
	}
	comps := make([]caldav.CompFilter, len(f.Comps))
	for i, c := range f.Comps {
		comps[i] = widen(c, anyTime)
	}
	f.Comps = comps
	return f
}

func repeats(c *ical.Calendar) bool {
	return slices.ContainsFunc(c.Children, func(e *ical.Component) bool {
		return e.Name != ical.CompTimezone && (e.Props[ical.PropRecurrenceRule] != nil || e.Props[ical.PropRecurrenceDates] != nil)
	})
}

func (s calBackend) PutCalendarObject(_ context.Context, url string, c *ical.Calendar, o *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	comp, uid, err := caldav.ValidateCalendarObject(c)
	if err != nil || uid == "" {
		return nil, caldav.NewPreconditionError(caldav.PreconditionValidCalendarObjectResource)
	}
	dir, err := calendars.collection(url)
	if err != nil {
		return nil, err
	}
	if !s.info(dir).accepts(comp) {
		return nil, caldav.NewPreconditionError(caldav.PreconditionSupportedCalendarComponent)
	}
	var b bytes.Buffer
	if err := ical.NewEncoder(&b).Encode(c); err != nil {
		return nil, caldav.NewPreconditionError(caldav.PreconditionValidCalendarData)
	}
	r, tag, err := s.put(calendars, url, b.Bytes(), o.IfMatch, o.IfNoneMatch)
	if err != nil {
		return nil, err
	}
	return &caldav.CalendarObject{Path: url, ModTime: time.UnixMilli(r.Modified), ETag: tag}, nil
}

func (s calBackend) DeleteCalendarObject(ctx context.Context, url string) error {
	return s.delete(ctx, calendars, url)
}

// Contacts

func cardObject(url string, b []byte, r store.Record) (*carddav.AddressObject, error) {
	c, err := vcard.NewDecoder(bytes.NewReader(b)).Decode()
	if err != nil {
		return nil, err
	}
	if c.Get(vcard.FieldVersion) == nil {
		return nil, errors.New("no VERSION")
	}
	return &carddav.AddressObject{Path: url, ModTime: time.UnixMilli(r.Modified), ETag: etag(r), Card: c}, nil
}

func (s cardBackend) AddressBookHomeSetPath(context.Context) (string, error) {
	return contacts.home(), nil
}

func (s cardBackend) book(dir string) carddav.AddressBook {
	i := s.info(dir)
	return carddav.AddressBook{
		Path: contacts.url(dir) + "/", Name: i.name, Description: i.description, MaxResourceSize: maxBody, ReadOnly: ReadOnly(s.Store, dir),
		SupportedAddressData: []carddav.AddressDataType{
			{ContentType: vcard.MIMEType, Version: "3.0"}, {ContentType: vcard.MIMEType, Version: "4.0"},
		},
	}
}

func (s cardBackend) ListAddressBooks(context.Context) ([]carddav.AddressBook, error) {
	var out []carddav.AddressBook
	for _, dir := range s.collections(contacts) {
		out = append(out, s.book(dir))
	}
	return out, nil
}

func (s cardBackend) GetAddressBook(_ context.Context, url string) (*carddav.AddressBook, error) {
	dir, err := contacts.collection(url)
	if err != nil {
		return nil, err
	}
	if !s.exists(contacts, dir) {
		return nil, errNotFound
	}
	b := s.book(dir)
	return &b, nil
}

func (s cardBackend) CreateAddressBook(context.Context, *carddav.AddressBook) error {
	return webdav.NewHTTPError(http.StatusForbidden, errors.New("not here"))
}

func (s cardBackend) DeleteAddressBook(context.Context, string) error {
	return webdav.NewHTTPError(http.StatusForbidden, errors.New("not here"))
}

func (s cardBackend) GetAddressObject(_ context.Context, url string, _ *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	b, r, err := s.read(contacts, url)
	if err != nil {
		return nil, err
	}
	return cardObject(url, b, r)
}

func (s cardBackend) ListAddressObjects(_ context.Context, url string, _ *carddav.AddressDataRequest) (out []carddav.AddressObject, err error) {
	err = s.each(contacts, url, func(u string, b []byte, r store.Record) error {
		o, err := cardObject(u, b, r)
		if err == nil {
			out = append(out, *o)
		}
		return err
	})
	return out, err
}

func (s cardBackend) QueryAddressObjects(ctx context.Context, url string, q *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	all, err := s.ListAddressObjects(ctx, url, &q.DataRequest)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(o carddav.AddressObject) bool { return !matchCard(q, o.Card) })
	// This is left to pick the details that were asked for, and to apply the limit.
	return carddav.Filter(&carddav.AddressBookQuery{DataRequest: q.DataRequest, Limit: q.Limit, FilterTest: carddav.FilterAllOf}, all)
}

func (s cardBackend) PutAddressObject(_ context.Context, url string, c vcard.Card, o *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	var b bytes.Buffer
	if err := vcard.NewEncoder(&b).Encode(c); err != nil {
		return nil, webdav.NewHTTPError(http.StatusBadRequest, err)
	}
	r, tag, err := s.put(contacts, url, b.Bytes(), o.IfMatch, o.IfNoneMatch)
	if err != nil {
		return nil, err
	}
	return &carddav.AddressObject{Path: url, ModTime: time.UnixMilli(r.Modified), ETag: tag}, nil
}

func (s cardBackend) DeleteAddressObject(ctx context.Context, url string) error {
	return s.delete(ctx, contacts, url)
}
