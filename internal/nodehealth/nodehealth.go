// Package nodehealth checks every node's Wings daemon on an interval and
// keeps the results in phoenix_node_status and phoenix_node_checks, for the
// node health area of the dashboard.
package nodehealth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Setting keys.
const (
	KeyEnabled  = "phoenix:node_health:enabled"
	KeyPublic   = "phoenix:node_health:public"
	KeyInterval = "phoenix:node_health:interval"
)

// History is how long check rows are kept.
const History = 7 * 24 * time.Hour

func init() {
	settings.RegisterDefaults(map[string]string{
		KeyEnabled:  "true",
		KeyPublic:   "false",
		KeyInterval: "60",
	})
}

// Stats is what Wings reported in the last successful check.
type Stats struct {
	Architecture      string  `json:"architecture"`
	OS                string  `json:"os"`
	KernelVersion     string  `json:"kernel_version"`
	CPUThreads        int     `json:"cpu_threads"`
	MemoryBytes       int64   `json:"memory_bytes"`
	DockerVersion     string  `json:"docker_version"`
	ContainersRunning int     `json:"containers_running"`
	ContainersTotal   int     `json:"containers_total"`
	ServersRunning    int     `json:"servers_running"`
	ServersTotal      int     `json:"servers_total"`
	MemoryUsedBytes   int64   `json:"memory_used_bytes"`
	CPUUsed           float64 `json:"cpu_used"`
	DiskUsedBytes     int64   `json:"disk_used_bytes"`
	NetworkRxBytes    int64   `json:"network_rx_bytes"`
	NetworkTxBytes    int64   `json:"network_tx_bytes"`
	// Utilization is false when Wings did not list its servers.
	Utilization bool `json:"utilization"`
}

// Monitor runs the checks.
type Monitor struct {
	DB       *sqlx.DB
	Wings    *wings.Client
	Settings *settings.Store
	Log      *slog.Logger
	Now      func() time.Time
	// OnCheck, when set, is called after each check is saved (alerts use
	// it to notice a node going offline).
	OnCheck func(ctx context.Context, n *models.Node, online bool)
	// RetryDelay is the wait before a failed check is tried again
	// (default 2s).
	RetryDelay time.Duration

	mu sync.Mutex
}

func (m *Monitor) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Monitor) retryDelay() time.Duration {
	if m.RetryDelay > 0 {
		return m.RetryDelay
	}
	return 2 * time.Second
}

// Loop checks all nodes on the configured interval until ctx ends.
func (m *Monitor) Loop(ctx context.Context) {
	lastPrune := time.Time{}
	for {
		if m.Settings.Bool(ctx, KeyEnabled) {
			m.CheckAll(ctx)
			if time.Since(lastPrune) > time.Hour {
				if _, err := m.DB.ExecContext(ctx, "DELETE FROM phoenix_node_checks WHERE checked_at < ?", m.now().Add(-History)); err != nil && ctx.Err() == nil {
					m.Log.Warn("pruning node checks failed", "error", err)
				}
				lastPrune = time.Now()
			}
		}
		interval := time.Duration(m.Settings.Int(ctx, KeyInterval, 60)) * time.Second
		if interval < 15*time.Second {
			interval = 15 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// CheckAll checks every node in parallel.
func (m *Monitor) CheckAll(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var nodes []models.Node
	if err := m.DB.SelectContext(ctx, &nodes, "SELECT * FROM nodes"); err != nil {
		if ctx.Err() == nil {
			m.Log.Warn("listing nodes for health checks failed", "error", err)
		}
		return
	}
	var wg sync.WaitGroup
	for i := range nodes {
		wg.Add(1)
		go func(n *models.Node) {
			defer wg.Done()
			if err := m.Check(ctx, n); err != nil && ctx.Err() == nil {
				m.Log.Warn("saving node health failed", "node", n.ID, "error", err)
			}
		}(&nodes[i])
	}
	wg.Wait()
}

// Check asks one node for its status and saves the result.
func (m *Monitor) Check(ctx context.Context, n *models.Node) error {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	info, err := m.Wings.SystemInformation(cctx, n, 2)
	if err != nil && wings.StatusOf(err) == 0 && ctx.Err() == nil {
		// One dropped connection is not an outage: try once more before
		// marking the node offline (and firing a node offline alert).
		select {
		case <-ctx.Done():
		case <-time.After(m.retryDelay()):
		}
		cancel()
		cctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		start = time.Now()
		info, err = m.Wings.SystemInformation(cctx, n, 2)
	}
	latency := time.Since(start)
	now := m.now()
	online := err == nil
	var stats *Stats
	var version, errText *string
	if online {
		stats = parseSystem(info)
		if v, _ := info["version"].(string); v != "" {
			version = &v
		}
		// Utilization of the servers on the node; optional.
		if _, body, err := m.Wings.Do(cctx, n, wings.Request{Method: http.MethodGet, Path: "/api/servers"}); err == nil {
			addServers(stats, body)
		}
	} else {
		msg := describe(err)
		errText = &msg
	}

	var prev struct {
		Online      bool       `db:"online"`
		OnlineSince *time.Time `db:"online_since"`
		LastOnline  *time.Time `db:"last_online_at"`
	}
	hasPrev := true
	if err := m.DB.GetContext(ctx, &prev, "SELECT online, online_since, last_online_at FROM phoenix_node_status WHERE node_id = ?", n.ID); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		hasPrev = false
	}
	var since, lastOnline *time.Time
	lastOnline = prev.LastOnline
	if online {
		since = &now
		if hasPrev && prev.Online && prev.OnlineSince != nil {
			since = prev.OnlineSince
		}
		lastOnline = &now
	}
	var statsJSON *string
	if stats != nil {
		b, _ := json.Marshal(stats)
		s := string(b)
		statsJSON = &s
	} else if hasPrev {
		// Keep the last known hardware details while the node is down.
		var old sql.NullString
		_ = m.DB.GetContext(ctx, &old, "SELECT stats FROM phoenix_node_status WHERE node_id = ?", n.ID)
		if old.Valid {
			statsJSON = &old.String
		}
	}
	ms := latency.Milliseconds()
	var latencyMS *int64
	if online {
		latencyMS = &ms
	}
	if _, err := m.DB.ExecContext(ctx, `INSERT INTO phoenix_node_status (node_id, online, checked_at, online_since, last_online_at, latency_ms, version, stats, error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE online = VALUES(online), checked_at = VALUES(checked_at), online_since = VALUES(online_since),
		last_online_at = VALUES(last_online_at), latency_ms = VALUES(latency_ms), version = COALESCE(VALUES(version), version),
		stats = VALUES(stats), error = VALUES(error)`,
		n.ID, online, now, since, lastOnline, latencyMS, version, statsJSON, errText); err != nil {
		return err
	}
	if _, err := m.DB.ExecContext(ctx, "INSERT INTO phoenix_node_checks (node_id, checked_at, online, latency_ms) VALUES (?, ?, ?, ?)", n.ID, now, online, latencyMS); err != nil {
		return err
	}
	if m.OnCheck != nil {
		m.OnCheck(ctx, n, online)
	}
	return nil
}

func describe(err error) string {
	if s := wings.StatusOf(err); s != 0 {
		return "Wings answered with HTTP " + http.StatusText(s)
	}
	msg := "Wings could not be reached"
	if errors.Is(err, context.DeadlineExceeded) {
		msg = "Wings did not answer in time"
	}
	return msg
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// parseSystem reads /api/system?v=2 (Wings 1.11+) and falls back to the
// v1 fields of older versions.
func parseSystem(info map[string]any) *Stats {
	s := &Stats{}
	if sys, ok := info["system"].(map[string]any); ok {
		s.Architecture = str(sys["architecture"])
		s.OS = str(sys["os"])
		s.KernelVersion = str(sys["kernel_version"])
		s.CPUThreads = int(num(sys["cpu_threads"]))
		s.MemoryBytes = int64(num(sys["memory_bytes"]))
	} else {
		s.Architecture = str(info["architecture"])
		s.OS = str(info["os"])
		s.KernelVersion = str(info["kernel_version"])
		s.CPUThreads = int(num(info["cpu_count"]))
	}
	if d, ok := info["docker"].(map[string]any); ok {
		s.DockerVersion = str(d["version"])
		if c, ok := d["containers"].(map[string]any); ok {
			s.ContainersRunning = int(num(c["running"]))
			s.ContainersTotal = int(num(c["total"]))
		}
	}
	return s
}

// addServers sums the utilization in Wings' GET /api/servers.
func addServers(s *Stats, body []byte) {
	var list []struct {
		State       string `json:"state"`
		Utilization struct {
			MemoryBytes int64   `json:"memory_bytes"`
			CPUAbsolute float64 `json:"cpu_absolute"`
			DiskBytes   int64   `json:"disk_bytes"`
			State       string  `json:"state"`
			Network     struct {
				Rx int64 `json:"rx_bytes"`
				Tx int64 `json:"tx_bytes"`
			} `json:"network"`
		} `json:"utilization"`
	}
	if json.Unmarshal(body, &list) != nil {
		return
	}
	s.Utilization = true
	s.ServersTotal = len(list)
	for _, srv := range list {
		state := srv.State
		if state == "" {
			state = srv.Utilization.State
		}
		if strings.EqualFold(state, "running") || strings.EqualFold(state, "starting") {
			s.ServersRunning++
		}
		s.MemoryUsedBytes += srv.Utilization.MemoryBytes
		s.CPUUsed += srv.Utilization.CPUAbsolute
		s.DiskUsedBytes += srv.Utilization.DiskBytes
		s.NetworkRxBytes += srv.Utilization.Network.Rx
		s.NetworkTxBytes += srv.Utilization.Network.Tx
	}
}
