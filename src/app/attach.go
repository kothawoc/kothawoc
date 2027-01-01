package app

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"personalsync/link"
	"personalsync/markdown"
	"personalsync/news"
	"personalsync/person"
	"personalsync/post"
)

// Files in posts and conversations. What does not fit into one post is in others that
// answer it; see post.Spread. Here they are found and put together again.

const (
	mostAttached  = 100 << 20 // bytes in one file
	mostLight     = 1000      // posts without their files, kept in memory
	stillMoves    = 5 * time.Minute
	smallMessage  = 300 << 10
	mostLookBytes = 40 << 20
)

// FileInfo is a file in a post, as the window shows it.
type FileInfo struct {
	Ref   string `json:"ref"` // for "file.look" and so on; "" if it cannot be had
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Look  string `json:"look"`  // "picture", "video", "sound", or "" for others
	Have  int    `json:"have"`  // parts that are here
	Parts int    `json:"parts"` // of how many
}

// attached is a file with the ways to its parts; nil for those that are missing.
type attached struct {
	FileInfo
	kind  string // as its author says
	sum   string
	parts []func() (post.File, error)
}

// follower is a post that only brings a part of a file.
type follower struct {
	file post.File
	load func() (post.File, error)
}

func look(kind string) string {
	switch {
	case isPicture(kind):
		return "picture"
	case strings.HasPrefix(kind, "video/"):
		return "video"
	case strings.HasPrefix(kind, "audio/"):
		return "sound"
	}
	return ""
}

// gather puts the files of a post and those that follow it in order.
func gather(ref string, own []post.File, load func(n int) (post.File, error), follow []follower) []attached {
	var out []attached
	add := func(f post.File, parts int) *attached {
		out = append(out, attached{FileInfo{fmt.Sprintf("%s/%d", ref, len(out)), f.Name, f.Size, look(f.Kind), 0, parts}, f.Kind, f.Sum, make([]func() (post.File, error), parts)})
		return &out[len(out)-1]
	}
	for i, f := range own {
		if f.Part > 0 {
			continue // its first post is gone
		}
		x := add(f, 1)
		x.Have, x.parts[0] = 1, func() (post.File, error) { return load(i) }
	}
	at := map[string]int{}
	for _, f := range follow {
		k := f.file.Sum + f.file.Name // one file can be there under two names
		i, known := at[k]
		if !known {
			if len(out) >= 2*post.MostFiles {
				continue
			}
			i = len(out)
			at[k] = i
			add(f.file, f.file.Parts)
		}
		if x := &out[i]; f.file.Parts == x.Parts && x.parts[f.file.Part-1] == nil {
			x.parts[f.file.Part-1] = f.load
			x.Have++
		}
	}
	return out
}

func infos(l []attached) []FileInfo {
	out := []FileInfo{}
	for _, x := range l {
		out = append(out, x.FileInfo)
	}
	return out
}

func (f attached) write(w io.Writer) error {
	if f.Have < f.Parts {
		return fmt.Errorf("only %d of %d parts are here so far", f.Have, f.Parts)
	}
	sum := sha256.New()
	for _, load := range f.parts {
		p, err := load()
		if err != nil {
			return err
		}
		sum.Write(p.Data)
		if _, err := w.Write(p.Data); err != nil {
			return err
		}
	}
	if f.sum != "" && hex.EncodeToString(sum.Sum(nil)) != f.sum {
		return errors.New("the parts of that file do not belong together")
	}
	return nil
}

// lightPosts remembers posts without their files, as reading those again each time
// something is shown would take long.
type lightPosts struct {
	mu  sync.Mutex
	all map[string]post.Post
}

func (a *App) lightPost(key string) post.Post {
	l := &a.light
	l.mu.Lock()
	p, ok := l.all[key]
	l.mu.Unlock()
	if ok {
		return p
	}
	p, err := a.news.Post(key)
	if err != nil {
		return post.Post{}
	}
	p = p.Light()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.all == nil || len(l.all) >= mostLight {
		l.all = map[string]post.Post{}
	}
	l.all[key] = p
	return p
}

// brief is a post in a few words.
func brief(p *post.Post) string {
	if s := strings.TrimSpace(markdown.Plain(p.Text)); s != "" || len(p.Files) == 0 {
		return s
	}
	var names []string
	for _, f := range p.Files {
		names = append(names, f.Name)
	}
	return strings.Join(names, ", ")
}

// filesOf finds the files of a post in a group.
func (a *App) filesOf(e *news.Entry, follow []*news.Entry) []attached {
	part := func(key string, n int) (post.File, error) {
		p, err := a.news.Post(key)
		if err != nil || n >= len(p.Files) {
			return post.File{}, errors.New("that file is gone")
		}
		return p.Files[n], nil
	}
	var l []follower
	for _, x := range follow {
		if f := a.lightPost(x.Key).Files; len(f) > 0 && f[0].Part > 0 {
			l = append(l, follower{f[0], func() (post.File, error) { return part(x.Key, 0) }})
		}
	}
	return gather("g/"+e.Key, a.lightPost(e.Key).Files, func(n int) (post.File, error) { return part(e.Key, n) }, l)
}

// followers are the posts with more files for one.
func (a *App) followers(e *news.Entry) (out []*news.Entry) {
	for _, x := range a.news.Entries(e.Group) {
		if x.Follows && x.Author == e.Author && len(x.Refs) > 0 && x.Refs[len(x.Refs)-1] == e.ID {
			out = append(out, x)
		}
	}
	return out
}

// filesIn is the same for a message of a conversation.
func (a *App) filesIn(id person.ID, c *talk, p stored) []attached {
	part := func(path string, n int) (post.File, error) {
		b, _, err := a.files.Read(path)
		if err != nil {
			return post.File{}, err
		}
		x, err := post.Parse(b)
		if err != nil || n >= len(x.Files) {
			return post.File{}, errors.New("that file is gone")
		}
		return x.Files[n], nil
	}
	var l []follower
	for _, x := range c.follow[cancelKey(p.Author, p.ID)] {
		l = append(l, follower{x.Files[0], func() (post.File, error) { return part(x.path, 0) }})
	}
	return gather("t/"+id.String()+"/"+p.Hash(), p.Files, func(n int) (post.File, error) { return part(p.path, n) }, l)
}

// attachment finds a file by FileInfo.Ref.
func (a *App) attachment(ref string) (attached, error) {
	gone := errors.New("that file is gone")
	s := strings.Split(ref, "/")
	n, err := strconv.Atoi(s[len(s)-1])
	if err != nil || n < 0 {
		return attached{}, gone
	}
	var l []attached
	switch {
	case s[0] == "g" && len(s) == 3:
		e, ok := a.news.Get(s[1])
		if !ok {
			return attached{}, gone
		}
		l = a.filesOf(e, a.followers(e))
	case s[0] == "t" && len(s) == 4:
		id, err := person.Parse(s[1])
		if err != nil {
			return attached{}, err
		}
		p, err := a.find(id, s[2])
		if err != nil {
			return attached{}, err
		}
		l = a.filesIn(id, a.conversation(id), p)
	}
	if n >= len(l) {
		return attached{}, gone
	}
	return l[n], nil
}

type limitedBuffer struct {
	b    []byte
	most int
}

func (l *limitedBuffer) Write(b []byte) (int, error) {
	if len(l.b)+len(b) > l.most {
		return 0, errors.New("too large")
	}
	l.b = append(l.b, b...)
	return len(b), nil
}

// lookAt is a picture to show. It is made here, so that the window never reads what
// others made.
func (a *App) lookAt(ref string) ([]byte, error) {
	f, err := a.attachment(ref)
	if err != nil {
		return nil, err
	}
	if f.Look != "picture" {
		return nil, errors.New("that is no picture")
	}
	a.looking.Lock() // one at a time, as they take much memory
	defer a.looking.Unlock()
	b := limitedBuffer{most: mostLookBytes}
	if err := f.write(&b); err != nil {
		return nil, err
	}
	return shrinkTo(b.b, lookSide, mostLook)
}

// keepFile puts a file with the user's downloads.
func (a *App) keepFile(ref string) (string, error) {
	f, err := a.attachment(ref)
	if err != nil {
		return "", err
	}
	if a.o.Inbox == "" {
		return "", errors.New("there is no folder for downloads")
	}
	if err := os.MkdirAll(a.o.Inbox, 0o755); err != nil {
		return "", err
	}
	if f.sum != "" { // below, nobody would hear of it
		if err := f.write(io.Discard); err != nil {
			return "", err
		}
	}
	r, w := io.Pipe()
	defer r.Close()
	go func() { w.CloseWithError(f.write(w)) }()
	path, err := a.saveFile(r, io.Discard, fileName(f.Name), f.Size)
	if err != nil {
		return "", err
	}
	if a.o.Received != nil {
		if err := a.o.Received(path); err != nil {
			a.log.Warn("a saved file stays where it is", "err", err)
		}
	}
	return path, nil
}

// playDir is for files that are being played. It is emptied at the start and the end.
func (a *App) playDir() string {
	return filepath.Join(cmp.Or(os.Getenv("XDG_RUNTIME_DIR"), os.TempDir()), "personalsync-play-"+a.Profile.ID.Onion()[:16])
}

// playable puts a video or sound where a player can read it.
func (a *App) playable(ref string) (string, error) {
	f, err := a.attachment(ref)
	if err != nil {
		return "", err
	}
	if f.Look != "video" && f.Look != "sound" {
		return "", errors.New("that cannot be played")
	}
	a.looking.Lock()
	defer a.looking.Unlock()
	dir := a.playDir()
	os.RemoveAll(dir) // one at a time
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	out, err := os.OpenFile(filepath.Join(dir, "play"+strings.ToLower(filepath.Ext(fileName(f.Name)))), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	if err := errors.Join(f.write(out), out.Close()); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return out.Name(), nil
}

// attach reads files that the user chose. Photos are made smaller, and lose what the
// camera wrote about them.
func (a *App) attach(paths []string) ([]post.File, error) {
	if len(paths) > post.MostFiles {
		return nil, fmt.Errorf("choose up to %d files", post.MostFiles)
	}
	var out []post.File
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return nil, errors.New("the whole path is needed")
		}
		name := filepath.Base(p)
		i, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !i.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a file", name)
		}
		if i.Size() > mostAttached {
			return nil, fmt.Errorf("%s is larger than %d MB", name, mostAttached>>20)
		}
		if i.Size() == 0 {
			return nil, fmt.Errorf("%s is empty", name)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, attachment(name, b))
	}
	return out, nil
}

func attachment(name string, b []byte) post.File {
	kind := http.DetectContentType(b)
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" && !isPicture(kind) {
		kind = t
	}
	if small, ext, ok := tidyPhoto(b); ok {
		b, name = small, strings.TrimSuffix(name, filepath.Ext(name))+ext
		kind = map[string]string{".jpg": "image/jpeg", ".png": "image/png"}[ext]
	} else {
		forgetCamera(b) // as it is too large, or of a rare kind
	}
	forgetPlace(b) // if it is such a video
	return post.File{Name: name, Kind: kind, Data: b}
}

// patient ends a transfer when nothing moves for long, and not when it only takes long.
type patient struct {
	ch link.Channel
	t  *time.Timer
}

func beingPatient(ch link.Channel) *patient {
	return &patient{ch, time.AfterFunc(stillMoves, func() { ch.Close() })}
}

func (p *patient) Read(b []byte) (int, error) {
	n, err := p.ch.Read(b)
	p.t.Reset(stillMoves)
	return n, err
}

func (p *patient) Write(b []byte) (done int, err error) {
	for len(b) > 0 && err == nil {
		var n int
		n, err = p.ch.Write(b[:min(len(b), 32<<10)])
		p.t.Reset(stillMoves)
		done, b = done+n, b[n:]
	}
	return done, err
}

func init() {
	groupRequests["file.look"] = func(a *App, r Request) (any, error) {
		b, err := a.lookAt(r.Key)
		if err != nil {
			return nil, err
		}
		return map[string]string{"picture": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)}, nil
	}
	groupRequests["file.keep"] = func(a *App, r Request) (any, error) {
		p, err := a.keepFile(r.Key)
		return map[string]string{"path": p}, err
	}
	groupRequests["file.play"] = func(a *App, r Request) (any, error) {
		p, err := a.playable(r.Key)
		return map[string]string{"path": p}, err
	}
}
