package config

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// LocalURL reports whether s points at this machine: localhost, a .localhost
// name or a loopback address. Plain http is fine there (development, and
// health checks behind a reverse proxy), so it is never switched to https.
func LocalURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// withHTTPS swaps an http:// prefix for https://.
func withHTTPS(s string) string {
	if len(s) >= 7 && strings.EqualFold(s[:7], "http://") {
		return "https://" + s[7:]
	}
	return s
}

// PanelURL is the panel address to hand out in generated links and commands
// and to give Wings as its remote: APP_URL, switched to https when the
// request that asks for it arrived over https while APP_URL still says http.
// That is the usual mistake after adding a certificate (certbot, a proxy)
// later: Wings' POSTs to an http remote: are redirected to https and arrive
// as GETs, so reporting server state fails.
//
// It only changes the scheme, never the host. An APP_URL with its own port
// (such as http://panel.example.com:8080) is kept, because the https side may
// be served on another port. Local addresses are kept as well.
func (c *Config) PanelURL(r *http.Request) string {
	s := strings.TrimRight(c.AppURL, "/")
	if r == nil || !strings.HasPrefix(strings.ToLower(s), "http://") || LocalURL(s) {
		return s
	}
	if r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return s
	}
	if u, err := url.Parse(s); err != nil || u.Port() != "" {
		return s
	}
	return withHTTPS(s)
}
