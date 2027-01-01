package link

import (
	"encoding/json"
	"errors"
	"io"
)

// Messages reads JSON values that follow each other, each up to a size. Without that, the
// other side could fill the memory with one that never ends.
type Messages struct {
	dec  *json.Decoder
	in   limited
	most int64
}

type limited struct {
	r    io.Reader
	left int64
}

var errLarge = errors.New("the message is too large")

func (l *limited) Read(b []byte) (int, error) {
	if l.left <= 0 {
		return 0, errLarge
	}
	n, err := l.r.Read(b[:min(int64(len(b)), l.left)])
	l.left -= int64(n)
	return n, err
}

// NewMessages reads from r.
func NewMessages(r io.Reader, most int64) *Messages {
	m := &Messages{in: limited{r: r}, most: most}
	m.dec = json.NewDecoder(&m.in)
	return m
}

func (m *Messages) Decode(v any) error {
	m.in.left = m.most // what was read ahead does not count
	return m.dec.Decode(v)
}
