package sso

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/session"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
	"github.com/sylphiras/phoenix-panel/internal/users"
)

func TestAuthCodeURL(t *testing.T) {
	u, err := url.Parse(Find("google").AuthCodeURL("id", "https://panel.test/cb", "xyz"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "accounts.google.com" || q.Get("client_id") != "id" || q.Get("redirect_uri") != "https://panel.test/cb" ||
		q.Get("state") != "xyz" || q.Get("response_type") != "code" || q.Get("scope") != "openid email profile" {
		t.Errorf("url = %s", u)
	}
}

func TestValidateCallback(t *testing.T) {
	for raw, ok := range map[string]bool{
		"":                                    true,
		"https://panel.test/auth/sso/discord": true,
		"https://panel.test/login/github/cb/": true,
		"http://localhost:8080/oauth/google":  true,
		"/relative/path":                      false,
		"ftp://panel.test/x":                  false,
		"https://panel.test/":                 false,
		"https://panel.test/api/client/x":     false,
		"https://panel.test/cb?x=1":           false,
	} {
		if err := ValidateCallback(raw); (err == nil) != ok {
			t.Errorf("ValidateCallback(%q) = %v", raw, err)
		}
	}
}

// fakeProvider stands in for Discord's OAuth and user endpoints.
type fakeProvider struct {
	*httptest.Server
	user map[string]any
	code string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	f := &fakeProvider{code: "the-code"}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != f.code || r.Form.Get("client_secret") != "secret" || r.Form.Get("grant_type") != "authorization_code" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "access", "token_type": "Bearer"})
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(f.user)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

type env struct {
	db     *sqlx.DB
	panel  *httptest.Server
	client *http.Client
	h      *Handler
	fake   *fakeProvider
	store  *settings.Store
}

func setup(t *testing.T) *env {
	db := testdb.Open(t, "sso")
	key := "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	enc, err := laravel.New(key)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{db: db, fake: newFakeProvider(t), store: settings.New(db)}
	sessions := &session.Store{DB: db, Enc: enc, Cookie: "phoenix_session", Lifetime: time.Hour, SameSite: http.SameSiteLaxMode}
	e.h = &Handler{DB: db, Enc: enc, Settings: e.store, Activity: &activity.Logger{DB: db}, Log: testdb.Log(),
		Override: func(p *Provider) *Provider {
			c := *p
			c.AuthURL, c.TokenURL, c.UserURL = e.fake.URL+"/authorize", e.fake.URL+"/token", e.fake.URL+"/user"
			return &c
		}}
	r := chi.NewRouter()
	r.Use(e.h.Intercept(sessions.Middleware()))
	r.Route("/auth", func(r chi.Router) {
		r.Use(sessions.Middleware())
		e.h.Routes(r)
	})
	e.panel = httptest.NewServer(r)
	t.Cleanup(e.panel.Close)
	e.h.AppURL = e.panel.URL

	ctx := context.Background()
	secret, _ := enc.EncryptString("secret")
	for k, v := range map[string]string{Key("discord", "enabled"): "true", Key("discord", "client_id"): "client", Key("discord", "client_secret"): secret} {
		if err := e.store.Set(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	jar, _ := cookiejar.New(nil)
	e.client = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return e
}

// signIn runs the flow and returns where the panel finally redirects.
func (e *env) signIn(t *testing.T, startPath string) string {
	t.Helper()
	res, err := e.client.Get(e.panel.URL + startPath)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	loc, _ := url.Parse(res.Header.Get("Location"))
	if !strings.HasPrefix(loc.String(), e.fake.URL+"/authorize") {
		return res.Header.Get("Location")
	}
	cb, _ := url.Parse(loc.Query().Get("redirect_uri"))
	q := url.Values{"code": {e.fake.code}, "state": {loc.Query().Get("state")}}
	res, err = e.client.Get(e.panel.URL + cb.Path + "?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return strings.TrimPrefix(res.Header.Get("Location"), e.panel.URL)
}

func (e *env) sessionUser(t *testing.T) *uint32 {
	t.Helper()
	var id *uint32
	_ = e.db.Get(&id, "SELECT user_id FROM sessions ORDER BY last_activity DESC LIMIT 1")
	return id
}

func TestSignInFlow(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	u, _, err := users.Create(ctx, e.db, users.CreateInput{Email: "dana@example.com", Username: "dana", Password: "password123", NameFirst: "Dana", NameLast: "X"})
	if err != nil {
		t.Fatal(err)
	}

	// Unverified email: refused.
	e.fake.user = map[string]any{"id": "111", "username": "dana", "email": "dana@example.com", "verified": false}
	if got := e.signIn(t, "/auth/sso/discord"); got != "/auth/login?sso_error=unverified" {
		t.Fatalf("unverified: redirect = %q", got)
	}

	// Verified email matches: linked and signed in.
	e.fake.user["verified"] = true
	if got := e.signIn(t, "/auth/sso/discord"); got != "/" {
		t.Fatalf("link by email: redirect = %q", got)
	}
	if id := e.sessionUser(t); id == nil || *id != u.ID {
		t.Fatalf("session user = %v, want %d", id, u.ID)
	}
	var n int
	_ = e.db.Get(&n, "SELECT COUNT(*) FROM phoenix_user_sso WHERE user_id = ? AND provider = 'discord' AND provider_user_id = '111'", u.ID)
	if n != 1 {
		t.Fatalf("links = %d", n)
	}

	// A wrong state is rejected.
	jar, _ := cookiejar.New(nil)
	e.client.Jar = jar
	res, _ := e.client.Get(e.panel.URL + "/auth/sso/discord")
	res.Body.Close()
	res, _ = e.client.Get(e.panel.URL + "/auth/sso/discord/callback?code=the-code&state=wrong")
	res.Body.Close()
	if got := res.Header.Get("Location"); !strings.HasSuffix(got, "sso_error=state") {
		t.Fatalf("bad state: redirect = %q", got)
	}

	// Unknown account without registration: refused.
	e.fake.user = map[string]any{"id": "222", "username": "newbie", "email": "new@example.com", "verified": true}
	if got := e.signIn(t, "/auth/sso/discord"); got != "/auth/login?sso_error=no_account" {
		t.Fatalf("no account: redirect = %q", got)
	}

	// With registration on, the account is created.
	if err := e.store.Set(ctx, KeyRegister, "true"); err != nil {
		t.Fatal(err)
	}
	if got := e.signIn(t, "/auth/sso/discord"); got != "/" {
		t.Fatalf("register: redirect = %q", got)
	}
	var username string
	if err := e.db.Get(&username, "SELECT username FROM users WHERE email = 'new@example.com'"); err != nil || username != "newbie" {
		t.Fatalf("registered username = %q, %v", username, err)
	}

	// Admins are never linked by email.
	e.db.MustExec("UPDATE users SET root_admin = 1 WHERE id = ?", u.ID)
	e.db.MustExec("DELETE FROM phoenix_user_sso WHERE user_id = ?", u.ID)
	e.fake.user = map[string]any{"id": "111", "username": "dana", "email": "dana@example.com", "verified": true}
	client := e.client
	jar, _ = cookiejar.New(nil)
	client.Jar = jar
	if got := e.signIn(t, "/auth/sso/discord"); got != "/auth/login?sso_error=not_linked" {
		t.Fatalf("admin: redirect = %q", got)
	}

	// Two-factor accounts go through the checkpoint.
	e.db.MustExec("UPDATE users SET root_admin = 0, use_totp = 1 WHERE id = ?", u.ID)
	if got := e.signIn(t, "/auth/sso/discord"); !strings.HasPrefix(got, "/auth/login?checkpoint=") {
		t.Fatalf("2fa: redirect = %q", got)
	}
}

func TestCustomCallbackPath(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, _, err := users.Create(ctx, e.db, users.CreateInput{Email: "kim@example.com", Username: "kim", Password: "password123", NameFirst: "Kim", NameLast: "Y"}); err != nil {
		t.Fatal(err)
	}
	if err := e.store.Set(ctx, Key("discord", "callback_url"), e.panel.URL+"/oauth/discord/return"); err != nil {
		t.Fatal(err)
	}
	e.fake.user = map[string]any{"id": "333", "username": "kim", "email": "kim@example.com", "verified": true}
	if got := e.signIn(t, "/auth/sso/discord"); got != "/" {
		t.Fatalf("custom callback: redirect = %q", got)
	}
}

func TestDisabledProvider(t *testing.T) {
	e := setup(t)
	if err := e.store.Set(context.Background(), Key("discord", "enabled"), "false"); err != nil {
		t.Fatal(err)
	}
	if got := e.signIn(t, "/auth/sso/discord"); !strings.HasSuffix(got, "/auth/login?sso_error=unavailable") {
		t.Fatalf("disabled: redirect = %q", got)
	}
	if got := e.signIn(t, "/auth/sso/nope"); !strings.HasSuffix(got, "/auth/login?sso_error=unavailable") {
		t.Fatalf("unknown: redirect = %q", got)
	}
}

// With strict cookies the provider's redirect arrives without the session;
// the panel reloads the callback from its own page, which sends it.
func TestStrictCookieBounce(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, _, err := users.Create(ctx, e.db, users.CreateInput{Email: "lee@example.com", Username: "lee", Password: "password123", NameFirst: "Lee", NameLast: "Z"}); err != nil {
		t.Fatal(err)
	}
	e.fake.user = map[string]any{"id": "444", "username": "lee", "email": "lee@example.com", "verified": true}
	res, err := e.client.Get(e.panel.URL + "/auth/sso/discord")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	loc, _ := url.Parse(res.Header.Get("Location"))
	q := url.Values{"code": {e.fake.code}, "state": {loc.Query().Get("state")}}
	cbURL := e.panel.URL + "/auth/sso/discord/callback?" + q.Encode()

	// No cookies: the browser left them off the cross-site redirect.
	bare := &http.Client{CheckRedirect: e.client.CheckRedirect}
	res, err = bare.Get(cbURL)
	if err != nil {
		t.Fatal(err)
	}
	body := new(strings.Builder)
	_, _ = io.Copy(body, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(body.String(), resumeParam+"=1") {
		t.Fatalf("bounce: status %d body %q", res.StatusCode, body)
	}

	// The reload from the panel's page carries the session and signs in.
	res, err = e.client.Get(cbURL + "&" + resumeParam + "=1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := strings.TrimPrefix(res.Header.Get("Location"), e.panel.URL); got != "/" {
		t.Fatalf("resume: redirect = %q", got)
	}

	// A resumed callback that still has no session fails instead of looping.
	res, err = bare.Get(cbURL + "&" + resumeParam + "=1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := res.Header.Get("Location"); !strings.HasSuffix(got, "sso_error=state") {
		t.Fatalf("no session after resume: redirect = %q", got)
	}
}
