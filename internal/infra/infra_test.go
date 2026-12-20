package infra

import (
	"context"
	"testing"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
)

func TestNodeIssues(t *testing.T) {
	lat := int64(1200)
	up := 97.0
	n := &Node{
		ID: 7, Status: "online", LatencyMS: &lat, Uptime24h: &up,
		MemoryLimit: 1000, MemoryAllocated: 960, // 96% of capacity
		DiskLimit: 1000, DiskOverallocate: -1, DiskAllocated: 5000, // check turned off
		Utilization: true, CPUThreads: 4, CPUUsed: 350, // 87.5%
		Addresses: []Address{{IP: "10.0.0.1", Ports: 10, Used: 10}},
	}
	got := map[string]string{}
	for _, is := range nodeIssues(n) {
		got[is.Kind] = is.Severity
	}
	want := map[string]string{"memory_allocated": "critical", "cpu_used": "warning", "ports": "critical", "latency": "critical", "uptime": "warning"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	if _, ok := got["disk_allocated"]; ok {
		t.Error("disk was flagged although overallocation checks are off")
	}
	if l := nodeLoad(n); l < 0.99 {
		t.Errorf("load = %v", l)
	}

	off := &Node{ID: 8, Status: "offline", LatencyMS: &lat}
	is := nodeIssues(off)
	if len(is) != 1 || is[0].Kind != "node_offline" {
		t.Errorf("offline issues = %+v", is)
	}
}

func TestSortIssues(t *testing.T) {
	is := []Issue{
		{Severity: "info", Kind: "node_maintenance"},
		{Severity: "warning", Kind: "cpu_used", Ratio: 0.9},
		{Severity: "critical", Kind: "ports", Ratio: 1},
		{Severity: "critical", Kind: "node_offline", Ratio: 2},
	}
	SortIssues(is)
	order := []string{"node_offline", "ports", "cpu_used", "node_maintenance"}
	for i, k := range order {
		if is[i].Kind != k {
			t.Fatalf("order = %+v", is)
		}
	}
}

func TestBuild(t *testing.T) {
	db := testdb.Open(t, "infra")
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	db.MustExec("INSERT INTO locations (id, short, `long`) VALUES (1, 'eu', 'Europe'), (2, 'us', NULL)")
	db.MustExec(`INSERT INTO nodes (id, uuid, public, name, location_id, fqdn, scheme, memory, disk, daemon_token_id, daemon_token, daemonListen, daemonSFTP, daemonBase)
		VALUES (1, 'n1', 1, 'alpha', 1, 'alpha.example.com', 'https', 4096, 100000, 't1', 'x', 8080, 2022, '/srv'),
		       (2, 'n2', 1, 'beta', 2, 'beta.example.com', 'https', 8192, 100000, 't2', 'x', 8080, 2022, '/srv')`)
	db.MustExec(`INSERT INTO phoenix_node_status (node_id, online, checked_at, latency_ms, stats) VALUES
		(1, 1, ?, 40, '{"cpu_threads":4,"memory_bytes":8000000000,"memory_used_bytes":7800000000,"cpu_used":20,"utilization":true}'),
		(2, 0, ?, NULL, NULL)`, now, now)
	db.MustExec("INSERT INTO phoenix_node_checks (node_id, checked_at, online, latency_ms) VALUES (1, ?, 1, 40), (2, ?, 0, NULL)", now.Add(-time.Minute), now.Add(-time.Minute))
	db.MustExec("INSERT INTO allocations (id, node_id, ip, ip_alias, port) VALUES (1, 1, '10.0.0.1', 'play.example.com', 25565), (2, 1, '10.0.0.1', NULL, 25566), (3, 2, '10.0.1.1', NULL, 25565)")
	db.MustExec("INSERT INTO nests (id, uuid, author, name) VALUES (1, 'nest', 'a@b.c', 'Minecraft')")
	db.MustExec(`INSERT INTO eggs (id, uuid, nest_id, author, name, docker_images, startup, script_container, script_entry)
		VALUES (1, 'egg', 1, 'a@b.c', 'Paper', '{}', 'java', 'alpine', 'ash')`)
	db.MustExec("INSERT INTO users (id, uuid, username, email, password, use_totp) VALUES (1, 'u', 'dana', 'dana@example.com', 'x', 0)")
	db.MustExec(`INSERT INTO servers (id, uuid, uuidShort, node_id, name, description, owner_id, memory, swap, disk, io, cpu, allocation_id, nest_id, egg_id, startup, image)
		VALUES (1, 'aaaa', 'aaaa0000', 1, 'Survival', '', 1, 1024, 0, 1000, 500, 100, 1, 1, 1, 'java', 'img'),
		       (2, 'bbbb', 'bbbb0000', 2, 'Creative', '', 1, 2048, 0, 1000, 500, 0, 3, 1, 1, 'java', 'img')`)
	db.MustExec("UPDATE allocations SET server_id = 1 WHERE id = 1")
	db.MustExec("UPDATE allocations SET server_id = 2 WHERE id = 3")
	// Two samples a minute apart: 60 KB received, 6 KB sent.
	db.MustExec(`INSERT INTO phoenix_server_stats (server_id, recorded_at, state, cpu, memory_bytes, rx_bytes, tx_bytes) VALUES
		(1, ?, 'running', 50, 500000000, 1000, 100), (1, ?, 'running', 99, 600000000, 61000, 6100),
		(2, ?, 'running', 10, 100, 0, 0)`, now.Add(-2*time.Minute), now.Add(-time.Minute), now.Add(-time.Minute))
	db.MustExec("INSERT INTO database_hosts (id, name, host, port, username, password, max_databases, node_id) VALUES (1, 'db', '10.0.0.5', 3306, 'u', 'p', 1, 1)")
	db.MustExec("INSERT INTO `databases` (server_id, database_host_id, `database`, username, remote, password) VALUES (1, 1, 's1_a', 'u1', '%', 'p')")

	h := &Handler{DB: db, Settings: settings.New(db), Log: testdb.Log(), Now: func() time.Time { return now }}
	m, err := h.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Locations) != 2 || len(m.Nodes) != 2 || len(m.Servers) != 2 || len(m.DatabaseHosts) != 1 {
		t.Fatalf("map = %+v", m)
	}
	a, b := m.Nodes[0], m.Nodes[1]
	if a.Name != "alpha" || a.Status != "online" || a.Servers != 1 || a.MemoryAllocated != 1024 || len(a.Addresses) != 1 || a.Addresses[0].Ports != 2 || a.Addresses[0].Used != 1 {
		t.Errorf("alpha = %+v", a)
	}
	if a.RxRate == nil || *a.RxRate != 1000 || *a.TxRate != 100 {
		t.Errorf("alpha rates = %v %v", a.RxRate, a.TxRate)
	}
	if b.Status != "offline" || b.RxRate != nil {
		t.Errorf("beta = %+v", b)
	}
	s1, s2 := m.Servers[1], m.Servers[0] // ordered by name: Creative, Survival
	if s1.Name != "Survival" || s1.State != "running" || s1.Address != "play.example.com:25565" || s1.Databases != 1 || len(s1.DBHostIDs) != 1 {
		t.Errorf("survival = %+v", s1)
	}
	if s2.State != "unknown" {
		t.Errorf("a server on an offline node is %q", s2.State)
	}
	if m.Summary.NodesOnline != 1 || m.Summary.NodesOffline != 1 || m.Summary.ServersRunning != 1 {
		t.Errorf("summary = %+v", m.Summary)
	}
	kinds := map[string]bool{}
	for _, is := range m.Bottlenecks {
		kinds[is.Kind] = true
	}
	for _, k := range []string{"node_offline", "memory_used", "server_cpu", "database_host"} {
		if !kinds[k] {
			t.Errorf("missing %s in %+v", k, m.Bottlenecks)
		}
	}
	if m.Bottlenecks[0].Kind != "node_offline" {
		t.Errorf("first bottleneck = %+v", m.Bottlenecks[0])
	}
}
