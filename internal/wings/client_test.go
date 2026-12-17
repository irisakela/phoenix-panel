package wings

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/models"
)

// Requests must share a connection pool: a new transport per request left a
// connection open on Wings for every call, until the node stopped accepting
// new ones and showed as offline.
func TestDoReusesConnections(t *testing.T) {
	enc, err := laravel.New("base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":"1.11.13"}`))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host, portStr, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(portStr)
	token, err := enc.EncryptString("secret")
	if err != nil {
		t.Fatal(err)
	}
	n := &models.Node{ID: 1, Scheme: "http", FQDN: host, DaemonListen: uint16(port), DaemonToken: token}

	// Separate Client values with the same settings share the pool too.
	for i := 0; i < 20; i++ {
		c := &Client{Enc: enc}
		if _, err := c.SystemInformation(context.Background(), n, 2); err != nil {
			t.Fatal(err)
		}
	}
	if got := conns.Load(); got != 1 {
		t.Errorf("20 sequential requests opened %d connections, want 1", got)
	}
}
