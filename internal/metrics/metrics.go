// Package metrics serves /metrics in the Prometheus text format: request
// counts and durations, and the panel's users, servers and nodes with the
// latest resource samples. It is off until PHOENIX_METRICS_TOKEN is set, and
// scrapers send that token as a bearer token.
package metrics

import (
	"context"
	"crypto/subtle"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/version"
)

// buckets are the request duration histogram's upper bounds in seconds.
var buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type reqKey struct {
	area, method, code string
}

type histogram struct {
	counts []uint64 // per bucket, not cumulative
	sum    float64
	count  uint64
}

// Metrics collects request metrics and serves the endpoint.
type Metrics struct {
	DB    *sqlx.DB
	Token string
	Log   *slog.Logger

	started time.Time
	once    sync.Once
	mu      sync.Mutex
	reqs    map[reqKey]uint64
	dur     map[string]*histogram // by area
}

func (m *Metrics) init() {
	m.once.Do(func() {
		m.started = time.Now()
		m.reqs = map[reqKey]uint64{}
		m.dur = map[string]*histogram{}
	})
}

// area groups request paths, keeping the number of label values small.
func area(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/client"):
		return "client_api"
	case strings.HasPrefix(path, "/api/application"):
		return "application_api"
	case strings.HasPrefix(path, "/api/remote"):
		return "wings"
	case strings.HasPrefix(path, "/api/"):
		return "phoenix_api"
	case strings.HasPrefix(path, "/auth"):
		return "auth"
	case strings.HasPrefix(path, "/dav"):
		return "drive"
	case strings.HasPrefix(path, "/assets/"), strings.HasPrefix(path, "/extensions/"):
		return "static"
	case path == "/metrics":
		return "metrics"
	}
	return "web"
}

// Middleware counts requests. Websockets and downloads count when they end.
func (m *Metrics) Middleware(next http.Handler) http.Handler {
	m.init()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		a := area(r.URL.Path)
		secs := time.Since(start).Seconds()
		k := reqKey{a, method(r.Method), strconv.Itoa(status/100) + "xx"}
		m.mu.Lock()
		m.reqs[k]++
		h := m.dur[a]
		if h == nil {
			h = &histogram{counts: make([]uint64, len(buckets))}
			m.dur[a] = h
		}
		for i, b := range buckets {
			if secs <= b {
				h.counts[i]++
				break
			}
		}
		h.sum += secs
		h.count++
		m.mu.Unlock()
	})
}

func method(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return m
	}
	return "OTHER"
}

// Enabled reports whether the endpoint is on.
func (m *Metrics) Enabled() bool { return m.Token != "" }

// ServeHTTP answers GET /metrics.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.init()
	if !m.Enabled() {
		http.NotFound(w, r)
		return
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(got), []byte(m.Token)) != 1 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="phoenix-metrics"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	m.Write(ctx, w)
}

// Write writes every metric.
func (m *Metrics) Write(ctx context.Context, w io.Writer) {
	m.init()
	p := &printer{w: w}
	p.help("phoenix_build_info", "gauge", "The running Phoenix version.")
	p.sample("phoenix_build_info", labels("version", version.Version, "commit", version.Commit, "go", runtime.Version()), 1)
	p.help("phoenix_start_time_seconds", "gauge", "When this Phoenix process started, as a Unix time.")
	p.sample("phoenix_start_time_seconds", "", float64(m.started.Unix()))
	p.help("phoenix_goroutines", "gauge", "Goroutines of the Phoenix process.")
	p.sample("phoenix_goroutines", "", float64(runtime.NumGoroutine()))
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	p.help("phoenix_memory_heap_bytes", "gauge", "Heap memory in use by the Phoenix process.")
	p.sample("phoenix_memory_heap_bytes", "", float64(mem.HeapAlloc))

	m.writeRequests(p)
	if m.DB != nil {
		m.writePanel(ctx, p)
	}
}

func (m *Metrics) writeRequests(p *printer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]reqKey, 0, len(m.reqs))
	for k := range m.reqs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		return a.area+a.method+a.code < b.area+b.method+b.code
	})
	p.help("phoenix_http_requests_total", "counter", "HTTP requests by area of the panel, method and status class.")
	for _, k := range keys {
		p.sample("phoenix_http_requests_total", labels("area", k.area, "method", k.method, "code", k.code), float64(m.reqs[k]))
	}
	areas := make([]string, 0, len(m.dur))
	for a := range m.dur {
		areas = append(areas, a)
	}
	sort.Strings(areas)
	p.help("phoenix_http_request_duration_seconds", "histogram", "How long HTTP requests took, by area of the panel.")
	for _, a := range areas {
		h := m.dur[a]
		var cum uint64
		for i, b := range buckets {
			cum += h.counts[i]
			p.sample("phoenix_http_request_duration_seconds_bucket", labels("area", a, "le", strconv.FormatFloat(b, 'g', -1, 64)), float64(cum))
		}
		p.sample("phoenix_http_request_duration_seconds_bucket", labels("area", a, "le", "+Inf"), float64(h.count))
		p.sample("phoenix_http_request_duration_seconds_sum", labels("area", a), h.sum)
		p.sample("phoenix_http_request_duration_seconds_count", labels("area", a), float64(h.count))
	}
}

func (m *Metrics) writePanel(ctx context.Context, p *printer) {
	var users, admins int
	if err := m.DB.GetContext(ctx, &users, "SELECT COUNT(*) FROM users"); err == nil {
		_ = m.DB.GetContext(ctx, &admins, "SELECT COUNT(*) FROM users WHERE root_admin = 1")
		p.help("phoenix_users", "gauge", "Panel accounts.")
		p.sample("phoenix_users", labels("role", "admin"), float64(admins))
		p.sample("phoenix_users", labels("role", "user"), float64(users-admins))
	}

	var byStatus []struct {
		Status *string `db:"status"`
		N      int     `db:"n"`
	}
	if err := m.DB.SelectContext(ctx, &byStatus, "SELECT status, COUNT(*) AS n FROM servers GROUP BY status"); err == nil {
		p.help("phoenix_servers", "gauge", "Servers by panel status (ok, installing, suspended, ...).")
		for _, s := range byStatus {
			st := "ok"
			if s.Status != nil && *s.Status != "" {
				st = *s.Status
			}
			p.sample("phoenix_servers", labels("status", st), float64(s.N))
		}
	}

	var nodes []struct {
		ID        uint32   `db:"id"`
		Name      string   `db:"name"`
		Online    *bool    `db:"online"`
		LatencyMS *float64 `db:"latency_ms"`
		Servers   int      `db:"servers"`
	}
	if err := m.DB.SelectContext(ctx, &nodes, `SELECT n.id, n.name, s.online, s.latency_ms,
		(SELECT COUNT(*) FROM servers WHERE node_id = n.id) AS servers
		FROM nodes n LEFT JOIN phoenix_node_status s ON s.node_id = n.id ORDER BY n.id`); err == nil {
		p.help("phoenix_node_up", "gauge", "1 when the node answered its last health check, 0 when not, -1 when never checked.")
		for _, n := range nodes {
			v := -1.0
			if n.Online != nil {
				v = 0
				if *n.Online {
					v = 1
				}
			}
			p.sample("phoenix_node_up", labels("node", n.Name, "node_id", strconv.Itoa(int(n.ID))), v)
		}
		p.help("phoenix_node_latency_seconds", "gauge", "How long the node's last health check took.")
		for _, n := range nodes {
			if n.LatencyMS != nil {
				p.sample("phoenix_node_latency_seconds", labels("node", n.Name, "node_id", strconv.Itoa(int(n.ID))), *n.LatencyMS/1000)
			}
		}
		p.help("phoenix_node_servers", "gauge", "Servers on the node.")
		for _, n := range nodes {
			p.sample("phoenix_node_servers", labels("node", n.Name, "node_id", strconv.Itoa(int(n.ID))), float64(n.Servers))
		}
	} else if m.Log != nil {
		m.Log.Debug("metrics: reading nodes failed", "error", err)
	}

	// The newest sample of each server from the last ten minutes.
	var samples []struct {
		UUID   string  `db:"uuidShort"`
		Name   string  `db:"name"`
		Node   string  `db:"node"`
		State  string  `db:"state"`
		CPU    float64 `db:"cpu"`
		Memory int64   `db:"memory_bytes"`
		Disk   int64   `db:"disk_bytes"`
		Rx     int64   `db:"rx_bytes"`
		Tx     int64   `db:"tx_bytes"`
		Uptime int64   `db:"uptime_ms"`
	}
	err := m.DB.SelectContext(ctx, &samples, `SELECT sv.uuidShort, sv.name, n.name AS node, st.state, st.cpu, st.memory_bytes, st.disk_bytes, st.rx_bytes, st.tx_bytes, st.uptime_ms
		FROM phoenix_server_stats st
		JOIN (SELECT server_id, MAX(recorded_at) AS at FROM phoenix_server_stats WHERE recorded_at > ? GROUP BY server_id) last
		  ON last.server_id = st.server_id AND last.at = st.recorded_at
		JOIN servers sv ON sv.id = st.server_id JOIN nodes n ON n.id = sv.node_id
		ORDER BY sv.id`, time.Now().UTC().Add(-10*time.Minute))
	if err != nil {
		return
	}
	type gauge struct {
		name, help string
		value      func(i int) float64
	}
	gauges := []gauge{
		{"phoenix_server_running", "1 when the server is running or starting.", func(i int) float64 {
			if s := strings.ToLower(samples[i].State); s == "running" || s == "starting" {
				return 1
			}
			return 0
		}},
		{"phoenix_server_cpu_percent", "CPU use, 100 per core.", func(i int) float64 { return samples[i].CPU }},
		{"phoenix_server_memory_bytes", "Memory in use.", func(i int) float64 { return float64(samples[i].Memory) }},
		{"phoenix_server_disk_bytes", "Disk space in use.", func(i int) float64 { return float64(samples[i].Disk) }},
		{"phoenix_server_network_rx_bytes", "Bytes received since the server started.", func(i int) float64 { return float64(samples[i].Rx) }},
		{"phoenix_server_network_tx_bytes", "Bytes sent since the server started.", func(i int) float64 { return float64(samples[i].Tx) }},
		{"phoenix_server_uptime_seconds", "Seconds since the server started.", func(i int) float64 { return float64(samples[i].Uptime) / 1000 }},
	}
	for _, g := range gauges {
		p.help(g.name, "gauge", g.help+" From the graphs' latest sample.")
		for i, s := range samples {
			p.sample(g.name, labels("server", s.UUID, "name", s.Name, "node", s.Node), g.value(i))
		}
	}
}

type printer struct{ w io.Writer }

func (p *printer) help(name, typ, text string) {
	fmt.Fprintf(p.w, "# HELP %s %s\n# TYPE %s %s\n", name, text, name, typ)
}

func (p *printer) sample(name, labels string, v float64) {
	fmt.Fprintf(p.w, "%s%s %s\n", name, labels, strconv.FormatFloat(v, 'g', -1, 64))
}

var escaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// labels formats name/value pairs as {a="b",...}.
func labels(kv ...string) string {
	var b strings.Builder
	b.WriteByte('{')
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(kv[i])
		b.WriteString(`="`)
		b.WriteString(escaper.Replace(kv[i+1]))
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}
