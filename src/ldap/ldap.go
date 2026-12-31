// Package ldap is an LDAP view of the contacts in the store, for programs that
// look up addresses that way. They can also add, change and delete contacts.
//
//	dc=personalsync
//	  ou=<address book>
//	    uid=<contact>
//
// glauth/ldap, from the GLAuth project, provides the protocol.
package ldap

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io/fs"
	"net"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/emersion/go-vcard"
	"github.com/glauth/ldap"

	"personalsync/dav"
	"personalsync/store"
)

const (
	Base = "dc=personalsync"
	User = "cn=me," + Base
)

type Server struct {
	Store *store.Store

	want  [sha256.Size]byte
	mu    sync.Mutex
	cache map[string]cached // by path
}

type cached struct {
	hash  store.Hash
	entry *entry // nil if not a usable contact
}

// Serve answers on ln until stop is closed.
func (s *Server) Serve(ln net.Listener, password string, stop <-chan struct{}) error {
	s.want = sha256.Sum256([]byte(password))
	srv := ldap.NewServer()
	srv.MaxRequestSize = 64 << 10
	srv.MaxRequestSizeAuthenticated = 64 << 10
	srv.BindFunc("", s)
	srv.SearchFunc("", s)
	srv.DeleteFunc("", s)
	srv.AddFunc("", s)
	srv.ModifyFunc("", s)
	quit := make(chan bool)
	srv.QuitChannel(quit)
	go func() {
		<-stop
		quit <- true
	}()
	return srv.Serve(ln)
}

// Bind checks the password. Without a name anyone may connect, but can then
// only ask what the server is.
func (s *Server) Bind(dn, password string, _ net.Conn) (ldap.LDAPResultCode, error) {
	if dn == "" && password == "" {
		return ldap.LDAPResultSuccess, nil
	}
	got := sha256.Sum256([]byte(password))
	ok := subtle.ConstantTimeCompare(got[:], s.want[:]) == 1
	if name := parseDN(dn); !ok || !slices.Equal(name, parseDN(User)) && !slices.Equal(name, []string{"cn=me"}) && !strings.EqualFold(dn, "me") {
		return ldap.LDAPResultInvalidCredentials, nil
	}
	return ldap.LDAPResultSuccess, nil
}

func (s *Server) Search(bound string, req ldap.SearchRequest, _ net.Conn) (ldap.ServerSearchResult, error) {
	fail := func(code ldap.LDAPResultCode) (ldap.ServerSearchResult, error) {
		return ldap.ServerSearchResult{ResultCode: code}, nil
	}
	base := parseDN(req.BaseDN)
	var all []*entry
	if len(base) == 0 && req.Scope == ldap.ScopeBaseObject {
		all = []*entry{newEntry("", "objectClass", "top", "namingContexts", Base, "supportedLDAPVersion", "3", "vendorName", "personalsync")}
	} else {
		if bound == "" {
			return fail(ldap.LDAPResultInsufficientAccessRights)
		}
		all = s.entries()
		if len(base) == 0 {
			base = parseDN(Base) // some programs leave it out
		}
		if !slices.ContainsFunc(all, func(e *entry) bool {
			if e.is(base) {
				base = e.name
				return true
			}
			return false
		}) {
			return fail(ldap.LDAPResultNoSuchObject)
		}
	}
	var out []*ldap.Entry
	for _, e := range all {
		if !inScope(e.name, base, req.Scope) || !match(req.FilterPacket, e) {
			continue
		}
		if req.SizeLimit > 0 && len(out) == req.SizeLimit {
			return ldap.ServerSearchResult{Entries: out, ResultCode: ldap.LDAPResultSizeLimitExceeded}, nil
		}
		out = append(out, e.pick(req.Attributes))
	}
	return ldap.ServerSearchResult{Entries: out, ResultCode: ldap.LDAPResultSuccess}, nil
}

// Delete removes one contact, on all devices. Whole address books are refused,
// as LDAP requires for anything that is not empty.
func (s *Server) Delete(bound, dn string, _ net.Conn) (ldap.LDAPResultCode, error) {
	if bound == "" {
		return ldap.LDAPResultInsufficientAccessRights, nil
	}
	name := parseDN(dn)
	for _, e := range s.entries() {
		if !e.is(name) {
			continue
		}
		if e.path == "" {
			return ldap.LDAPResultNotAllowedOnNonLeaf, nil
		}
		if dav.ReadOnly(s.Store, path.Dir(e.path)) {
			return ldap.LDAPResultInsufficientAccessRights, nil
		}
		switch err := s.Store.Remove(e.path, nil); {
		case errors.Is(err, fs.ErrNotExist):
			return ldap.LDAPResultNoSuchObject, nil
		case err != nil:
			return ldap.LDAPResultOperationsError, err
		}
		return ldap.LDAPResultSuccess, nil
	}
	return ldap.LDAPResultNoSuchObject, nil
}

func inScope(name, base []string, scope int) bool {
	above := len(name) - len(base)
	if above < 0 || !slices.Equal(name[above:], base) {
		return false
	}
	switch scope {
	case ldap.ScopeBaseObject:
		return above == 0
	case ldap.ScopeSingleLevel:
		return above == 1
	}
	return true
}

// entries lists everything there is. Contacts are only read again when they
// change, because programs search on every key press.
func (s *Server) entries() []*entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []*entry{newEntry(Base, "objectClass", "top", "objectClass", "domain", "dc", "personalsync")}
	next := map[string]cached{}
	books := map[string]bool{}
	for _, r := range s.Store.List("contacts") {
		parts := strings.Split(r.Path, "/")
		if len(parts) != 3 || parts[1][0] == '.' {
			continue
		}
		dn := "ou=" + escapeDN(parts[1]) + "," + Base
		if !books[parts[1]] {
			books[parts[1]] = true
			book := newEntry(dn, "objectClass", "top", "objectClass", "organizationalUnit", "ou", parts[1])
			book.book = parts[1]
			out = append(out, book)
		}
		ext := path.Ext(parts[2])
		if !strings.EqualFold(ext, ".vcf") {
			continue
		}
		c, ok := s.cache[r.Path]
		if !ok || c.hash != r.Hash {
			b, now, err := s.Store.Read(r.Path)
			if err != nil {
				continue // it may have just been deleted
			}
			c = cached{hash: now.Hash}
			if card, err := vcard.NewDecoder(bytes.NewReader(b)).Decode(); err == nil {
				id := strings.TrimSuffix(parts[2], ext)
				c.entry = fromCard("uid="+escapeDN(id)+","+dn, id, card, now.Modified)
				if c.entry != nil {
					c.entry.path = r.Path
				}
			}
		}
		next[r.Path] = c
		if c.entry != nil {
			out = append(out, c.entry)
		}
	}
	s.cache = next
	return out
}
