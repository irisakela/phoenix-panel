package extensions

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

type memSettings map[string]string

func (m memSettings) Raw(_ context.Context, k string) (string, bool) { v, ok := m[k]; return v, ok }
func (m memSettings) Set(_ context.Context, k, v string) error {
	m["settings::"+k] = v
	return nil
}
func (m memSettings) DeletePrefix(_ context.Context, p string) error {
	for k := range m {
		if strings.HasPrefix(k, "settings::"+p) {
			delete(m, k)
		}
	}
	return nil
}

const manifest = `info:
  name: Hello
  identifier: hello
  version: 1.0.0
web:
  script: index.js
  css: web/style.css
settings:
  - key: greeting
    label: Greeting
    default: Hi
    public: true
  - key: secret
  - key: size
    type: number
    default: 3
  - key: mode
    type: select
    options: [a, b]
`

func pack(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseManifest(t *testing.T) {
	m, err := ParseManifest([]byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.Web.CSS != "style.css" || m.Settings[1].Type != TypeString || m.Settings[2].Default != float64(3) || m.Settings[3].Default != "a" {
		t.Fatalf("unexpected manifest %+v", m)
	}
	for _, bad := range []string{
		"info: {name: x, identifier: X, version: 1}",
		"info: {name: x, identifier: ok, version: 1}\nweb: {script: ../evil.js}",
		"info: {name: x, identifier: ok, version: 1}\nweb: {script: index.ts}",
		"info: {name: x, identifier: ok, version: 1}\nsettings: [{key: a, type: color}]",
		"info: {name: x, identifier: ok, version: 1}\nsettings: [{key: a}, {key: a}]",
	} {
		if _, err := ParseManifest([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestInstallSettingsAndRemove(t *testing.T) {
	st := memSettings{}
	reg := &Registry{Dir: filepath.Join(t.TempDir(), "extensions"), Settings: st}
	if err := reg.Load(); err != nil {
		t.Fatal(err)
	}
	pkg := pack(t, map[string]string{
		"hello/extension.yml":  manifest,
		"hello/web/index.js":   "export default () => ({})",
		"hello/web/style.css":  "body{}",
		"hello/private/notes":  "not served",
		"hello/web/sub/a.json": "{}",
	})
	if _, err := reg.Install(bytes.NewReader(pkg), int64(len(pkg))); err != nil {
		t.Fatal(err)
	}
	e := reg.Get("hello")
	if e == nil || !reg.Enabled(context.Background(), "hello") {
		t.Fatal("extension not installed and enabled")
	}

	ctx := context.Background()
	if err := reg.SaveValues(ctx, e, map[string]any{"greeting": "Yo", "size": json.Number("7")}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SaveValues(ctx, e, map[string]any{"mode": "c"}); err == nil {
		t.Fatal("accepted a value outside the options")
	}
	if err := reg.SaveValues(ctx, e, map[string]any{"nope": "x"}); err == nil {
		t.Fatal("accepted an unknown key")
	}
	pub := reg.Values(ctx, e, true)
	if len(pub) != 1 || pub["greeting"] != "Yo" {
		t.Fatalf("public values %v", pub)
	}
	if all := reg.Values(ctx, e, false); all["size"] != float64(7) || all["mode"] != "a" {
		t.Fatalf("values %v", all)
	}

	h := &Handler{Registry: reg}
	r := chi.NewRouter()
	r.Get("/extensions/{identifier}/*", h.Assets)
	r.Get("/list", h.List)
	for path, want := range map[string]int{
		"/extensions/hello/index.js":               http.StatusOK,
		"/extensions/hello/sub/a.json":             http.StatusOK,
		"/extensions/hello/../hello/extension.yml": http.StatusNotFound,
		"/extensions/hello/%2e%2e/extension.yml":   http.StatusNotFound,
		"/extensions/hello/%2e%2e/private/notes":   http.StatusNotFound,
		"/extensions/other/index.js":               http.StatusNotFound,
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("%s: got %d, want %d", path, rec.Code, want)
		}
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/list", nil))
	if !strings.Contains(rec.Body.String(), `"/extensions/hello/index.js?v=1.0.0-`) || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("list: %s", rec.Body.String())
	}

	if err := reg.SetEnabled(ctx, "hello", false); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/extensions/hello/index.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled extension served: %d", rec.Code)
	}

	// An update keeps settings and the enabled state.
	if _, err := reg.Install(bytes.NewReader(pkg), int64(len(pkg))); err != nil {
		t.Fatal(err)
	}
	if reg.Enabled(ctx, "hello") || reg.Values(ctx, reg.Get("hello"), false)["greeting"] != "Yo" {
		t.Fatal("update lost state")
	}

	if err := reg.Remove(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	if reg.Get("hello") != nil || len(st) != 0 {
		t.Fatalf("remove left %v", st)
	}
	if _, err := os.Stat(filepath.Join(reg.Dir, "hello")); !os.IsNotExist(err) {
		t.Fatal("folder not removed")
	}
}

func TestInstallRejectsBadArchives(t *testing.T) {
	reg := &Registry{Dir: t.TempDir(), Settings: memSettings{}}
	for name, files := range map[string]map[string]string{
		"no manifest":    {"web/index.js": ""},
		"two manifests":  {"a/extension.yml": manifest, "b/extension.yml": manifest},
		"missing script": {"extension.yml": manifest, "web/style.css": ""},
		"zip slip":       {"extension.yml": manifest, "web/index.js": "", "web/style.css": "", "../../evil": "x"},
	} {
		pkg := pack(t, files)
		if _, err := reg.Install(bytes.NewReader(pkg), int64(len(pkg))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(reg.Dir), "evil")); !os.IsNotExist(err) {
		t.Fatal("zip slip wrote outside the folder")
	}
	entries, _ := os.ReadDir(reg.Dir)
	if len(entries) != 0 {
		t.Fatalf("left files behind: %v", entries)
	}
}

func TestBrokenFolderIsReported(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "wrongname", "web"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "wrongname", ManifestFile), []byte("info: {name: x, identifier: other, version: 1}"), 0o644)
	reg := &Registry{Dir: dir, Settings: memSettings{}}
	if err := reg.Load(); err != nil {
		t.Fatal(err)
	}
	exts, broken := reg.List()
	if len(exts) != 0 || len(broken) != 1 || broken[0].Folder != "wrongname" {
		t.Fatalf("got %v %v", exts, broken)
	}
}

const networkManifest = `info:
  name: Stats
  identifier: stats
  version: 1.0.0
web:
  script: index.js
permissions:
  network: [https://API.example.com/, wss://live.example.com:8443, https://api.example.com]
`

func TestNetworkPermissionsNeedApproval(t *testing.T) {
	for _, bad := range []string{"http://x.test", "https://x.test/path", "https://*.x.test", "javascript:alert(1)", "https://x.test 'unsafe-inline'"} {
		if _, err := ParseManifest([]byte(strings.Replace(networkManifest, "https://api.example.com]", bad+"]", 1))); err == nil {
			t.Errorf("origin %q was accepted", bad)
		}
	}
	m, err := ParseManifest([]byte(networkManifest))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.Permissions.Network, " "); got != "https://api.example.com wss://live.example.com:8443" {
		t.Fatalf("network = %q", got)
	}

	ctx := context.Background()
	st := memSettings{}
	reg := &Registry{Dir: t.TempDir(), Settings: st}
	pkg := pack(t, map[string]string{"extension.yml": networkManifest, "web/index.js": "export default () => ({})"})
	prev, err := Inspect(bytes.NewReader(pkg), int64(len(pkg)))
	if err != nil || prev.Info.Identifier != "stats" || len(prev.Permissions.Network) != 2 {
		t.Fatalf("inspect = %+v, %v", prev, err)
	}
	if reg.Get("stats") != nil {
		t.Fatal("inspect installed the extension")
	}
	if _, err := reg.Install(bytes.NewReader(pkg), int64(len(pkg))); err != nil {
		t.Fatal(err)
	}
	e := reg.Get("stats")
	if !reg.NeedsApproval(ctx, e) || reg.Enabled(ctx, "stats") || len(reg.NetworkOrigins(ctx)) != 0 {
		t.Fatal("an unapproved extension runs")
	}
	if err := reg.Approve(ctx, e); err != nil {
		t.Fatal(err)
	}
	if !reg.Enabled(ctx, "stats") || len(reg.NetworkOrigins(ctx)) != 2 {
		t.Fatal("the approved extension does not run")
	}

	// An update that asks for a new origin waits for approval again.
	more := strings.Replace(networkManifest, "1.0.0", "1.1.0", 1)
	more = strings.Replace(more, "https://api.example.com]", "https://api.example.com, https://evil.example.net]", 1)
	pkg = pack(t, map[string]string{"extension.yml": more, "web/index.js": "export default () => ({})"})
	if _, err := reg.Install(bytes.NewReader(pkg), int64(len(pkg))); err != nil {
		t.Fatal(err)
	}
	if reg.Enabled(ctx, "stats") || !reg.SwitchedOn(ctx, "stats") {
		t.Fatal("an update with new permissions runs without approval")
	}
}
