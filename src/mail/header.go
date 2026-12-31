package mail

import (
	"bytes"
	"strings"
)

// SplitHeader takes a message apart into its header fields, each with its line
// ends, and the body.
func SplitHeader(b []byte) (fields []string, body []byte) {
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n') + 1
		if i == 0 {
			i = len(b)
		}
		line := string(b[:i])
		b = b[i:]
		if strings.TrimRight(line, "\r\n") == "" {
			break
		}
		if n := len(fields); n > 0 && (line[0] == ' ' || line[0] == '\t') {
			fields[n-1] += line
		} else {
			fields = append(fields, line)
		}
	}
	return fields, b
}

// JoinHeader is the reverse of SplitHeader.
func JoinHeader(fields []string, body []byte) []byte {
	return append([]byte(strings.Join(fields, "")+"\r\n"), body...)
}

// FieldIs reports whether a header field has a name.
func FieldIs(field, name string) bool {
	n, _, ok := strings.Cut(field, ":")
	return ok && strings.EqualFold(strings.TrimRight(n, " \t"), name)
}
