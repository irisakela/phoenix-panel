// Package infra serves the admin infrastructure map: every location, node,
// server and database host with how they connect, the nodes' live health,
// and a list of the bottlenecks it finds (GET /api/phoenix/admin/infrastructure).
//
// It only reads what other packages already collect: node health checks
// (phoenix_node_status, phoenix_node_checks) and server samples
// (phoenix_server_stats). It never calls Wings itself, so the page is cheap
// to poll.
package infra

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/nodehealth"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/stats"
)

// Thresholds for bottlenecks. A ratio is use against capacity.
const (
	WarnRatio     = 0.85
	CriticalRatio = 0.95
	WarnLatency   = 300  // ms
	CritLatency   = 1000 // ms
	WarnUptime    = 99.0 // % over 24h
	CritUptime    = 95.0
	WarnFreePorts = 0.10 // share of a node's ports still free
)

// sampleWindow is how far back a server sample counts as live.
const sampleWindow = 5 * time.Minute

// Handler serves the map.
type Handler struct {
	DB       *sqlx.DB
	Settings *settings.Store
	Log      *slog.Logger
	Now      func() time.Time
}

// AdminRoutes registers GET /. The caller requires a root admin.
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/", api.Wrap(h.Log, h.get))
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Map is the response body's data.
type Map struct {
	GeneratedAt   time.Time  `json:"generated_at"`
	HealthEnabled bool       `json:"health_enabled"`
	StatsEnabled  bool       `json:"stats_enabled"`
	Summary       Summary    `json:"summary"`
	Locations     []Location `json:"locations"`
	Nodes         []Node     `json:"nodes"`
	Servers       []Server   `json:"servers"`
	DatabaseHosts []DBHost   `json:"database_hosts"`
	Bottlenecks   []Issue    `json:"bottlenecks"`
}

// Summary counts things for the header of the page.
type Summary struct {
	Nodes          int     `json:"nodes"`
	NodesOnline    int     `json:"nodes_online"`
	NodesOffline   int     `json:"nodes_offline"`
	Servers        int     `json:"servers"`
	ServersRunning int     `json:"servers_running"`
	Critical       int     `json:"critical"`
	Warnings       int     `json:"warnings"`
	RxRate         float64 `json:"rx_rate"`
	TxRate         float64 `json:"tx_rate"`
}

// Location groups nodes.
type Location struct {
	ID    uint32  `json:"id" db:"id"`
	Short string  `json:"short" db:"short"`
	Long  *string `json:"long" db:"long"`
}

// Node is one Wings machine and what is known about it.
type Node struct {
	ID           uint32   `json:"id"`
	Name         string   `json:"name"`
	LocationID   uint32   `json:"location_id"`
	FQDN         string   `json:"fqdn"`
	Scheme       string   `json:"scheme"`
	BehindProxy  bool     `json:"behind_proxy"`
	DaemonListen uint16   `json:"daemon_listen"`
	DaemonSFTP   uint16   `json:"daemon_sftp"`
	Maintenance  bool     `json:"maintenance"`
	Status       string   `json:"status"` // online, offline, maintenance or unknown
	CheckedAt    *string  `json:"checked_at"`
	LatencyMS    *int64   `json:"latency_ms"`
	Uptime24h    *float64 `json:"uptime_24h"`
	Version      *string  `json:"version"`
	Error        *string  `json:"error"`
	// Hardware and live use, from the last health check.
	CPUThreads      int     `json:"cpu_threads"`
	MemoryBytes     int64   `json:"memory_bytes"`
	CPUUsed         float64 `json:"cpu_used"`
	MemoryUsedBytes int64   `json:"memory_used_bytes"`
	DiskUsedBytes   int64   `json:"disk_used_bytes"`
	Utilization     bool    `json:"utilization"`
	// Network throughput of the node's servers (bytes per second), from
	// the last two samples of each; nil without samples.
	RxRate *float64 `json:"rx_rate"`
	TxRate *float64 `json:"tx_rate"`
	// What the panel has assigned, in MB, against the node's limits.
	Servers            int   `json:"servers"`
	MemoryAllocated    int64 `json:"memory_allocated"`
	DiskAllocated      int64 `json:"disk_allocated"`
	MemoryLimit        int64 `json:"memory_limit"`
	DiskLimit          int64 `json:"disk_limit"`
	MemoryOverallocate int64 `json:"memory_overallocate"`
	DiskOverallocate   int64 `json:"disk_overallocate"`
	// Ports (allocations) by IP address.
	Addresses []Address `json:"addresses"`
	// Load is the highest of the node's use ratios (0 to 1 and above), for
	// colouring it on the map.
	Load float64 `json:"load"`
}

// Address is an IP of a node with its ports.
type Address struct {
	IP    string  `json:"ip"`
	Alias *string `json:"alias"`
	Ports int     `json:"ports"`
	Used  int     `json:"used"`
}

// Server is a game server and where it runs.
type Server struct {
	ID         uint32   `json:"id"`
	Identifier string   `json:"identifier"`
	Name       string   `json:"name"`
	NodeID     uint32   `json:"node_id"`
	Status     *string  `json:"status"` // the panel's status (installing, suspended, ...)
	State      string   `json:"state"`  // Wings' power state, or unknown
	Address    string   `json:"address"`
	CPU        *float64 `json:"cpu"`
	CPULimit   uint32   `json:"cpu_limit"`
	Memory     *int64   `json:"memory_bytes"`
	MemoryMB   uint32   `json:"memory_limit"`
	RxRate     *float64 `json:"rx_rate"`
	TxRate     *float64 `json:"tx_rate"`
	Databases  int      `json:"databases"`
	DBHostIDs  []uint32 `json:"database_host_ids"`
	Allocation int      `json:"allocations"`
}

// DBHost is a database host and the node it is linked to.
type DBHost struct {
	ID           uint32  `json:"id" db:"id"`
	Name         string  `json:"name" db:"name"`
	Host         string  `json:"host" db:"host"`
	Port         uint32  `json:"port" db:"port"`
	NodeID       *uint32 `json:"node_id" db:"node_id"`
	MaxDatabases *uint32 `json:"max_databases" db:"max_databases"`
	Databases    int     `json:"databases" db:"databases_count"`
}

// Issue is one bottleneck. Kind names it for the page's translations;
// Value and Limit are in the kind's unit.
type Issue struct {
	Severity string   `json:"severity"` // critical, warning or info
	Kind     string   `json:"kind"`
	NodeID   *uint32  `json:"node_id,omitempty"`
	ServerID *uint32  `json:"server_id,omitempty"`
	HostID   *uint32  `json:"database_host_id,omitempty"`
	Value    float64  `json:"value"`
	Limit    *float64 `json:"limit,omitempty"`
	// Ratio orders issues of the same severity (worst first).
	Ratio float64 `json:"ratio"`
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	m, err := h.Build(r.Context())
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": m})
	return nil
}

type nodeRow struct {
	ID           uint32     `db:"id"`
	Name         string     `db:"name"`
	LocationID   uint32     `db:"location_id"`
	FQDN         string     `db:"fqdn"`
	Scheme       string     `db:"scheme"`
	BehindProxy  bool       `db:"behind_proxy"`
	Maintenance  bool       `db:"maintenance_mode"`
	Memory       int64      `db:"memory"`
	MemoryOver   int64      `db:"memory_overallocate"`
	Disk         int64      `db:"disk"`
	DiskOver     int64      `db:"disk_overallocate"`
	DaemonListen uint16     `db:"daemonListen"`
	DaemonSFTP   uint16     `db:"daemonSFTP"`
	Online       *bool      `db:"online"`
	CheckedAt    *time.Time `db:"checked_at"`
	LatencyMS    *int64     `db:"latency_ms"`
	Version      *string    `db:"version"`
	Stats        *string    `db:"stats"`
	Error        *string    `db:"error"`
}

type serverRow struct {
	ID         uint32  `db:"id"`
	Identifier string  `db:"uuidShort"`
	Name       string  `db:"name"`
	NodeID     uint32  `db:"node_id"`
	Status     *string `db:"status"`
	Memory     uint32  `db:"memory"`
	Disk       uint32  `db:"disk"`
	CPU        uint32  `db:"cpu"`
	IP         *string `db:"ip"`
	IPAlias    *string `db:"ip_alias"`
	Port       *uint32 `db:"port"`
}

// Build gathers the map.
func (h *Handler) Build(ctx context.Context) (*Map, error) {
	now := h.now()
	m := &Map{
		GeneratedAt:   now.UTC(),
		HealthEnabled: h.Settings.Bool(ctx, nodehealth.KeyEnabled),
		StatsEnabled:  h.Settings.Bool(ctx, stats.KeyEnabled),
		Locations:     []Location{},
		Nodes:         []Node{},
		Servers:       []Server{},
		DatabaseHosts: []DBHost{},
		Bottlenecks:   []Issue{},
	}
	if err := h.DB.SelectContext(ctx, &m.Locations, "SELECT id, short, `long` FROM locations ORDER BY short"); err != nil {
		return nil, err
	}

	var nodes []nodeRow
	if err := h.DB.SelectContext(ctx, &nodes, `SELECT nodes.id, nodes.name, nodes.location_id, nodes.fqdn, nodes.scheme, nodes.behind_proxy,
		nodes.maintenance_mode, nodes.memory, nodes.memory_overallocate, nodes.disk, nodes.disk_overallocate, nodes.daemonListen, nodes.daemonSFTP,
		s.online, s.checked_at, s.latency_ms, s.version, s.stats, s.error
		FROM nodes LEFT JOIN phoenix_node_status s ON s.node_id = nodes.id ORDER BY nodes.name`); err != nil {
		return nil, err
	}

	var uptimes []struct {
		NodeID uint32  `db:"node_id"`
		Up     float64 `db:"up"`
	}
	if err := h.DB.SelectContext(ctx, &uptimes, "SELECT node_id, AVG(online) * 100 AS up FROM phoenix_node_checks WHERE checked_at >= ? GROUP BY node_id", now.Add(-24*time.Hour)); err != nil {
		return nil, err
	}
	uptime := map[uint32]float64{}
	for _, u := range uptimes {
		uptime[u.NodeID] = u.Up
	}

	var addrs []struct {
		NodeID uint32  `db:"node_id"`
		IP     string  `db:"ip"`
		Alias  *string `db:"ip_alias"`
		Ports  int     `db:"ports"`
		Used   int     `db:"used"`
	}
	if err := h.DB.SelectContext(ctx, &addrs, `SELECT node_id, ip, MAX(ip_alias) AS ip_alias, COUNT(*) AS ports, COUNT(server_id) AS used
		FROM allocations GROUP BY node_id, ip ORDER BY node_id, ip`); err != nil {
		return nil, err
	}
	byNodeAddr := map[uint32][]Address{}
	for _, a := range addrs {
		byNodeAddr[a.NodeID] = append(byNodeAddr[a.NodeID], Address{IP: a.IP, Alias: a.Alias, Ports: a.Ports, Used: a.Used})
	}

	var servers []serverRow
	if err := h.DB.SelectContext(ctx, &servers, `SELECT servers.id, servers.uuidShort, servers.name, servers.node_id, servers.status,
		servers.memory, servers.disk, servers.cpu, allocations.ip, allocations.ip_alias, allocations.port
		FROM servers LEFT JOIN allocations ON allocations.id = servers.allocation_id ORDER BY servers.name`); err != nil {
		return nil, err
	}
	var allocCounts []struct {
		ServerID uint32 `db:"server_id"`
		N        int    `db:"n"`
	}
	if err := h.DB.SelectContext(ctx, &allocCounts, "SELECT server_id, COUNT(*) AS n FROM allocations WHERE server_id IS NOT NULL GROUP BY server_id"); err != nil {
		return nil, err
	}
	allocs := map[uint32]int{}
	for _, a := range allocCounts {
		allocs[a.ServerID] = a.N
	}
	var dbLinks []struct {
		ServerID uint32 `db:"server_id"`
		HostID   uint32 `db:"database_host_id"`
		N        int    `db:"n"`
	}
	if err := h.DB.SelectContext(ctx, &dbLinks, "SELECT server_id, database_host_id, COUNT(*) AS n FROM `databases` GROUP BY server_id, database_host_id ORDER BY server_id, database_host_id"); err != nil {
		return nil, err
	}
	if err := h.DB.SelectContext(ctx, &m.DatabaseHosts, "SELECT database_hosts.id, database_hosts.name, database_hosts.host, database_hosts.port, database_hosts.node_id, database_hosts.max_databases, "+
		"(SELECT COUNT(*) FROM `databases` WHERE databases.database_host_id = database_hosts.id) AS databases_count FROM database_hosts ORDER BY database_hosts.name"); err != nil {
		return nil, err
	}

	live, err := h.samples(ctx, now)
	if err != nil {
		return nil, err
	}

	nodeIdx := map[uint32]int{}
	for _, x := range nodes {
		n := Node{
			ID: x.ID, Name: x.Name, LocationID: x.LocationID, FQDN: x.FQDN, Scheme: x.Scheme, BehindProxy: x.BehindProxy,
			DaemonListen: x.DaemonListen, DaemonSFTP: x.DaemonSFTP, Maintenance: x.Maintenance,
			LatencyMS: x.LatencyMS, Version: x.Version, Error: x.Error,
			MemoryLimit: x.Memory, DiskLimit: x.Disk, MemoryOverallocate: x.MemoryOver, DiskOverallocate: x.DiskOver,
			Addresses: byNodeAddr[x.ID],
		}
		if n.Addresses == nil {
			n.Addresses = []Address{}
		}
		switch {
		case x.Online == nil:
			n.Status = "unknown"
		case !*x.Online:
			n.Status = "offline"
		case x.Maintenance:
			n.Status = "maintenance"
		default:
			n.Status = "online"
		}
		if x.CheckedAt != nil {
			s := x.CheckedAt.UTC().Format(time.RFC3339)
			n.CheckedAt = &s
		}
		if v, ok := uptime[x.ID]; ok {
			n.Uptime24h = &v
		}
		if x.Stats != nil {
			var s nodehealth.Stats
			if json.Unmarshal([]byte(*x.Stats), &s) == nil {
				n.CPUThreads, n.MemoryBytes = s.CPUThreads, s.MemoryBytes
				// Live use is only meaningful while the node answers.
				if n.Status == "online" || n.Status == "maintenance" {
					n.Utilization = s.Utilization
					n.CPUUsed, n.MemoryUsedBytes, n.DiskUsedBytes = s.CPUUsed, s.MemoryUsedBytes, s.DiskUsedBytes
				}
			}
		}
		nodeIdx[x.ID] = len(m.Nodes)
		m.Nodes = append(m.Nodes, n)
	}

	srvIdx := map[uint32]int{}
	for _, x := range servers {
		s := Server{
			ID: x.ID, Identifier: x.Identifier, Name: x.Name, NodeID: x.NodeID, Status: x.Status, State: "unknown",
			CPULimit: x.CPU, MemoryMB: x.Memory, Allocation: allocs[x.ID], DBHostIDs: []uint32{},
		}
		if x.IP != nil && x.Port != nil {
			host := *x.IP
			if x.IPAlias != nil && *x.IPAlias != "" {
				host = *x.IPAlias
			}
			s.Address = net.JoinHostPort(host, strconv.FormatUint(uint64(*x.Port), 10))
		}
		if l, ok := live[x.ID]; ok {
			s.State = l.state
			cpu, mem := l.cpu, l.memory
			s.CPU, s.Memory = &cpu, &mem
			if l.rates {
				rx, tx := l.rx, l.tx
				s.RxRate, s.TxRate = &rx, &tx
			}
		}
		if i, ok := nodeIdx[x.NodeID]; ok {
			n := &m.Nodes[i]
			n.Servers++
			n.MemoryAllocated += int64(x.Memory)
			n.DiskAllocated += int64(x.Disk)
			if s.RxRate != nil {
				n.RxRate = add(n.RxRate, *s.RxRate)
				n.TxRate = add(n.TxRate, *s.TxRate)
			}
			// A node that is down takes its servers with it.
			if n.Status == "offline" {
				s.State = "unknown"
			}
		}
		srvIdx[x.ID] = len(m.Servers)
		m.Servers = append(m.Servers, s)
	}
	for _, l := range dbLinks {
		if i, ok := srvIdx[l.ServerID]; ok {
			m.Servers[i].Databases += l.N
			m.Servers[i].DBHostIDs = append(m.Servers[i].DBHostIDs, l.HostID)
		}
	}

	for i := range m.Nodes {
		n := &m.Nodes[i]
		n.Load = nodeLoad(n)
		m.Bottlenecks = append(m.Bottlenecks, nodeIssues(n)...)
		m.Summary.Nodes++
		switch n.Status {
		case "online", "maintenance":
			m.Summary.NodesOnline++
		case "offline":
			m.Summary.NodesOffline++
		}
		if n.RxRate != nil {
			m.Summary.RxRate += *n.RxRate
			m.Summary.TxRate += *n.TxRate
		}
	}
	for i := range m.Servers {
		s := &m.Servers[i]
		m.Summary.Servers++
		if stats.Up(s.State) {
			m.Summary.ServersRunning++
		}
		m.Bottlenecks = append(m.Bottlenecks, serverIssues(s)...)
	}
	for i := range m.DatabaseHosts {
		m.Bottlenecks = append(m.Bottlenecks, hostIssues(&m.DatabaseHosts[i])...)
	}
	SortIssues(m.Bottlenecks)
	for _, is := range m.Bottlenecks {
		switch is.Severity {
		case "critical":
			m.Summary.Critical++
		case "warning":
			m.Summary.Warnings++
		}
	}
	return m, nil
}

type liveServer struct {
	state  string
	cpu    float64
	memory int64
	rx, tx float64
	rates  bool
}

// samples returns each server's latest sample from the last few minutes,
// with network rates from the sample before it.
func (h *Handler) samples(ctx context.Context, now time.Time) (map[uint32]*liveServer, error) {
	var rows []stats.Sample
	if err := h.DB.SelectContext(ctx, &rows, `SELECT server_id, recorded_at, state, cpu, memory_bytes, memory_limit_bytes, disk_bytes, rx_bytes, tx_bytes, uptime_ms
		FROM phoenix_server_stats WHERE recorded_at >= ? ORDER BY server_id, recorded_at`, now.Add(-sampleWindow)); err != nil {
		return nil, err
	}
	out := map[uint32]*liveServer{}
	var prev *stats.Sample
	for i := range rows {
		cur := &rows[i]
		l := &liveServer{state: cur.State, cpu: cur.CPU, memory: cur.MemoryBytes}
		if prev != nil && prev.ServerID == cur.ServerID {
			if dt := cur.At.Sub(prev.At).Seconds(); dt > 0 && cur.RxBytes >= prev.RxBytes && cur.TxBytes >= prev.TxBytes {
				l.rx = float64(cur.RxBytes-prev.RxBytes) / dt
				l.tx = float64(cur.TxBytes-prev.TxBytes) / dt
				l.rates = true
			}
		}
		out[cur.ServerID] = l
		prev = cur
	}
	return out, nil
}

func add(p *float64, v float64) *float64 {
	if p == nil {
		return &v
	}
	x := *p + v
	return &x
}

// capacity is a node limit with its overallocation (a negative percentage
// turns the check off).
func capacity(limit, over int64) float64 {
	if limit <= 0 || over < 0 {
		return 0
	}
	return float64(limit) * (1 + float64(over)/100)
}

// ratios are the node's use ratios by issue kind.
func ratios(n *Node) map[string][2]float64 {
	out := map[string][2]float64{}
	if c := capacity(n.MemoryLimit, n.MemoryOverallocate); c > 0 {
		out["memory_allocated"] = [2]float64{float64(n.MemoryAllocated), c}
	}
	if c := capacity(n.DiskLimit, n.DiskOverallocate); c > 0 {
		out["disk_allocated"] = [2]float64{float64(n.DiskAllocated), c}
	}
	if n.Utilization && n.MemoryBytes > 0 {
		out["memory_used"] = [2]float64{float64(n.MemoryUsedBytes), float64(n.MemoryBytes)}
	}
	if n.Utilization && n.CPUThreads > 0 {
		out["cpu_used"] = [2]float64{n.CPUUsed, float64(n.CPUThreads) * 100}
	}
	ports, used := 0, 0
	for _, a := range n.Addresses {
		ports += a.Ports
		used += a.Used
	}
	if ports > 0 {
		out["ports"] = [2]float64{float64(used), float64(ports)}
	}
	return out
}

func nodeLoad(n *Node) float64 {
	load := 0.0
	for _, r := range ratios(n) {
		if v := r[0] / r[1]; v > load {
			load = v
		}
	}
	return load
}

func nodeIssues(n *Node) []Issue {
	id := n.ID
	var out []Issue
	switch n.Status {
	case "offline":
		out = append(out, Issue{Severity: "critical", Kind: "node_offline", NodeID: &id, Ratio: 2})
	case "maintenance":
		out = append(out, Issue{Severity: "info", Kind: "node_maintenance", NodeID: &id})
	}
	for kind, r := range ratios(n) {
		ratio := r[0] / r[1]
		var sev string
		switch {
		case kind == "ports" && r[0] >= r[1]:
			sev = "critical"
		case kind == "ports" && (r[1]-r[0])/r[1] < WarnFreePorts:
			sev = "warning"
		case kind == "ports":
		case ratio >= CriticalRatio:
			sev = "critical"
		case ratio >= WarnRatio:
			sev = "warning"
		}
		if sev != "" {
			limit := r[1]
			out = append(out, Issue{Severity: sev, Kind: kind, NodeID: &id, Value: r[0], Limit: &limit, Ratio: ratio})
		}
	}
	if n.LatencyMS != nil && n.Status != "offline" {
		l := float64(*n.LatencyMS)
		switch {
		case l >= CritLatency:
			out = append(out, Issue{Severity: "critical", Kind: "latency", NodeID: &id, Value: l, Ratio: l / CritLatency})
		case l >= WarnLatency:
			out = append(out, Issue{Severity: "warning", Kind: "latency", NodeID: &id, Value: l, Ratio: l / CritLatency})
		}
	}
	if n.Uptime24h != nil && n.Status != "offline" {
		u := *n.Uptime24h
		switch {
		case u < CritUptime:
			out = append(out, Issue{Severity: "critical", Kind: "uptime", NodeID: &id, Value: u, Ratio: 1 - u/100})
		case u < WarnUptime:
			out = append(out, Issue{Severity: "warning", Kind: "uptime", NodeID: &id, Value: u, Ratio: 1 - u/100})
		}
	}
	return out
}

// serverIssues flags a running server held at its CPU or memory limit.
func serverIssues(s *Server) []Issue {
	if !stats.Up(s.State) {
		return nil
	}
	id, node := s.ID, s.NodeID
	var out []Issue
	check := func(kind string, v, limit float64) {
		if limit <= 0 {
			return
		}
		ratio := v / limit
		sev := ""
		switch {
		case ratio >= CriticalRatio:
			sev = "critical"
		case ratio >= WarnRatio:
			sev = "warning"
		}
		if sev != "" {
			out = append(out, Issue{Severity: sev, Kind: kind, ServerID: &id, NodeID: &node, Value: v, Limit: &limit, Ratio: ratio})
		}
	}
	if s.CPU != nil {
		check("server_cpu", *s.CPU, float64(s.CPULimit))
	}
	if s.Memory != nil {
		check("server_memory", float64(*s.Memory), float64(s.MemoryMB)*1024*1024)
	}
	return out
}

func hostIssues(h *DBHost) []Issue {
	if h.MaxDatabases == nil || *h.MaxDatabases == 0 {
		return nil
	}
	limit := float64(*h.MaxDatabases)
	ratio := float64(h.Databases) / limit
	sev := ""
	switch {
	case ratio >= 1:
		sev = "critical"
	case ratio >= WarnRatio:
		sev = "warning"
	default:
		return nil
	}
	id := h.ID
	return []Issue{{Severity: sev, Kind: "database_host", HostID: &id, NodeID: h.NodeID, Value: float64(h.Databases), Limit: &limit, Ratio: ratio}}
}

var severityRank = map[string]int{"critical": 0, "warning": 1, "info": 2}

// SortIssues orders issues by severity, then worst ratio first, then kind.
func SortIssues(is []Issue) {
	sort.SliceStable(is, func(i, j int) bool {
		a, b := is[i], is[j]
		if severityRank[a.Severity] != severityRank[b.Severity] {
			return severityRank[a.Severity] < severityRank[b.Severity]
		}
		if a.Ratio != b.Ratio {
			return a.Ratio > b.Ratio
		}
		return a.Kind < b.Kind
	})
}
