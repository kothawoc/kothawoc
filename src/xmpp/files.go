package xmpp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"personalsync/post"
)

// Files go through HTTP (XEP-0363). Programs ask without a password there, so the
// address has something in it that nobody can guess.

const (
	mostFile = 100 << 20
	slotLife = time.Hour
	mostSlot = 20
)

type slot struct {
	post.File
	at   time.Time
	sent bool // it only stays as long as there is space
}

type files struct {
	mu    sync.Mutex
	slots map[string]slot
}

func (s *Server) sign(ref string) string {
	m := hmac.New(sha256.New, []byte(s.pass))
	m.Write([]byte("xmpp file " + ref))
	return hex.EncodeToString(m.Sum(nil)[:20])
}

// fileURL also says the size, as programs ask for that first.
func (s *Server) fileURL(ref, name string, size int64) string {
	n := strconv.FormatInt(size, 10)
	return "http://" + s.addr + "/file/" + s.sign(ref+" "+n) + "/" + base64.RawURLEncoding.EncodeToString([]byte(ref)) + "/" + n + "/" + url.PathEscape(name)
}

// newSlot is an address to send a file to, and "" if there are too many.
func (s *Server) newSlot(name, kind string) string {
	s.files.mu.Lock()
	defer s.files.mu.Unlock()
	size := 0
	for k, f := range s.files.slots {
		if time.Since(f.at) > slotLife {
			delete(s.files.slots, k)
			continue
		}
		size += len(f.Data)
	}
	for k, f := range s.files.slots {
		if f.sent && (len(s.files.slots) >= mostSlot || size > mostFile) {
			delete(s.files.slots, k)
			size -= len(f.Data)
		}
	}
	if len(s.files.slots) >= mostSlot || size > mostFile {
		return ""
	}
	id := rand.Text()
	s.files.slots[id] = slot{post.File{Name: name, Kind: kind}, time.Now(), false}
	return "http://" + s.addr + "/upload/" + id + "/" + url.PathEscape(name)
}

// uploaded finds a file by its address, for sending it.
func (s *Server) uploaded(address string) (post.File, bool) {
	rest, ok := strings.CutPrefix(address, "http://"+s.addr+"/upload/")
	if !ok {
		return post.File{}, false
	}
	id, _, _ := strings.Cut(rest, "/")
	s.files.mu.Lock()
	defer s.files.mu.Unlock()
	f, ok := s.files.slots[id]
	if !ok || len(f.Data) == 0 {
		return post.File{}, false
	}
	f.sent = true
	s.files.slots[id] = f
	return f.File, true
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	l := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	if len(l) < 3 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	switch {
	case l[0] == "upload" && r.Method == http.MethodPut:
		s.files.mu.Lock()
		f, ok := s.files.slots[l[1]]
		s.files.mu.Unlock()
		if !ok || len(f.Data) > 0 {
			http.Error(w, "ask for a new address", http.StatusForbidden)
			return
		}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mostFile))
		if err != nil {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			return
		}
		f.Data = b
		s.files.mu.Lock()
		s.files.slots[l[1]] = f
		s.files.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	case l[0] == "upload" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		s.files.mu.Lock()
		f, ok := s.files.slots[l[1]]
		s.files.mu.Unlock()
		if !ok || len(f.Data) == 0 {
			http.NotFound(w, r)
			return
		}
		head(w, f.Name, f.Kind)
		w.Write(f.Data)
	case l[0] == "file" && len(l) == 5 && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		ref, err := base64.RawURLEncoding.DecodeString(l[2])
		if err != nil || !hmac.Equal([]byte(l[1]), []byte(s.sign(string(ref)+" "+l[3]))) {
			http.NotFound(w, r)
			return
		}
		name, _ := url.PathUnescape(l[4])
		head(w, name, mime.TypeByExtension(ext(name)))
		w.Header().Set("Content-Length", l[3])
		if r.Method == http.MethodHead {
			return
		}
		if err := s.Stream.House.File(string(ref), w); err != nil {
			s.Log.Debug("a chat program did not get a file", "err", err)
		}
	default:
		http.NotFound(w, r)
	}
}

func ext(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return strings.ToLower(name[i:])
	}
	return ""
}

func head(w http.ResponseWriter, name, kind string) {
	t, _, err := mime.ParseMediaType(kind)
	if err != nil || !strings.HasPrefix(t, "image/") && !strings.HasPrefix(t, "video/") && !strings.HasPrefix(t, "audio/") || t == "image/svg+xml" {
		t = "application/octet-stream"
	}
	w.Header().Set("Content-Type", t)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
}
