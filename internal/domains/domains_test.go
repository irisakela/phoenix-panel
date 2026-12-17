package domains

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
)

func TestResolveTarget(t *testing.T) {
	alias := func(s string) *string { return &s }
	cases := []struct {
		name      string
		ip        string
		alias     *string
		fqdn      string
		wantType  string
		wantValue string
	}{
		{"public ip", "203.0.113.5", nil, "node.example.com", "A", "203.0.113.5"},
		{"alias wins", "10.0.0.5", alias("198.51.100.7"), "node.example.com", "A", "198.51.100.7"},
		{"any ip uses fqdn host", "0.0.0.0", nil, "node.example.com", "CNAME", "node.example.com"},
		{"fqdn ip", "0.0.0.0", nil, "198.51.100.9", "A", "198.51.100.9"},
		{"private ip, hostname node", "192.168.1.10", nil, "Node.Example.com.", "CNAME", "node.example.com"},
		{"private only", "192.168.1.10", nil, "localhost", "A", "192.168.1.10"},
		{"ipv6", "2001:db8::1", nil, "node.example.com", "AAAA", "2001:db8::1"},
		{"hostname alias", "0.0.0.0", alias("play.host.net"), "127.0.0.1", "CNAME", "play.host.net"},
	}
	for _, c := range cases {
		got, err := ResolveTarget(c.ip, c.alias, 25565, c.fqdn)
		if err != nil || got.Type != c.wantType || got.Value != c.wantValue || got.Port != 25565 {
			t.Errorf("%s: got %+v, %v", c.name, got, err)
		}
	}
	if _, err := ResolveTarget("0.0.0.0", nil, 1, "127.0.0.1"); err == nil {
		t.Error("expected an error without any usable address")
	}
}

func TestValidSubdomain(t *testing.T) {
	for _, ok := range []string{"play", "mc-1", "a", "survival2"} {
		if err := ValidSubdomain(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "-play", "play-", "Play", "a.b", "www", "mail", "pl_ay", strings.Repeat("a", 64)} {
		if ValidSubdomain(bad) == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
	if !ValidDomain("example.com") || !ValidDomain("mc.example.co.uk") || ValidDomain("localhost") || ValidDomain("-x.com") {
		t.Error("ValidDomain")
	}
}

// fakeCloudflare is a small in-memory Cloudflare API.
type fakeCloudflare struct {
	mu      sync.Mutex
	token   string
	records map[string]map[string]any
	next    int
}

func (f *fakeCloudflare) handler(t *testing.T) http.Handler {
	r := chi.NewRouter()
	reply := func(w http.ResponseWriter, code int, result any, errs ...string) {
		list := []map[string]any{}
		for _, e := range errs {
			list = append(list, map[string]any{"code": 1000, "message": e})
		}
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": code < 300, "errors": list, "result": result,
			"result_info": map[string]any{"page": 1, "total_pages": 1}})
	}
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+f.token {
				reply(w, 403, nil, "Authentication error")
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			next.ServeHTTP(w, r)
		})
	})
	r.Get("/zones", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("name") {
		case "example.com":
			reply(w, 200, []map[string]any{{"id": "zone1", "name": "example.com", "status": "active"}})
			return
		case "pending.example":
			// Added to a Cloudflare account, but its nameservers were never changed.
			reply(w, 200, []map[string]any{{"id": "zone2", "name": "pending.example", "status": "pending"}})
			return
		}
		reply(w, 200, []any{})
	})
	r.Get("/zones/zone1/dns_records", func(w http.ResponseWriter, r *http.Request) {
		out := []any{}
		for _, rec := range f.records {
			out = append(out, rec)
		}
		reply(w, 200, out)
	})
	save := func(w http.ResponseWriter, r *http.Request, id string) {
		var rec map[string]any
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		if rec["type"] == "SRV" {
			if rec["data"] == nil || rec["content"] != nil {
				reply(w, 400, nil, "SRV records need data")
				return
			}
		}
		rec["id"] = id
		f.records[id] = rec
		reply(w, 200, rec)
	}
	r.Post("/zones/zone1/dns_records", func(w http.ResponseWriter, r *http.Request) {
		f.next++
		save(w, r, "rec"+strconv.Itoa(f.next))
	})
	r.Put("/zones/zone1/dns_records/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if f.records[id] == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":81044,"message":"Record does not exist."}]}`))
			return
		}
		save(w, r, id)
	})
	r.Delete("/zones/zone1/dns_records/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if f.records[id] == nil {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":81044,"message":"Record does not exist."}]}`))
			return
		}
		delete(f.records, id)
		reply(w, 200, map[string]any{"id": id})
	})
	return r
}

func newFake(t *testing.T) (*fakeCloudflare, *httptest.Server) {
	f := &fakeCloudflare{token: "secret", records: map[string]map[string]any{}}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	return f, srv
}

func TestCloudflare(t *testing.T) {
	f, srv := newFake(t)
	ctx := context.Background()
	p, _ := NewProvider("cloudflare", "secret", srv.URL, nil)
	if id, err := p.Zone(ctx, "example.com"); err != nil || id != "zone1" {
		t.Fatalf("zone = %q, %v", id, err)
	}
	if _, err := p.Zone(ctx, "other.com"); err == nil {
		t.Error("unknown zone should fail")
	}
	bad, _ := NewProvider("cloudflare", "wrong", srv.URL, nil)
	if _, err := bad.Zone(ctx, "example.com"); err == nil || !strings.Contains(err.Error(), "Authentication error") {
		t.Errorf("bad token: %v", err)
	}
	port := 25570
	rec, err := p.Create(ctx, "zone1", Record{Type: "SRV", Name: "_minecraft._tcp.play.example.com", Content: "play.example.com", Port: &port, Priority: ptr(0), Weight: ptr(5)})
	if err != nil || rec.ID == "" || rec.Content != "play.example.com" || *rec.Port != 25570 {
		t.Fatalf("create srv = %+v, %v", rec, err)
	}
	a, err := p.Create(ctx, "zone1", Record{Type: "A", Name: "play.example.com", Content: "203.0.113.5", Proxied: true})
	if err != nil || !a.Proxied || a.TTL != 1 {
		t.Fatalf("create a = %+v, %v", a, err)
	}
	list, err := p.List(ctx, "zone1")
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if _, err := p.Update(ctx, "zone1", Record{ID: "nope", Type: "A", Name: "x.example.com", Content: "1.2.3.4"}); !errors.Is(err, ErrRecordNotFound) {
		t.Errorf("update missing = %v", err)
	}
	if err := p.Delete(ctx, "zone1", a.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(ctx, "zone1", a.ID); err != nil {
		t.Errorf("deleting twice = %v", err)
	}
	if len(f.records) != 1 {
		t.Errorf("records = %v", f.records)
	}
}

// fakeDNS answers lookups from maps.
type fakeDNS struct {
	mu    sync.Mutex
	hosts map[string][]string
	cname map[string]string
	srv   map[string][]*net.SRV
	txt   map[string][]string
}

func newDNS() *fakeDNS {
	return &fakeDNS{hosts: map[string][]string{}, cname: map[string]string{}, srv: map[string][]*net.SRV{}, txt: map[string][]string{}}
}

func (f *fakeDNS) LookupHost(_ context.Context, h string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.cname[h]; ok {
		return f.hosts[strings.TrimSuffix(c, ".")], nil
	}
	return f.hosts[h], nil
}

func (f *fakeDNS) LookupCNAME(_ context.Context, h string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cname[h], nil
}

func (f *fakeDNS) LookupSRV(_ context.Context, svc, proto, name string) (string, []*net.SRV, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return "", f.srv["_"+svc+"._"+proto+"."+name], nil
}

func (f *fakeDNS) LookupTXT(_ context.Context, n string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.txt[n], nil
}

func (f *fakeDNS) set(fn func(f *fakeDNS)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

type env struct {
	s      *Service
	db     *sqlx.DB
	cf     *fakeCloudflare
	dns    *fakeDNS
	web    *httptest.Server
	router chi.Router
	events []string
}

func setup(t *testing.T) *env {
	db := testdb.Open(t, "domains")
	key := make([]byte, 32)
	enc, err := laravel.New("base64:" + base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	f, srv := newFake(t)
	dns := newDNS()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("map of " + r.Host + " proto " + r.Header.Get("X-Forwarded-Proto")))
	}))
	t.Cleanup(web.Close)
	_, webPort, _ := net.SplitHostPort(strings.TrimPrefix(web.URL, "http://"))
	s := &Service{DB: db, Enc: enc, Settings: settings.New(db), Log: testdb.Log(), AppURL: "https://panel.example.net", HTTPS: true, Resolver: dns,
		Provider: func(id, cred string) (Provider, error) { return NewProvider(id, cred, srv.URL, nil) }}
	db.MustExec("INSERT INTO locations (id, short) VALUES (1, 'here')")
	db.MustExec(`INSERT INTO nodes (id, uuid, public, name, location_id, fqdn, scheme, memory, disk, daemon_token_id, daemon_token, daemonListen, daemonSFTP, daemonBase)
		VALUES (1, 'n-uuid', 1, 'node', 1, 'node.example.net', 'https', 32000, 100000, 'tokenid', 'token', 8080, 2022, '/srv'),
		       (2, 'n2-uuid', 1, 'local', 1, '127.0.0.1', 'http', 32000, 100000, 'tokenid2', 'token', 8080, 2022, '/srv')`)
	db.MustExec("INSERT INTO allocations (id, node_id, ip, port) VALUES (1, 1, '203.0.113.5', 25570), (2, 1, '0.0.0.0', 25571), (3, 2, '0.0.0.0', ?), (4, 1, '0.0.0.0', 25572)", webPort)
	db.MustExec("INSERT INTO nests (id, uuid, author, name) VALUES (1, 'nest-uuid', 'a@b.c', 'Minecraft')")
	db.MustExec(`INSERT INTO eggs (id, uuid, nest_id, author, name, docker_images, startup, script_container, script_entry)
		VALUES (1, 'egg1', 1, 'a@b.c', 'Paper', '{}', 'java', 'alpine', 'ash')`)
	db.MustExec(`INSERT INTO users (id, uuid, username, email, password, use_totp) VALUES (1, 'u-uuid', 'dana', 'dana@example.com', 'x', 0),
		(2, 'u2-uuid', 'eve', 'eve@example.com', 'x', 0)`)
	db.MustExec(`INSERT INTO servers (id, uuid, uuidShort, node_id, name, description, owner_id, memory, swap, disk, io, cpu, allocation_id, nest_id, egg_id, startup, image)
		VALUES (1, 'aaaa', 'aaaa0000', 1, 'Survival', '', 1, 1024, 0, 1000, 500, 100, 1, 1, 1, 'java', 'img'),
		       (2, 'bbbb', 'bbbb0000', 1, 'Eve''s', '', 2, 1024, 0, 1000, 500, 100, 4, 1, 1, 'java', 'img')`)
	db.MustExec("UPDATE allocations SET server_id = 1 WHERE id IN (1, 3)")
	db.MustExec("UPDATE allocations SET server_id = 2 WHERE id = 4")

	e := &env{s: s, db: db, cf: f, dns: dns, web: web}
	r := chi.NewRouter()
	r.Route("/admin", s.AdminRoutes)
	// /as/{user}/... acts as that user; server 1 belongs to user 1.
	r.Route("/as/{user}", func(r chi.Router) {
		uid := func(r *http.Request) uint32 { id, _ := strconv.Atoi(chi.URLParam(r, "user")); return uint32(id) }
		r.Route("/account/domains", func(r chi.Router) { s.AccountRoutes(r, uid) })
		r.Route("/servers/{server}/domains", func(r chi.Router) {
			s.ServerRoutes(r, func(r *http.Request) (Access, error) {
				id, _ := strconv.Atoi(chi.URLParam(r, "server"))
				return Access{ServerID: uint32(id), UserID: uid(r), Write: true}, nil
			}, func(_ *http.Request, ev, n string) { e.events = append(e.events, ev+" "+n) })
		})
	})
	e.router = r
	return e
}

func do(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func zoneID(t *testing.T, db *sqlx.DB, domain string) string {
	var id int
	if err := db.Get(&id, "SELECT id FROM phoenix_dns_zones WHERE domain = ?", domain); err != nil {
		t.Fatal(err)
	}
	return strconv.Itoa(id)
}

// A panel domain on Cloudflare: subdomains with SRV records, records kept
// in step, cleanup after the server is deleted.
func TestPanelDomain(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	h := e.router

	if code, out := do(t, h, "POST", "/admin/zones", `{"domain":"example.com","provider":"cloudflare","credential":"wrong"}`); code < 400 {
		t.Fatalf("bad credential = %d %v", code, out)
	}
	if code, out := do(t, h, "POST", "/admin/zones", `{"domain":"Example.com.","provider":"cloudflare","credential":"secret"}`); code != 200 {
		t.Fatalf("store zone = %d %v", code, out)
	}
	var z Zone
	if err := e.db.Get(&z, "SELECT * FROM phoenix_dns_zones"); err != nil || z.Domain != "example.com" || *z.ProviderZoneID != "zone1" || *z.Credential == "secret" || z.VerifiedAt == nil {
		t.Fatalf("zone = %+v %v", z, err)
	}
	zid := strconv.Itoa(int(z.ID))

	e.cf.records["manual"] = map[string]any{"id": "manual", "type": "A", "name": "taken.example.com", "content": "1.1.1.1", "ttl": 1}
	if code, out := do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":"taken"}`); code != 422 {
		t.Errorf("taken = %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":"www"}`); code != 422 {
		t.Errorf("reserved = %d", code)
	}
	if code, _ := do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":""}`); code != 422 {
		t.Errorf("apex of a panel domain = %d", code)
	}
	code, out := do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":"play","srv_service":"minecraft"}`)
	if code != 200 {
		t.Fatalf("create = %d %v", code, out)
	}
	d := out["data"].(map[string]any)
	if d["name"] != "play.example.com" || d["status"] != "active" || d["address"] != "203.0.113.5:25570" || d["record_type"] != "A" {
		t.Errorf("domain = %v", d)
	}
	var srvRec map[string]any
	for _, r := range e.cf.records {
		if r["type"] == "SRV" {
			srvRec = r
		}
	}
	if data := srvRec["data"].(map[string]any); srvRec["name"] != "_minecraft._tcp.play.example.com" || data["target"] != "play.example.com" || data["port"] != float64(25570) {
		t.Errorf("srv = %v", srvRec)
	}
	if len(e.events) != 1 || e.events[0] != "create play.example.com" {
		t.Errorf("events = %v", e.events)
	}

	// Managed records can't be changed from the record editor.
	code, out = do(t, h, "GET", "/admin/zones/"+zid+"/records", "")
	if code != 200 {
		t.Fatalf("records = %d %v", code, out)
	}
	managed := 0
	for _, r := range out["data"].(map[string]any)["records"].([]any) {
		rec := r.(map[string]any)
		if rec["managed_by"] != nil {
			managed++
			if code, _ := do(t, h, "DELETE", "/admin/zones/"+zid+"/records/"+rec["id"].(string), ""); code == 204 {
				t.Error("deleting a managed record should be refused")
			}
		}
	}
	if managed != 2 {
		t.Errorf("managed = %d", managed)
	}
	if code, out := do(t, h, "POST", "/admin/zones/"+zid+"/records", `{"type":"TXT","name":"@","content":"hello"}`); code != 200 {
		t.Errorf("txt = %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/admin/zones/"+zid+"/records", `{"type":"A","name":"x","content":"not-an-ip"}`); code != 422 {
		t.Errorf("bad A = %d", code)
	}

	// The server moves to an allocation without a public IP: Check points
	// the domain at the node's host name instead.
	e.db.MustExec("UPDATE allocations SET server_id = 1 WHERE id = 2")
	e.db.MustExec("UPDATE servers SET allocation_id = 2 WHERE id = 1")
	e.s.Check(ctx)
	var row Domain
	if err := e.db.Get(&row, "SELECT * FROM phoenix_server_domains"); err != nil {
		t.Fatal(err)
	}
	if *row.RecordType != "CNAME" || *row.RecordTarget != "node.example.net" || *row.SRVPort != 25571 || row.State != StateActive {
		t.Errorf("after move = %+v", row)
	}

	// Deleting the server removes its records; the other records stay.
	e.db.MustExec("UPDATE allocations SET server_id = NULL WHERE server_id = 1")
	e.db.MustExec("DELETE FROM servers WHERE id = 1")
	e.s.Check(ctx)
	var n int
	_ = e.db.Get(&n, "SELECT COUNT(*) FROM phoenix_server_domains")
	if n != 0 || len(e.cf.records) != 2 {
		t.Errorf("after delete: rows %d, records %v", n, e.cf.records)
	}
	if code, _ := do(t, h, "DELETE", "/admin/zones/"+zid, ""); code != 204 {
		t.Errorf("delete zone = %d", code)
	}
}

// A user's own domain at any DNS provider: verified with a TXT record,
// linked as a game address and as websites served by the panel.
func TestOwnDomain(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	h := e.router

	code, out := do(t, h, "POST", "/as/1/account/domains", `{"domain":"https://MyGame.net/","provider":"manual"}`)
	if code != 200 {
		t.Fatalf("add = %d %v", code, out)
	}
	zone := out["data"].(map[string]any)["zones"].([]any)[0].(map[string]any)
	vr := zone["verify_record"].(map[string]any)
	if zone["domain"] != "mygame.net" || zone["verified"] != false || vr["name"] != "_phoenix-verify.mygame.net" {
		t.Fatalf("zone = %v", zone)
	}
	zid := strconv.Itoa(int(zone["id"].(float64)))

	// Not verified yet: can't be linked, and someone else may claim it.
	if code, _ := do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":"play"}`); code != 422 {
		t.Errorf("link unverified = %d", code)
	}
	if code, _ := do(t, h, "POST", "/as/1/account/domains/"+zid+"/verify", ""); code < 400 {
		t.Errorf("verify without TXT = %d", code)
	}
	if code, _ := do(t, h, "GET", "/as/2/account/domains/"+zid+"/verify", ""); code != 404 && code != 405 {
		t.Errorf("other user = %d", code)
	}
	e.dns.set(func(f *fakeDNS) { f.txt["_phoenix-verify.mygame.net"] = []string{vr["content"].(string)} })
	if code, out := do(t, h, "POST", "/as/1/account/domains/"+zid+"/verify", ""); code != 200 {
		t.Fatalf("verify = %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/as/2/account/domains", `{"domain":"mygame.net","provider":"manual"}`); code != 422 {
		t.Errorf("claim a verified domain = %d", code)
	}
	if code, _ := do(t, h, "POST", "/as/2/servers/2/domains", `{"zone_id":`+zid+`,"subdomain":"x"}`); code != 422 {
		t.Errorf("link someone else's domain = %d", code)
	}

	// Game address: waiting until the records show up in DNS.
	code, out = do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":"play","srv_service":"minecraft"}`)
	if code != 200 {
		t.Fatalf("link = %d %v", code, out)
	}
	d := out["data"].(map[string]any)
	recs := d["records"].([]any)
	if d["status"] != "waiting" || len(recs) != 2 || recs[0].(map[string]any)["content"] != "203.0.113.5" ||
		recs[1].(map[string]any)["name"] != "_minecraft._tcp.play.mygame.net" {
		t.Fatalf("waiting = %v", d)
	}
	gameID := strconv.Itoa(int(d["id"].(float64)))
	e.dns.set(func(f *fakeDNS) {
		f.hosts["play.mygame.net"] = []string{"203.0.113.5"}
		f.srv["_minecraft._tcp.play.mygame.net"] = []*net.SRV{{Target: "play.mygame.net.", Port: 25570}}
	})
	if code, out := do(t, h, "POST", "/as/1/servers/1/domains/"+gameID+"/sync", ""); code != 200 || out["data"].(map[string]any)["status"] != "active" {
		t.Errorf("sync = %d %v", code, out)
	}

	// Website on the apex with HTTPS: the record points at the panel's
	// address (flattened to an A record), and the panel proxies to the
	// server's port.
	e.dns.set(func(f *fakeDNS) { f.hosts["panel.example.net"] = []string{"198.51.100.1"} })
	code, out = do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":"","kind":"website","https":true,"allocation_id":3}`)
	if code != 200 {
		t.Fatalf("website = %d %v", code, out)
	}
	d = out["data"].(map[string]any)
	if d["name"] != "mygame.net" || d["address"] != "https://mygame.net" || d["records"].([]any)[0].(map[string]any)["content"] != "198.51.100.1" {
		t.Errorf("website = %v", d)
	}
	// A website on a subdomain gets a CNAME to the panel.
	code, out = do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":"map","kind":"website","allocation_id":3}`)
	if code != 200 || out["data"].(map[string]any)["records"].([]any)[0].(map[string]any)["type"] != "CNAME" {
		t.Fatalf("map = %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/as/1/servers/1/domains", `{"zone_id":`+zid+`,"subdomain":"x","kind":"website","allocation_id":2}`); code != 422 {
		t.Errorf("someone else's allocation = %d", code)
	}

	if err := e.s.HTTPSHost(ctx, "mygame.net"); err != nil {
		t.Errorf("https host: %v", err)
	}
	if err := e.s.HTTPSHost(ctx, "map.mygame.net"); err == nil {
		t.Error("map has no HTTPS")
	}
	if err := e.s.HTTPSHost(ctx, "evil.example.org"); err == nil {
		t.Error("unknown host")
	}
	panel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("panel")) })
	sites := e.s.Sites(panel)
	get := func(url string) (int, string, string) {
		rec := httptest.NewRecorder()
		sites.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
		return rec.Code, rec.Body.String(), rec.Header().Get("Location")
	}
	if code, body, _ := get("http://map.mygame.net/"); code != 200 || body != "map of map.mygame.net proto http" {
		t.Errorf("proxy = %d %q", code, body)
	}
	if code, _, loc := get("http://mygame.net/a?b=1"); code != 302 || loc != "https://mygame.net/a?b=1" {
		t.Errorf("https redirect = %d %q", code, loc)
	}
	if _, body, _ := get("http://panel.example.net/"); body != "panel" {
		t.Errorf("panel = %q", body)
	}

	// Removing the domain removes its links.
	if code, _ := do(t, h, "DELETE", "/as/1/account/domains/"+zid, ""); code != 204 {
		t.Errorf("delete = %d", code)
	}
	var n int
	_ = e.db.Get(&n, "SELECT COUNT(*) FROM phoenix_server_domains")
	if n != 0 {
		t.Errorf("links left = %d", n)
	}
	if _, body, _ := get("http://map.mygame.net/"); body != "panel" {
		t.Errorf("after delete = %q", body)
	}
}

// An unverified claim does not block the real owner, and users can
// connect their own Cloudflare domain and edit its records.
func TestClaimsAndOwnCloudflare(t *testing.T) {
	e := setup(t)
	h := e.router
	if code, _ := do(t, h, "POST", "/as/2/account/domains", `{"domain":"example.com","provider":"manual"}`); code != 200 {
		t.Fatal("claim")
	}
	if code, out := do(t, h, "POST", "/as/1/account/domains", `{"domain":"example.com","provider":"cloudflare","credential":"secret"}`); code != 200 {
		t.Fatalf("real owner = %d %v", code, out)
	}
	var owner uint32
	_ = e.db.Get(&owner, "SELECT user_id FROM phoenix_dns_zones WHERE domain = 'example.com'")
	if owner != 1 {
		t.Errorf("owner = %d", owner)
	}
	zid := zoneID(t, e.db, "example.com")
	if code, out := do(t, h, "POST", "/as/1/account/domains/"+zid+"/records", `{"type":"CNAME","name":"www","content":"example.com"}`); code != 200 {
		t.Errorf("own record = %d %v", code, out)
	}
	if code, _ := do(t, h, "GET", "/as/2/account/domains/"+zid+"/records", ""); code != 404 {
		t.Errorf("someone else's records = %d", code)
	}
	if code, _ := do(t, h, "POST", "/as/1/account/domains", `{"domain":"panel.example.net","provider":"manual"}`); code != 422 {
		t.Errorf("the panel's own domain = %d", code)
	}
	// A zone that is only pending at Cloudflare does not prove the domain
	// is theirs.
	if code, out := do(t, h, "POST", "/as/2/account/domains", `{"domain":"pending.example","provider":"cloudflare","credential":"secret"}`); code < 400 {
		t.Errorf("pending Cloudflare zone = %d %v", code, out)
	} else if !strings.Contains(fmt.Sprint(out), "not active on Cloudflare") {
		t.Errorf("pending Cloudflare zone refused for another reason: %v", out)
	}
	var pending int
	_ = e.db.Get(&pending, "SELECT COUNT(*) FROM phoenix_dns_zones WHERE domain = 'pending.example'")
	if pending != 0 {
		t.Error("a pending Cloudflare zone was connected")
	}
}
