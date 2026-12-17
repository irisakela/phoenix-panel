package nodehealth

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

func TestParseSystem(t *testing.T) {
	v2 := parseSystem(map[string]any{
		"version": "1.11.13",
		"docker":  map[string]any{"version": "27.1.1", "containers": map[string]any{"total": 5.0, "running": 3.0}},
		"system":  map[string]any{"architecture": "amd64", "cpu_threads": 8.0, "memory_bytes": 16e9, "kernel_version": "6.8", "os": "Ubuntu 24.04"},
	})
	if v2.CPUThreads != 8 || v2.MemoryBytes != 16e9 || v2.DockerVersion != "27.1.1" || v2.ContainersRunning != 3 || v2.OS != "Ubuntu 24.04" {
		t.Errorf("v2 = %+v", v2)
	}
	v1 := parseSystem(map[string]any{"architecture": "arm64", "cpu_count": 4.0, "kernel_version": "6.1", "os": "linux", "version": "1.7.0"})
	if v1.CPUThreads != 4 || v1.Architecture != "arm64" {
		t.Errorf("v1 = %+v", v1)
	}
	addServers(v1, []byte(`[{"state":"running","utilization":{"memory_bytes":100,"cpu_absolute":12.5,"disk_bytes":7,"network":{"rx_bytes":1,"tx_bytes":2}}},
		{"state":"offline","utilization":{"memory_bytes":0,"cpu_absolute":0,"disk_bytes":3}}]`))
	if !v1.Utilization || v1.ServersTotal != 2 || v1.ServersRunning != 1 || v1.MemoryUsedBytes != 100 || v1.CPUUsed != 12.5 || v1.DiskUsedBytes != 10 {
		t.Errorf("utilization = %+v", v1)
	}
}

func TestCheck(t *testing.T) {
	db := testdb.Open(t, "nodehealth")
	enc, err := laravel.New("base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	up := true
	var drop atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/system" && drop.Add(-1) >= 0 {
			// Close the connection without answering, like a dropped
			// packet or a connection a firewall forgot about.
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
			return
		}
		if !up {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/system":
			_, _ = w.Write([]byte(`{"version":"1.11.13","system":{"cpu_threads":4,"memory_bytes":8000000000}}`))
		case "/api/servers":
			_, _ = w.Write([]byte(`[{"state":"running","utilization":{"memory_bytes":1000}}]`))
		}
	}))
	defer fake.Close()
	u, _ := url.Parse(fake.URL)
	port, _ := strconv.Atoi(u.Port())
	token, _ := enc.EncryptString("token")
	db.MustExec("INSERT INTO locations (id, short) VALUES (1, 'here')")
	db.MustExec(`INSERT INTO nodes (id, uuid, public, name, location_id, fqdn, scheme, memory, disk, daemon_token_id, daemon_token, daemonListen, daemonSFTP, daemonBase)
		VALUES (1, 'n', 1, 'node', 1, ?, 'http', 1000, 1000, 'tid', ?, ?, 2022, '/srv')`, u.Hostname(), token, port)

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	m := &Monitor{DB: db, Wings: &wings.Client{Enc: enc}, Settings: settings.New(db), Log: testdb.Log(), Now: func() time.Time { return now }, RetryDelay: time.Millisecond}
	var n models.Node
	if err := db.Get(&n, "SELECT * FROM nodes WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := m.Check(ctx, &n); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := m.Check(ctx, &n); err != nil {
		t.Fatal(err)
	}
	var st struct {
		Online      bool       `db:"online"`
		OnlineSince *time.Time `db:"online_since"`
		Version     *string    `db:"version"`
		Stats       *string    `db:"stats"`
	}
	if err := db.Get(&st, "SELECT online, online_since, version, stats FROM phoenix_node_status WHERE node_id = 1"); err != nil {
		t.Fatal(err)
	}
	if !st.Online || st.OnlineSince == nil || !st.OnlineSince.Equal(now.Add(-time.Minute)) || st.Version == nil || *st.Version != "1.11.13" || st.Stats == nil {
		t.Errorf("status = %+v", st)
	}

	// Dropped connections are retried, so the node stays online.
	// Two drops: Go's transport already retries a GET once on a reused
	// connection, so the second drop reaches the check's own retry.
	drop.Store(2)
	now = now.Add(time.Minute)
	if err := m.Check(ctx, &n); err != nil {
		t.Fatal(err)
	}
	var stillUp bool
	_ = db.Get(&stillUp, "SELECT online FROM phoenix_node_status WHERE node_id = 1")
	if !stillUp || drop.Load() >= 0 {
		t.Errorf("after dropped connections online = %v, drops left = %d", stillUp, drop.Load())
	}

	up = false
	now = now.Add(time.Minute)
	if err := m.Check(ctx, &n); err != nil {
		t.Fatal(err)
	}
	var down struct {
		Online     bool       `db:"online"`
		Since      *time.Time `db:"online_since"`
		LastOnline *time.Time `db:"last_online_at"`
		Error      *string    `db:"error"`
		Stats      *string    `db:"stats"`
	}
	if err := db.Get(&down, "SELECT online, online_since, last_online_at, error, stats FROM phoenix_node_status WHERE node_id = 1"); err != nil {
		t.Fatal(err)
	}
	if down.Online || down.Since != nil || down.LastOnline == nil || down.Error == nil || down.Stats == nil {
		t.Errorf("down = %+v", down)
	}
	var checks int
	var avg float64
	_ = db.Get(&checks, "SELECT COUNT(*) FROM phoenix_node_checks WHERE node_id = 1")
	_ = db.Get(&avg, "SELECT AVG(online) * 100 FROM phoenix_node_checks WHERE node_id = 1")
	if checks != 4 || avg != 75 {
		t.Errorf("checks = %d, uptime = %.1f", checks, avg)
	}
}
