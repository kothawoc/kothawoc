package post

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message"
)

const (
	// MostText is the length of the longest text, in bytes.
	MostText = 256 << 10
	// MostFiles is how many can be in one post.
	MostFiles = 20
	// MostParts is how many posts one file can take.
	MostParts = 400

	partField = "PersonalSync-Part"
	longName  = 60    // letters
	mostHead  = 12000 // bytes, for all in front of a post
	fileHead  = 1500  // in front of a file
	perLine   = 57    // bytes of a file in a line of 76 letters
)

// File is a picture, a video, or anything else that goes with a post. One that is
// too large for a post is split: each part is in a post of its own, which answers
// the one that the file belongs to, as people do in groups for such files.
type File struct {
	Name string
	Kind string // such as image/jpeg
	Size int64  // of the whole file
	// Part counts from 1, if this is in a post of its own. Sum is then the SHA-256
	// of the whole file.
	Part, Parts int
	Sum         string
	Data        []byte
}

// Follows says whether the post only brings a file for an earlier one, the last
// of its References.
func (p Post) Follows() bool { return len(p.Files) > 0 && p.Files[0].Part > 0 }

// Light is the post without what takes much space.
func (p Post) Light() Post {
	p.hash, p.Raw = p.Hash(), nil
	files := make([]File, len(p.Files))
	for i, f := range p.Files {
		f.Data = nil
		files[i] = f
	}
	if len(files) == 0 {
		files = nil
	}
	p.Files = files
	return p
}

// FileName is a name that is safe to show, and not too long.
func FileName(s string) string {
	s = line(s[strings.LastIndexAny(s, `/\`)+1:])
	ext := path.Ext(s)
	if utf8.RuneCountInString(ext) > 10 || ext == s {
		ext = ""
	}
	base := []rune(strings.TrimSuffix(s, ext))
	if most := longName - utf8.RuneCountInString(ext); len(base) > most {
		base = base[:most]
	}
	if len(base) == 0 {
		base = []rune("file")
	}
	return string(base) + ext
}

// fileKind is a media type that can be written in a header.
func fileKind(s string) string {
	t, _, err := mime.ParseMediaType(s)
	if err != nil || len(t) > 100 || !strings.Contains(t, "/") || strings.HasPrefix(t, "multipart/") || strings.HasPrefix(t, "message/") {
		return "application/octet-stream"
	}
	return t
}

// write adds the fields and the content.
func (f File) write(b *bytes.Buffer) {
	name := FileName(f.Name)
	field := func(name, value string) {
		fmt.Fprintf(b, "%s: %s\r\n", name, strings.ReplaceAll(value, "; ", ";\r\n "))
	}
	field("Content-Type", mime.FormatMediaType(fileKind(f.Kind), map[string]string{"name": name}))
	field("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	field("Content-Transfer-Encoding", "base64")
	if f.Part > 0 {
		field(partField, fmt.Sprintf("%d/%d %d %s", f.Part, f.Parts, f.Size, f.Sum))
	}
	b.WriteString("\r\n")
	b.Grow(encoded(len(f.Data)))
	for d := f.Data; len(d) > 0; {
		n := min(len(d), perLine)
		b.Write(base64.StdEncoding.AppendEncode(b.AvailableBuffer(), d[:n]))
		b.WriteString("\r\n")
		d = d[n:]
	}
}

// encoded is how long the content becomes.
func encoded(n int) int { return (n/perLine + 1) * (perLine/3*4 + 2) }

// readFile takes a file out of a post. ok is false if it is none.
func readFile(x *message.Entity) (f File, ok bool) {
	kind, params, _ := x.Header.ContentType()
	how, disposition, _ := x.Header.ContentDisposition()
	name := disposition["filename"]
	if name == "" {
		name = params["name"]
	}
	if name == "" && !strings.EqualFold(how, "attachment") && (kind == "" || strings.HasPrefix(kind, "text/")) || strings.HasPrefix(kind, "multipart/") {
		return f, false
	}
	b, err := io.ReadAll(io.LimitReader(x.Body, Most))
	if err != nil {
		return f, false
	}
	f = File{Name: FileName(name), Kind: fileKind(kind), Size: int64(len(b)), Data: b}
	var p File
	if n, _ := fmt.Sscanf(x.Header.Get(partField), "%d/%d %d %64s", &p.Part, &p.Parts, &p.Size, &p.Sum); n == 4 {
		sum, err := hex.DecodeString(p.Sum)
		if err == nil && len(sum) == sha256.Size && p.Part >= 1 && p.Part <= p.Parts && p.Parts <= MostParts && p.Size >= f.Size {
			f.Part, f.Parts, f.Size, f.Sum = p.Part, p.Parts, p.Size, strings.ToLower(p.Sum)
		}
	}
	return f, true
}

// ReadFile takes a file out of what another program wrote.
func ReadFile(x *message.Entity) (File, bool) {
	x.Header.Del(partField)
	return readFile(x)
}

// Spread returns a post with as many of its files as fit into one of most bytes,
// and the posts for the others. Those need the first one's ID in their References.
func Spread(p Post, most int) (first Post, more []Post, err error) {
	files := p.Files
	p.Files = nil
	if len(files) == 0 {
		return p, nil, nil
	}
	if len(files) > MostFiles {
		return p, nil, fmt.Errorf("more than %d files", MostFiles)
	}
	each := (min(most, Most) - mostHead - fileHead) / (perLine/3*4 + 2) * perLine
	if each < 1000 {
		return p, nil, errors.New("only text is allowed there")
	}
	var q bytes.Buffer
	w := quotedprintable.NewWriter(&q)
	io.WriteString(w, p.Text)
	w.Close()
	left := min(most, Most) - mostHead - q.Len() - len(p.Card)*3
	for _, f := range files {
		f.Name, f.Size, f.Part, f.Parts, f.Sum = FileName(f.Name), int64(len(f.Data)), 0, 0, ""
		if need := fileHead + encoded(len(f.Data)); need <= left {
			left -= need
			p.Files = append(p.Files, f)
			continue
		}
		f.Parts = (len(f.Data) + each - 1) / each
		if f.Parts > MostParts {
			return p, nil, fmt.Errorf("%s is too large", f.Name)
		}
		sum := sha256.Sum256(f.Data)
		f.Sum = hex.EncodeToString(sum[:])
		for d := f.Data; len(d) > 0; {
			n := min(len(d), each)
			f.Part++
			f.Data, d = d[:n:n], d[n:]
			more = append(more, Post{Group: p.Group, Name: p.Name, Subject: fmt.Sprintf("%s (%d/%d)", f.Name, f.Part, f.Parts), Files: []File{f}})
		}
	}
	return p, more, nil
}
