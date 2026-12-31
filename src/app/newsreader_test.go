package app

import (
	"fmt"
	"net"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type reader struct {
	t *testing.T
	*textproto.Conn
}

func (d *dev) reader() *reader {
	d.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	ok(d.t, err)
	p := &part{}
	p.ctx = d.ctx
	served := make(chan struct{})
	go func() { defer close(served); d.serveNews(p, ln) }()
	c, err := textproto.Dial("tcp", ln.Addr().String())
	ok(d.t, err)
	d.t.Cleanup(func() { c.Close(); ln.Close() })
	r := &reader{d.t, c}
	r.gets("200")
	return r
}

func (r *reader) gets(code string) string {
	r.t.Helper()
	s, err := r.ReadLine()
	if err != nil || !strings.HasPrefix(s, code) {
		r.t.Fatalf("got %q %v, want %s", s, err, code)
	}
	return s
}

func (r *reader) do(code, format string, args ...any) string {
	r.t.Helper()
	r.PrintfLine(format, args...)
	return r.gets(code)
}

// lines does a command with an answer of several lines.
func (r *reader) lines(code, format string, args ...any) []string {
	r.t.Helper()
	r.do(code, format, args...)
	l, err := r.ReadDotLines()
	ok(r.t, err)
	return l
}

func (r *reader) post(code, text string) string {
	r.t.Helper()
	r.do("340", "POST")
	w := r.DotWriter()
	fmt.Fprint(w, text)
	w.Close()
	return r.gets(code)
}

func (r *reader) login(d *dev) {
	r.t.Helper()
	r.do("381", "AUTHINFO USER me")
	r.do("281", "AUTHINFO PASS %s", d.pass)
}

func TestNewsreader(t *testing.T) {
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	g := anna.create(Request{Name: "Hills", Kind: "public", Text: "Walks\nand more"})
	first := anna.post(g, "Who walks?\n.dot", "")
	ben.sees("Hills")
	ben.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	until(t, "at Ben", func() bool { return ben.reads() != "" })

	r := ben.reader()
	r.do("200", "MODE READER")
	r.do("480", "GROUP %s", g)
	r.do("480", "LIST")
	r.do("480", "POST")
	r.do("482", "AUTHINFO PASS x")
	r.do("381", "AUTHINFO USER me")
	r.do("481", "AUTHINFO PASS wrong")
	if l := r.lines("101", "CAPABILITIES"); !slices.Contains(l, "AUTHINFO USER") {
		t.Error(l)
	}
	r.login(ben)
	if l := r.lines("215", "LIST"); len(l) != 1 || !strings.HasPrefix(l[0], g+" ") || !strings.HasSuffix(l[0], " y") {
		t.Error(l)
	}
	if l := r.lines("215", "LIST NEWSGROUPS *.hills"); len(l) != 1 || l[0] != g+"\tHills: Walks and more" {
		t.Errorf("%q", l)
	}
	if l := r.lines("215", "LIST ACTIVE other.*"); len(l) != 0 {
		t.Error(l)
	}
	if l := r.lines("215", "LIST OVERVIEW.FMT"); len(l) != 7 || l[0] != "Subject:" {
		t.Error(l)
	}
	if l := r.lines("231", "NEWGROUPS 20200101 000000 GMT"); len(l) != 1 {
		t.Error(l)
	}
	if l := r.lines("231", "NEWGROUPS 20990101 000000 GMT"); len(l) != 0 {
		t.Error(l)
	}
	r.do("411", "GROUP nothing")
	var n, low, high int
	fmt.Sscanf(r.do("211", "GROUP %s", g), "211 %d %d %d", &n, &low, &high)
	if n != 1 || low != high || low == 0 {
		t.Error(n, low, high)
	}
	e, _ := ben.news.Get(first)
	id := "<" + e.ID + ">"
	for _, c := range []string{fmt.Sprint(low), fmt.Sprintf("%d-", low), id, ""} {
		l := r.lines("224", "OVER %s", c)
		if len(l) != 1 {
			t.Fatal(c, l)
		}
		f := strings.Split(l[0], "\t")
		want := strconv.Itoa(low)
		if c == id {
			want = "0"
		}
		if len(f) != 8 || f[0] != want || f[1] != "Who walks?" || !strings.HasPrefix(f[2], `"Anna" <`) || f[4] != id {
			t.Errorf("%q", f)
		}
	}
	r.do("423", "OVER 1-2")
	r.do("423", "ARTICLE 1")
	r.do("430", "ARTICLE <no@where>")
	whole := strings.Join(r.lines("220 "+strconv.Itoa(low)+" "+id, "ARTICLE"), "\n")
	if !strings.HasPrefix(whole, "Path: ") || !strings.HasSuffix(strings.TrimSpace(whole), "\n\nWho walks?\n.dot") {
		t.Errorf("%q", whole)
	}
	head, body := r.lines("221", "HEAD %d", low), r.lines("222", "BODY %d", low)
	if strings.Join(head, "\n")+"\n\n"+strings.Join(body, "\n") != whole {
		t.Errorf("%q %q", head, body)
	}
	// The overview has to say what the header does.
	for _, f := range []string{"Subject", "From", "Date", "Message-ID"} {
		a, b := r.lines("225", "HDR %s %d", f, low), r.lines("225", "HDR %s %d-", f, low)
		if len(a) != 1 || len(b) != 1 || a[0] != b[0] {
			t.Errorf("%q %q", a, b)
		}
	}
	if l := r.lines("225", "HDR Newsgroups %d-", low); len(l) != 1 || !strings.HasSuffix(l[0], " "+g) {
		t.Error(l)
	}
	r.do("421", "NEXT")
	r.do("422", "LAST")

	// Posting: nothing of the program's own goes along.
	answer := "From: Ben <ben@secret.example>\nNewsgroups: " + g + "\nSubject: Re: Who walks?\nReferences: " + id +
		"\nMessage-ID: <1@secret.example>\nUser-Agent: Spy\nContent-Type: text/plain; charset=utf-8; format=flowed\n\n.I do, \nén\n"
	r.post("240", answer)
	r.post("240", answer) // sent again
	until(t, "at Anna", func() bool { return anna.reads() == "Anna: Who walks?\n.dot/>Ben: .I do, én" })
	r.do("211 2", "GROUP %s", g)
	r.do("223", "NEXT")
	text := strings.Join(r.lines("220", "ARTICLE"), "\n")
	if strings.Contains(text, "secret") || strings.Contains(text, "Spy") {
		t.Error("gives away too much", text)
	}
	mine := strings.Fields(r.do("223", "STAT"))[2]
	if s := r.post("441", "Newsgroups: other\n\nx\n"); !strings.Contains(s, "no such group") {
		t.Error(s)
	}
	r.post("441", "Newsgroups: "+g+"\nControl: cancel "+id+"\nSubject: cancel\n\nx\n") // it is Anna's
	r.post("240", "Newsgroups: "+g+"\nControl: cancel "+mine+"\nSubject: cancel\n\nx\n")
	until(t, "gone", func() bool { return anna.reads() == "Anna: Who walks?\n.dot" })
	r.do("430", "STAT %s", mine)
	fmt.Sscanf(r.do("211", "GROUP %s", g), "211 %d %d %d", &n, &low, &high)
	if n != 1 || high <= low {
		t.Error("a number was given back", n, low, high)
	}

	// Groups by control messages.
	r.post("240", "Newsgroups: ben.cakes\nSubject: Cakes\nControl: newgroup ben.cakes\n\nx\n")
	l := ben.groupList()
	i := l[slices.IndexFunc(l, func(g GroupInfo) bool { return g.Title == "Cakes" })]
	if !i.Mine || !i.Subscribed {
		t.Errorf("%+v", i)
	}
	r.do("211 0", "GROUP %s", i.ID)
	r.do("420", "ARTICLE")
	r.post("441", "Newsgroups: "+g+"\nSubject: x\nControl: rmgroup "+g+"\n\nx\n")
	r.post("240", "Newsgroups: "+i.ID+"\nSubject: x\nControl: rmgroup "+i.ID+"\n\nx\n")
	r.do("411", "GROUP %s", i.ID)

	ben.call(Request{Do: "person.ignore", ID: anna.me().String(), Yes: true})
	r.do("211 0", "GROUP %s", g)
	r.do("430", "STAT %s", id)
	r.do("205", "QUIT")
}

func TestNewsreaderMarkdown(t *testing.T) {
	anna := somebody(t, "Anna")
	g := anna.create(Request{Name: "Hills", Kind: "public"})
	anna.post(g, "Who **walks**?\n\n- me", "")
	r := anna.reader()
	r.login(anna)
	r.do("211", "GROUP %s", g)
	all := strings.Join(r.lines("220", "ARTICLE"), "\n")
	for _, x := range []string{"Subject: Who walks?\n", "multipart/alternative", "\nWho walks?", "Who **walks**?", "Who <b>walks</b>?"} {
		if !strings.Contains(all, x) {
			t.Errorf("no %q in %s", x, all)
		}
	}
	if head := strings.Join(r.lines("221", "HEAD"), "\n"); !strings.Contains(head, "multipart/alternative") || !strings.HasPrefix(all, head) {
		t.Error("another header", head)
	}
}

func TestNewsreaderTooMuch(t *testing.T) {
	d := newDev(t, "laptop")
	r := d.reader()
	r.SetDeadline(t)
	big := strings.Repeat("x", 64<<10)
	for range 40 {
		if _, err := r.W.WriteString(big); err != nil {
			return
		}
	}
	if s, err := r.ReadLine(); err == nil {
		t.Error("still there", s)
	}
}

func (r *reader) SetDeadline(t *testing.T) {
	stop := time.AfterFunc(20*time.Second, func() { r.Close() })
	t.Cleanup(func() { stop.Stop() })
}

func TestReadInNewsreader(t *testing.T) {
	defer func(d time.Duration) { readPause = d }(readPause)
	readPause = 200 * time.Millisecond
	anna, ben := somebody(t, "Anna"), somebody(t, "Ben")
	befriended(t, anna, ben)
	g := anna.create(Request{Name: "Hills", Kind: "public"})
	for i := range 6 {
		anna.post(g, fmt.Sprint("Walk ", i), "")
	}
	ben.sees("Hills")
	ben.call(Request{Do: "group.subscribe", ID: g, Yes: true})
	left := func() int {
		n := 0
		for _, e := range ben.news.Entries(g) {
			if !ben.mineOf(g).hasRead(e) {
				n++
			}
		}
		return n
	}
	until(t, "at Ben", func() bool { return left() == 6 })
	r := ben.reader()
	r.login(ben)
	r.do("211 6", "GROUP %s", g)
	settled := func() {
		until(t, "counted", func() bool {
			ben.mu.Lock()
			defer ben.mu.Unlock()
			return ben.doing["opened posts"] == nil
		})
	}
	// Lists and headers do not count, nor does fetching everything at once.
	r.lines("224", "OVER 1-")
	r.lines("221", "HEAD")
	r.lines("225", "HDR Newsgroups 1-")
	settled()
	if left() != 6 {
		t.Error("a header counts")
	}
	for _, e := range ben.news.Entries(g) {
		r.lines("220", "ARTICLE <%s>", e.ID)
	}
	settled()
	if left() != 6 {
		t.Error("storing counts", left())
	}
	r.lines("222", "BODY")
	settled()
	e := ben.news.Entries(g)[0]
	if left() != 5 || !ben.mineOf(g).hasRead(e) {
		t.Error("opening does not count", left())
	}
}
