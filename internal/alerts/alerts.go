// Package alerts sends Discord and JSON webhook alerts when a server
// crashes, a server stays above a usage threshold, or a node goes offline
// (and comes back). Administrators manage panel-wide webhooks and the
// default thresholds; server owners can add webhooks for their own server
// with their own thresholds. Webhooks live in phoenix_alert_webhooks and
// sent alerts in phoenix_alert_log.
//
// Crash detection works from the resource samples of the stats package: a
// server that was running and is now offline, or whose uptime went back to
// zero, crashed unless someone stopped or restarted it. Wings reports
// power actions and console commands in batches, so a possible crash waits
// for Grace before the activity log is checked.
package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/stats"
)

// Setting keys.
const (
	KeyEnabled        = "phoenix:alerts:enabled"
	KeyServerWebhooks = "phoenix:alerts:server_webhooks"
	KeyCPU            = "phoenix:alerts:cpu"
	KeyMemory         = "phoenix:alerts:memory"
	KeyDisk           = "phoenix:alerts:disk"
	KeyDuration       = "phoenix:alerts:duration"
	KeyCooldown       = "phoenix:alerts:cooldown"
	KeyNodeFailures   = "phoenix:alerts:node_failures"
)

func init() {
	settings.RegisterDefaults(map[string]string{
		KeyEnabled:        "true",
		KeyServerWebhooks: "true",
		KeyCPU:            "90",
		KeyMemory:         "90",
		KeyDisk:           "90",
		KeyDuration:       "5",
		KeyCooldown:       "30",
		KeyNodeFailures:   "2",
	})
}

// Events a webhook can subscribe to.
const (
	EventCrash = "crash"
	EventUsage = "usage"
	EventNode  = "node"
	// Server activity, from the activity log.
	EventPower   = "power"   // started, stopped, restarted, killed
	EventBackup  = "backup"  // backups and restores finishing or failing
	EventAccess  = "access"  // subusers added, changed or removed
	EventChanges = "changes" // reinstalls, startup and name changes, version switches
)

// Events lists the subscribable events.
var Events = []string{EventCrash, EventUsage, EventNode, EventPower, EventBackup, EventAccess, EventChanges}

// Alert kinds sent in payloads.
const (
	KindCrash       = "server_crash"
	KindUsage       = "high_usage"
	KindNodeOffline = "node_offline"
	KindNodeOnline  = "node_online"
	KindTest        = "test"
	// KindActivity alerts carry the activity log event in Activity.
	KindActivity = "server_activity"
)

// Levels.
const (
	LevelCritical = "critical"
	LevelWarning  = "warning"
	LevelResolved = "resolved"
	LevelInfo     = "info"
)

// Metrics for usage alerts.
const (
	MetricCPU    = "cpu"
	MetricMemory = "memory"
	MetricDisk   = "disk"
)

// DefaultGrace is how long a possible crash waits for Wings' activity.
const DefaultGrace = 90 * time.Second

// MaxServerWebhooks is how many webhooks one server can have.
const MaxServerWebhooks = 5

// Defaults are the admin's alert settings.
type Defaults struct {
	Enabled        bool  `json:"enabled"`
	ServerWebhooks bool  `json:"server_webhooks"`
	CPU            int64 `json:"cpu"`
	Memory         int64 `json:"memory"`
	Disk           int64 `json:"disk"`
	// Duration and Cooldown are minutes.
	Duration     int64 `json:"duration"`
	Cooldown     int64 `json:"cooldown"`
	NodeFailures int64 `json:"node_failures"`
}

func clamp(v, lo, hi int64) int64 { return max(lo, min(hi, v)) }

// ReadDefaults reads the admin's alert settings.
func ReadDefaults(ctx context.Context, st *settings.Store) Defaults {
	return Defaults{
		Enabled:        st.Bool(ctx, KeyEnabled),
		ServerWebhooks: st.Bool(ctx, KeyServerWebhooks),
		CPU:            clamp(st.Int(ctx, KeyCPU, 90), 1, 100),
		Memory:         clamp(st.Int(ctx, KeyMemory, 90), 1, 100),
		Disk:           clamp(st.Int(ctx, KeyDisk, 90), 1, 100),
		Duration:       clamp(st.Int(ctx, KeyDuration, 5), 0, 1440),
		Cooldown:       clamp(st.Int(ctx, KeyCooldown, 30), 1, 10080),
		NodeFailures:   clamp(st.Int(ctx, KeyNodeFailures, 2), 1, 100),
	}
}

// Webhook is a row of phoenix_alert_webhooks. URL is encrypted.
type Webhook struct {
	ID              uint32     `db:"id"`
	ServerID        *uint32    `db:"server_id"`
	Name            string     `db:"name"`
	URL             string     `db:"url"`
	Format          string     `db:"format"`
	Events          string     `db:"events"`
	CPUThreshold    *int64     `db:"cpu_threshold"`
	MemoryThreshold *int64     `db:"memory_threshold"`
	DiskThreshold   *int64     `db:"disk_threshold"`
	Enabled         bool       `db:"enabled"`
	LastSentAt      *time.Time `db:"last_sent_at"`
	LastStatus      *int64     `db:"last_status"`
	LastError       *string    `db:"last_error"`
	CreatedAt       *time.Time `db:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at"`
}

// Subscribed reports whether the webhook wants an event.
func (w *Webhook) Subscribed(event string) bool {
	for _, e := range strings.Split(w.Events, ",") {
		if strings.TrimSpace(e) == event {
			return true
		}
	}
	return false
}

// Threshold returns the webhook's threshold for a metric, or the default.
func (w *Webhook) Threshold(metric string, d Defaults) int64 {
	var v *int64
	def := d.CPU
	switch metric {
	case MetricCPU:
		v = w.CPUThreshold
	case MetricMemory:
		v, def = w.MemoryThreshold, d.Memory
	case MetricDisk:
		v, def = w.DiskThreshold, d.Disk
	}
	if v != nil && *v > 0 {
		return *v
	}
	return def
}

// ServerRef names the server an alert is about.
type ServerRef struct {
	ID         uint32 `json:"id"`
	UUID       string `json:"uuid"`
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
}

// NodeRef names a node.
type NodeRef struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
}

// Alert is one notification.
type Alert struct {
	Kind      string     `json:"event"`
	Level     string     `json:"level"`
	Title     string     `json:"title"`
	Message   string     `json:"message"`
	Server    *ServerRef `json:"server,omitempty"`
	Node      *NodeRef   `json:"node,omitempty"`
	Metric    string     `json:"metric,omitempty"`
	Value     *float64   `json:"value,omitempty"`
	Threshold *float64   `json:"threshold,omitempty"`
	URL       string     `json:"url,omitempty"`
	Time      time.Time  `json:"timestamp"`
	// Activity is the activity log event (server:power.start, ...) of a
	// server_activity alert, and Actor who caused it.
	Activity   string         `json:"activity,omitempty"`
	Actor      string         `json:"actor,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`

	subscription string
}

// event is the subscription an alert kind belongs to.
func (a *Alert) event() string {
	switch a.Kind {
	case KindCrash:
		return EventCrash
	case KindUsage:
		return EventUsage
	case KindNodeOffline, KindNodeOnline:
		return EventNode
	case KindActivity:
		return a.subscription
	}
	return a.Kind
}

// Service evaluates samples and node checks and sends alerts.
type Service struct {
	DB       *sqlx.DB
	Enc      *laravel.Encrypter
	Settings *settings.Store
	Log      *slog.Logger
	AppURL   string
	AppName  func(ctx context.Context) string
	Now      func() time.Time
	// Client sends panel-wide webhooks. ServerClient sends webhooks added
	// by server owners and refuses private and local addresses. Nil uses
	// the defaults.
	Client       *http.Client
	ServerClient *http.Client
	// SigningKey derives each JSON webhook's signing secret (APP_KEY).
	SigningKey []byte
	// Grace is how long a possible crash waits before it is reported
	// (DefaultGrace when 0).
	Grace time.Duration

	once      sync.Once
	mu        sync.Mutex
	last      map[uint32]stats.Sample
	high      map[usageKey]time.Time
	fired     map[usageKey]time.Time
	pending   map[uint32]crash
	nodeFails map[uint32]int64
	nodeDown  map[uint32]bool
	sem       chan struct{}
	inflight  sync.WaitGroup
}

type usageKey struct {
	server    uint32
	metric    string
	threshold int64
}

type crash struct {
	server    uint32
	node      NodeRef
	from, at  time.Time
	restarted bool
}

func (s *Service) init() {
	s.once.Do(func() {
		s.last = map[uint32]stats.Sample{}
		s.high = map[usageKey]time.Time{}
		s.fired = map[usageKey]time.Time{}
		s.pending = map[uint32]crash{}
		s.nodeFails = map[uint32]int64{}
		s.nodeDown = map[uint32]bool{}
		s.sem = make(chan struct{}, 8)
	})
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) grace() time.Duration {
	if s.Grace > 0 {
		return s.Grace
	}
	return DefaultGrace
}

func (s *Service) appName(ctx context.Context) string {
	if s.AppName != nil {
		if n := s.AppName(ctx); n != "" {
			return n
		}
	}
	return "Phoenix"
}

// Wait blocks until alerts being sent have been delivered (for tests and
// shutdown).
func (s *Service) Wait() { s.inflight.Wait() }

type serverRow struct {
	ID         uint32  `db:"id"`
	UUID       string  `db:"uuid"`
	Identifier string  `db:"uuidShort"`
	Name       string  `db:"name"`
	NodeID     uint32  `db:"node_id"`
	CPU        int64   `db:"cpu"`
	Memory     int64   `db:"memory"`
	Disk       int64   `db:"disk"`
	Status     *string `db:"status"`
}

const serverCols = "id, uuid, uuidShort, name, node_id, cpu, memory, disk, status"

func (r *serverRow) ref() *ServerRef {
	return &ServerRef{ID: r.ID, UUID: r.UUID, Identifier: r.Identifier, Name: r.Name}
}

// webhooks returns the enabled webhooks. Server webhooks are left out when
// the admin turned them off.
func (s *Service) webhooks(ctx context.Context, d Defaults) ([]Webhook, error) {
	var out []Webhook
	q := "SELECT * FROM phoenix_alert_webhooks WHERE enabled = 1"
	if !d.ServerWebhooks {
		q += " AND server_id IS NULL"
	}
	return out, s.DB.SelectContext(ctx, &out, q)
}

// matching returns the webhooks that want an event about a server (nil
// for panel-wide events).
func matching(hooks []Webhook, event string, serverID *uint32) []Webhook {
	var out []Webhook
	for _, h := range hooks {
		if !h.Enabled || !h.Subscribed(event) {
			continue
		}
		if h.ServerID != nil && (serverID == nil || *h.ServerID != *serverID) {
			continue
		}
		out = append(out, h)
	}
	return out
}

// usagePercent is a sample's use of a server's limit, or false when the
// server has no limit for the metric.
func usagePercent(metric string, smp stats.Sample, srv *serverRow) (float64, bool) {
	const mib = 1024 * 1024
	switch metric {
	case MetricCPU:
		if srv.CPU <= 0 {
			return 0, false
		}
		return smp.CPU / float64(srv.CPU) * 100, true
	case MetricMemory:
		limit := float64(srv.Memory) * mib
		if limit <= 0 {
			return 0, false
		}
		return float64(smp.MemoryBytes) / limit * 100, true
	case MetricDisk:
		limit := float64(srv.Disk) * mib
		if limit <= 0 {
			return 0, false
		}
		return float64(smp.DiskBytes) / limit * 100, true
	}
	return 0, false
}

// OnSamples checks a node's new samples for crashes and high usage. It is
// the stats collector's hook.
func (s *Service) OnSamples(ctx context.Context, n *models.Node, samples []stats.Sample) {
	s.init()
	d := ReadDefaults(ctx, s.Settings)
	if !d.Enabled {
		s.mu.Lock()
		for _, smp := range samples {
			delete(s.last, smp.ServerID)
		}
		s.mu.Unlock()
		return
	}
	var servers []serverRow
	if err := s.DB.SelectContext(ctx, &servers, "SELECT "+serverCols+" FROM servers WHERE node_id = ?", n.ID); err != nil {
		s.Log.Warn("loading servers for alerts failed", "node", n.ID, "error", err)
		return
	}
	byID := make(map[uint32]*serverRow, len(servers))
	for i := range servers {
		byID[servers[i].ID] = &servers[i]
	}
	hooks, err := s.webhooks(ctx, d)
	if err != nil {
		s.Log.Warn("loading alert webhooks failed", "error", err)
		return
	}
	node := NodeRef{ID: n.ID, Name: n.Name}
	now := s.now()
	type send struct {
		alert Alert
		hooks []Webhook
	}
	var out []send

	s.mu.Lock()
	for _, smp := range samples {
		prev, seen := s.last[smp.ServerID]
		s.last[smp.ServerID] = smp
		srv := byID[smp.ServerID]
		if srv == nil {
			continue
		}
		if seen && prev.Running() && srv.Status == nil {
			stopped := !smp.Running()
			restarted := smp.Running() && prev.UptimeMS > 0 && smp.UptimeMS < prev.UptimeMS
			if stopped || restarted {
				if _, ok := s.pending[smp.ServerID]; !ok {
					s.pending[smp.ServerID] = crash{server: smp.ServerID, node: node, from: prev.At, at: smp.At, restarted: restarted}
				}
			}
		}
		// High usage, once for each distinct threshold the webhooks use.
		id := smp.ServerID
		usageHooks := matching(hooks, EventUsage, &id)
		for _, metric := range []string{MetricCPU, MetricMemory, MetricDisk} {
			pct, ok := usagePercent(metric, smp, srv)
			byThreshold := map[int64][]Webhook{}
			for _, h := range usageHooks {
				t := h.Threshold(metric, d)
				byThreshold[t] = append(byThreshold[t], h)
			}
			for t, hs := range byThreshold {
				key := usageKey{id, metric, t}
				// Disk is used while the server is off too; CPU and
				// memory only count while it runs.
				active := ok && pct >= float64(t) && (metric == MetricDisk || smp.Running())
				if !active {
					delete(s.high, key)
					continue
				}
				since, isHigh := s.high[key]
				if !isHigh {
					since = smp.At
					s.high[key] = since
				}
				if smp.At.Sub(since) < time.Duration(d.Duration)*time.Minute {
					continue
				}
				if f, ok := s.fired[key]; ok && now.Sub(f) < time.Duration(d.Cooldown)*time.Minute {
					continue
				}
				s.fired[key] = now
				out = append(out, send{s.usageAlert(ctx, srv, node, metric, pct, t, d.Duration, now), hs})
			}
		}
	}
	due := []crash{}
	for id, c := range s.pending {
		if now.Sub(c.at) >= s.grace() {
			due = append(due, c)
			delete(s.pending, id)
		}
	}
	s.mu.Unlock()

	for _, x := range out {
		s.Dispatch(ctx, x.alert, x.hooks)
	}
	for _, c := range due {
		s.reportCrash(ctx, c, hooks)
	}
}

var stopCommand = regexp.MustCompile(`(?i)^\s*/?(stop|end|quit|exit|shutdown|restart|halt)\b`)

// intentional reports whether someone stopped or restarted the server
// between from and to: a power action or stop command in the activity log,
// a schedule that ran one, or a status such as installing or suspended.
func (s *Service) intentional(ctx context.Context, serverID uint32, from, to time.Time) (bool, error) {
	from, to = from.Add(-30*time.Second), to.Add(30*time.Second)
	var srv serverRow
	if err := s.DB.GetContext(ctx, &srv, "SELECT "+serverCols+" FROM servers WHERE id = ?", serverID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		return false, err
	}
	if srv.Status != nil {
		return true, nil
	}
	var transfers int
	if err := s.DB.GetContext(ctx, &transfers, "SELECT COUNT(*) FROM server_transfers WHERE server_id = ? AND successful IS NULL", serverID); err != nil {
		return false, err
	}
	if transfers > 0 {
		return true, nil
	}
	var acts []struct {
		Event      string `db:"event"`
		Properties string `db:"properties"`
	}
	if err := s.DB.SelectContext(ctx, &acts, `SELECT a.event, a.properties FROM activity_logs a
		JOIN activity_log_subjects j ON j.activity_log_id = a.id
		WHERE j.subject_type = ? AND j.subject_id = ? AND a.timestamp BETWEEN ? AND ?
		AND (a.event LIKE 'server:power.%' OR a.event = 'server:console.command' OR a.event LIKE 'server:reinstall%' OR a.event LIKE 'server:backup.restore%')`,
		models.MorphServer, serverID, from, to); err != nil {
		return false, err
	}
	for _, a := range acts {
		switch {
		case a.Event == "server:power.start":
		case a.Event == "server:console.command":
			var p struct {
				Command string `json:"command"`
			}
			if json.Unmarshal([]byte(a.Properties), &p) == nil && stopCommand.MatchString(p.Command) {
				return true, nil
			}
		default:
			return true, nil
		}
	}
	var tasks []struct {
		Action  string `db:"action"`
		Payload string `db:"payload"`
	}
	if err := s.DB.SelectContext(ctx, &tasks, `SELECT tasks.action, tasks.payload FROM tasks JOIN schedules ON schedules.id = tasks.schedule_id
		WHERE schedules.server_id = ? AND schedules.last_run_at BETWEEN ? AND ?`, serverID, from.Add(-time.Hour), to); err != nil {
		return false, err
	}
	for _, t := range tasks {
		if (t.Action == "power" && t.Payload != "start") || (t.Action == "command" && stopCommand.MatchString(t.Payload)) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) reportCrash(ctx context.Context, c crash, hooks []Webhook) {
	id := c.server
	hs := matching(hooks, EventCrash, &id)
	if len(hs) == 0 {
		return
	}
	ok, err := s.intentional(ctx, c.server, c.from, c.at)
	if err != nil {
		s.Log.Warn("checking a possible crash failed", "server", c.server, "error", err)
		return
	}
	if ok {
		return
	}
	var srv serverRow
	if err := s.DB.GetContext(ctx, &srv, "SELECT "+serverCols+" FROM servers WHERE id = ?", c.server); err != nil {
		return
	}
	node := c.node
	msg := fmt.Sprintf("%s stopped unexpectedly and is now offline.", srv.Name)
	if c.restarted {
		msg = fmt.Sprintf("%s stopped unexpectedly and was restarted.", srv.Name)
	}
	s.Dispatch(ctx, Alert{
		Kind: KindCrash, Level: LevelCritical, Title: "Server crashed: " + srv.Name, Message: msg,
		Server: srv.ref(), Node: &node, URL: s.serverURL(srv.Identifier), Time: c.at,
	}, hs)
}

func (s *Service) serverURL(identifier string) string {
	if s.AppURL == "" {
		return ""
	}
	return strings.TrimRight(s.AppURL, "/") + "/server/" + identifier
}

var metricNames = map[string]string{MetricCPU: "CPU", MetricMemory: "Memory", MetricDisk: "Disk"}

func (s *Service) usageAlert(_ context.Context, srv *serverRow, node NodeRef, metric string, pct float64, threshold, minutes int64, at time.Time) Alert {
	v := math.Round(pct*10) / 10
	t := float64(threshold)
	name := metricNames[metric]
	msg := fmt.Sprintf("%s use is at %.0f%% of the server's limit (alert threshold %d%%).", name, v, threshold)
	if minutes > 0 && metric != MetricDisk {
		msg = fmt.Sprintf("%s use has been above %d%% of the server's limit for %d minutes and is now at %.0f%%.", name, threshold, minutes, v)
	}
	return Alert{
		Kind: KindUsage, Level: LevelWarning, Title: fmt.Sprintf("High %s use on %s", strings.ToLower(name), srv.Name), Message: msg,
		Server: srv.ref(), Node: &node, Metric: metric, Value: &v, Threshold: &t, URL: s.serverURL(srv.Identifier), Time: at,
	}
}

// OnNodeCheck is the node health monitor's hook. After the configured
// number of failed checks in a row it reports the node offline, and when
// it answers again it reports it back online.
func (s *Service) OnNodeCheck(ctx context.Context, n *models.Node, online bool) {
	s.init()
	d := ReadDefaults(ctx, s.Settings)
	s.mu.Lock()
	var kind string
	if online {
		if s.nodeDown[n.ID] {
			kind = KindNodeOnline
		}
		delete(s.nodeDown, n.ID)
		delete(s.nodeFails, n.ID)
	} else {
		s.nodeFails[n.ID]++
		if s.nodeFails[n.ID] >= d.NodeFailures && !s.nodeDown[n.ID] {
			s.nodeDown[n.ID] = true
			kind = KindNodeOffline
		}
	}
	s.mu.Unlock()
	if kind == "" || !d.Enabled || n.MaintenanceMode {
		return
	}
	hooks, err := s.webhooks(ctx, d)
	if err != nil {
		s.Log.Warn("loading alert webhooks failed", "error", err)
		return
	}
	node := &NodeRef{ID: n.ID, Name: n.Name}
	now := s.now()
	a := Alert{Kind: kind, Node: node, Time: now}
	if kind == KindNodeOffline {
		a.Level, a.Title = LevelCritical, "Node offline: "+n.Name
		a.Message = fmt.Sprintf("Node %s has not answered %d health checks in a row. Its servers cannot be reached.", n.Name, d.NodeFailures)
	} else {
		a.Level, a.Title = LevelResolved, "Node back online: "+n.Name
		a.Message = fmt.Sprintf("Node %s is answering again.", n.Name)
	}
	if hs := matching(hooks, EventNode, nil); len(hs) > 0 {
		s.Dispatch(ctx, a, hs)
	}
	// Server webhooks hear about the node their server is on.
	var servers []serverRow
	if err := s.DB.SelectContext(ctx, &servers, `SELECT `+serverCols+` FROM servers WHERE node_id = ?
		AND id IN (SELECT server_id FROM phoenix_alert_webhooks WHERE server_id IS NOT NULL AND enabled = 1)`, n.ID); err != nil {
		s.Log.Warn("loading servers for node alerts failed", "node", n.ID, "error", err)
		return
	}
	for i := range servers {
		srv := &servers[i]
		id := srv.ID
		var hs []Webhook
		for _, h := range matching(hooks, EventNode, &id) {
			if h.ServerID != nil {
				hs = append(hs, h)
			}
		}
		if len(hs) == 0 {
			continue
		}
		sa := a
		sa.Server, sa.URL = srv.ref(), s.serverURL(srv.Identifier)
		if kind == KindNodeOffline {
			sa.Message = fmt.Sprintf("%s is on node %s, which has stopped answering. The server cannot be reached until the node is back.", srv.Name, n.Name)
		} else {
			sa.Message = fmt.Sprintf("Node %s, which hosts %s, is answering again.", n.Name, srv.Name)
		}
		s.Dispatch(ctx, sa, hs)
	}
}
