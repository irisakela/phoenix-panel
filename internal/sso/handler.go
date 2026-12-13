package sso

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/crypto/hash"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/demo"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/session"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/users"
)

// Setting keys. Per-provider keys are "phoenix:sso:<provider>:<name>".
const (
	KeyLinkByEmail = "phoenix:sso:link_by_email"
	KeyRegister    = "phoenix:sso:register"
)

// Key returns a per-provider setting key.
func Key(provider, name string) string { return "phoenix:sso:" + provider + ":" + name }

func init() {
	settings.RegisterDefaults(map[string]string{
		KeyLinkByEmail: "true",
		KeyRegister:    "false",
	})
}

// Handler serves the SSO sign-in routes.
type Handler struct {
	DB       *sqlx.DB
	Enc      *laravel.Encrypter
	Settings *settings.Store
	Activity *activity.Logger
	Log      *slog.Logger
	AppURL   string
	// HTTPClient talks to the providers.
	HTTPClient *http.Client
	// Override replaces provider endpoints in tests.
	Override func(p *Provider) *Provider
}

// Config is a provider's settings.
type Config struct {
	Enabled  bool
	ClientID string
	Secret   string
	Callback string
}

func (h *Handler) provider(id string) *Provider {
	p := Find(id)
	if p != nil && h.Override != nil {
		p = h.Override(p)
	}
	return p
}

// DefaultCallback is the callback URL used when none is configured.
func DefaultCallback(appURL, provider string) string {
	return strings.TrimRight(appURL, "/") + "/auth/sso/" + provider + "/callback"
}

// Config reads a provider's settings; the secret is decrypted.
func (h *Handler) Config(ctx context.Context, provider string) Config {
	c := Config{
		Enabled:  h.Settings.Bool(ctx, Key(provider, "enabled")),
		ClientID: h.Settings.Get(ctx, Key(provider, "client_id")),
		Callback: h.Settings.Get(ctx, Key(provider, "callback_url")),
	}
	if raw := h.Settings.Get(ctx, Key(provider, "client_secret")); raw != "" && h.Enc != nil {
		if s, err := h.Enc.DecryptString(raw); err == nil {
			c.Secret = s
		}
	}
	if c.Callback == "" {
		c.Callback = DefaultCallback(h.AppURL, provider)
	}
	c.Enabled = c.Enabled && c.ClientID != "" && c.Secret != ""
	return c
}

// Enabled lists the providers that can be used to sign in.
func (h *Handler) Enabled(ctx context.Context) []*Provider {
	var out []*Provider
	for _, p := range Providers {
		if h.Config(ctx, p.ID).Enabled {
			out = append(out, p)
		}
	}
	return out
}

// ValidateCallback checks an admin-entered callback URL. Paths under /api/
// and the site root cannot be used, because the panel needs them.
func ValidateCallback(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be a full http or https URL")
	}
	p := strings.TrimRight(u.Path, "/")
	if p == "" || p == "/api" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/assets/") {
		return errors.New("cannot use the site root, /api or /assets")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("cannot contain a query string")
	}
	return nil
}

func cleanPath(p string) string {
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	return p
}

// callbackFor returns the provider whose callback path is path.
func (h *Handler) callbackFor(ctx context.Context, path string) *Provider {
	path = cleanPath(path)
	for _, p := range Providers {
		c := h.Config(ctx, p.ID)
		if !c.Enabled {
			continue
		}
		if u, err := url.Parse(c.Callback); err == nil && cleanPath(u.Path) == path {
			return h.provider(p.ID)
		}
	}
	return nil
}

// Intercept serves provider callbacks wherever they are configured. It
// must run before routing so a custom callback path works anywhere.
// withSession applies the session middleware.
func (h *Handler) Intercept(withSession func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") {
				if p := h.callbackFor(r.Context(), r.URL.Path); p != nil {
					withSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.callback(w, r, p) })).ServeHTTP(w, r)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Routes registers GET /sso/{provider} on the /auth router, which already
// has the session middleware.
func (h *Handler) Routes(r chi.Router) {
	r.Get("/sso/{provider}", h.start)
}

// state is kept in the session between the redirect and the callback.
type state struct {
	Value    string    `json:"value"`
	Provider string    `json:"provider"`
	Link     bool      `json:"link"`
	UserID   uint32    `json:"user_id"`
	Expires  time.Time `json:"expires"`
}

const stateKey = "phoenix_sso_state"

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "provider")
	p := h.provider(id)
	link := r.URL.Query().Get("link") == "1"
	if p == nil || !h.Config(ctx, id).Enabled {
		h.fail(w, r, link, "unavailable")
		return
	}
	s := session.From(r)
	u, err := s.User(ctx)
	if err != nil {
		h.fail(w, r, link, "error")
		return
	}
	st := state{Value: hash.RandomString(40), Provider: id, Link: link, Expires: time.Now().Add(10 * time.Minute)}
	if link {
		if u == nil {
			http.Redirect(w, r, h.url("/auth/login"), http.StatusFound)
			return
		}
		if demo.IsUser(u) { // the public demo account cannot be changed
			h.fail(w, r, link, "unavailable")
			return
		}
		st.UserID = u.ID
	} else if u != nil {
		http.Redirect(w, r, h.url("/"), http.StatusFound)
		return
	}
	s.Put(stateKey, st)
	c := h.Config(ctx, id)
	http.Redirect(w, r, p.AuthCodeURL(c.ClientID, c.Callback, st.Value), http.StatusFound)
}

func (h *Handler) url(path string) string { return strings.TrimRight(h.AppURL, "/") + path }

// fail sends the browser back with an error code the frontend translates.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, link bool, code string) {
	target := "/auth/login"
	if link {
		target = "/account"
	}
	http.Redirect(w, r, h.url(target+"?sso_error="+url.QueryEscape(code)), http.StatusFound)
}

func (h *Handler) client() *http.Client {
	if h.HTTPClient != nil {
		return h.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (h *Handler) callback(w http.ResponseWriter, r *http.Request, p *Provider) {
	ctx := r.Context()
	s := session.From(r)
	var st state
	ok := s.Get(stateKey, &st)
	q := r.URL.Query()
	if !ok && q.Get(resumeParam) == "" && q.Get("state") != "" {
		// With SESSION_SAME_SITE=strict the browser leaves the session
		// cookie off the provider's cross-site redirect. Reloading the
		// callback from a page on this site sends it.
		h.bounce(w, r)
		return
	}
	s.Forget(stateKey)
	if !ok || st.Provider != p.ID || st.Expires.Before(time.Now()) || q.Get("state") == "" || !hash.Equal(q.Get("state"), st.Value) {
		h.fail(w, r, ok && st.Link, "state")
		return
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		h.fail(w, r, st.Link, "cancelled")
		return
	}
	c := h.Config(ctx, p.ID)
	token, err := p.Exchange(ctx, h.client(), c.ClientID, c.Secret, c.Callback, q.Get("code"))
	if err != nil {
		h.Log.Warn("SSO token exchange failed", "provider", p.ID, "error", err)
		h.fail(w, r, st.Link, "provider")
		return
	}
	id, err := p.Identity(ctx, h.client(), token)
	if err != nil {
		h.Log.Warn("reading SSO identity failed", "provider", p.ID, "error", err)
		h.fail(w, r, st.Link, "provider")
		return
	}
	if st.Link {
		h.link(w, r, p, id, st.UserID)
		return
	}
	u, code, err := h.resolve(r, p, id)
	if err != nil {
		h.Log.Error("SSO sign-in failed", "provider", p.ID, "error", err)
		h.fail(w, r, false, "error")
		return
	}
	if u == nil {
		h.fail(w, r, false, code)
		return
	}
	h.login(w, r, p, u)
}

// resumeParam marks a callback that was reloaded by bounce.
const resumeParam = "phx_resume"

// bounce answers with a page that loads the callback again from this site,
// so cookies with SameSite=Strict are sent with it.
func (h *Handler) bounce(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	q.Set(resumeParam, "1")
	target := html.EscapeString(r.URL.Path + "?" + q.Encode())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=`+target+`"><title>Signing in</title></head><body><p><a href="`+target+`">Continue signing in</a></p></body></html>`)
}

// Link is a row of phoenix_user_sso.
type Link struct {
	ID             uint32     `db:"id" json:"-"`
	UserID         uint32     `db:"user_id" json:"-"`
	Provider       string     `db:"provider" json:"provider"`
	ProviderUserID string     `db:"provider_user_id" json:"-"`
	Email          *string    `db:"email" json:"email"`
	DisplayName    *string    `db:"display_name" json:"display_name"`
	CreatedAt      *time.Time `db:"created_at" json:"created_at"`
	LastUsedAt     *time.Time `db:"last_used_at" json:"last_used_at"`
}

func (h *Handler) findLink(ctx context.Context, provider, providerID string) (*Link, error) {
	var l Link
	err := h.DB.GetContext(ctx, &l, "SELECT * FROM phoenix_user_sso WHERE provider = ? AND provider_user_id = ?", provider, providerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

func (h *Handler) saveLink(ctx context.Context, userID uint32, p *Provider, id *Identity) error {
	now := time.Now()
	_, err := h.DB.ExecContext(ctx, `INSERT INTO phoenix_user_sso (user_id, provider, provider_user_id, email, display_name, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, userID, p.ID, id.ID, nullable(id.Email), nullable(id.Name), now, now)
	return err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// resolve finds or creates the panel user for an identity. A nil user
// comes with the error code to show.
func (h *Handler) resolve(r *http.Request, p *Provider, id *Identity) (*models.User, string, error) {
	ctx := r.Context()
	l, err := h.findLink(ctx, p.ID, id.ID)
	if err != nil {
		return nil, "", err
	}
	if l != nil {
		var u models.User
		err := h.DB.GetContext(ctx, &u, "SELECT * FROM users WHERE id = ?", l.UserID)
		if err != nil {
			return nil, "", err
		}
		_, _ = h.DB.ExecContext(ctx, "UPDATE phoenix_user_sso SET last_used_at = ?, email = ?, display_name = ? WHERE id = ?",
			time.Now(), nullable(id.Email), nullable(id.Name), l.ID)
		return &u, "", nil
	}
	if id.Email == "" || !id.EmailVerified {
		return nil, "unverified", nil
	}
	var u models.User
	err = h.DB.GetContext(ctx, &u, "SELECT * FROM users WHERE email = ? LIMIT 1", id.Email)
	switch {
	case err == nil:
		if !h.Settings.Bool(ctx, KeyLinkByEmail) {
			return nil, "not_linked", nil
		}
		// Admin accounts are never linked automatically: a provider
		// account with the same address must be linked from the account
		// page while signed in.
		if u.RootAdmin {
			return nil, "not_linked", nil
		}
		if err := h.saveLink(ctx, u.ID, p, id); err != nil {
			return nil, "", err
		}
		return &u, "", nil
	case !errors.Is(err, sql.ErrNoRows):
		return nil, "", err
	}
	if !h.Settings.Bool(ctx, KeyRegister) {
		return nil, "no_account", nil
	}
	created, err := h.register(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if err := h.saveLink(ctx, created.ID, p, id); err != nil {
		return nil, "", err
	}
	h.logActivity(ctx, activity.FromRequest(r, "user:user.create").WithRequestMetadata(r).Subject(models.MorphUser, uint64(created.ID)).Property("email", created.Email).Property("provider", p.ID))
	return created, "", nil
}

var usernameStrip = regexp.MustCompile(`[^a-z0-9_.-]+`)

// register creates a user for a new identity, with a free username based
// on the provider's.
func (h *Handler) register(ctx context.Context, id *Identity) (*models.User, error) {
	base := usernameStrip.ReplaceAllString(strings.ToLower(id.Username), "")
	base = strings.Trim(base, "_.-")
	if len(base) < 3 {
		base = "user"
	}
	if len(base) > 180 {
		base = base[:180]
	}
	name := base
	for i := 0; ; i++ {
		var n int
		if err := h.DB.GetContext(ctx, &n, "SELECT COUNT(*) FROM users WHERE username = ?", name); err != nil {
			return nil, err
		}
		if n == 0 {
			break
		}
		if i > 50 {
			name = base + strings.ToLower(hash.RandomString(6))
			continue
		}
		name = fmt.Sprintf("%s%d", base, i+2)
	}
	first, last := id.Name, ""
	if i := strings.LastIndex(first, " "); i > 0 {
		first, last = first[:i], first[i+1:]
	}
	if first == "" {
		first = name
	}
	if last == "" {
		last = "-"
	}
	u, _, err := users.Create(ctx, h.DB, users.CreateInput{
		Email: id.Email, Username: name, Password: hash.RandomString(40),
		NameFirst: truncate(first, 191), NameLast: truncate(last, 191),
	})
	return u, err
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// confirmation matches webauth's two-factor checkpoint session value.
type confirmation struct {
	UserID    uint32    `json:"user_id"`
	Token     string    `json:"token_value"`
	ExpiresAt time.Time `json:"expires_at"`
}

// login signs the user in, through the two-factor checkpoint when the
// account has it turned on.
func (h *Handler) login(w http.ResponseWriter, r *http.Request, p *Provider, u *models.User) {
	ctx := r.Context()
	s := session.From(r)
	if u.UseTotp {
		tok := hash.RandomString(64)
		s.Put("auth_confirmation_token", confirmation{UserID: u.ID, Token: tok, ExpiresAt: time.Now().Add(5 * time.Minute)})
		h.logActivity(ctx, activity.FromRequest(r, "auth:checkpoint").WithRequestMetadata(r).Subject(models.MorphUser, uint64(u.ID)).Property("provider", p.ID))
		http.Redirect(w, r, h.url("/auth/login?checkpoint="+url.QueryEscape(tok)), http.StatusFound)
		return
	}
	s.Forget("auth_confirmation_token")
	if err := s.Login(ctx, u, true); err != nil {
		h.fail(w, r, false, "error")
		return
	}
	h.logActivity(ctx, activity.FromRequest(r, "auth:success").WithRequestMetadata(r).Actor(u.ID).Subject(models.MorphUser, uint64(u.ID)).Property("provider", p.ID))
	http.Redirect(w, r, h.url("/"), http.StatusFound)
}

func (h *Handler) link(w http.ResponseWriter, r *http.Request, p *Provider, id *Identity, userID uint32) {
	ctx := r.Context()
	u, err := session.From(r).User(ctx)
	if err != nil || u == nil || u.ID != userID {
		h.fail(w, r, true, "state")
		return
	}
	existing, err := h.findLink(ctx, p.ID, id.ID)
	if err != nil {
		h.fail(w, r, true, "error")
		return
	}
	if existing != nil {
		code := "taken"
		if existing.UserID == u.ID {
			code = "already_linked"
		}
		h.fail(w, r, true, code)
		return
	}
	if _, err := h.DB.ExecContext(ctx, "DELETE FROM phoenix_user_sso WHERE user_id = ? AND provider = ?", u.ID, p.ID); err != nil {
		h.fail(w, r, true, "error")
		return
	}
	if err := h.saveLink(ctx, u.ID, p, id); err != nil {
		h.fail(w, r, true, "error")
		return
	}
	h.logActivity(ctx, activity.FromRequest(r, "user:sso.link").Actor(u.ID).Subject(models.MorphUser, uint64(u.ID)).Property("provider", p.Name))
	http.Redirect(w, r, h.url("/account?sso_linked="+p.ID), http.StatusFound)
}

func (h *Handler) logActivity(ctx context.Context, e *activity.Entry) {
	if h.Activity == nil {
		return
	}
	if err := h.Activity.Log(context.WithoutCancel(ctx), e); err != nil && h.Log != nil {
		h.Log.Error("writing activity log failed", "event", e.Event, "error", err)
	}
}

// AccountRoutes registers the signed-in user's SSO endpoints
// (/api/phoenix/account/sso). The caller authenticates the request.
func (h *Handler) AccountRoutes(r chi.Router) {
	w := func(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }
	r.Get("/", w(h.listLinks))
	r.Delete("/{provider}", w(h.unlink))
}

func (h *Handler) listLinks(w http.ResponseWriter, r *http.Request) error {
	u := auth.FromContext(r.Context()).User
	var links []Link
	if err := h.DB.SelectContext(r.Context(), &links, "SELECT * FROM phoenix_user_sso WHERE user_id = ? ORDER BY provider", u.ID); err != nil {
		return err
	}
	type provider struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
		Linked  *Link  `json:"linked"`
	}
	out := []provider{}
	for _, p := range Providers {
		item := provider{ID: p.ID, Name: p.Name, Enabled: h.Config(r.Context(), p.ID).Enabled}
		for i := range links {
			if links[i].Provider == p.ID {
				item.Linked = &links[i]
			}
		}
		if item.Enabled || item.Linked != nil {
			out = append(out, item)
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

func (h *Handler) unlink(w http.ResponseWriter, r *http.Request) error {
	u := auth.FromContext(r.Context()).User
	p := Find(chi.URLParam(r, "provider"))
	if p == nil {
		return api.ErrNotFound
	}
	res, err := h.DB.ExecContext(r.Context(), "DELETE FROM phoenix_user_sso WHERE user_id = ? AND provider = ?", u.ID, p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return api.ErrNotFound
	}
	h.logActivity(r.Context(), activity.FromRequest(r, "user:sso.unlink").Actor(u.ID).Subject(models.MorphUser, uint64(u.ID)).Property("provider", p.Name))
	api.NoContent(w)
	return nil
}
