package alerts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/orderedmap"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/stats"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
)

func TestPayload(t *testing.T) {
	v, th := 95.4, 90.0
	a := Alert{Kind: KindUsage, Level: LevelWarning, Title: "High cpu use on Survival", Message: "CPU is high.",
		Server: &ServerRef{ID: 1, Name: "Survival", Identifier: "abcd1234"}, Node: &NodeRef{ID: 2, Name: "de-1"},
		Value: &v, Threshold: &th, URL: "https://panel.example.com/server/abcd1234", Time: time.Unix(1700000000, 0)}
	raw, err := Payload(FormatDiscord, a, "My Panel")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Username string `json:"username"`
		Embeds   []struct {
			Title  string `json:"title"`
			Color  int    `json:"color"`
			URL    string `json:"url"`
			Fields []struct{ Name, Value string }
		} `json:"embeds"`
		AllowedMentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if d.Username != "My Panel" || len(d.Embeds) != 1 || d.Embeds[0].Color != colors[LevelWarning] || d.Embeds[0].URL != a.URL ||
		len(d.Embeds[0].Fields) != 3 || d.Embeds[0].Fields[2].Value != "95% (threshold 90%)" || d.AllowedMentions.Parse == nil {
		t.Errorf("discord = %s", raw)
	}
	raw, _ = Payload(FormatJSON, a, "My Panel")
	var j map[string]any
	_ = json.Unmarshal(raw, &j)
	if j["event"] != KindUsage || j["panel"] != "My Panel" || j["value"] != 95.4 || j["server"].(map[string]any)["identifier"] != "abcd1234" {
		t.Errorf("json = %s", raw)
	}
}

func TestValidateURL(t *testing.T) {
	for _, c := range []struct {
		url   string
		owned bool
		ok    bool
	}{
		{"https://discord.com/api/webhooks/1/abc", true, true},
		{"http://discord.com/api/webhooks/1/abc", true, false},
		{"http://10.0.0.5:8080/hook", false, true},
		{"https://10.0.0.5/hook", true, false},
		{"https://127.0.0.1/hook", true, false},
		{"https://[::1]/hook", true, false},
		{"https://localhost/hook", true, false},
		{"https://169.254.169.254/latest", true, false},
		{"https://user:pw@example.com/hook", false, false},
		{"ftp://example.com", false, false},
		{"not a url", false, false},
	} {
		if err := ValidateURL(c.url, c.owned); (err == nil) != c.ok {
			t.Errorf("ValidateURL(%q, %v) = %v", c.url, c.owned, err)
		}
	}
	if publicIP(netip.MustParseAddr("100.64.1.1")) || !publicIP(netip.MustParseAddr("1.1.1.1")) || publicIP(netip.MustParseAddr("::ffff:127.0.0.1")) {
		t.Error("publicIP")
	}
}

func TestPublicOnlyClientRefusesLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	_, err := PublicOnlyClient().Post(srv.URL, "application/json", strings.NewReader("{}"))
	if !errors.Is(err, errPrivate) {
		t.Errorf("err = %v, want errPrivate", err)
	}
}

type receiver struct {
	mu     sync.Mutex
	bodies []map[string]any
	srv    *httptest.Server
}

func newReceiver(t *testing.T) *receiver {
	rc := &receiver{}
	rc.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		rc.mu.Lock()
		rc.bodies = append(rc.bodies, m)
		rc.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(rc.srv.Close)
	return rc
}

func (rc *receiver) take() []map[string]any {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	out := rc.bodies
	rc.bodies = nil
	return out
}

func events(bodies []map[string]any) []string {
	var out []string
	for _, b := range bodies {
		s, _ := b["event"].(string)
		if srv, ok := b["server"].(map[string]any); ok {
			s += ":" + srv["name"].(string)
		}
		if m, ok := b["metric"].(string); ok {
			s += ":" + m
		}
		out = append(out, s)
	}
	return out
}

type fixture struct {
	db   *sqlx.DB
	svc  *Service
	now  time.Time
	node *models.Node
	rc   *receiver
}

func setup(t *testing.T) *fixture {
	db := testdb.Open(t, "alerts")
	enc, err := laravel.New("base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	token, _ := enc.EncryptString("token")
	db.MustExec("INSERT INTO locations (id, short) VALUES (1, 'here')")
	db.MustExec(`INSERT INTO nodes (id, uuid, public, name, location_id, fqdn, scheme, memory, disk, daemon_token_id, daemon_token, daemonListen, daemonSFTP, daemonBase)
		VALUES (1, 'n-uuid', 1, 'de-1', 1, 'wings.test', 'http', 32000, 100000, 'tokenid', ?, 8080, 2022, '/srv')`, token)
	db.MustExec("INSERT INTO allocations (id, node_id, ip, port) VALUES (1, 1, '10.0.0.1', 25565), (2, 1, '10.0.0.1', 25566)")
	db.MustExec("INSERT INTO nests (id, uuid, author, name) VALUES (1, 'nest-uuid', 'a@b.c', 'Minecraft')")
	db.MustExec(`INSERT INTO eggs (id, uuid, nest_id, author, name, docker_images, startup, script_container, script_entry)
		VALUES (1, 'egg1', 1, 'a@b.c', 'Paper', '{}', 'java', 'alpine', 'ash')`)
	db.MustExec("INSERT INTO users (id, uuid, username, email, password, use_totp) VALUES (1, 'u-uuid', 'dana', 'dana@example.com', 'x', 0)")
	db.MustExec(`INSERT INTO servers (id, uuid, uuidShort, node_id, name, description, owner_id, memory, swap, disk, io, cpu, allocation_id, nest_id, egg_id, startup, image)
		VALUES (1, 'aaaa', 'aaaa0000', 1, 'Survival', '', 1, 1024, 0, 1000, 500, 100, 1, 1, 1, 'java', 'img'),
		       (2, 'bbbb', 'bbbb0000', 1, 'Creative', '', 1, 1024, 0, 1000, 500, 100, 2, 1, 1, 'java', 'img')`)
	f := &fixture{db: db, now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), rc: newReceiver(t)}
	plain := &http.Client{Transport: &http.Transport{}}
	f.svc = &Service{DB: db, Enc: enc, Settings: settings.New(db), Log: testdb.Log(), AppURL: "https://panel.test",
		AppName: func(context.Context) string { return "Phoenix" }, Now: func() time.Time { return f.now },
		Client: plain, ServerClient: plain, Grace: time.Minute}
	f.node = &models.Node{ID: 1, Name: "de-1"}
	return f
}

func (f *fixture) hook(t *testing.T, serverID *uint32, events string, cpu *int64) {
	url, _ := f.svc.Enc.EncryptString(f.rc.srv.URL)
	f.db.MustExec(`INSERT INTO phoenix_alert_webhooks (server_id, name, url, format, events, cpu_threshold, enabled) VALUES (?, 'hook', ?, 'json', ?, ?, 1)`,
		serverID, url, events, cpu)
}

func (f *fixture) samples(at time.Time, s ...stats.Sample) {
	f.now = at
	for i := range s {
		s[i].At = at
	}
	f.svc.OnSamples(context.Background(), f.node, s)
	f.svc.Wait()
}

func TestAlerts(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_ = f.svc.Settings.Set(ctx, KeyDuration, "2")
	one := uint32(1)
	fifty := int64(50)
	f.hook(t, nil, "crash,usage,node", nil)
	f.hook(t, &one, "usage,node", &fifty)

	t0 := f.now
	run := func(id uint32, cpu float64, uptime int64) stats.Sample {
		return stats.Sample{ServerID: id, State: "running", CPU: cpu, UptimeMS: uptime}
	}
	off := func(id uint32) stats.Sample { return stats.Sample{ServerID: id, State: "offline"} }

	f.samples(t0, run(1, 60, 1000), run(2, 5, 1000))
	f.samples(t0.Add(time.Minute), run(1, 60, 61000), off(2))
	if got := f.rc.take(); len(got) != 0 {
		t.Fatalf("too early: %v", events(got))
	}
	// Server 1 has been above its own 50% for two minutes; the crash of
	// server 2 has waited out the grace period with no stop in the log.
	f.samples(t0.Add(2*time.Minute), run(1, 95, 121000), off(2))
	got := events(f.rc.take())
	if strings.Join(got, ",") != "high_usage:Survival:cpu,server_crash:Creative" && strings.Join(got, ",") != "server_crash:Creative,high_usage:Survival:cpu" {
		t.Fatalf("alerts = %v", got)
	}
	// The cooldown holds back repeats; the panel-wide 90% threshold has
	// only just been crossed.
	f.samples(t0.Add(3*time.Minute), run(1, 95, 181000), off(2))
	if got := f.rc.take(); len(got) != 0 {
		t.Fatalf("repeated: %v", events(got))
	}
	f.samples(t0.Add(4*time.Minute), run(1, 95, 241000), off(2))
	if got := events(f.rc.take()); len(got) != 1 || got[0] != "high_usage:Survival:cpu" {
		t.Fatalf("global threshold alerts = %v", got)
	}

	// A stop someone asked for is not a crash.
	res := f.db.MustExec("INSERT INTO activity_logs (event, ip, properties, timestamp) VALUES ('server:power.stop', '127.0.0.1', '{}', ?)", t0.Add(4*time.Minute+30*time.Second))
	id, _ := res.LastInsertId()
	f.db.MustExec("INSERT INTO activity_log_subjects (activity_log_id, subject_id, subject_type) VALUES (?, 1, ?)", id, models.MorphServer)
	f.samples(t0.Add(5*time.Minute), off(1), off(2))
	f.samples(t0.Add(7*time.Minute), off(1), off(2))
	if got := f.rc.take(); len(got) != 0 {
		t.Fatalf("intentional stop alerted: %v", events(got))
	}
	// A restart with no stop in the log (uptime went back) is a crash, but
	// only the panel-wide hook wants crashes.
	f.samples(t0.Add(8*time.Minute), run(1, 1, 5000), off(2))
	f.samples(t0.Add(9*time.Minute), run(1, 1, 2000), off(2))
	f.samples(t0.Add(10*time.Minute), run(1, 1, 62000), off(2))
	if got := events(f.rc.take()); len(got) != 1 || got[0] != "server_crash:Survival" {
		t.Fatalf("restart crash = %v", got)
	}

	// Node offline after two failed checks, once, then back online. The
	// server hook hears about it for its server.
	f.svc.OnNodeCheck(ctx, f.node, false)
	f.svc.Wait()
	if got := f.rc.take(); len(got) != 0 {
		t.Fatalf("one failure alerted: %v", events(got))
	}
	f.svc.OnNodeCheck(ctx, f.node, false)
	f.svc.OnNodeCheck(ctx, f.node, false)
	f.svc.Wait()
	if got := events(f.rc.take()); len(got) != 2 || !contains(got, "node_offline") || !contains(got, "node_offline:Survival") {
		t.Fatalf("node offline = %v", got)
	}
	f.svc.OnNodeCheck(ctx, f.node, true)
	f.svc.Wait()
	if got := events(f.rc.take()); len(got) != 2 || !contains(got, "node_online") {
		t.Fatalf("node online = %v", got)
	}
	var logged int
	_ = f.db.Get(&logged, "SELECT COUNT(*) FROM phoenix_alert_log")
	if logged != 8 {
		t.Errorf("alert log rows = %d, want 8", logged)
	}
	var status *int
	_ = f.db.Get(&status, "SELECT last_status FROM phoenix_alert_webhooks WHERE server_id IS NULL")
	if status == nil || *status != 204 {
		t.Errorf("last_status = %v", status)
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func TestRoutes(t *testing.T) {
	f := setup(t)
	one := uint32(1)
	var scope *uint32
	r := chi.NewRouter()
	r.Route("/hooks", func(r chi.Router) { f.svc.Routes(r, func(*http.Request) (*uint32, error) { return scope, nil }) })
	do := func(method, path, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	// Panel-wide webhooks may use plain http to a private address.
	code, m := do("POST", "/hooks", `{"name":"Ops","url":"`+f.rc.srv.URL+`/secret-token-here","format":"discord","events":["crash","node"]}`)
	if code != 200 {
		t.Fatalf("create = %d %v", code, m)
	}
	hook := m["data"].(map[string]any)
	if _, leaked := hook["url"]; leaked || !strings.HasPrefix(hook["url_hint"].(string), "http://127.0.0.1") {
		t.Errorf("view = %v", hook)
	}
	code, _ = do("POST", "/hooks", `{"name":"Bad","url":"https://x.test","format":"discord","events":["nope"]}`)
	if code != 422 {
		t.Errorf("bad event = %d", code)
	}
	code, m = do("POST", "/hooks/1/test", ``)
	if code != 200 || m["data"].(map[string]any)["status"] != 204.0 {
		t.Errorf("test = %d %v", code, m)
	}
	if got := f.rc.take(); len(got) != 1 || got[0]["embeds"] == nil {
		t.Errorf("test delivery = %v", got)
	}
	code, m = do("PATCH", "/hooks/1", `{"enabled":false,"cpu_threshold":75,"url":""}`)
	if code != 200 || m["data"].(map[string]any)["enabled"] != false || m["data"].(map[string]any)["cpu_threshold"] != 75.0 {
		t.Errorf("update = %d %v", code, m)
	}
	// A server's webhooks are separate, need https and a public host.
	scope = &one
	code, m = do("GET", "/hooks", ``)
	if code != 200 || len(m["data"].(map[string]any)["webhooks"].([]any)) != 0 {
		t.Errorf("server list = %d %v", code, m)
	}
	if code, _ = do("PATCH", "/hooks/1", `{"name":"x"}`); code != 404 {
		t.Errorf("other scope update = %d", code)
	}
	if code, _ = do("POST", "/hooks", `{"name":"Mine","url":"`+f.rc.srv.URL+`","format":"json","events":["usage"]}`); code != 422 {
		t.Errorf("private server hook = %d", code)
	}
	for i := 0; i < MaxServerWebhooks; i++ {
		if code, m = do("POST", "/hooks", `{"name":"Mine","url":"https://discord.com/api/webhooks/1/x","format":"discord","events":["usage"]}`); code != 200 {
			t.Fatalf("server hook %d = %d %v", i, code, m)
		}
	}
	if code, _ = do("POST", "/hooks", `{"name":"Mine","url":"https://discord.com/api/webhooks/1/x","format":"discord","events":["usage"]}`); code == 200 {
		t.Error("limit not enforced")
	}
	scope = nil
	if code, _ = do("DELETE", "/hooks/1", ``); code != 204 {
		t.Errorf("delete = %d", code)
	}
}

func TestActivityWebhooksAreSigned(t *testing.T) {
	f := setup(t)
	f.svc.SigningKey = []byte("app-key")
	var mu sync.Mutex
	var got []struct {
		body      map[string]any
		signature string
		raw       []byte
		ts        string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		got = append(got, struct {
			body      map[string]any
			signature string
			raw       []byte
			ts        string
		}{m, r.Header.Get("X-Phoenix-Signature"), b, r.Header.Get("X-Phoenix-Timestamp")})
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	url, _ := f.svc.Enc.EncryptString(srv.URL)
	f.db.MustExec(`INSERT INTO phoenix_alert_webhooks (id, server_id, name, url, format, events, enabled) VALUES (50, NULL, 'ops', ?, 'json', 'power,backup', 1)`, url)

	log := &activity.Logger{DB: f.db, OnLog: f.svc.OnActivity}
	ctx := context.Background()
	actor, typ := uint64(1), models.MorphUser
	for _, ev := range []string{"server:power.start", "server:file.write", "server:backup.fail", "server:subuser.create"} {
		e := &activity.Entry{Event: ev, ActorID: &actor, ActorType: &typ, Properties: orderedmap.New()}
		e.Subjects = []activity.Subject{{ID: 1, Type: models.MorphServer}}
		if err := log.Log(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	f.svc.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("sent %d webhooks, want 2 (power and backup only)", len(got))
	}
	acts := map[string]bool{}
	secret := f.svc.Secret(&Webhook{ID: 50})
	for _, g := range got {
		acts[g.body["activity"].(string)] = true
		if g.body["event"] != KindActivity || g.body["actor"] != "dana" {
			t.Errorf("body = %v", g.body)
		}
		if g.signature != Sign(secret, g.ts, g.raw) || !strings.HasPrefix(secret, "whsec_") {
			t.Errorf("signature %q does not verify", g.signature)
		}
	}
	if !acts["server:power.start"] || !acts["server:backup.fail"] {
		t.Errorf("activities = %v", acts)
	}
}
