package app

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"personalsync/nntp"
	"personalsync/post"
)

// photo is w by h, red on its left side, with what a camera writes into it.
func photo(t *testing.T, w, h int, orientation byte) []byte {
	p := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{0, 0, 255, 255}
			if x < w/2 {
				c = color.RGBA{255, 0, 0, 255}
			}
			p.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	ok(t, jpeg.Encode(&b, p, nil))
	exif := append([]byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00"), orientation, 0, 0, 0, 0, 0, 0)
	exif = append(exif, "GPS 52.1 N"...)
	head := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(len(exif)+2))
	return append(append(head, exif...), b.Bytes()[2:]...)
}

func TestTidyPhoto(t *testing.T) {
	// Where red is afterwards.
	for o, red := range map[byte]image.Point{1: {10, 30}, 2: {90, 30}, 3: {90, 30}, 6: {30, 10}, 8: {30, 90}} {
		b, ext, yes := tidyPhoto(photo(t, 100, 60, o))
		if !yes || ext != ".jpg" || bytes.Contains(b, []byte("GPS")) || bytes.Contains(b, []byte("Exif")) {
			t.Fatal(o, yes, ext)
		}
		p, err := jpeg.Decode(bytes.NewReader(b))
		ok(t, err)
		if r, _, b, _ := p.At(red.X, red.Y).RGBA(); r < 50000 || b > 15000 {
			t.Error("not upright", o, p.Bounds())
		}
	}
	b, _, _ := tidyPhoto(photo(t, 5000, 3000, 6))
	if c, err := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil || c.Width != 1536 || c.Height != 2560 {
		t.Error(c.Width, c.Height, err)
	}
	var w bytes.Buffer
	see := image.NewNRGBA(image.Rect(0, 0, 9, 9))
	see.Set(3, 3, color.NRGBA{1, 2, 3, 100})
	ok(t, png.Encode(&w, see))
	b, ext, _ := tidyPhoto(w.Bytes())
	if p, err := png.Decode(bytes.NewReader(b)); err != nil || ext != ".png" || p.At(3, 3) != see.At(3, 3) {
		t.Error("a PNG changed", err)
	}
	for _, bad := range []string{"", "GIF89a", "\xff\xd8\xff\xe1\xff\xff"} {
		if _, _, yes := tidyPhoto([]byte(bad)); yes {
			t.Errorf("%q", bad)
		}
	}
}

func atom(kind, content string) string {
	return string(binary.BigEndian.AppendUint32(nil, uint32(len(content)+8))) + kind + content
}

func TestForgetPlace(t *testing.T) {
	place := atom("udta", atom("\xa9xyz", "+52.1+005.2/"))
	film := atom("ftyp", "isom0000") + atom("moov", atom("mvhd", "x")+atom("trak", atom("tkhd", "y")+place)+place+atom("meta", "+52.1")) + atom("mdat", "udta+picture")
	b := []byte(film)
	ok(t, forgetPlace(b))
	if len(b) != len(film) || bytes.Contains(b, []byte("52.1")) || !bytes.Contains(b, []byte("mdat"+"udta+picture")) || !bytes.Contains(b, []byte("tkhdy")) {
		t.Errorf("%q", b)
	}
	for _, bad := range []string{"", "ftyp", film[:40], strings.Replace(film, "trak", "moov", 1)} {
		x := []byte(bad)
		forgetPlace(x)
	}
}

func (d *dev) file(name string, b []byte) string {
	d.t.Helper()
	p := filepath.Join(d.t.TempDir(), name)
	ok(d.t, os.WriteFile(p, b, 0o600))
	return p
}

func noise(n int) []byte {
	r, b := rand.NewChaCha8([32]byte{1}), make([]byte, n)
	r.Read(b)
	return b
}

func (d *dev) kept(f FileInfo) []byte {
	d.t.Helper()
	p := d.call(Request{Do: "file.keep", Key: f.Ref}).(map[string]string)["path"]
	b, err := os.ReadFile(p)
	ok(d.t, err)
	return b
}

func TestFilesInGroup(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	g := anna.create(Request{Name: "Photos", Kind: "private", List: []string{ben.me().String()}, Larger: 200_000})
	ben.sees("Photos")
	ben.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	film := append([]byte(atom("ftyp", "isom0000")), noise(700_000)...)
	paths := []string{anna.file("sea.jpg", photo(t, 300, 200, 1)), anna.file("film.mp4", film)}
	key := anna.call(Request{Do: "group.post", ID: g, Text: "The *sea*", Files: paths}).(map[string]string)["id"]
	var l []FileInfo
	until(t, "all parts are there", func() bool {
		f := ben.feed()
		if len(f) != 1 || f[0].Answers != 0 || f[0].Text != "The *sea*" {
			return false
		}
		l = f[0].Files
		return len(l) == 2 && l[1].Have == l[1].Parts
	})
	if l[0].Look != "picture" || l[0].Parts != 1 || l[1].Look != "video" || l[1].Parts < 4 || l[1].Name != "film.mp4" || l[1].Size != int64(len(film)) {
		t.Fatalf("%+v", l)
	}
	if u := ben.groupInfoOf(g).Unread; u != 1 {
		t.Error("parts count as unread:", u)
	}
	if !bytes.Equal(ben.kept(l[1]), film) {
		t.Error("the film changed")
	}
	if s := ben.call(Request{Do: "file.look", Key: l[0].Ref}).(map[string]string)["picture"]; !strings.HasPrefix(s, "data:image/jpeg;base64,") {
		t.Error(s[:30])
	} else if b, _ := base64.StdEncoding.DecodeString(s[23:]); len(b) < 500 {
		t.Error("no picture")
	}
	p := ben.call(Request{Do: "file.play", Key: l[1].Ref}).(map[string]string)["path"]
	if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, film) || filepath.Ext(p) != ".mp4" {
		t.Error(p, err)
	}
	// Only a file, as an answer.
	ben.call(Request{Do: "group.post", ID: g, Key: key, Files: paths[:1]})
	until(t, "the answer", func() bool { f := anna.feed(); return f[0].Answers == 1 })
	if x, _ := anna.thread(g, key); len(x) != 2 || len(x[1].Files) != 1 || x[1].Text != "" {
		t.Errorf("%+v", x)
	}
	// A newsreader sends one too.
	ok(t, anna.postFromProgram(nntp.Message{Group: g, Subject: "Mine", Text: "x", Files: nil}))
	anna.call(Request{Do: "group.delete", ID: g, Key: key})
	until(t, "gone, with all its parts", func() bool {
		for _, e := range ben.news.Entries(g) {
			if e.Follows {
				return false
			}
		}
		return !strings.Contains(ben.reads(), "sea")
	})
	for _, bad := range []string{"", "g/x/0", l[0].Ref, "t/x/y/0", "g/" + key + "/-1"} {
		if _, err := ben.Call(Request{Do: "file.keep", Key: bad}); err == nil {
			t.Error("took", bad)
		}
	}
	small := anna.create(Request{Name: "Text", Kind: "public", Larger: 10_000})
	if _, err := anna.Call(Request{Do: "group.post", ID: small, Text: "x", Files: paths[:1]}); err == nil {
		t.Error("a file where only text is allowed")
	}
}

func TestFilesInTalk(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	film := append([]byte(atom("ftyp", "isom0000")), noise(40_000_000)...) // more than one post
	text := noise(5000)
	anna.call(Request{Do: "talk.say", ID: ben.me().String(), Text: "look", Files: []string{anna.file("big.mp4", film), anna.file("a.bin", text)}})
	_, err := anna.Call(Request{Do: "talk.say", ID: ben.me().String(), Text: "and read"})
	ok(t, err)
	var l []TalkMessage
	until(t, "arrived", func() bool {
		l = ben.messages(anna.me())
		return len(l) == 2 && len(l[0].Files) == 2 && l[0].Files[1].Have == 2
	})
	until(t, "known to have arrived", func() bool { m := anna.messages(ben.me()); return m[0].Arrived && m[1].Arrived })
	if f := l[0].Files; f[0].Name != "a.bin" || !bytes.Equal(ben.kept(f[0]), text) || !bytes.Equal(ben.kept(f[1]), film) {
		t.Errorf("%+v", f)
	}
	if n, _ := ben.talkState(anna.me()); n != 2 {
		t.Error("unread", n)
	}
	anna.call(Request{Do: "talk.delete", ID: ben.me().String(), Key: l[0].Key})
	until(t, "deleted with its files", func() bool {
		return len(ben.messages(anna.me())) == 1 && len(ben.conversation(anna.me()).follow) == 0
	})
}

// Two files with the same content are both there.
func TestSameFileTwice(t *testing.T) {
	var follow []follower
	for _, name := range []string{"a.jpg", "b.jpg"} {
		for i := range 2 {
			follow = append(follow, follower{file: post.File{Name: name, Sum: "ab", Part: i + 1, Parts: 2}, load: func() (post.File, error) { return post.File{}, nil }})
		}
	}
	if l := gather("x", nil, nil, follow); len(l) != 2 || l[1].Name != "b.jpg" || l[1].Have != 2 {
		t.Errorf("%+v", l)
	}
}

// A photo that is too large to be made smaller says nothing about the place either.
func TestForgetCamera(t *testing.T) {
	b := photo(t, 100, 60, 6)
	// 20000 points wide and high, as far as the header says.
	i := bytes.Index(b, []byte{0xff, 0xc0})
	copy(b[i+5:], []byte{0x4e, 0x20, 0x4e, 0x20})
	f := attachment("a.jpg", bytes.Clone(b))
	if bytes.Contains(f.Data, []byte("GPS")) {
		t.Error("the place is still in it")
	}
	if len(f.Data) != len(b) || orientation(f.Data) != 6 || f.Name != "a.jpg" {
		t.Error("it was spoilt", len(f.Data), orientation(f.Data))
	}
}
