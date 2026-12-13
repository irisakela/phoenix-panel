package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
)

func TestSharedRateLimits(t *testing.T) {
	db := testdb.Open(t, "ratelimit")
	api.Limits = &api.DBLimits{DB: db}
	t.Cleanup(func() { api.Limits = nil })

	// Two limiters with the same name stand for two Phoenix instances.
	newLimiter := func() http.Handler {
		l := &api.RateLimiter{Name: "test", Limit: 3, Period: time.Minute, Key: func(*http.Request) string { return "k" }}
		return l.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	}
	a, b := newLimiter(), newLimiter()
	codes := []int{}
	for _, h := range []http.Handler{a, b, a, b, a} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		codes = append(codes, rec.Code)
		if rec.Code == http.StatusTooManyRequests && rec.Header().Get("Retry-After") == "" {
			t.Error("no Retry-After on a limited request")
		}
	}
	want := []int{204, 204, 204, 429, 429}
	for i := range want {
		if codes[i] != want[i] {
			t.Fatalf("codes = %v, want %v", codes, want)
		}
	}
	var hits int
	if err := db.Get(&hits, "SELECT hits FROM phoenix_rate_limits WHERE `key` = 'rl:test:k'"); err != nil || hits != 4 {
		t.Fatalf("stored hits = %d, %v (capped at limit+1)", hits, err)
	}

	// Login attempts survive a "restart" (a new Attempts value).
	first := &api.Attempts{Name: "login", Max: 2, Decay: time.Minute}
	first.Hit("dana|1.2.3.4")
	first.Hit("dana|1.2.3.4")
	again := &api.Attempts{Name: "login", Max: 2, Decay: time.Minute}
	if locked, secs := again.TooMany("dana|1.2.3.4"); !locked || secs < 50 {
		t.Fatalf("after restart: locked=%v secs=%d", locked, secs)
	}
	again.Clear("dana|1.2.3.4")
	if locked, _ := first.TooMany("dana|1.2.3.4"); locked {
		t.Fatal("Clear did not reach the shared store")
	}

	// An expired window starts again from one.
	db.MustExec("UPDATE phoenix_rate_limits SET reset_at = NOW(6) - INTERVAL 1 SECOND")
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusNoContent || rec.Header().Get("X-RateLimit-Remaining") != "2" {
		t.Fatalf("after expiry: %d remaining %s", rec.Code, rec.Header().Get("X-RateLimit-Remaining"))
	}

	// Without the table, limits fall back to memory instead of failing.
	db.MustExec("DROP TABLE phoenix_rate_limits")
	rec = httptest.NewRecorder()
	a.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("without the table: %d", rec.Code)
	}
}
