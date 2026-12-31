package mail

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
)

// leaves decodes a message like a mail program does.
func leaves(t *testing.T, b []byte) (out []string) {
	t.Helper()
	e, err := message.Read(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	err = e.Walk(func(_ []int, e *message.Entity, err error) error {
		if err != nil {
			return err
		}
		typ, _, _ := e.Header.ContentType()
		if e.MultipartReader() == nil {
			c, err := io.ReadAll(e.Body)
			if err != nil {
				return err
			}
			out = append(out, typ+": "+string(c))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSevenBit(t *testing.T) {
	long := strings.Repeat("word ", 300)
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	for name, m := range map[string]string{
		"plain":     "Subject: x\nContent-Type: text/plain; charset=utf-8\nContent-Transfer-Encoding: 8bit\n\nGrüße = ok \n.\nFrom me\n",
		"no header": "Subject: x\n\n" + long + "\n",
		"mixed": "Content-Type: multipart/mixed; boundary=\"a b\"\nContent-Transfer-Encoding: 8bit\n\npreamble\n--a b\nContent-Type: multipart/alternative; boundary=in\n\n" +
			"--in\nContent-Type: text/plain; charset=utf-8\n\nhé\n--in\nContent-Type: text/html; charset=utf-8\n\n<p>hé " + long + "</p>\n\n--in--\n\n--a b\n" +
			"Content-Type: application/octet-stream\nContent-Transfer-Encoding: binary\n\n\x01\xff\xfe\n--a b\nContent-Type: image/png\nContent-Transfer-Encoding: base64\n\nAAEC\n--a b--\nafter\n",
	} {
		m = crlf(m)
		got := SevenBit([]byte(m))
		if !safe(got) {
			t.Errorf("%s: not safe:\n%s", name, got)
		}
		a, b := leaves(t, []byte(m)), leaves(t, got)
		if strings.Join(a, "\x00") != strings.Join(b, "\x00") {
			t.Errorf("%s: was\n%q\nis\n%q\n%s", name, a, b, got)
		}
		if again := SevenBit(got); string(again) != string(got) {
			t.Errorf("%s: changed again", name)
		}
	}
	for name, m := range map[string]string{
		"nothing to do": "Subject: é\n\nhello\n",
		"encoded":       "Content-Transfer-Encoding: base64\n\n" + strings.Repeat("A", 1200) + "\n",
		"signed":        "Content-Type: multipart/signed; boundary=a\n\n--a\n\nhé\n--a\n\nx\n--a--\n",
		"message":       "Content-Type: message/rfc822\n\nSubject: x\n\nhé\n",
		"cut off":       "Content-Type: multipart/mixed; boundary=a\n\n--a\n\nhé\n",
	} {
		m = crlf(m)
		if got := SevenBit([]byte(m)); string(got) != m {
			t.Errorf("%s: changed to\n%s", name, got)
		}
	}
}

func FuzzSevenBit(f *testing.F) {
	f.Add([]byte("Content-Type: multipart/mixed; boundary=a\r\n\r\n--a\r\n\r\nh\xc3\xa9\r\n--a--\r\n"))
	f.Add([]byte("\r\nh\xc3\xa9"))
	f.Fuzz(func(t *testing.T, b []byte) {
		once := SevenBit(b)
		if twice := SevenBit(once); !bytes.Equal(once, twice) {
			t.Errorf("%q\n%q\n%q", b, once, twice)
		}
	})
}
