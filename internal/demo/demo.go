// Package demo is the public demo mode: one shared, read-only account whose
// sign-in details are shown on the login page.
//
// Demo mode is turned on with `phoenix demo:enable`, which only works on the
// project's official demo server. That server is recognised by its public
// IP address, which is not stored anywhere in the source: only a salted,
// deliberately slow Argon2id hash of it is (see allowedHosts).
//
// While demo mode is on, the demo user can look around but not change
// anything: every API request other than GET, HEAD and OPTIONS is refused,
// the websocket token only allows watching the console, SFTP is refused,
// and its password cannot be reset.
package demo

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/sylphiras/phoenix-panel/internal/models"
)

// state is the demo account of the running panel (empty when demo mode is
// off). It is package state, like users.AppKey, because the checks run in
// many packages that do not share a handler.
var state atomic.Pointer[string]

// Configure turns demo mode on for username, or off when enabled is false
// or username is empty.
func Configure(enabled bool, username string) {
	if !enabled || username == "" {
		state.Store(nil)
		return
	}
	u := strings.ToLower(username)
	state.Store(&u)
}

// Enabled reports whether demo mode is on.
func Enabled() bool { return state.Load() != nil }

// IsUser reports whether u is the demo account.
func IsUser(u *models.User) bool {
	name := state.Load()
	return name != nil && u != nil && strings.EqualFold(u.Username, *name)
}

// IsUsername reports whether name (or e-mail address) belongs to the demo
// account. It is used where only the login form is known.
func IsUsername(name string) bool {
	n := state.Load()
	return n != nil && strings.EqualFold(strings.TrimSpace(name), *n)
}

// ReadOnly reports whether method only reads.
func ReadOnly(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

// Message is the error shown when the demo account tries to change something.
const Message = "This is a public demo: changes are turned off."

// websocketPermissions are what the demo account may do on a server's
// websocket: watch the console and stats, but not send commands or power
// actions.
var websocketPermissions = []string{"websocket.connect"}

// ServerPermissions narrows a user's server permissions for the demo
// account to ones that only read. Other users keep perms as they are.
func ServerPermissions(u *models.User, perms []string) []string {
	if !IsUser(u) {
		return perms
	}
	if slices.Contains(perms, "*") {
		return slices.Clone(readPermissions)
	}
	out := []string{}
	for _, p := range perms {
		if slices.Contains(readPermissions, p) {
			out = append(out, p)
		}
	}
	return out
}

// readPermissions are the server permissions that only show things. Backup
// downloads, SFTP and database passwords are left out on purpose.
var readPermissions = []string{
	"websocket.connect", "user.read", "file.read", "file.read-content", "backup.read",
	"allocation.read", "startup.read", "database.read", "schedule.read", "settings.read", "activity.read",
}

// WebsocketPermissions returns the permissions to put in a websocket token.
func WebsocketPermissions(u *models.User, perms []string) []string {
	if !IsUser(u) {
		return perms
	}
	return slices.Clone(websocketPermissions)
}

// ---- Which server may run the demo ----

// host is a salted Argon2id hash of a public IP address.
type host struct{ salt, hash string }

// allowedHosts are the servers allowed to run the public demo. Only a salted
// hash of their address is kept here so the address itself is not published.
//
// An IPv4 address has only 2^32 values, so a hash like this cannot keep the
// address secret from someone determined to find it; the slow Argon2id
// parameters below make each guess cost about half a second of CPU and 64 MiB
// of memory, which is the most a public file can do.
var allowedHosts = []host{
	{salt: "9eaba9db24bf89d3abd6d59eb51ce81f", hash: "3193d39cabf15b03604097f587f4ca0fce597de5d4ddad95fb9af3285abfe251"},
}

// Argon2id parameters for allowedHosts. Changing them changes every hash.
const (
	kdfTime    = 16
	kdfMemory  = 64 * 1024 // KiB
	kdfThreads = 2
	kdfKeyLen  = 32
)

// HashAddress returns the hex Argon2id hash of ip with the hex salt. A
// maintainer adds a demo server by hashing its address with a new random
// salt and adding both to allowedHosts.
func HashAddress(saltHex, ip string) (string, error) {
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return "", err
	}
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return "", errors.New("not an IP address")
	}
	if v4 := parsed.To4(); v4 != nil {
		parsed = v4
	}
	key := argon2.IDKey([]byte(parsed.String()), salt, kdfTime, kdfMemory, kdfThreads, kdfKeyLen)
	return hex.EncodeToString(key), nil
}

// matches reports whether any of ips hashes to one of hosts.
func matches(hosts []host, ips []string) bool {
	for _, ip := range ips {
		for _, h := range hosts {
			got, err := HashAddress(h.salt, ip)
			if err != nil {
				continue
			}
			if subtle.ConstantTimeCompare([]byte(got), []byte(h.hash)) == 1 {
				return true
			}
		}
	}
	return false
}

// ErrNotAllowed is returned by VerifyHost on any other server.
var ErrNotAllowed = errors.New("the public demo can only be installed on the official Phoenix demo server")

// lookupServices return the caller's public IPv4 address as plain text.
var lookupServices = []string{
	"https://api.ipify.org",
	"https://ipv4.icanhazip.com",
	"https://checkip.amazonaws.com",
}

// VerifyHost checks that this machine is an allowed demo server: one of its
// own addresses, or the public address the internet sees it as, must match
// allowedHosts.
func VerifyHost(ctx context.Context) error {
	ips := localAddresses()
	ips = append(ips, publicAddresses(ctx)...)
	if matches(allowedHosts, dedupe(ips)) {
		return nil
	}
	return ErrNotAllowed
}

func localAddresses() []string {
	var out []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || !n.IP.IsGlobalUnicast() || n.IP.IsPrivate() {
			continue
		}
		out = append(out, n.IP.String())
	}
	return out
}

func publicAddresses(ctx context.Context) []string {
	c := &http.Client{Timeout: 8 * time.Second}
	var out []string
	for _, u := range lookupServices {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		resp, err := c.Do(req)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
		resp.Body.Close()
		if ip := net.ParseIP(strings.TrimSpace(string(b))); resp.StatusCode == http.StatusOK && ip != nil {
			out = append(out, ip.String())
		}
	}
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
