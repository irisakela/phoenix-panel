// Package privacy hides IP addresses and other sensitive details.
//
// Two options exist:
//
//   - "Hide IP addresses" (KeyHideIPs) is a panel-wide admin setting. While
//     it is on, the Client API sends "[hidden]" in place of every IP address
//     to users who are not administrators, and the web UI masks the
//     addresses it still receives (administrators can reveal them).
//   - "Hide sensitive info" is a per-user preference kept in
//     phoenix_user_privacy. It only changes how the web UI shows IP
//     addresses, email addresses and node addresses to that user, for
//     streaming or screen sharing; the API is unchanged.
package privacy

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/demo"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
)

// KeyHideIPs hides IP addresses across the panel.
const KeyHideIPs = "phoenix:privacy:hide_ips"

// Hidden replaces a value the viewer may not see. The activity log already
// uses it for other users' IP addresses.
const Hidden = "[hidden]"

func init() {
	settings.RegisterDefaults(map[string]string{KeyHideIPs: "false"})
}

// Setting reads panel settings.
type Setting interface {
	Bool(ctx context.Context, key string) bool
}

// HideIPsFor reports whether IP addresses must be withheld from u: the
// admin setting is on and u is not an administrator.
func HideIPsFor(ctx context.Context, s Setting, u *models.User) bool {
	if s == nil || u == nil || u.RootAdmin {
		return false
	}
	return s.Bool(ctx, KeyHideIPs)
}

// IsIP reports whether s is an IP address literal (IPv4 or IPv6, with or
// without brackets), as opposed to a host name.
func IsIP(s string) bool {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	if i := strings.IndexByte(s, '%'); i > 0 { // IPv6 zone
		s = s[:i]
	}
	return s != "" && net.ParseIP(s) != nil
}

// IP returns s, or Hidden when hide is set and s is an IP address. Host
// names stay visible, so users can still connect by a domain or an alias.
func IP(s string, hide bool) string {
	if hide && IsIP(s) {
		return Hidden
	}
	return s
}

// IPPtr is IP for an optional value.
func IPPtr(s *string, hide bool) *string {
	if s == nil || !hide || !IsIP(*s) {
		return s
	}
	h := Hidden
	return &h
}

// Prefs is a user's privacy preferences.
type Prefs struct {
	HideSensitive bool `json:"hide_sensitive"`
}

// Load returns the preferences of a user (the defaults when none are
// stored, or before the migration ran).
func Load(ctx context.Context, db *sqlx.DB, userID uint32) (Prefs, error) {
	var p Prefs
	err := db.GetContext(ctx, &p.HideSensitive, "SELECT hide_sensitive FROM phoenix_user_privacy WHERE user_id = ?", userID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Prefs{}, err
	}
	return p, nil
}

// Save stores a user's preferences.
func Save(ctx context.Context, db *sqlx.DB, userID uint32, p Prefs) error {
	_, err := db.ExecContext(ctx, `INSERT INTO phoenix_user_privacy (user_id, hide_sensitive, updated_at) VALUES (?, ?, ?)
		ON DUPLICATE KEY UPDATE hide_sensitive = VALUES(hide_sensitive), updated_at = VALUES(updated_at)`, userID, p.HideSensitive, time.Now())
	return err
}

// Handler serves /api/phoenix/account/privacy.
type Handler struct {
	DB  *sqlx.DB
	Log *slog.Logger
}

// AccountRoutes registers GET / and PUT /. The caller authenticates the
// request.
func (h *Handler) AccountRoutes(r chi.Router) {
	w := func(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }
	r.Get("/", w(h.get))
	r.Put("/", w(h.put))
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	p, err := Load(r.Context(), h.DB, auth.FromContext(r.Context()).User.ID)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": p})
	return nil
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	u := auth.FromContext(ctx).User
	if demo.IsUser(u) {
		return api.Forbidden("The demo account cannot be changed.")
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := (&api.Validator{DB: h.DB}).Validate(ctx, in, api.Rules{{Field: "hide_sensitive", Rules: "required|boolean"}}); err != nil {
		return err
	}
	p := Prefs{HideSensitive: in.Bool("hide_sensitive")}
	if err := Save(ctx, h.DB, u.ID, p); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": p})
	return nil
}

// ipv4Re matches IPv4 addresses inside text. ipv6Re matches runs that may
// be IPv6 addresses (bracketed, or hex groups with two or more colons);
// Text keeps the ones that do not parse, such as a time like 12:30:45.
var (
	ipv4Re = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)
	ipv6Re = regexp.MustCompile(`\[[0-9a-fA-F:.]+(?:%\w+)?\]|[0-9a-fA-F]*:[0-9a-fA-F:.]*:[0-9a-fA-F.]*(?:%\w+)?`)
)

// Text replaces every IP address in s with Hidden when hide is set, such
// as the "1.2.3.4:25565" of an allocation in an activity entry.
func Text(s string, hide bool) string {
	if !hide {
		return s
	}
	s = ipv4Re.ReplaceAllString(s, Hidden)
	return ipv6Re.ReplaceAllStringFunc(s, func(m string) string {
		if IsIP(m) {
			return Hidden
		}
		return m
	})
}
