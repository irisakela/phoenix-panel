package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/config"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
)

func TestBuildCSP(t *testing.T) {
	p := buildCSP([]string{"wss://node.test:8080", "https://node.test:8080", "wss://node.test:8080"}, false)
	for _, want := range []string{
		"default-src 'self'", "script-src 'self';", "object-src 'none'", "frame-ancestors 'none'",
		"connect-src 'self' https://node.test:8080 wss://node.test:8080;",
	} {
		if !strings.Contains(p+";", want) {
			t.Errorf("policy %q lacks %q", p, want)
		}
	}
	if strings.Contains(p, "unsafe-eval") || strings.Contains(p, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("policy allows inline scripts: %q", p)
	}
	if p := buildCSP(nil, true); !strings.Contains(p, "script-src 'self' https://www.google.com https://www.gstatic.com") {
		t.Errorf("reCAPTCHA missing: %q", p)
	}
}

func TestNodeOrigins(t *testing.T) {
	got := nodeOrigins(&models.Node{Scheme: "https", FQDN: "wings.example.com", DaemonListen: 8443})
	if strings.Join(got, " ") != "https://wings.example.com:8443 wss://wings.example.com:8443" {
		t.Fatalf("origins = %v", got)
	}
	if got := nodeOrigins(&models.Node{Scheme: "http", FQDN: "bad host;script-src *", DaemonListen: 1}); got != nil {
		t.Fatalf("unsafe fqdn accepted: %v", got)
	}
}

func TestSecurityHeaders(t *testing.T) {
	db := testdb.Open(t, "csp")
	db.MustExec("INSERT INTO locations (short, created_at, updated_at) VALUES ('x', NOW(), NOW())")
	db.MustExec(`INSERT INTO nodes (uuid, public, name, location_id, fqdn, scheme, memory, memory_overallocate, disk, disk_overallocate,
		upload_size, daemon_token_id, daemon_token, daemonListen, daemonSFTP, daemonBase, created_at, updated_at)
		VALUES (UUID(), 1, 'n', LAST_INSERT_ID(), 'wings.test', 'https', 1, 0, 1, 0, 100, 'id', 'tok', 8443, 2022, '/srv', NOW(), NOW())`)
	s := &Server{cfg: &config.Config{AppURL: "https://panel.test", HSTS: true, CSP: true}, db: db}
	rec := httptest.NewRecorder()
	s.securityHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	h := rec.Header()
	if h.Get("Strict-Transport-Security") == "" {
		t.Error("no HSTS on an https panel")
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "wss://wings.test:8443") || !strings.Contains(csp, "wss://panel.test") {
		t.Errorf("CSP lacks the node or panel websocket: %q", csp)
	}

	s = &Server{cfg: &config.Config{AppURL: "http://panel.test", HSTS: true, CSP: false}}
	rec = httptest.NewRecorder()
	s.securityHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Header().Get("Strict-Transport-Security") != "" || rec.Header().Get("Content-Security-Policy") != "" {
		t.Error("HSTS on http, or CSP while turned off")
	}
}

// Building the full router (with the database, so every feature is on)
// catches middleware added after a route, which chi refuses at start-up.
func TestRoutesWithDatabase(t *testing.T) {
	db := testdb.Open(t, "routes")
	key := "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	s := New(&config.Config{AppName: "Phoenix", AppURL: "http://panel.test", AppKey: key, MetricsToken: "t", CSP: true}, db, testdb.Log())
	h := s.Routes()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer t")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "phoenix_build_info") {
		t.Fatalf("/metrics: %d %s", rec.Code, rec.Body.String())
	}
}
