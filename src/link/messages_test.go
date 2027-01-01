package link_test

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"personalsync/link"
)

type endless struct{ n int }

func (e *endless) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 'x'
	}
	e.n += len(b)
	return len(b), nil
}

func TestMessages(t *testing.T) {
	var all strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&all, "{\"n\":%d,\"s\":%q}\n", i, strings.Repeat("y", i%900))
	}
	e := &endless{}
	in := link.NewMessages(io.MultiReader(strings.NewReader(all.String()), strings.NewReader(`{"s":"`), e), 1000)
	var m struct {
		N int
		S string
	}
	for i := range 5000 {
		if err := in.Decode(&m); err != nil || m.N != i || len(m.S) != i%900 {
			t.Fatal(i, err, m.N)
		}
	}
	if err := in.Decode(&m); err == nil || e.n > 5000 {
		t.Error(err, e.n)
	}
}
