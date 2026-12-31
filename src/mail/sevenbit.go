package mail

import (
	"bytes"
	"encoding/base64"
	"mime"
	"mime/quotedprintable"
	"slices"
	"strings"
)

// SevenBit encodes what some servers change on the way: text with other
// characters than ASCII, and very long lines. Changes would break a signature.
// What is signed by other means, and messages in messages, stay as they are.
func SevenBit(message []byte) []byte {
	out, _ := sevenBit(message, 0)
	return out
}

const cte = "Content-Transfer-Encoding"

func safe(b []byte) bool {
	line := 0
	for _, c := range b {
		if line++; c == '\n' {
			line = 0
		}
		if c >= 0x80 || c == 0 || line > 990 {
			return false
		}
	}
	return true
}

func sevenBit(b []byte, depth int) ([]byte, bool) {
	fields, body := SplitHeader(b)
	if safe(body) || depth > 20 {
		return b, false
	}
	value := func(name string) string {
		for _, f := range fields {
			if FieldIs(f, name) {
				_, v, _ := strings.Cut(f, ":")
				return strings.Join(strings.Fields(v), " ")
			}
		}
		return ""
	}
	typ, params, err := mime.ParseMediaType(value("Content-Type"))
	if value("Content-Type") == "" {
		typ, err = "text/plain", nil
	}
	if err != nil {
		return b, false // whoever wrote it knows
	}
	encoding := ""
	switch kind, _, _ := strings.Cut(typ, "/"); {
	case kind == "message" || typ == "multipart/signed" || typ == "multipart/encrypted":
		return b, false
	case kind == "multipart":
		next, changed := parts(body, params["boundary"], depth)
		if !changed {
			return b, false
		}
		if body = next; safe(body) && value(cte) != "" {
			encoding = "7bit"
		}
	default:
		switch strings.ToLower(value(cte)) {
		case "", "7bit", "8bit", "binary":
		default:
			return b, false // it is encoded
		}
		var buf bytes.Buffer
		if kind == "text" && !bytes.Contains(body, []byte{0}) {
			encoding = "quoted-printable"
			w := quotedprintable.NewWriter(&buf)
			w.Write(body)
			w.Close()
		} else {
			encoding = "base64"
			s := base64.StdEncoding.EncodeToString(body)
			for len(s) > 0 {
				n := min(len(s), 76)
				buf.WriteString(s[:n] + "\r\n")
				s = s[n:]
			}
		}
		body = buf.Bytes()
	}
	if encoding != "" {
		i := slices.IndexFunc(fields, func(f string) bool { return FieldIs(f, cte) })
		field := cte + ": " + encoding + "\r\n"
		if i >= 0 {
			fields[i] = field
		} else {
			fields = append(fields, field)
		}
	}
	return JoinHeader(fields, body), true
}

// parts does the same with the parts of a multipart body.
func parts(body []byte, boundary string, depth int) ([]byte, bool) {
	if boundary == "" {
		return body, false
	}
	var out []byte
	changed, inside, begin := false, false, 0
	end := func(at int) { // of a part, or of what is before the first
		piece := body[begin:at]
		if inside {
			// The line end before a boundary belongs to that.
			text := bytes.TrimSuffix(bytes.TrimSuffix(piece, []byte("\n")), []byte("\r"))
			if next, did := sevenBit(text, depth+1); did {
				piece = append(slices.Clone(next), piece[len(text):]...)
				changed = true
			}
		}
		out = append(out, piece...)
	}
	for at := 0; at < len(body); {
		n := bytes.IndexByte(body[at:], '\n') + 1
		if n == 0 {
			n = len(body) - at
		}
		if rest, ok := strings.CutPrefix(strings.TrimRight(string(body[at:at+n]), " \t\r\n"), "--"+boundary); ok && (rest == "" || rest == "--") {
			end(at)
			out = append(out, body[at:at+n]...)
			begin, inside = at+n, rest == ""
			if rest == "--" {
				break
			}
		}
		at += n
	}
	if inside { // the end is missing
		return body, false
	}
	return append(out, body[begin:]...), changed
}
