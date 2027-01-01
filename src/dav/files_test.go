package dav

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"personalsync/disk"
)

func TestFiles(t *testing.T) {
	for name, open := range map[string]disk.Opener{"plain": disk.Plain, "sealed": disk.Sealed{Key: bytes.Repeat([]byte{3}, 32)}.Open} {
		t.Run(name, func(t *testing.T) { testFiles(t, open) })
	}
}

func testFiles(t *testing.T, open disk.Opener) {
	d, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.MkdirAll(".sync/tmp")
	d.MkdirAll("secrets/mail")
	disk.Put(d, "secrets/mail", "secrets/mail/x", []byte("password"))
	srv := httptest.NewServer((&Server{Folder: d}).Handler("secret"))
	defer srv.Close()
	do := func(method, path, body string, headers ...string) (int, string, http.Header) {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		r.SetBasicAuth(User, "secret")
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], strings.ReplaceAll(headers[i+1], "URL", srv.URL))
		}
		a, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Body.Close()
		b, _ := io.ReadAll(a.Body)
		return a.StatusCode, string(b), a.Header
	}
	want := func(code int, method, path, body string, headers ...string) string {
		t.Helper()
		got, b, _ := do(method, path, body, headers...)
		if got != code {
			t.Errorf("%s %s: %d %s, want %d", method, path, got, b, code)
		}
		return b
	}
	big := strings.Repeat("0123456789abcdef", 1<<20) // more than calendars may have
	want(201, "MKCOL", "/files/my%20folder", "")
	want(405, "MKCOL", "/files/my%20folder", "")
	want(409, "MKCOL", "/files/no/such", "")
	want(201, "PUT", "/files/my%20folder/%C3%A4.txt", "one")
	want(201, "PUT", "/files/my%20folder/big", big)
	want(404, "PUT", "/files/no/such", "x") // no folder
	if b := want(200, "GET", "/files/my%20folder/big", ""); b != big {
		t.Error("another content")
	}
	if b := want(206, "GET", "/files/my%20folder/big", "", "Range", "bytes=70000-70003"); b != big[70000:70004] {
		t.Errorf("got %q", b)
	}
	want(201, "PUT", "/files/my%20folder/%C3%A4.txt", "two")
	if b := want(200, "GET", "/files/my%20folder/%C3%A4.txt", ""); b != "two" {
		t.Errorf("got %q", b)
	}
	list := want(207, "PROPFIND", "/files/my%20folder/", "", "Depth", "1")
	if !strings.Contains(list, "%C3%A4.txt") || !strings.Contains(list, "<D:getcontentlength>16777216<") {
		t.Error(list)
	}
	want(201, "MOVE", "/files/my%20folder", "", "Destination", "URL/files/other")
	want(201, "COPY", "/files/other/%C3%A4.txt", "", "Destination", "URL/files/copy")
	if b := want(200, "GET", "/files/copy", ""); b != "two" {
		t.Errorf("got %q", b)
	}
	if list := want(207, "PROPFIND", "/files/", "", "Depth", "1"); strings.Contains(list, "secrets") || strings.Contains(list, ".sync") {
		t.Error("shows what is not the user's: ", list)
	}
	for _, p := range []string{"/files/secrets/mail/x", "/files/other/../secrets/mail/x", "/files/%2e%2e/secrets/mail/x", "/files//secrets/mail/x", "/files/.sync/tmp"} {
		if code, b, _ := do("GET", p, ""); code == 200 || strings.Contains(b, "password") {
			t.Errorf("%s: %d %q", p, code, b)
		}
	}
	// What is there is not deleted for something that cannot take its place.
	want(404, "MOVE", "/files/no-such", "", "Destination", "URL/files/copy", "Overwrite", "T")
	want(403, "MOVE", "/files/copy", "", "Destination", "URL/files/copy/", "Overwrite", "T")
	want(200, "GET", "/files/copy", "")
	want(403, "MOVE", "/files/other/big", "", "Destination", "URL/files/other", "Overwrite", "T")
	want(403, "COPY", "/files/other", "", "Destination", "URL/files/other/big")
	want(200, "GET", "/files/other/big", "")
	want(204, "DELETE", "/files/other", "")
	want(404, "GET", "/files/other/big", "")
	if code, _, _ := do("DELETE", "/files/", ""); code < 400 {
		t.Error("deleted everything")
	}

	// An upload that is cut off leaves the old content.
	c, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := http.NewRequest("PUT", srv.URL+"/files/copy", nil)
	r.SetBasicAuth(User, "secret")
	io.WriteString(c, "PUT /files/copy HTTP/1.1\r\nHost: x\r\nAuthorization: "+r.Header.Get("Authorization")+"\r\nContent-Length: 1000\r\n\r\nhalf")
	time.Sleep(100 * time.Millisecond)
	c.Close()
	time.Sleep(200 * time.Millisecond)
	if b := want(200, "GET", "/files/copy", ""); b != "two" {
		t.Errorf("got %q", b)
	}
	if l, err := d.ReadDir(".sync/tmp"); err != nil || len(l) != 0 {
		t.Error("temporary files stay", l, err)
	}
	if d.Real("copy") == filepath.Join(d.Path(), "copy") { // not encrypted
		os.Symlink("/etc/hostname", filepath.Join(d.Path(), "link"))
		if code, _, _ := do("GET", "/files/link", ""); code == 200 {
			t.Error("followed a link")
		}
	}
}
