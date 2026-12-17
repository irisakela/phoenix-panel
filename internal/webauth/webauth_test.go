package webauth

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/session"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
	"github.com/sylphiras/phoenix-panel/internal/users"
)

// A password reset signs out every browser that was signed in to the
// account, so it locks out whoever got in with the old password.
func TestPasswordResetSignsOutOtherSessions(t *testing.T) {
	db := testdb.Open(t, "webauth")
	ctx := context.Background()
	key := "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	enc, err := laravel.New(key)
	if err != nil {
		t.Fatal(err)
	}
	users.AppKey = key
	sessions := &session.Store{DB: db, Enc: enc, Cookie: "phoenix_session", Lifetime: time.Hour, SameSite: http.SameSiteLaxMode}
	h := &Handler{DB: db, Enc: enc, Settings: settings.New(db), Activity: &activity.Logger{DB: db}, Sessions: sessions,
		Log: testdb.Log(), Index: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })}
	r := chi.NewRouter()
	r.Route("/auth", func(r chi.Router) {
		r.Use(sessions.Middleware())
		h.Routes(r)
	})
	srv := httptest.NewServer(r)
	defer srv.Close()
	h.AppURL = srv.URL

	u, _, err := users.Create(ctx, db, users.CreateInput{Email: "alice@example.com", Username: "alice", Password: "old-password", NameFirst: "A", NameLast: "B"})
	if err != nil {
		t.Fatal(err)
	}
	// Someone else's browser, signed in to the account.
	db.MustExec("INSERT INTO sessions (id, user_id, ip_address, user_agent, payload, last_activity) VALUES (?, ?, '203.0.113.9', 'x', '', ?)",
		strings.Repeat("a", 40), u.ID, time.Now().Unix())
	tok, err := users.CreateResetToken(ctx, db, u.Email)
	if err != nil {
		t.Fatal(err)
	}

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	res, err := c.Get(srv.URL + "/auth/password/reset/" + tok)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	base, _ := url.Parse(srv.URL)
	xsrf := ""
	for _, ck := range jar.Cookies(base) {
		if ck.Name == "XSRF-TOKEN" {
			xsrf = ck.Value
		}
	}
	form := url.Values{"token": {tok}, "email": {u.Email}, "password": {"new-password"}, "password_confirmation": {"new-password"}}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/password/reset", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-XSRF-TOKEN", xsrf)
	res, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("reset answered %d", res.StatusCode)
	}
	var other int
	if err := db.Get(&other, "SELECT COUNT(*) FROM sessions WHERE id = ?", strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	if other != 0 {
		t.Error("the other browser's session survived the password reset")
	}
	// The browser that reset the password is signed in.
	var mine int
	if err := db.Get(&mine, "SELECT COUNT(*) FROM sessions WHERE user_id = ?", u.ID); err != nil {
		t.Fatal(err)
	}
	if mine != 1 {
		t.Errorf("signed-in sessions after the reset = %d, want 1", mine)
	}
}
