// Package webauth implements Pterodactyl's /auth routes: login with an
// optional two-factor checkpoint, logout, and password resets, with the
// same JSON responses, throttling and activity events.
package webauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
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
	"github.com/sylphiras/phoenix-panel/internal/notify"
	"github.com/sylphiras/phoenix-panel/internal/session"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/totp"
	"github.com/sylphiras/phoenix-panel/internal/users"
)

const (
	msgFailed           = "No account matching those credentials could be found."
	msgCheckpointFailed = "The two-factor authentication token was invalid."
	msgTokenExpired     = "The authentication token provided has expired, please refresh the page and try again."
	msgThrottle         = "Too many login attempts. Please try again in :seconds seconds."
	msgResetSent        = "We have e-mailed your password reset link!"
	msgResetToken       = "This password reset token is invalid."
	msgResetUser        = "We can't find a user with that e-mail address."

	resetExpiry   = 60 * time.Minute
	resetThrottle = 60 * time.Second
)

// Handler serves /auth.
type Handler struct {
	DB       *sqlx.DB
	Enc      *laravel.Encrypter
	Settings *settings.Store
	Activity *activity.Logger
	Notify   *notify.Notifier
	Sessions *session.Store
	Log      *slog.Logger
	// AppURL is used for the "guest" redirect.
	AppURL string
	// TwoFactorWindow is APP_2FA_WINDOW (default 4).
	TwoFactorWindow int64
	// Index serves the frontend for GET routes.
	Index http.Handler
	// HTTPClient verifies reCAPTCHA responses.
	HTTPClient *http.Client

	routeLimiter *api.RateLimiter
	attempts     *api.Attempts
}

// Routes registers the routes of routes/auth.php. The session middleware
// must already be applied.
func (h *Handler) Routes(r chi.Router) {
	h.routeLimiter = &api.RateLimiter{Name: "auth-route", Limit: 10, Period: time.Minute, Key: auth.ClientIP,
		LimitFor: func(r *http.Request) int {
			if r.URL.Path == "/auth/password" {
				return 2
			}
			return 10
		}}
	// ThrottlesLogins: 5 attempts, 1 minute.
	h.attempts = &api.Attempts{Name: "login", Max: 5, Decay: time.Minute}
	w := func(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }

	r.Post("/logout", w(h.logout))
	r.Group(func(r chi.Router) {
		r.Use(h.guest)
		r.Get("/*", h.Index.ServeHTTP)
		r.Post("/password/reset", w(h.resetPassword))
		r.Group(func(r chi.Router) {
			r.Use(h.routeLimiter.Middleware)
			r.With(h.recaptcha).Post("/login", w(h.login))
			r.Post("/login/checkpoint", w(h.checkpoint))
			r.With(h.recaptcha).Post("/password", w(h.forgotPassword))
		})
	})
}

// guest redirects logged-in users to the panel (RedirectIfAuthenticated).
func (h *Handler) guest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, _ := session.From(r).User(r.Context()); u != nil {
			http.Redirect(w, r, strings.TrimRight(h.AppURL, "/"), http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// recaptcha mirrors VerifyReCaptcha.
func (h *Handler) recaptcha(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if !h.Settings.Bool(ctx, "recaptcha:enabled") {
			next.ServeHTTP(w, r)
			return
		}
		in, err := api.ReadInput(r)
		if err != nil {
			api.WriteError(w, r, h.Log, err)
			return
		}
		if resp := in.String("g-recaptcha-response"); resp != "" {
			if host, ok := h.verifyCaptcha(ctx, resp); ok && host == hostOnly(r.Host) {
				next.ServeHTTP(w, r)
				return
			}
		}
		api.WriteError(w, r, h.Log, api.NewError(http.StatusBadRequest, "HttpException", "Failed to validate reCAPTCHA data."))
	})
}

func hostOnly(h string) string {
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.HasSuffix(h, "]") {
		return h[:i]
	}
	return h
}

func (h *Handler) verifyCaptcha(ctx context.Context, response string) (string, bool) {
	client := h.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	form := url.Values{"secret": {h.Settings.Get(ctx, "recaptcha:secret_key")}, "response": {response}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://www.google.com/recaptcha/api/siteverify", strings.NewReader(form.Encode()))
	if err != nil {
		return "", false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	var out struct {
		Success  bool   `json:"success"`
		Hostname string `json:"hostname"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&out) != nil {
		return "", false
	}
	return out.Hostname, out.Success
}

// throttleKey is ThrottlesLogins::throttleKey: the lowercased "email" input
// (which the login form never sends) and the IP.
func throttleKey(r *http.Request, in api.Input) string {
	return strings.ToLower(in.String("email")) + "|" + auth.ClientIP(r)
}

func (h *Handler) lockout(key string) error {
	if locked, secs := h.attempts.TooMany(key); locked {
		e := api.NewError(http.StatusTooManyRequests, "ValidationException", strings.ReplaceAll(msgThrottle, ":seconds", strconv.Itoa(secs)))
		e.Extra = []api.ErrorObject{{Code: "ValidationException", Status: "422", Detail: e.Detail,
			Meta: api.ValidationMeta{SourceField: "email", Rule: ""}}}
		return e
	}
	return nil
}

// failed mirrors sendFailedLoginResponse.
func (h *Handler) failed(r *http.Request, in api.Input, u *models.User, checkpoint bool, msg string) error {
	h.attempts.Hit(throttleKey(r, in))
	e := activity.FromRequest(r, "auth:fail").WithRequestMetadata(r)
	if u != nil {
		e.Subject(models.MorphUser, uint64(u.ID))
	}
	login := in.StringPtr("user")
	field := "username"
	if login != nil && strings.Contains(*login, "@") {
		field = "email"
	}
	var v any
	if login != nil {
		v = *login
	}
	e.Property(field, v)
	h.logActivity(r, e)
	if checkpoint {
		if msg == "" {
			msg = msgCheckpointFailed
		}
		return api.Display("DisplayException", msg)
	}
	return api.Display("DisplayException", msgFailed)
}

func (h *Handler) logActivity(r *http.Request, e *activity.Entry) {
	if err := h.Activity.Log(context.WithoutCancel(r.Context()), e); err != nil && h.Log != nil {
		h.Log.Error("writing activity log failed", "event", e.Event, "error", err)
	}
}

// VueUser is User::toVueObject(): toArray() without id and external_id,
// plus the realtime identifier.
func VueUser(u *models.User) any {
	return struct {
		UUID      string  `json:"uuid"`
		Username  string  `json:"username"`
		Email     string  `json:"email"`
		NameFirst *string `json:"name_first"`
		NameLast  *string `json:"name_last"`
		Language  string  `json:"language"`
		RootAdmin bool    `json:"root_admin"`
		UseTotp   bool    `json:"use_totp"`
		Gravatar  bool    `json:"gravatar"`
		CreatedAt *string `json:"created_at"`
		UpdatedAt *string `json:"updated_at"`
		Identifer string  `json:"identifier"`
	}{u.UUID, u.Username, u.Email, u.NameFirst, u.NameLast, u.Language, u.RootAdmin, u.UseTotp, u.Gravatar,
		api.LaravelDate(u.CreatedAt), api.LaravelDate(u.UpdatedAt), models.Identifier("user", u.UUID)}
}

// sendLoginResponse logs the user in and answers like Pterodactyl.
func (h *Handler) sendLoginResponse(w http.ResponseWriter, r *http.Request, in api.Input, u *models.User) error {
	s := session.From(r)
	s.Forget("auth_confirmation_token")
	h.attempts.Clear(throttleKey(r, in))
	if err := s.Login(r.Context(), u, true); err != nil {
		return err
	}
	h.logActivity(r, activity.FromRequest(r, "auth:success").WithRequestMetadata(r).Actor(u.ID).Subject(models.MorphUser, uint64(u.ID)))
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": struct {
		Complete bool   `json:"complete"`
		Intended string `json:"intended"`
		User     any    `json:"user"`
	}{true, "/", VueUser(u)}})
	return nil
}

func (h *Handler) findUser(ctx context.Context, field, value string) (*models.User, error) {
	var u models.User
	err := h.DB.GetContext(ctx, &u, "SELECT * FROM users WHERE "+field+" = ? LIMIT 1", value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &u, err
}

type confirmation struct {
	UserID    uint32    `json:"user_id"`
	Token     string    `json:"token_value"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.lockout(throttleKey(r, in)); err != nil {
		return err
	}
	login := in.StringPtr("user")
	if login == nil {
		return h.failed(r, in, nil, false, "")
	}
	field := "username"
	if strings.Contains(*login, "@") {
		field = "email"
	}
	u, err := h.findUser(r.Context(), field, *login)
	if err != nil {
		return err
	}
	if u == nil {
		return h.failed(r, in, nil, false, "")
	}
	// The password is checked before revealing whether 2FA is needed.
	if !hash.Check(in.String("password"), u.Password) {
		return h.failed(r, in, u, false, "")
	}
	if !u.UseTotp {
		return h.sendLoginResponse(w, r, in, u)
	}
	h.logActivity(r, activity.FromRequest(r, "auth:checkpoint").WithRequestMetadata(r).Subject(models.MorphUser, uint64(u.ID)))
	tok := hash.RandomString(64)
	session.From(r).Put("auth_confirmation_token", confirmation{UserID: u.ID, Token: tok, ExpiresAt: time.Now().Add(5 * time.Minute)})
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": struct {
		Complete bool   `json:"complete"`
		Token    string `json:"confirmation_token"`
	}{false, tok}})
	return nil
}

func (h *Handler) checkpoint(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	codeRules, recoveryRules := "nullable|numeric", "nullable|string"
	if isEmpty(in["recovery_token"]) {
		codeRules += "|required"
	}
	if isEmpty(in["authentication_code"]) {
		recoveryRules += "|required"
	}
	v := &api.Validator{DB: h.DB}
	if err := v.Validate(r.Context(), in, api.Rules{
		{Field: "confirmation_token", Rules: "required|string"},
		{Field: "authentication_code", Rules: codeRules},
		{Field: "recovery_token", Rules: recoveryRules},
	}); err != nil {
		return err
	}
	if err := h.lockout(throttleKey(r, in)); err != nil {
		return err
	}
	var c confirmation
	s := session.From(r)
	if !s.Get("auth_confirmation_token", &c) || c.UserID == 0 || c.Token == "" || c.ExpiresAt.Before(time.Now()) {
		return h.failed(r, in, nil, true, msgTokenExpired)
	}
	if !hash.Equal(in.String("confirmation_token"), c.Token) {
		return h.failed(r, in, nil, true, "")
	}
	var u models.User
	if err := h.DB.GetContext(r.Context(), &u, "SELECT * FROM users WHERE id = ?", c.UserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return h.failed(r, in, nil, true, msgTokenExpired)
		}
		return err
	}
	if rt := in.StringPtr("recovery_token"); rt != nil {
		ok, err := h.useRecoveryToken(r.Context(), u.ID, *rt)
		if err != nil {
			return err
		}
		if ok {
			h.logActivity(r, activity.FromRequest(r, "auth:recovery-token").WithRequestMetadata(r).Subject(models.MorphUser, uint64(u.ID)))
			return h.sendLoginResponse(w, r, in, &u)
		}
		return h.failed(r, in, &u, true, "The recovery token provided is not valid.")
	}
	if u.TotpSecret != nil {
		secret, err := h.Enc.DecryptString(*u.TotpSecret)
		if err != nil {
			return err
		}
		var old *int64
		if u.TotpAuthenticatedAt != nil {
			c := totp.Counter(*u.TotpAuthenticatedAt)
			old = &c
		}
		window := h.TwoFactorWindow
		if window == 0 {
			window = 4
		}
		if _, ok := totp.VerifyNewer(secret, in.String("authentication_code"), old, window, time.Now()); ok {
			if _, err := h.DB.ExecContext(r.Context(), "UPDATE users SET totp_authenticated_at = ?, updated_at = ? WHERE id = ?", time.Now(), time.Now(), u.ID); err != nil {
				return err
			}
			h.logActivity(r, activity.FromRequest(r, "auth:token").WithRequestMetadata(r).Subject(models.MorphUser, uint64(u.ID)))
			return h.sendLoginResponse(w, r, in, &u)
		}
	}
	return h.failed(r, in, &u, true, "")
}

func isEmpty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == "" || t == "0"
	}
	return false
}

func (h *Handler) useRecoveryToken(ctx context.Context, userID uint32, value string) (bool, error) {
	var tokens []models.RecoveryToken
	if err := h.DB.SelectContext(ctx, &tokens, "SELECT * FROM recovery_tokens WHERE user_id = ?", userID); err != nil {
		return false, err
	}
	for _, t := range tokens {
		if hash.Check(value, t.Token) {
			_, err := h.DB.ExecContext(ctx, "DELETE FROM recovery_tokens WHERE id = ?", t.ID)
			return true, err
		}
	}
	return false, nil
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) error {
	s := session.From(r)
	u, err := s.User(r.Context())
	if err != nil {
		return err
	}
	if u == nil {
		return api.ErrUnauthenticated
	}
	if err := s.Logout(r.Context()); err != nil {
		return err
	}
	if wantsJSON(r) {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	http.Redirect(w, r, "/", http.StatusFound)
	return nil
}

func wantsJSON(r *http.Request) bool {
	a := r.Header.Get("Accept")
	return strings.Contains(a, "/json") || strings.Contains(a, "+json") || r.Header.Get("X-Requested-With") == "XMLHttpRequest"
}

func (h *Handler) forgotPassword(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	v := &api.Validator{DB: h.DB}
	if err := v.Validate(r.Context(), in, api.Rules{{Field: "email", Rules: "required|email"}}); err != nil {
		return err
	}
	// Success is reported whether or not the account exists.
	if err := h.sendResetLink(r, in.String("email")); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"status": msgResetSent})
	return nil
}

// sendResetLink mirrors PasswordBroker::sendResetLink with Laravel's
// 60 second throttle between tokens.
func (h *Handler) sendResetLink(r *http.Request, email string) error {
	ctx := r.Context()
	u, err := h.findUser(ctx, "email", email)
	if err != nil || u == nil || demo.IsUser(u) {
		return err
	}
	var created time.Time
	err = h.DB.GetContext(ctx, &created, "SELECT created_at FROM password_resets WHERE email = ? ORDER BY created_at DESC LIMIT 1", u.Email)
	if err == nil && created.Add(resetThrottle).After(time.Now()) {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	tok, err := users.CreateResetToken(ctx, h.DB, u.Email)
	if err != nil {
		return err
	}
	desc := "sending password reset email"
	e := activity.FromRequest(r, "auth:reset-password").WithRequestMetadata(r).Subject(models.MorphUser, uint64(u.ID))
	e.Description = &desc
	h.logActivity(r, e)
	if h.Notify != nil {
		h.Notify.PasswordReset(u, tok)
	}
	return nil
}

func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	v := &api.Validator{DB: h.DB}
	if err := v.Validate(r.Context(), in, api.Rules{
		{Field: "token", Rules: "required|string"},
		{Field: "email", Rules: "required|email"},
		{Field: "password", Rules: "required|string|confirmed|min:8"},
	}); err != nil {
		return err
	}
	ctx := r.Context()
	u, err := h.findUser(ctx, "email", in.String("email"))
	if err != nil {
		return err
	}
	if u == nil {
		return api.Display("DisplayException", msgResetUser)
	}
	if demo.IsUser(u) {
		return api.Forbidden(demo.Message)
	}
	var rec struct {
		Token     string    `db:"token"`
		CreatedAt time.Time `db:"created_at"`
	}
	err = h.DB.GetContext(ctx, &rec, "SELECT token, created_at FROM password_resets WHERE email = ? LIMIT 1", u.Email)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (rec.CreatedAt.Add(resetExpiry).Before(time.Now()) || !hash.Check(in.String("token"), rec.Token))) {
		return api.Display("DisplayException", msgResetToken)
	}
	if err != nil {
		return err
	}
	hashed, err := hash.Make(in.String("password"))
	if err != nil {
		return err
	}
	now := time.Now()
	if _, err := h.DB.ExecContext(ctx, "UPDATE users SET password = ?, remember_token = ?, updated_at = ? WHERE id = ?", hashed, hash.RandomString(60), now, u.ID); err != nil {
		return err
	}
	u.Password = hashed
	if _, err := h.DB.ExecContext(ctx, "DELETE FROM password_resets WHERE email = ?", u.Email); err != nil {
		return err
	}
	h.logActivity(r, activity.FromRequest(r, "event:password-reset").WithRequestMetadata(r).Subject(models.MorphUser, uint64(u.ID)))
	// A reset is how people take back an account someone else got into, so
	// every browser still signed in to it is signed out, as a password
	// change on the account page does. This request is not signed in (the
	// guest middleware), so it keeps its own session.
	if h.Sessions != nil {
		if err := h.Sessions.DestroyForUser(ctx, u.ID, ""); err != nil {
			return err
		}
	}
	// PasswordChanged: disconnect the user from Wings.
	if users.Revoke != nil {
		users.Revoke(context.WithoutCancel(ctx), u.ID)
	}
	if !u.UseTotp {
		if err := session.From(r).Login(ctx, u, false); err != nil {
			return err
		}
	}
	api.WriteJSON(w, http.StatusOK, struct {
		Success     bool   `json:"success"`
		RedirectTo  string `json:"redirect_to"`
		SendToLogin bool   `json:"send_to_login"`
	}{true, "/", u.UseTotp})
	return nil
}
