package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/testdb"
)

func TestEndpointNeedsToken(t *testing.T) {
	off := &Metrics{}
	rec := httptest.NewRecorder()
	off.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("without a token configured: %d", rec.Code)
	}
	m := &Metrics{Token: "s3cret"}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	m.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", rec.Code)
	}
}

func TestRequestAndPanelMetrics(t *testing.T) {
	db := testdb.Open(t, "metrics")
	db.MustExec("INSERT INTO users (uuid, username, email, password, root_admin, use_totp) VALUES ('u1', 'a', 'a@x.test', 'x', 1, 0), ('u2', 'b', 'b@x.test', 'x', 0, 0)")
	m := &Metrics{DB: db, Token: "s3cret"}
	h := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/client/missing" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	for _, p := range []string{"/api/client/servers", "/api/client/missing", "/auth/login"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/metrics", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	m.ServeHTTP(rec, req)
	body := rec.Body.String()
	for _, want := range []string{
		`phoenix_http_requests_total{area="client_api",method="GET",code="2xx"} 1`,
		`phoenix_http_requests_total{area="client_api",method="GET",code="4xx"} 1`,
		`phoenix_http_request_duration_seconds_count{area="auth"} 1`,
		`phoenix_users{role="admin"} 1`,
		`phoenix_users{role="user"} 1`,
		"# TYPE phoenix_node_up gauge",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
	if got := labels("name", "a \"quoted\"\nname"); got != `{name="a \"quoted\"\nname"}` {
		t.Errorf("labels = %s", got)
	}
}
