// Package passkeys adds passkey (WebAuthn) sign-in. A user adds passkeys on
// the account page and can then sign in with one instead of a username,
// password and two-factor code: a passkey already proves possession of the
// device and, with user verification, the person using it. Passkeys are kept
// in phoenix_passkeys, so Pterodactyl's users table is never changed.
package passkeys

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/demo"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/session"
)

// MaxPerUser is how many passkeys one account may have.
const MaxPerUser = 20

// Session keys for the ceremony in progress.
const (
	registerKey = "phoenix_passkey_register"
	loginKey    = "phoenix_passkey_login"
)

// Handler serves the passkey endpoints.
type Handler struct {
	DB       *sqlx.DB
	Activity *activity.Logger
	Log      *slog.Logger
	AppURL   string
	AppName  string
	// UserView turns a user into the JSON the login page expects.
	UserView func(*models.User) any

	once sync.Once
	wa   *webauthn.WebAuthn
	err  error
}

func (h *Handler) webauthn() (*webauthn.WebAuthn, error) {
	h.once.Do(func() {
		u, err := url.Parse(h.AppURL)
		if err != nil || u.Hostname() == "" {
			h.err = fmt.Errorf("APP_URL %q has no host name", h.AppURL)
			return
		}
		name := h.AppName
		if name == "" {
			name = "Phoenix"
		}
		h.wa, h.err = webauthn.New(&webauthn.Config{
			RPID:          u.Hostname(),
			RPDisplayName: name,
			RPOrigins:     []string{u.Scheme + "://" + u.Host},
			AuthenticatorSelection: protocol.AuthenticatorSelection{
				ResidentKey:      protocol.ResidentKeyRequirementRequired,
				UserVerification: protocol.VerificationRequired,
			},
		})
	})
	return h.wa, h.err
}

// Passkey is a row of phoenix_passkeys.
type Passkey struct {
	ID           uint32     `db:"id" json:"id"`
	UserID       uint32     `db:"user_id" json:"-"`
	CredentialID string     `db:"credential_id" json:"-"`
	Credential   string     `db:"credential" json:"-"`
	Name         string     `db:"name" json:"name"`
	CreatedAt    *time.Time `db:"created_at" json:"created_at"`
	LastUsedAt   *time.Time `db:"last_used_at" json:"last_used_at"`
}

// user adapts a panel user to webauthn.User.
type user struct {
	u     *models.User
	creds []webauthn.Credential
}

func (u *user) WebAuthnID() []byte                         { return []byte(u.u.UUID) }
func (u *user) WebAuthnName() string                       { return u.u.Username }
func (u *user) WebAuthnDisplayName() string                { return displayName(u.u) }
func (u *user) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func displayName(u *models.User) string {
	var parts []string
	if u.NameFirst != nil && *u.NameFirst != "" {
		parts = append(parts, *u.NameFirst)
	}
	if u.NameLast != nil && *u.NameLast != "" && *u.NameLast != "-" {
		parts = append(parts, *u.NameLast)
	}
	if len(parts) == 0 {
		return u.Username
	}
	return strings.Join(parts, " ")
}

func (h *Handler) loadUser(ctx context.Context, u *models.User) (*user, []Passkey, error) {
	var rows []Passkey
	if err := h.DB.SelectContext(ctx, &rows, "SELECT * FROM phoenix_passkeys WHERE user_id = ? ORDER BY id", u.ID); err != nil {
		return nil, nil, err
	}
	out := &user{u: u}
	for _, p := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(p.Credential), &c); err == nil {
			out.creds = append(out.creds, c)
		}
	}
	return out, rows, nil
}

func encodeID(id []byte) string { return base64.RawURLEncoding.EncodeToString(id) }

// ---- Account: add, list and remove passkeys ----

// AccountRoutes registers /api/phoenix/account/passkeys. The caller
// authenticates the request; adding a passkey needs the browser session.
func (h *Handler) AccountRoutes(r chi.Router) {
	w := func(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }
	r.Get("/", w(h.list))
	r.Post("/options", w(h.registerOptions))
	r.Post("/", w(h.register))
	r.Patch("/{id}", w(h.rename))
	r.Delete("/{id}", w(h.remove))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	u := auth.FromContext(r.Context()).User
	rows := []Passkey{}
	if err := h.DB.SelectContext(r.Context(), &rows, "SELECT * FROM phoenix_passkeys WHERE user_id = ? ORDER BY id", u.ID); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": rows})
	return nil
}

func (h *Handler) sessionFor(r *http.Request) (*session.Session, error) {
	s := session.From(r)
	if s == nil {
		return nil, api.BadRequest("Passkeys can only be added from the panel in a browser.")
	}
	return s, nil
}

func (h *Handler) registerOptions(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	u := auth.FromContext(ctx).User
	if demo.IsUser(u) {
		return api.Forbidden("The demo account cannot be changed.")
	}
	s, err := h.sessionFor(r)
	if err != nil {
		return err
	}
	wa, err := h.webauthn()
	if err != nil {
		return err
	}
	wu, rows, err := h.loadUser(ctx, u)
	if err != nil {
		return err
	}
	if len(rows) >= MaxPerUser {
		return api.Display("DisplayException", fmt.Sprintf("An account can have at most %d passkeys.", MaxPerUser))
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(wu.creds))
	for _, c := range wu.creds {
		exclude = append(exclude, c.Descriptor())
	}
	creation, sd, err := wa.BeginRegistration(wu, webauthn.WithExclusions(exclude))
	if err != nil {
		return err
	}
	s.Put(registerKey, sd)
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": creation.Response})
	return nil
}

// registerInput is the body of POST /passkeys.
type registerInput struct {
	Name       string          `json:"name"`
	Credential json.RawMessage `json:"credential"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	u := auth.FromContext(ctx).User
	if demo.IsUser(u) {
		return api.Forbidden("The demo account cannot be changed.")
	}
	s, err := h.sessionFor(r)
	if err != nil {
		return err
	}
	var in registerInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || len(in.Credential) == 0 {
		return api.BadRequest("Send the new passkey as the credential field.")
	}
	var sd webauthn.SessionData
	if !s.Get(registerKey, &sd) {
		return api.Display("DisplayException", "The passkey request expired. Please try again.")
	}
	s.Forget(registerKey)
	wa, err := h.webauthn()
	if err != nil {
		return err
	}
	wu, _, err := h.loadUser(ctx, u)
	if err != nil {
		return err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(in.Credential))
	if err != nil {
		return api.Display("DisplayException", "The passkey could not be read: "+protocolDetail(err))
	}
	cred, err := wa.CreateCredential(wu, sd, parsed)
	if err != nil {
		return api.Display("DisplayException", "The passkey was not accepted: "+protocolDetail(err))
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "Passkey"
	}
	if len(name) > 191 {
		name = name[:191]
	}
	now := time.Now()
	res, err := h.DB.ExecContext(ctx, "INSERT INTO phoenix_passkeys (user_id, credential_id, credential, name, created_at) VALUES (?, ?, ?, ?, ?)",
		u.ID, encodeID(cred.ID), string(raw), name, now)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	h.logActivity(ctx, activity.FromRequest(r, "user:passkey.create").Actor(u.ID).Subject(models.MorphUser, uint64(u.ID)).Property("name", name))
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": Passkey{ID: uint32(id), Name: name, CreatedAt: &now}})
	return nil
}

func (h *Handler) rename(w http.ResponseWriter, r *http.Request) error {
	u := auth.FromContext(r.Context()).User
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(in.String("name"))
	if name == "" || len(name) > 191 {
		return api.Display("DisplayException", "The name must be 1 to 191 characters.")
	}
	res, err := h.DB.ExecContext(r.Context(), "UPDATE phoenix_passkeys SET name = ? WHERE id = ? AND user_id = ?", name, chi.URLParam(r, "id"), u.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		_ = h.DB.GetContext(r.Context(), &exists, "SELECT COUNT(*) FROM phoenix_passkeys WHERE id = ? AND user_id = ?", chi.URLParam(r, "id"), u.ID)
		if exists == 0 {
			return api.ErrNotFound
		}
	}
	api.NoContent(w)
	return nil
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request) error {
	u := auth.FromContext(r.Context()).User
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 32)
	if err != nil {
		return api.ErrNotFound
	}
	var p Passkey
	if err := h.DB.GetContext(r.Context(), &p, "SELECT * FROM phoenix_passkeys WHERE id = ? AND user_id = ?", id, u.ID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return api.ErrNotFound
		}
		return err
	}
	if _, err := h.DB.ExecContext(r.Context(), "DELETE FROM phoenix_passkeys WHERE id = ?", p.ID); err != nil {
		return err
	}
	h.logActivity(r.Context(), activity.FromRequest(r, "user:passkey.delete").Actor(u.ID).Subject(models.MorphUser, uint64(u.ID)).Property("name", p.Name))
	api.NoContent(w)
	return nil
}

// ---- Sign in ----

// Routes registers POST /passkey/options and POST /passkey on the /auth
// router, which already has the session middleware. limit throttles them
// like the password login.
func (h *Handler) Routes(r chi.Router, limit func(http.Handler) http.Handler) {
	w := func(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }
	r.Group(func(r chi.Router) {
		if limit != nil {
			r.Use(limit)
		}
		r.Post("/passkey/options", w(h.loginOptions))
		r.Post("/passkey", w(h.login))
	})
}

func (h *Handler) loginOptions(w http.ResponseWriter, r *http.Request) error {
	wa, err := h.webauthn()
	if err != nil {
		return err
	}
	assertion, sd, err := wa.BeginDiscoverableLogin()
	if err != nil {
		return err
	}
	session.From(r).Put(loginKey, sd)
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": assertion.Response})
	return nil
}

const msgPasskeyFailed = "That passkey is not registered for an account on this panel."

func (h *Handler) login(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	s := session.From(r)
	var sd webauthn.SessionData
	if !s.Get(loginKey, &sd) {
		return api.Display("DisplayException", "The sign-in request expired. Please try again.")
	}
	s.Forget(loginKey)
	wa, err := h.webauthn()
	if err != nil {
		return err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		return api.Display("DisplayException", "The passkey response could not be read.")
	}
	var found *Passkey
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		var p Passkey
		if err := h.DB.GetContext(ctx, &p, "SELECT * FROM phoenix_passkeys WHERE credential_id = ?", encodeID(rawID)); err != nil {
			return nil, err
		}
		var u models.User
		if err := h.DB.GetContext(ctx, &u, "SELECT * FROM users WHERE id = ?", p.UserID); err != nil {
			return nil, err
		}
		if !bytes.Equal(userHandle, []byte(u.UUID)) {
			return nil, errors.New("user handle does not match")
		}
		wu, _, err := h.loadUser(ctx, &u)
		if err != nil {
			return nil, err
		}
		found = &p
		return wu, nil
	}
	wuser, cred, err := wa.ValidatePasskeyLogin(handler, sd, parsed)
	if err != nil || found == nil {
		e := activity.FromRequest(r, "auth:fail").WithRequestMetadata(r).Property("method", "passkey")
		if found != nil {
			e.Subject(models.MorphUser, uint64(found.UserID))
		}
		h.logActivity(ctx, e)
		if h.Log != nil && err != nil {
			h.Log.Debug("passkey sign-in refused", "error", protocolDetail(err))
		}
		return api.Display("DisplayException", msgPasskeyFailed)
	}
	u := wuser.(*user).u
	// Store the new sign count and flags, which detect cloned authenticators.
	if raw, err := json.Marshal(cred); err == nil {
		_, _ = h.DB.ExecContext(ctx, "UPDATE phoenix_passkeys SET credential = ?, last_used_at = ? WHERE id = ?", string(raw), time.Now(), found.ID)
	}
	s.Forget("auth_confirmation_token")
	if err := s.Login(ctx, u, true); err != nil {
		return err
	}
	h.logActivity(ctx, activity.FromRequest(r, "auth:success").WithRequestMetadata(r).Actor(u.ID).Subject(models.MorphUser, uint64(u.ID)).Property("method", "passkey").Property("passkey", found.Name))
	var view any = struct{}{}
	if h.UserView != nil {
		view = h.UserView(u)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": struct {
		Complete bool   `json:"complete"`
		Intended string `json:"intended"`
		User     any    `json:"user"`
	}{true, "/", view}})
	return nil
}

func protocolDetail(err error) string {
	var pe *protocol.Error
	if errors.As(err, &pe) && pe.Details != "" {
		return pe.Details
	}
	return err.Error()
}

func (h *Handler) logActivity(ctx context.Context, e *activity.Entry) {
	if h.Activity == nil {
		return
	}
	if err := h.Activity.Log(context.WithoutCancel(ctx), e); err != nil && h.Log != nil {
		h.Log.Error("writing activity log failed", "event", e.Event, "error", err)
	}
}
