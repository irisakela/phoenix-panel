package config

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"
)

func TestPanelURL(t *testing.T) {
	cases := []struct {
		app       string
		tls       bool
		forwarded string
		want      string
	}{
		{"https://panel.example.com", false, "", "https://panel.example.com"},
		{"http://panel.example.com", false, "", "http://panel.example.com"},
		{"http://panel.example.com/", true, "", "https://panel.example.com"},
		{"http://panel.example.com", false, "https", "https://panel.example.com"},
		{"HTTP://panel.example.com", false, "HTTPS", "https://panel.example.com"},
		{"http://panel.example.com", false, "http", "http://panel.example.com"},
		// An own port may not be the https one.
		{"http://panel.example.com:8080", false, "https", "http://panel.example.com:8080"},
		// Local and development addresses stay as they are.
		{"http://localhost:8080", true, "", "http://localhost:8080"},
		{"http://127.0.0.1", false, "https", "http://127.0.0.1"},
		{"http://dev.localhost", false, "https", "http://dev.localhost"},
		{"http://[::1]", false, "https", "http://[::1]"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/api/application/nodes/1/configuration", nil)
		if c.tls {
			r.TLS = &tls.ConnectionState{}
		}
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-Proto", c.forwarded)
		}
		cfg := &Config{AppURL: c.app}
		if got := cfg.PanelURL(r); got != c.want {
			t.Errorf("PanelURL(%q, tls=%v, proto=%q) = %q, want %q", c.app, c.tls, c.forwarded, got, c.want)
		}
	}
	if got := (&Config{AppURL: "http://panel.example.com"}).PanelURL(nil); got != "http://panel.example.com" {
		t.Errorf("PanelURL(nil) = %q", got)
	}
}

func TestLoadBuiltinTLSMakesAppURLHTTPS(t *testing.T) {
	t.Setenv("APP_URL", "http://panel.example.com")
	t.Setenv("PHOENIX_TLS_CERT", "cert.pem")
	t.Setenv("PHOENIX_TLS_KEY", "key.pem")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppURL != "https://panel.example.com" {
		t.Errorf("AppURL = %q, want https://panel.example.com", cfg.AppURL)
	}
	if !cfg.SessionSecure {
		t.Error("session cookie should be Secure with built-in HTTPS")
	}
}
