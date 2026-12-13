package admin

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/config"
)

func TestUpdateRequests(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the in-panel updater uses systemd and only runs on Linux")
	}
	t.Setenv("PHOENIX_UPDATE_CHECK", "false")
	base := t.TempDir()
	h := &Handler{Cfg: &config.Config{UpdateDir: base}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	call := func(f api.HandlerFunc, method, body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/updates", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		api.Wrap(h.Log, f)(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// Not set up by the installer: refused.
	if code, _ := call(h.requestUpdate, http.MethodPost, `{}`); code == http.StatusAccepted {
		t.Fatal("update accepted without the updater")
	}
	_ = os.MkdirAll(filepath.Join(base, "update-request"), 0o770)
	_ = os.MkdirAll(filepath.Join(base, "update-status"), 0o750)
	_ = os.WriteFile(filepath.Join(base, "update-status", "enabled"), nil, 0o644)

	if code, _ := call(h.requestUpdate, http.MethodPost, `{"version":"1.2.3; reboot"}`); code == http.StatusAccepted {
		t.Fatal("a bad version was accepted")
	}
	if code, _ := call(h.requestUpdate, http.MethodPost, `{"version":"v1.2.0"}`); code != http.StatusAccepted {
		t.Fatalf("request: %d", code)
	}
	b, _ := os.ReadFile(filepath.Join(base, "update-request", "request"))
	if string(b) != "v1.2.0\n" {
		t.Fatalf("request file = %q", b)
	}
	_, out := call(h.updateStatus, http.MethodGet, "")
	data := out["data"].(map[string]any)
	if data["supported"] != true || data["pending"] != true {
		t.Fatalf("status = %v", data)
	}

	// While the updater reports a run, a second request is refused.
	_ = os.WriteFile(filepath.Join(base, "update-status", "status.json"),
		[]byte(`{"state":"running","version":"v1.2.0","started_at":"`+nowRFC3339()+`","finished_at":"","exit_code":null}`), 0o640)
	_ = os.WriteFile(filepath.Join(base, "update-status", "log"), []byte("\x1b[32m==>\x1b[0m Downloading Phoenix\n"), 0o640)
	if code, _ := call(h.requestUpdate, http.MethodPost, `{}`); code == http.StatusAccepted {
		t.Fatal("a second update was accepted while one runs")
	}
	_, out = call(h.updateStatus, http.MethodGet, "")
	data = out["data"].(map[string]any)
	if data["log"] != "==> Downloading Phoenix\n" || data["status"].(map[string]any)["state"] != "running" {
		t.Fatalf("status = %v", data)
	}
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }
