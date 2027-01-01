package post

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"personalsync/mail/sign"
)

// Parts in parts in parts must not take all memory.
func TestDeepParts(t *testing.T) {
	w := newWriter(t)
	key, s := w.key, w.s
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nNewsgroups: a.b\r\nSubject: x\r\nDate: %s\r\nMessage-ID: <a@b>\r\nMIME-Version: 1.0\r\n", From("x", s.Person), Date(time.Now()))
	fmt.Fprintf(&b, "%s: %s\r\n", sign.StatementField, s)
	for i := range 30000 {
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=x%dx\r\n\r\n--x%dx\r\n", i, i)
	}
	b.WriteString("Content-Type: text/plain\r\n\r\n" + strings.Repeat("deep\r\n", 3))
	raw, err := sign.SignPost(b.Bytes(), key)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	p, err := Parse(raw)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
	if err == nil && strings.Contains(p.Text, "deep") {
		t.Error("read to the bottom")
	}
}
