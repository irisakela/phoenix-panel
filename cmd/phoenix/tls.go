package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/sylphiras/phoenix-panel/internal/config"
)

// builtinTLS sets up HTTPS without a reverse proxy. It returns the TLS
// configuration for the main server and, when PHOENIX_HTTP_LISTEN is set, the
// handler for the plain HTTP server: it answers Let's Encrypt HTTP-01
// challenges and redirects everything else to HTTPS.
//
// sites serves the websites users link to their servers: Let's Encrypt
// certificates are also fetched for those with HTTPS turned on, and the
// plain HTTP server passes requests for the others on.
func builtinTLS(cfg *config.Config, log *slog.Logger, sites siteHosts) (*tls.Config, http.Handler, error) {
	t := cfg.TLS
	if t.ACME {
		u, err := url.Parse(cfg.AppURL)
		if err != nil || u.Hostname() == "" {
			return nil, nil, fmt.Errorf("PHOENIX_TLS_ACME needs APP_URL with a domain name")
		}
		host := u.Hostname()
		if net.ParseIP(host) != nil {
			return nil, nil, fmt.Errorf("PHOENIX_TLS_ACME needs a domain name in APP_URL, not an IP address (%s)", host)
		}
		if err := os.MkdirAll(t.ACMECacheDir, 0o700); err != nil {
			return nil, nil, fmt.Errorf("creating the certificate folder: %w", err)
		}
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			Cache:      autocert.DirCache(t.ACMECacheDir),
			HostPolicy: func(ctx context.Context, h string) error {
				if h == host {
					return nil
				}
				return sites.HTTPSHost(ctx, h)
			},
			Email:      t.ACMEEmail,
		}
		if t.ACMEDirectory != "" {
			m.Client = &acme.Client{DirectoryURL: t.ACMEDirectory}
		}
		_, port, _ := net.SplitHostPort(cfg.Listen)
		if t.RedirectListen == "" && port != "443" {
			log.Warn("Let's Encrypt can only verify the domain through port 80 or 443: set PHOENIX_HTTP_LISTEN=:80 or listen on :443")
		}
		log.Info("HTTPS with Let's Encrypt", "domain", host, "certificates", t.ACMECacheDir)
		return m.TLSConfig(), m.HTTPHandler(sites.Sites(http.HandlerFunc(redirectToHTTPS))), nil
	}

	r := &certReloader{cert: t.CertFile, key: t.KeyFile}
	if _, err := r.get(); err != nil {
		return nil, nil, err
	}
	log.Info("HTTPS with a certificate file", "cert", t.CertFile)
	tc := &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return r.get() },
	}
	return tc, sites.Sites(http.HandlerFunc(redirectToHTTPS)), nil
}

// siteHosts is the part of the server that serves users' websites.
type siteHosts interface {
	HTTPSHost(ctx context.Context, host string) error
	Sites(next http.Handler) http.Handler
}

func redirectToHTTPS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Use HTTPS", http.StatusBadRequest)
		return
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusFound)
}

// certReloader loads a certificate and key from disk and loads them again
// when the files change, so a renewal (certbot, win-acme, ...) needs no
// restart.
type certReloader struct {
	cert, key string

	mu      sync.Mutex
	current *tls.Certificate
	modTime time.Time
	checked time.Time
}

func (c *certReloader) get() (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != nil && time.Since(c.checked) < time.Minute {
		return c.current, nil
	}
	c.checked = time.Now()
	mod := modTime(c.cert)
	if k := modTime(c.key); k.After(mod) {
		mod = k
	}
	if c.current != nil && !mod.After(c.modTime) {
		return c.current, nil
	}
	pair, err := tls.LoadX509KeyPair(c.cert, c.key)
	if err != nil {
		if c.current != nil {
			// Half-written renewal: keep serving the old certificate.
			return c.current, nil
		}
		return nil, fmt.Errorf("loading the TLS certificate: %w", err)
	}
	c.current, c.modTime = &pair, mod
	return c.current, nil
}

func modTime(path string) time.Time {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
