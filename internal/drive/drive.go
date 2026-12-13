// Package drive lets users mount a server's files as a network drive. The
// panel serves each server over WebDAV at /dav/<identifier>/, which
// Windows, macOS and Linux can open without extra software, and passes
// every read and write to Wings like the file manager does.
//
// Users sign in with their panel username and an app password made for
// one server, so their real password and 2FA are never typed into a file
// manager. Each request is checked against the user's current access to
// the server and the same subuser permissions as the file manager, and
// changes are written to the server's activity log.
package drive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/demo"
	"github.com/sylphiras/phoenix-panel/internal/malware"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/servers"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// KeyEnabled turns the feature on or off panel-wide.
const KeyEnabled = "phoenix:drive:enabled"

func init() {
	settings.RegisterDefaults(map[string]string{KeyEnabled: "true"})
}

// Prefix is the URL path drives are served under.
const Prefix = "/dav"

// MaxPasswords is how many app passwords a user may have per server.
const MaxPasswords = 10

// Service manages app passwords and serves the drives.
type Service struct {
	DB       *sqlx.DB
	Settings *settings.Store
	Wings    *wings.Client
	Activity *activity.Logger
	Log      *slog.Logger
	AppURL   string
	// Malware scans files written through the drive (nil or disabled
	// writes them unscanned).
	Malware *malware.Scanner

	dav      Handler
	once     sync.Once
	attempts *api.Attempts
}

// Enabled reports whether administrators allow mounting servers.
func (s *Service) Enabled(ctx context.Context) bool { return s.Settings.Bool(ctx, KeyEnabled) }

// Address is the WebDAV URL of a server.
func (s *Service) Address(server *models.Server) string {
	return strings.TrimRight(s.AppURL, "/") + Prefix + "/" + server.UUIDShort + "/"
}

// ---- App passwords ----

// Password is a row of phoenix_drive_passwords.
type Password struct {
	ID         uint32     `db:"id"`
	UserID     uint32     `db:"user_id"`
	ServerID   uint32     `db:"server_id"`
	Identifier string     `db:"identifier"`
	TokenHash  string     `db:"token_hash"`
	Name       string     `db:"name"`
	LastUsedAt *time.Time `db:"last_used_at"`
	LastUsedIP *string    `db:"last_used_ip"`
	CreatedAt  *time.Time `db:"created_at"`
}

// Token format: "pxd_" + 16 character identifier + 32 character secret.
const (
	tokenPrefix = "pxd_"
	idLen       = 16
	secretLen   = 32
)

const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randomString(n int) (string, error) {
	b := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range b {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = alphabet[v.Int64()]
	}
	return string(b), nil
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// parseToken splits an app password into its identifier and secret.
func parseToken(token string) (id, secret string, ok bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(token), tokenPrefix)
	if !ok || len(rest) != idLen+secretLen {
		return "", "", false
	}
	return rest[:idLen], rest[idLen:], true
}

// Passwords lists a user's app passwords for a server, newest first.
func (s *Service) Passwords(ctx context.Context, userID, serverID uint32) ([]Password, error) {
	out := []Password{}
	err := s.DB.SelectContext(ctx, &out, "SELECT * FROM phoenix_drive_passwords WHERE user_id = ? AND server_id = ? ORDER BY id DESC", userID, serverID)
	return out, err
}

// CreatePassword makes an app password and returns it with the token,
// which is shown once and only its hash is kept.
func (s *Service) CreatePassword(ctx context.Context, userID, serverID uint32, name string) (*Password, string, error) {
	var n int
	if err := s.DB.GetContext(ctx, &n, "SELECT COUNT(*) FROM phoenix_drive_passwords WHERE user_id = ? AND server_id = ?", userID, serverID); err != nil {
		return nil, "", err
	}
	if n >= MaxPasswords {
		return nil, "", api.Display("DisplayException", fmt.Sprintf("You can have at most %d drive passwords for a server. Revoke one first.", MaxPasswords))
	}
	id, err := randomString(idLen)
	if err != nil {
		return nil, "", err
	}
	secret, err := randomString(secretLen)
	if err != nil {
		return nil, "", err
	}
	now := time.Now().UTC().Truncate(time.Second)
	res, err := s.DB.ExecContext(ctx, "INSERT INTO phoenix_drive_passwords (user_id, server_id, identifier, token_hash, name, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		userID, serverID, id, hashSecret(secret), name, now)
	if err != nil {
		return nil, "", err
	}
	rowID, _ := res.LastInsertId()
	p := &Password{ID: uint32(rowID), UserID: userID, ServerID: serverID, Identifier: id, Name: name, CreatedAt: &now}
	return p, tokenPrefix + id + secret, nil
}

// DeletePassword revokes one of a user's app passwords for a server.
func (s *Service) DeletePassword(ctx context.Context, userID, serverID, id uint32) (*Password, error) {
	var p Password
	err := s.DB.GetContext(ctx, &p, "SELECT * FROM phoenix_drive_passwords WHERE id = ? AND user_id = ? AND server_id = ?", id, userID, serverID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, api.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.ExecContext(ctx, "DELETE FROM phoenix_drive_passwords WHERE id = ?", p.ID); err != nil {
		return nil, err
	}
	return &p, nil
}

// ---- Serving ----

var errCredentials = errors.New("drive: wrong credentials")

// access is what an authenticated request may do.
type access struct {
	user   *models.User
	server *models.Server
	node   *models.Node
	// perms is nil for owners and administrators, who may do everything.
	perms []string
	owner bool
	pw    *Password
}

func (a *access) can(permission string) bool {
	return a.owner || slices.Contains(a.perms, permission)
}

func (s *Service) init() {
	s.once.Do(func() {
		// Like SFTP: five wrong passwords a minute per user and address.
		s.attempts = &api.Attempts{Max: 5, Decay: time.Minute}
		s.dav.Scan, s.dav.ScanEnabled = s.scan, s.scanEnabled
	})
}

func plain(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

// ServeHTTP serves /dav/<server>/...
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.init()
	ctx := r.Context()
	if !s.Enabled(ctx) {
		plain(w, http.StatusNotFound, "Not found.")
		return
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, Prefix), "/")
	ident, _, _ := strings.Cut(rest, "/")
	if r.Method == http.MethodOptions {
		WriteOptions(w)
		return
	}
	if ident == "" {
		plain(w, http.StatusNotFound, "Open the address shown under Files, Mount as drive in the panel.")
		return
	}
	username, password, ok := r.BasicAuth()
	if !ok {
		challenge(w)
		return
	}
	key := strings.ToLower(username) + "|" + auth.ClientIP(r)
	if locked, secs := s.attempts.TooMany(key); locked {
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		plain(w, http.StatusTooManyRequests, fmt.Sprintf("Too many failed sign-ins. Try again in %d seconds.", secs))
		return
	}
	a, err := s.authenticate(ctx, ident, username, password)
	if errors.Is(err, errCredentials) {
		s.attempts.Hit(key)
		challenge(w)
		return
	}
	if err != nil {
		var ae *api.Error
		if errors.As(err, &ae) {
			plain(w, ae.Status, ae.Detail)
			return
		}
		s.Log.Error("drive sign-in failed", "error", err)
		plain(w, http.StatusInternalServerError, "Something went wrong. Please try again.")
		return
	}
	s.touch(r, a.pw)

	fs := &WingsFS{Wings: s.Wings, Node: a.node, Server: a.server.UUID}
	sess := &Session{
		FS:  fs,
		Can: a.can,
		Log: func(event string, props ...Prop) {
			e := activity.FromRequest(r, event).Actor(a.user.ID).Subject(models.MorphServer, uint64(a.server.ID))
			for _, p := range props {
				e.Property(p.Key, p.Value)
			}
			e.Property("via", "drive")
			if err := s.Activity.Log(context.WithoutCancel(ctx), e); err != nil {
				s.Log.Error("writing activity log failed", "event", event, "error", err)
			}
		},
	}
	s.dav.Serve(w, r, Prefix+"/"+ident, sess)
}

func challenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="Phoenix drive", charset="UTF-8"`)
	plain(w, http.StatusUnauthorized, "Sign in with your panel username and a drive password.")
}

// authenticate checks an app password against the server in the URL and
// loads the user's current access to it.
func (s *Service) authenticate(ctx context.Context, ident, username, password string) (*access, error) {
	id, secret, ok := parseToken(password)
	if !ok {
		return nil, errCredentials
	}
	var pw Password
	if err := s.DB.GetContext(ctx, &pw, "SELECT * FROM phoenix_drive_passwords WHERE identifier = ? LIMIT 1", id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errCredentials
		}
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(pw.TokenHash)) != 1 {
		return nil, errCredentials
	}
	var srv models.Server
	if err := s.DB.GetContext(ctx, &srv, "SELECT * FROM servers WHERE id = ?", pw.ServerID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errCredentials
		}
		return nil, err
	}
	if srv.UUIDShort != ident && srv.UUID != ident {
		return nil, errCredentials
	}
	var u models.User
	if err := s.DB.GetContext(ctx, &u, "SELECT * FROM users WHERE id = ?", pw.UserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errCredentials
		}
		return nil, err
	}
	name := strings.TrimSpace(username)
	if !strings.EqualFold(name, u.Username) && !strings.EqualFold(name, u.Email) {
		return nil, errCredentials
	}
	// The demo account is shared by everyone.
	if demo.IsUser(&u) {
		return nil, errCredentials
	}
	a := &access{user: &u, server: &srv, pw: &pw, owner: u.RootAdmin || srv.OwnerID == u.ID}
	if !a.owner {
		var raw json.RawMessage
		err := s.DB.GetContext(ctx, &raw, "SELECT permissions FROM subusers WHERE server_id = ? AND user_id = ? LIMIT 1", srv.ID, u.ID)
		if errors.Is(err, sql.ErrNoRows) {
			// No longer has access to the server.
			return nil, errCredentials
		}
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &a.perms)
		if a.perms == nil {
			a.perms = []string{}
		}
	}
	if !a.can(PermMount) {
		return nil, api.Forbidden("Your account does not have the SFTP permission on this server, which the drive needs.")
	}
	var node models.Node
	if err := s.DB.GetContext(ctx, &node, "SELECT * FROM nodes WHERE id = ?", srv.NodeID); err != nil {
		return nil, err
	}
	a.node = &node
	if err := s.stateConflict(ctx, &srv, &node); err != nil {
		return nil, err
	}
	return a, nil
}

// stateConflict refuses servers the file manager refuses too.
func (s *Service) stateConflict(ctx context.Context, srv *models.Server, node *models.Node) error {
	msg := ""
	switch {
	case servers.IsSuspended(srv):
		msg = "This server is suspended."
	case node.MaintenanceMode:
		msg = "The node of this server is under maintenance."
	case !servers.IsInstalled(srv):
		msg = "This server has not finished installing yet."
	case srv.Status != nil && *srv.Status == models.ServerStatusRestoringBackup:
		msg = "This server is restoring a backup."
	}
	if msg == "" {
		var n int
		if err := s.DB.GetContext(ctx, &n, "SELECT COUNT(*) FROM server_transfers WHERE server_id = ? AND successful IS NULL", srv.ID); err != nil {
			return err
		}
		if n > 0 {
			msg = "This server is being transferred to another node."
		}
	}
	if msg == "" {
		return nil
	}
	return api.NewError(http.StatusServiceUnavailable, "ServerStateConflictException", msg)
}

// touch records when and from where a password was last used, at most
// once a minute.
func (s *Service) touch(r *http.Request, pw *Password) {
	now := time.Now().UTC()
	if pw.LastUsedAt != nil && now.Sub(*pw.LastUsedAt) < time.Minute {
		return
	}
	if _, err := s.DB.ExecContext(context.WithoutCancel(r.Context()), "UPDATE phoenix_drive_passwords SET last_used_at = ?, last_used_ip = ? WHERE id = ?",
		now.Truncate(time.Second), auth.ClientIP(r), pw.ID); err != nil {
		s.Log.Warn("recording drive password use failed", "error", err)
	}
}
