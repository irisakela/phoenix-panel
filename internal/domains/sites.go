package domains

import (
	"context"
	"errors"
	"html"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Websites: a server domain of kind "website" points at the panel, and the
// panel passes requests for that host name on to the server's allocation
// (Wings forwards the port to the container). With the built-in HTTPS and
// Let's Encrypt, the panel also gets a certificate for the host name when
// the link has HTTPS turned on.

type site struct {
	upstream string
	https    bool
}

type siteCache struct {
	mu      sync.Mutex
	sites   map[string]site
	loaded  time.Time
	proxies sync.Map // upstream -> *httputil.ReverseProxy
}

func (c *siteCache) invalidate() {
	c.mu.Lock()
	c.loaded = time.Time{}
	c.mu.Unlock()
}

// siteTTL is how long the list of websites is cached.
const siteTTL = 30 * time.Second

func (s *Service) site(ctx context.Context, host string) (site, bool) {
	c := &s.sites
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.loaded) > siteTTL || c.sites == nil {
		if m, err := s.loadSites(ctx); err == nil {
			c.sites, c.loaded = m, time.Now()
		} else if s.Log != nil {
			s.Log.Warn("loading websites failed", "error", err)
		}
	}
	x, ok := c.sites[host]
	return x, ok
}

func (s *Service) loadSites(ctx context.Context) (map[string]site, error) {
	if s.DB == nil {
		return map[string]site{}, nil
	}
	var rows []struct {
		Domain
		ZoneDomain string `db:"zone_domain"`
	}
	if err := s.DB.SelectContext(ctx, &rows, `SELECT d.*, z.domain AS zone_domain FROM phoenix_server_domains d
		JOIN phoenix_dns_zones z ON z.id = d.zone_id WHERE d.kind = ? AND z.verified_at IS NOT NULL`, KindWebsite); err != nil {
		return nil, err
	}
	out := make(map[string]site, len(rows))
	for i := range rows {
		a, err := s.allocation(ctx, &rows[i].Domain)
		if err != nil {
			continue
		}
		out[hostName(rows[i].Subdomain, rows[i].ZoneDomain)] = site{upstream: Upstream(a), https: rows[i].HTTPS && s.HTTPS}
	}
	return out, nil
}

func requestHost(r *http.Request) string {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(host, ".")
}

// HTTPSHost reports whether the panel should get a certificate for host:
// a website with HTTPS turned on. It is the extra Let's Encrypt host
// policy next to the panel's own host name.
func (s *Service) HTTPSHost(ctx context.Context, host string) error {
	if x, ok := s.site(ctx, strings.ToLower(host)); ok && x.https {
		return nil
	}
	return errors.New("not a website with HTTPS on this panel")
}

// Sites passes requests for a website's host name to its server and hands
// everything else to next.
func (s *Service) Sites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := requestHost(r)
		x, ok := s.site(r.Context(), host)
		if !ok || host == s.panelHost() {
			next.ServeHTTP(w, r)
			return
		}
		if x.https && r.TLS == nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			http.Redirect(w, r, "https://"+requestHost(r)+r.URL.RequestURI(), http.StatusFound)
			return
		}
		s.proxy(x.upstream).ServeHTTP(w, r)
	})
}

func (s *Service) proxy(upstream string) *httputil.ReverseProxy {
	if p, ok := s.sites.proxies.Load(upstream); ok {
		return p.(*httputil.ReverseProxy)
	}
	target := &url.URL{Scheme: "http", Host: upstream}
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host // the server's web app sees its own host name
			pr.SetXForwarded()
		},
		Transport: &http.Transport{
			Proxy:                 nil, // straight to the node
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			ResponseHeaderTimeout: 60 * time.Second,
			IdleConnTimeout:       90 * time.Second,
			MaxIdleConnsPerHost:   16,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Offline</title><body style="font-family:system-ui;background:#0b0b10;color:#ddd;display:grid;place-items:center;height:100vh;margin:0"><div style="text-align:center"><h1 style="font-weight:600">This website is offline</h1><p>` +
				html.EscapeString(requestHost(r)) + ` is hosted on a game server that is not answering right now.</p></div>`))
		},
	}
	actual, _ := s.sites.proxies.LoadOrStore(upstream, p)
	return actual.(*httputil.ReverseProxy)
}
