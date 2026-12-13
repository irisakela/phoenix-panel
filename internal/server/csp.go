package server

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// cspCache holds the parts of the Content-Security-Policy that come from the
// database: the Wings nodes the browser talks to (console websocket, file
// uploads and downloads), extensions' approved origins and reCAPTCHA.
type cspCache struct {
	mu      sync.Mutex
	policy  string
	expires time.Time
}

const cspTTL = 30 * time.Second

// recaptchaHosts are the hosts Google's reCAPTCHA script loads from.
var recaptchaHosts = []string{"https://www.google.com", "https://www.gstatic.com", "https://www.recaptcha.net"}

func (s *Server) contentSecurityPolicy(ctx context.Context) string {
	s.csp.mu.Lock()
	defer s.csp.mu.Unlock()
	if s.csp.policy != "" && time.Now().Before(s.csp.expires) {
		return s.csp.policy
	}
	var connect []string
	// 'self' covers the panel's own websockets in current browsers; older
	// Safari versions need them named.
	if u, err := url.Parse(s.cfg.AppURL); err == nil && u.Host != "" && !strings.ContainsAny(u.Host, " ;'") {
		if u.Scheme == "https" {
			connect = append(connect, "wss://"+u.Host)
		} else {
			connect = append(connect, "ws://"+u.Host)
		}
	}
	if s.db != nil {
		var nodes []models.Node
		if err := s.db.SelectContext(ctx, &nodes, "SELECT * FROM nodes"); err == nil {
			for i := range nodes {
				connect = append(connect, nodeOrigins(&nodes[i])...)
			}
		}
	}
	if s.exts != nil {
		connect = append(connect, s.exts.Registry.NetworkOrigins(ctx)...)
	}
	recaptcha := s.settings != nil && s.settings.Bool(ctx, "recaptcha:enabled")
	s.csp.policy = buildCSP(connect, recaptcha)
	s.csp.expires = time.Now().Add(cspTTL)
	return s.csp.policy
}

// nodeOrigins are the origins of a node's API and websocket.
func nodeOrigins(n *models.Node) []string {
	u, err := url.Parse(wings.BaseURL(n))
	if err != nil || u.Host == "" || strings.ContainsAny(u.Host, " ;'") {
		return nil
	}
	ws := "ws"
	if u.Scheme == "https" {
		ws = "wss"
	}
	return []string{u.Scheme + "://" + u.Host, ws + "://" + u.Host}
}

func buildCSP(connect []string, recaptcha bool) string {
	dedupe := func(in []string) string {
		out := []string{}
		for _, v := range in {
			if v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		sort.Strings(out[min(len(out), 1):]) // keep 'self' first
		return strings.Join(out, " ")
	}
	script := []string{"'self'"}
	frame := []string{"'self'"}
	if recaptcha {
		script = append(script, recaptchaHosts...)
		frame = append(frame, recaptchaHosts...)
		connect = append(connect, recaptchaHosts...)
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src " + dedupe(script),
		// React, CodeMirror and the theme set inline styles.
		"style-src 'self' 'unsafe-inline'",
		// Logos, avatars and egg images may come from anywhere.
		"img-src 'self' data: blob: https:",
		"font-src 'self' data:",
		"connect-src " + dedupe(append([]string{"'self'"}, connect...)),
		"frame-src " + dedupe(frame),
		"worker-src 'self' blob:",
		"media-src 'self' blob:",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
}

// securityHeaders adds the panel's security headers. Handlers that serve
// other content (WebDAV, extension files) replace the policy with their own.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	hsts := s.cfg.HSTS && strings.HasPrefix(s.cfg.AppURL, "https://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		if hsts {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if s.cfg.CSP {
			h.Set("Content-Security-Policy", s.contentSecurityPolicy(r.Context()))
		}
		next.ServeHTTP(w, r)
	})
}
