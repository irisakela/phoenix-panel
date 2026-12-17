// Package auth authenticates API requests the way Pterodactyl does with
// Laravel Sanctum: "Authorization: Bearer <identifier><token>" API keys, or
// the panel session cookie for the web UI.
package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/demo"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
)

// Principal is the authenticated caller.
type Principal struct {
	User *models.User
	// Key is the API key used, or nil for a session (Sanctum TransientToken).
	Key *models.APIKey
}

type ctxKey struct{}

// FromContext returns the authenticated principal, or nil.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// WithPrincipal stores p in the context.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// SessionResolver looks up the user of a session cookie. It is provided by
// the session package so the API does not depend on it directly.
type SessionResolver func(r *http.Request) (*models.User, error)

// Authenticator implements the "api" middleware group of Pterodactyl.
type Authenticator struct {
	DB        *sqlx.DB
	Encrypter *laravel.Encrypter
	Settings  *settings.Store
	Sessions  SessionResolver
	Now       func() time.Time
}

const (
	identifierLength = 16
	// 2FA enforcement levels (settings pterodactyl:auth:2fa_required).
	twoFactorNone  = "0"
	twoFactorAdmin = "1"
)

// Middleware authenticates the request and enforces 2FA requirements and the
// key's allowed IPs. Unauthenticated requests get a 401.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return a.middleware(next, true)
}

// MiddlewareSkipTwoFactor authenticates without enforcing the panel's 2FA
// requirement, for the account routes a user needs to set 2FA up.
func (a *Authenticator) MiddlewareSkipTwoFactor(next http.Handler) http.Handler {
	return a.middleware(next, false)
}

// RequireTwoFactor enforces the 2FA requirement after authentication.
func (a *Authenticator) RequireTwoFactor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := FromContext(r.Context()); p != nil {
			if err := a.checkTwoFactor(r.Context(), p.User); err != nil {
				api.WriteError(w, r, nil, err)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *Authenticator) middleware(next http.Handler, twoFactor bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.authenticate(r)
		if err != nil {
			api.WriteError(w, r, nil, err)
			return
		}
		if p == nil {
			api.WriteError(w, r, nil, api.ErrUnauthenticated)
			return
		}
		if twoFactor {
			if err := a.checkTwoFactor(r.Context(), p.User); err != nil {
				api.WriteError(w, r, nil, err)
				return
			}
		}
		if err := checkIP(r, p.Key); err != nil {
			api.WriteError(w, r, nil, err)
			return
		}
		// The public demo account may look but not change anything.
		if demo.IsUser(p.User) && !demo.ReadOnly(r.Method) {
			api.WriteError(w, r, nil, api.Forbidden(demo.Message))
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

func (a *Authenticator) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *Authenticator) authenticate(r *http.Request) (*Principal, error) {
	// Stateful (cookie) requests from the panel UI.
	if a.Sessions != nil {
		if u, err := a.Sessions(r); err != nil {
			return nil, err
		} else if u != nil {
			return &Principal{User: u}, nil
		}
	}

	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return nil, nil
	}
	token := strings.TrimSpace(header[len("Bearer "):])
	if len(token) <= identifierLength {
		return nil, nil
	}
	key, err := a.FindKey(r.Context(), token)
	if err != nil || key == nil {
		return nil, err
	}
	if key.ExpiresAt != nil && key.ExpiresAt.Before(a.now()) {
		return nil, nil
	}
	var user models.User
	if err := a.DB.GetContext(r.Context(), &user, "SELECT * FROM users WHERE id = ?", key.UserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	now := a.now().UTC()
	if _, err := a.DB.ExecContext(r.Context(), "UPDATE api_keys SET last_used_at = ?, updated_at = ? WHERE id = ?", now, now, key.ID); err != nil {
		return nil, err
	}
	key.LastUsedAt = &now
	return &Principal{User: &user, Key: key}, nil
}

// FindKey mirrors ApiKey::findToken: the first 16 characters are the
// identifier, the rest must equal the decrypted stored token.
func (a *Authenticator) FindKey(ctx context.Context, token string) (*models.APIKey, error) {
	identifier, secret := token[:identifierLength], token[identifierLength:]
	var key models.APIKey
	err := a.DB.GetContext(ctx, &key, "SELECT * FROM api_keys WHERE identifier = ? LIMIT 1", identifier)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plain, err := a.Encrypter.DecryptString(key.Token)
	if err != nil || plain != secret {
		return nil, nil
	}
	return &key, nil
}

func (a *Authenticator) checkTwoFactor(ctx context.Context, u *models.User) error {
	level := twoFactorNone
	if a.Settings != nil {
		level = a.Settings.Get(ctx, "pterodactyl:auth:2fa_required")
	}
	// The demo account cannot set up 2FA (it cannot change anything), so a
	// panel-wide 2FA requirement would lock it out.
	if level == twoFactorNone || level == "" || level == "false" || u.UseTotp || demo.IsUser(u) {
		return nil
	}
	if level == twoFactorAdmin && !u.RootAdmin {
		return nil
	}
	return api.ErrTwoFactorNeeded
}

// checkIP mirrors AuthenticateIPAccess.
func checkIP(r *http.Request, key *models.APIKey) error {
	if key == nil || key.AllowedIPs == nil {
		return nil
	}
	var allowed []string
	if err := json.Unmarshal([]byte(*key.AllowedIPs), &allowed); err != nil || len(allowed) == 0 {
		return nil
	}
	ip, err := netip.ParseAddr(ClientIP(r))
	if err == nil {
		ip = ip.Unmap()
		for _, entry := range allowed {
			if allowedIP(strings.TrimSpace(entry), ip) {
				return nil
			}
		}
	}
	return api.Forbidden("This IP address (" + ClientIP(r) + ") does not have permission to access the API using these credentials.")
}

// allowedIP reports whether ip matches one entry of a key's allowed IPs.
// The client API accepts the forms IPTools' Range::parse() does (an
// address, an address written as a number, a CIDR range, a "first-last"
// range or a wildcard such as 192.168.1.*), so all of them are matched
// here, like AuthenticateIPAccess does with Range::contains().
func allowedIP(entry string, ip netip.Addr) bool {
	if entry == "" {
		return false
	}
	if strings.Contains(entry, "/") {
		p, err := netip.ParsePrefix(entry)
		return err == nil && p.Masked().Contains(ip)
	}
	if first, last, ok := strings.Cut(entry, "-"); ok {
		a, err1 := netip.ParseAddr(strings.TrimSpace(first))
		b, err2 := netip.ParseAddr(strings.TrimSpace(last))
		if err1 != nil || err2 != nil {
			return false
		}
		a, b = a.Unmap(), b.Unmap()
		return a.BitLen() == ip.BitLen() && a.Compare(ip) <= 0 && ip.Compare(b) <= 0
	}
	if strings.Contains(entry, "*") {
		a, err1 := netip.ParseAddr(strings.ReplaceAll(entry, "*", "0"))
		b, err2 := netip.ParseAddr(strings.ReplaceAll(entry, "*", wildcardMax(entry)))
		if err1 != nil || err2 != nil {
			return false
		}
		return a.BitLen() == ip.BitLen() && a.Compare(ip) <= 0 && ip.Compare(b) <= 0
	}
	if n, err := strconv.ParseUint(entry, 10, 32); err == nil {
		return ip.Is4() && ip == netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	}
	a, err := netip.ParseAddr(entry)
	return err == nil && a.Unmap() == ip
}

// wildcardMax is the largest value of one wildcard part of an address.
func wildcardMax(entry string) string {
	if strings.Contains(entry, ":") {
		return "ffff"
	}
	return "255"
}

// ClientIP returns the request IP (RealIP middleware already applied).
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// RequireAdmin is AuthenticateApplicationUser: only root admins may use the
// Application API.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := FromContext(r.Context())
		if p == nil || !p.User.RootAdmin {
			api.WriteError(w, r, nil, api.Forbidden("This account does not have permission to access the API."))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireClientKey is RequireClientApiKey: application keys cannot be used
// on the Client API.
func RequireClientKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := FromContext(r.Context())
		if p != nil && p.Key != nil && p.Key.KeyType == models.APIKeyTypeApplication {
			api.WriteError(w, r, nil, api.Forbidden("You are attempting to use an application API key on an endpoint that requires a client API key."))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Admin ACL resources (AdminAcl::RESOURCE_*).
const (
	ResourceServers         = "servers"
	ResourceNodes           = "nodes"
	ResourceAllocations     = "allocations"
	ResourceUsers           = "users"
	ResourceLocations       = "locations"
	ResourceNests           = "nests"
	ResourceEggs            = "eggs"
	ResourceDatabaseHosts   = "database_hosts"
	ResourceServerDatabases = "server_databases"
)

// Permission levels.
const (
	Read  = 1
	Write = 2
)

func (p *Principal) keyPermission(resource string) uint8 {
	k := p.Key
	switch resource {
	case ResourceServers:
		return k.RServers
	case ResourceNodes:
		return k.RNodes
	case ResourceAllocations:
		return k.RAllocations
	case ResourceUsers:
		return k.RUsers
	case ResourceLocations:
		return k.RLocations
	case ResourceNests:
		return k.RNests
	case ResourceEggs:
		return k.REggs
	case ResourceDatabaseHosts:
		return k.RDatabaseHosts
	case ResourceServerDatabases:
		return k.RServerDatabases
	}
	return 0
}

// CanRequest mirrors ApplicationApiRequest::authorize: sessions and client
// (account) keys of admins pass, application keys need the r_* permission.
func (p *Principal) CanRequest(resource string, action int) bool {
	if p.Key == nil || p.Key.KeyType == models.APIKeyTypeAccount {
		return true
	}
	return int(p.keyPermission(resource))&action != 0
}

// CanInclude mirrors BaseTransformer::authorize, used for ?include=.
// Pterodactyl refuses every include for session requests; Phoenix lets a
// root admin's session include relations, because its admin pages use the
// Application API with the session. API keys behave exactly as upstream.
func (p *Principal) CanInclude(resource string) bool {
	if p.Key == nil {
		return p.User != nil && p.User.RootAdmin
	}
	switch p.Key.KeyType {
	case models.APIKeyTypeAccount:
		return p.User.RootAdmin
	case models.APIKeyTypeApplication:
		return int(p.keyPermission(resource))&Read != 0
	}
	return false
}

// Authorize returns 403 "This action is unauthorized." when the principal
// lacks the permission.
func Authorize(r *http.Request, resource string, action int) error {
	p := FromContext(r.Context())
	if p == nil {
		return api.ErrUnauthenticated
	}
	if !p.CanRequest(resource, action) {
		return api.ErrUnauthorized
	}
	return nil
}

// TwoFactorMissing reports whether the panel requires 2FA for this user and
// they have not enabled it.
func (a *Authenticator) TwoFactorMissing(ctx context.Context, u *models.User) bool {
	return a.checkTwoFactor(ctx, u) != nil
}
