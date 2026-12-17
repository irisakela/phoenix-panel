package drive

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// memFS is an in-memory FS for tests.
type memFS struct {
	mu    sync.Mutex
	files map[string]*memFile
}

type memFile struct {
	dir  bool
	data []byte
	mod  time.Time
}

func newMemFS() *memFS {
	return &memFS{files: map[string]*memFile{"/": {dir: true, mod: time.Now()}}}
}

func (m *memFS) info(p string, f *memFile) FileInfo {
	return FileInfo{Name: path.Base(p), Size: int64(len(f.data)), Dir: f.dir, Modified: f.mod, Created: f.mod, Mime: "text/plain"}
}

func (m *memFS) Stat(_ context.Context, p string) (*FileInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.files[p]
	if !ok {
		return nil, ErrNotExist
	}
	fi := m.info(p, f)
	return &fi, nil
}

func (m *memFS) List(_ context.Context, dir string) ([]FileInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f, ok := m.files[dir]; !ok || !f.dir {
		return nil, ErrNotExist
	}
	var out []FileInfo
	for p, f := range m.files {
		if p != "/" && path.Dir(p) == dir {
			out = append(out, m.info(p, f))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *memFS) Read(_ context.Context, p string) (io.ReadCloser, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.files[p]
	if !ok || f.dir {
		return nil, 0, ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(f.data)), int64(len(f.data)), nil
}

func (m *memFS) Write(_ context.Context, p string, body io.Reader, size int64) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return io.ErrUnexpectedEOF
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[p] = &memFile{data: data, mod: time.Now()}
	return nil
}

func (m *memFS) Mkdir(_ context.Context, p string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[p] = &memFile{dir: true, mod: time.Now()}
	return nil
}

func (m *memFS) Remove(_ context.Context, p string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.files {
		if k == p || strings.HasPrefix(k, p+"/") {
			delete(m.files, k)
		}
	}
	return nil
}

func (m *memFS) Rename(_ context.Context, from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, f := range m.files {
		if k == from || strings.HasPrefix(k, from+"/") {
			delete(m.files, k)
			m.files[to+strings.TrimPrefix(k, from)] = f
		}
	}
	return nil
}

type logged struct {
	event string
	props []Prop
}

type rig struct {
	fs        *memFS
	perms     []string
	logs      []logged
	srv       *httptest.Server
	maxUpload int64
}

const prefix = "/dav/abcd1234"

func newRig(t *testing.T, perms ...string) *rig {
	t.Helper()
	rg := &rig{fs: newMemFS(), perms: perms}
	h := &Handler{}
	rg.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.Serve(w, r, prefix, &Session{
			FS:        rg.fs,
			Can:       func(p string) bool { return rg.perms == nil || slices.Contains(rg.perms, p) },
			Log:       func(e string, props ...Prop) { rg.logs = append(rg.logs, logged{e, props}) },
			MaxUpload: rg.maxUpload,
		})
	}))
	t.Cleanup(rg.srv.Close)
	return rg
}

func (rg *rig) do(t *testing.T, method, p string, body string, headers ...string) (*http.Response, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, rg.srv.URL+prefix+p, rd)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func want(t *testing.T, resp *http.Response, status int, body string) {
	t.Helper()
	if resp.StatusCode != status {
		t.Fatalf("%s %s: status %d, want %d: %s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, status, body)
	}
}

type multistatus struct {
	Responses []struct {
		Href     string `xml:"href"`
		Propstat []struct {
			Prop struct {
				Inner string `xml:",innerxml"`
			} `xml:"prop"`
			Status string `xml:"status"`
		} `xml:"propstat"`
	} `xml:"response"`
}

func parseMS(t *testing.T, body string) multistatus {
	t.Helper()
	var ms multistatus
	if err := xml.Unmarshal([]byte(body), &ms); err != nil {
		t.Fatalf("bad multistatus: %v\n%s", err, body)
	}
	return ms
}

func TestPropfind(t *testing.T) {
	rg := newRig(t)
	rg.fs.files["/server.properties"] = &memFile{data: []byte("motd=hi"), mod: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	rg.fs.files["/plugins"] = &memFile{dir: true, mod: time.Now()}
	rg.fs.files["/plugins/a b&c.jar"] = &memFile{data: []byte("x"), mod: time.Now()}

	resp, body := rg.do(t, "PROPFIND", "/", "", "Depth", "1")
	want(t, resp, http.StatusMultiStatus, body)
	ms := parseMS(t, body)
	var hrefs []string
	for _, r := range ms.Responses {
		hrefs = append(hrefs, r.Href)
	}
	if !slices.Equal(hrefs, []string{prefix + "/", prefix + "/plugins/", prefix + "/server.properties"}) {
		t.Fatalf("hrefs = %v", hrefs)
	}
	if !strings.Contains(body, "<D:getcontentlength>7</D:getcontentlength>") || !strings.Contains(body, "Fri, 02 Jan 2026 03:04:05 GMT") {
		t.Fatalf("missing file props: %s", body)
	}

	// Names are escaped in hrefs.
	resp, body = rg.do(t, "PROPFIND", "/plugins", "", "Depth", "1")
	want(t, resp, http.StatusMultiStatus, body)
	if !strings.Contains(body, prefix+"/plugins/a%20b&amp;c.jar") {
		t.Fatalf("escaped href missing: %s", body)
	}

	// Named properties: known ones are 200, unknown ones 404.
	resp, body = rg.do(t, "PROPFIND", "/server.properties", `<?xml version="1.0"?><D:propfind xmlns:D="DAV:" xmlns:Z="urn:x"><D:prop><D:getcontentlength/><Z:color/><D:quota-available-bytes/></D:prop></D:propfind>`, "Depth", "0")
	want(t, resp, http.StatusMultiStatus, body)
	ms = parseMS(t, body)
	if len(ms.Responses) != 1 || len(ms.Responses[0].Propstat) != 2 || !strings.Contains(ms.Responses[0].Propstat[1].Status, "404") ||
		!strings.Contains(ms.Responses[0].Propstat[1].Prop.Inner, `xmlns:x="urn:x"`) {
		t.Fatalf("propstat = %+v", ms)
	}

	resp, body = rg.do(t, "PROPFIND", "/missing", "", "Depth", "0")
	want(t, resp, http.StatusNotFound, body)
}

func TestPutGetRangeAndLog(t *testing.T) {
	rg := newRig(t)
	resp, body := rg.do(t, http.MethodPut, "/hello.txt", "hello world")
	want(t, resp, http.StatusCreated, body)
	resp, body = rg.do(t, http.MethodPut, "/hello.txt", "hello there world")
	want(t, resp, http.StatusNoContent, body)
	resp, body = rg.do(t, http.MethodGet, "/hello.txt", "")
	want(t, resp, http.StatusOK, body)
	if body != "hello there world" {
		t.Fatalf("body = %q", body)
	}
	resp, body = rg.do(t, http.MethodGet, "/hello.txt", "", "Range", "bytes=6-10")
	want(t, resp, http.StatusPartialContent, body)
	if body != "there" || resp.Header.Get("Content-Range") != "bytes 6-10/17" {
		t.Fatalf("range = %q %q", body, resp.Header.Get("Content-Range"))
	}
	resp, body = rg.do(t, http.MethodGet, "/hello.txt", "", "Range", "bytes=-5")
	want(t, resp, http.StatusPartialContent, body)
	if body != "world" {
		t.Fatalf("suffix range = %q", body)
	}
	resp, body = rg.do(t, http.MethodGet, "/hello.txt", "", "Range", "bytes=99-")
	want(t, resp, http.StatusRequestedRangeNotSatisfiable, body)

	// A parent that does not exist is a conflict.
	resp, body = rg.do(t, http.MethodPut, "/nope/x.txt", "x")
	want(t, resp, http.StatusConflict, body)

	if len(rg.logs) != 2 || rg.logs[0].event != "server:file.write" || rg.logs[0].props[0].Value != "/hello.txt" {
		t.Fatalf("logs = %+v", rg.logs)
	}
}

func TestChunkedPut(t *testing.T) {
	rg := newRig(t)
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("chunk one, "))
		_, _ = pw.Write([]byte("chunk two"))
		pw.Close()
	}()
	req, _ := http.NewRequest(http.MethodPut, rg.srv.URL+prefix+"/chunked.txt", pr)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || string(rg.fs.files["/chunked.txt"].data) != "chunk one, chunk two" {
		t.Fatalf("status %d, data %q", resp.StatusCode, rg.fs.files["/chunked.txt"].data)
	}
}

// Uploads larger than the server's disk are refused, and one without a
// length stops being read (and spooled on the panel's disk) at the limit.
func TestPutLimit(t *testing.T) {
	rg := newRig(t)
	rg.maxUpload = 16
	resp, body := rg.do(t, http.MethodPut, "/big.txt", strings.Repeat("x", 17))
	want(t, resp, http.StatusRequestEntityTooLarge, body)
	resp, body = rg.do(t, http.MethodPut, "/small.txt", strings.Repeat("x", 16))
	want(t, resp, http.StatusCreated, body)

	pr, pw := io.Pipe()
	go func() {
		for i := 0; i < 64; i++ {
			if _, err := pw.Write([]byte("0123456789")); err != nil {
				return
			}
		}
		pw.Close()
	}()
	req, _ := http.NewRequest(http.MethodPut, rg.srv.URL+prefix+"/chunked.txt", pr)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("chunked upload over the limit: status %d", res.StatusCode)
	}
	if _, ok := rg.fs.files["/big.txt"]; ok {
		t.Error("the oversized file was written")
	}
	if _, ok := rg.fs.files["/chunked.txt"]; ok {
		t.Error("the oversized chunked file was written")
	}
}

func TestMkcolMoveCopyDelete(t *testing.T) {
	rg := newRig(t)
	resp, body := rg.do(t, "MKCOL", "/world", "")
	want(t, resp, http.StatusCreated, body)
	resp, body = rg.do(t, "MKCOL", "/world", "")
	want(t, resp, http.StatusMethodNotAllowed, body)
	resp, body = rg.do(t, "MKCOL", "/a/b", "")
	want(t, resp, http.StatusConflict, body)
	rg.do(t, http.MethodPut, "/world/level.dat", "data")

	dest := rg.srv.URL + prefix + "/world2"
	resp, body = rg.do(t, "COPY", "/world", "", "Destination", dest)
	want(t, resp, http.StatusCreated, body)
	if string(rg.fs.files["/world2/level.dat"].data) != "data" {
		t.Fatal("copy did not copy contents")
	}
	resp, body = rg.do(t, "MOVE", "/world2", "", "Destination", rg.srv.URL+prefix+"/world", "Overwrite", "F")
	want(t, resp, http.StatusPreconditionFailed, body)
	resp, body = rg.do(t, "MOVE", "/world2", "", "Destination", rg.srv.URL+prefix+"/backup%20world")
	want(t, resp, http.StatusCreated, body)
	if _, ok := rg.fs.files["/backup world/level.dat"]; !ok {
		t.Fatalf("move failed: %v", rg.fs.files)
	}
	resp, body = rg.do(t, "MOVE", "/world", "", "Destination", rg.srv.URL+prefix+"/world/inner")
	want(t, resp, http.StatusConflict, body)
	resp, body = rg.do(t, "MOVE", "/world", "", "Destination", "http://elsewhere/dav/other/x")
	want(t, resp, http.StatusBadGateway, body)
	resp, body = rg.do(t, http.MethodDelete, "/backup world", "")
	want(t, resp, http.StatusNoContent, body)
	if _, ok := rg.fs.files["/backup world/level.dat"]; ok {
		t.Fatal("delete left files behind")
	}
	resp, body = rg.do(t, http.MethodDelete, "/", "")
	want(t, resp, http.StatusForbidden, body)

	var events []string
	for _, l := range rg.logs {
		events = append(events, l.event)
	}
	wantEvents := []string{"server:file.create-directory", "server:file.write", "server:file.copy", "server:file.rename", "server:file.delete"}
	if !slices.Equal(events, wantEvents) {
		t.Fatalf("events = %v", events)
	}
}

func TestPermissions(t *testing.T) {
	// A subuser who can list but not read contents or change anything.
	rg := newRig(t, PermRead)
	rg.fs.files["/secret.txt"] = &memFile{data: []byte("s"), mod: time.Now()}
	resp, body := rg.do(t, "PROPFIND", "/", "", "Depth", "1")
	want(t, resp, http.StatusMultiStatus, body)
	resp, body = rg.do(t, http.MethodGet, "/secret.txt", "")
	want(t, resp, http.StatusForbidden, body)
	resp, body = rg.do(t, http.MethodPut, "/new.txt", "x")
	want(t, resp, http.StatusForbidden, body)
	resp, body = rg.do(t, "MKCOL", "/dir", "")
	want(t, resp, http.StatusForbidden, body)
	resp, body = rg.do(t, http.MethodDelete, "/secret.txt", "")
	want(t, resp, http.StatusForbidden, body)
	resp, body = rg.do(t, "MOVE", "/secret.txt", "", "Destination", rg.srv.URL+prefix+"/x.txt")
	want(t, resp, http.StatusForbidden, body)

	// Overwriting by MOVE also needs the delete permission.
	rg.perms = []string{PermRead, PermUpdate}
	rg.fs.files["/x.txt"] = &memFile{data: []byte("x"), mod: time.Now()}
	resp, body = rg.do(t, "MOVE", "/secret.txt", "", "Destination", rg.srv.URL+prefix+"/x.txt")
	want(t, resp, http.StatusForbidden, body)

	// Nothing is listed without file.read.
	rg.perms = []string{}
	resp, body = rg.do(t, "PROPFIND", "/", "", "Depth", "1")
	want(t, resp, http.StatusForbidden, body)
	if len(rg.logs) != 0 {
		t.Fatalf("refused requests were logged: %+v", rg.logs)
	}
}

func TestLocks(t *testing.T) {
	rg := newRig(t)
	lockBody := `<?xml version="1.0"?><D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner><D:href>me</D:href></D:owner></D:lockinfo>`
	resp, body := rg.do(t, "LOCK", "/new.txt", lockBody, "Timeout", "Second-600")
	want(t, resp, http.StatusCreated, body)
	token := strings.Trim(resp.Header.Get("Lock-Token"), "<>")
	if !strings.HasPrefix(token, "opaquelocktoken:") || !strings.Contains(body, "Second-600") || !strings.Contains(body, "<D:href>me</D:href>") {
		t.Fatalf("lock = %q %s", token, body)
	}
	if _, ok := rg.fs.files["/new.txt"]; !ok {
		t.Fatal("LOCK on a new name did not create the file")
	}
	resp, body = rg.do(t, "PROPFIND", "/new.txt", "", "Depth", "0")
	if !strings.Contains(body, token) {
		t.Fatalf("lockdiscovery missing token: %s", body)
	}
	resp, body = rg.do(t, "LOCK", "/new.txt", "", "If", "(<"+token+">)", "Timeout", "Second-60")
	want(t, resp, http.StatusOK, body)
	// Others cannot change a locked file; the lock holder can.
	resp, body = rg.do(t, http.MethodPut, "/new.txt", "other")
	want(t, resp, http.StatusLocked, body)
	resp, body = rg.do(t, http.MethodDelete, "/", "")
	want(t, resp, http.StatusForbidden, body)
	resp, body = rg.do(t, http.MethodPut, "/new.txt", "mine", "If", "(<"+token+">)")
	want(t, resp, http.StatusNoContent, body)
	resp, body = rg.do(t, "LOCK", "/new.txt", lockBody)
	want(t, resp, http.StatusLocked, body)
	resp, body = rg.do(t, "UNLOCK", "/new.txt", "", "Lock-Token", "<"+token+">")
	want(t, resp, http.StatusNoContent, body)
	resp, body = rg.do(t, "LOCK", "/new.txt", "", "If", "(<"+token+">)")
	want(t, resp, http.StatusPreconditionFailed, body)
	// Bodies that are not XML are refused.
	resp, body = rg.do(t, "LOCK", "/new.txt", "<D:lockinfo")
	want(t, resp, http.StatusBadRequest, body)
	if sanitizeOwner("<a>x</a><b>") != "" || sanitizeOwner("<a>x</a>") != "<a>x</a>" {
		t.Fatal("sanitizeOwner")
	}
}

func TestByteRange(t *testing.T) {
	cases := []struct {
		h             string
		start, length int64
		partial       bool
	}{
		{"", 0, 10, false},
		{"bytes=0-0", 0, 1, true},
		{"bytes=5-", 5, 5, true},
		{"bytes=5-100", 5, 5, true},
		{"bytes=-3", 7, 3, true},
		{"bytes=1-2,4-5", 0, 10, false},
		{"bytes=10-", -1, 0, true},
		{"items=1-2", 0, 10, false},
	}
	for _, c := range cases {
		s, l, p := byteRange(c.h, 10)
		if s != c.start || l != c.length || p != c.partial {
			t.Errorf("byteRange(%q) = %d %d %v, want %d %d %v", c.h, s, l, p, c.start, c.length, c.partial)
		}
	}
}

// TestLitmus runs the litmus WebDAV test suite when it is installed and
// PHOENIX_LITMUS is set.
func TestLitmus(t *testing.T) {
	if os.Getenv("PHOENIX_LITMUS") == "" {
		t.Skip("PHOENIX_LITMUS not set")
	}
	rg := newRig(t)
	rg.fs.files["/litmus"] = &memFile{dir: true, mod: time.Now()}
	// litmus creates and checks its own "litmus" collection.
	delete(rg.fs.files, "/litmus")
	cmd := exec.Command("litmus", rg.srv.URL+prefix+"/")
	// Dead properties are not stored (Wings has nowhere to keep them), so
	// the "props" suite is left out.
	cmd.Env = append(os.Environ(), "TESTS=basic copymove locks http")
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
