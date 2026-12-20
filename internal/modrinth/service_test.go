package modrinth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/backups"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

type fixture struct {
	db     *sqlx.DB
	svc    *Service
	fake   *fakeModrinth
	server *models.Server
	node   *models.Node

	mu    sync.Mutex
	calls []string
	state string
	files []string
	// contents are the files' bytes, by name, for the Installed tab.
	contents map[string]string
}

func (f *fixture) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func setup(t *testing.T) *fixture {
	db := testdb.Open(t, "modrinth")
	enc, err := laravel.New("base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, state: "running"}
	wingsFake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		p := strings.TrimPrefix(r.URL.Path, "/api/servers/srv-uuid")
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && p == "/files/list-directory":
			out := []map[string]any{}
			for _, n := range f.files {
				out = append(out, map[string]any{"name": n, "is_file": true, "size": len(f.contents[n]), "modified": "2024-01-01T00:00:00Z"})
			}
			json.NewEncoder(w).Encode(out)
			return
		case r.Method == http.MethodGet && p == "/files/contents":
			c, ok := f.contents[strings.TrimPrefix(r.URL.Query().Get("file"), "/mods/")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.calls = append(f.calls, "READ "+r.URL.Query().Get("file"))
			io.WriteString(w, c)
			return
		case r.Method == http.MethodGet:
			io.WriteString(w, `{"state":"`+f.state+`"}`)
			return
		case p == "/files/write":
			f.calls = append(f.calls, "WRITE "+r.URL.Query().Get("file")+" "+string(body))
		default:
			f.calls = append(f.calls, r.Method+" "+p+" "+strings.TrimSpace(string(body)))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(wingsFake.Close)
	u, _ := url.Parse(wingsFake.URL)
	port, _ := strconv.Atoi(u.Port())
	token, _ := enc.EncryptString("token")

	db.MustExec("INSERT INTO locations (id, short) VALUES (1, 'here')")
	db.MustExec(`INSERT INTO nodes (id, uuid, public, name, location_id, fqdn, scheme, memory, disk, daemon_token_id, daemon_token, daemonListen, daemonSFTP, daemonBase)
		VALUES (1, 'n-uuid', 1, 'node', 1, ?, 'http', 32000, 100000, 'tokenid', ?, ?, 2022, '/srv')`, u.Hostname(), token, port)
	db.MustExec("INSERT INTO allocations (id, node_id, ip, port) VALUES (1, 1, '10.0.0.1', 25565)")
	db.MustExec("INSERT INTO nests (id, uuid, author, name) VALUES (1, 'nest-uuid', 'a@b.c', 'Minecraft')")
	db.MustExec(`INSERT INTO eggs (id, uuid, nest_id, author, name, docker_images, startup, script_container, script_entry)
		VALUES (1, 'egg1', 1, 'a@b.c', 'Fabric', '{"Java 21":"ghcr.io/pterodactyl/yolks:java_21"}', 'java -jar {{SERVER_JARFILE}}', 'alpine', 'ash')`)
	db.MustExec("INSERT INTO users (id, uuid, username, email, password, use_totp) VALUES (1, 'u-uuid', 'dana', 'dana@example.com', 'x', 0)")
	db.MustExec(`INSERT INTO servers (id, uuid, uuidShort, node_id, name, description, owner_id, memory, swap, disk, io, cpu, allocation_id, nest_id, egg_id, startup, image, database_limit, allocation_limit, backup_limit)
		VALUES (1, 'srv-uuid', 'srv00000', 1, 'Survival', '', 1, 4096, 0, 20000, 500, 200, 1, 1, 1, 'java -jar {{SERVER_JARFILE}}', 'ghcr.io/pterodactyl/yolks:java_21', 0, 1, 2)`)

	f.fake = newFake(t)
	wc := &wings.Client{Enc: enc}
	f.svc = &Service{
		DB: db, Wings: wc, Settings: settings.New(db), Log: testdb.Log(), Client: f.fake.client(),
		PollInterval: 20 * time.Millisecond, BackupTimeout: 5 * time.Second,
		Backups: &backups.Service{DB: db, Wings: wc},
	}
	f.server, f.node = &models.Server{}, &models.Node{}
	if err := db.Get(f.server, "SELECT * FROM servers WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(f.node, "SELECT * FROM nodes WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestInstallModWithDependencies(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.files = []string{"fabric-api.jar"}
	inst, plan, err := f.svc.Start(ctx, f.server, f.node, Request{PlanRequest: PlanRequest{ServerType: "FABRIC", Kind: KindMod, ProjectID: "lithium", GameVersion: "1.21.1"}, UserID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Status != StatusInstalling || inst.FilesTotal != 1 || inst.ProjectTitle != "Lithium" || inst.VersionName != "0.12" || len(plan.Skipped) != 6 {
		t.Fatalf("install %+v, plan %+v", inst, plan)
	}
	f.svc.Wait()
	done, err := f.svc.Get(ctx, 1, inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != StatusDone || done.FilesDone != 1 || done.FinishedAt == nil || done.Username == nil || *done.Username != "dana" {
		t.Fatalf("install did not finish: %+v", done)
	}
	want := `POST /files/pull {"file_name":"lithium.jar","foreground":true,"root":"/mods","url":"` + f.fake.URL + `/data/lithium.jar","use_header":false}`
	if calls := f.Calls(); len(calls) != 1 || calls[0] != want {
		t.Fatalf("wings calls %v", calls)
	}

	// Everything already there: nothing to do.
	f.files = []string{"fabric-api.jar", "lithium.jar"}
	if _, _, err := f.svc.Start(ctx, f.server, f.node, Request{PlanRequest: PlanRequest{ServerType: "FABRIC", Kind: KindMod, ProjectID: "lithium", GameVersion: "1.21.1"}}); err == nil || !strings.Contains(err.Error(), "already installed") {
		t.Fatalf("a second install started: %v", err)
	}
}

func TestInstallModpackServerFilesOnly(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.fake.pack = buildPack(t, f.fake.host, nil)
	req := Request{PlanRequest: PlanRequest{ServerType: "FABRIC", Kind: KindModpack, ProjectID: "pack", GameVersion: "1.21.1"}, Backup: true, CleanMods: true, UserID: 1}
	if _, _, err := f.svc.Start(ctx, f.server, f.node, req); err == nil || !strings.Contains(err.Error(), "Stop the server") {
		t.Fatalf("a modpack was installed on a running server: %v", err)
	}
	f.state = "offline"
	inst, _, err := f.svc.Start(ctx, f.server, f.node, req)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Status != StatusBackup || inst.BackupUUID == nil || inst.FilesTotal != 6 {
		t.Fatalf("install %+v", inst)
	}
	// Only one install at a time.
	if _, _, err := f.svc.Start(ctx, f.server, f.node, req); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("a second install started: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if calls := f.Calls(); len(calls) != 1 || !strings.HasPrefix(calls[0], "POST /backup ") {
		t.Fatalf("files changed before the backup finished: %v", calls)
	}
	f.db.MustExec("UPDATE backups SET is_successful = 1, completed_at = NOW() WHERE uuid = ?", *inst.BackupUUID)
	f.svc.Wait()
	done, _ := f.svc.Get(ctx, 1, inst.ID)
	if done.Status != StatusDone || done.FilesDone != 6 {
		t.Fatalf("install %+v", done)
	}
	calls := strings.Join(f.Calls()[1:], "\n")
	for _, want := range []string{
		`POST /files/delete {"files":["mods"],"root":"/"}`,
		`"file_name":"lithium.jar","foreground":true,"root":"/mods","url":"https://cdn.modrinth.com/data/a/lithium.jar"`,
		`"file_name":"spark.jar"`,
		`"file_name":"noenv.jar"`,
		"WRITE /config/lithium.properties both",
		"WRITE /server.properties motd=server",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing wings call %s in:\n%s", want, calls)
		}
	}
	for _, bad := range []string{"sodium", "options.txt", "escape", "elsewhere", "passwd"} {
		if strings.Contains(calls, bad) {
			t.Errorf("client-only or unsafe file %s was installed:\n%s", bad, calls)
		}
	}
	// The pack's shared server.properties is written before the
	// server-only one, so the server one wins.
	if strings.LastIndex(calls, "motd=pack") > strings.LastIndex(calls, "motd=server") {
		t.Errorf("server overrides were written first:\n%s", calls)
	}
	hist, err := f.svc.History(ctx, 1, 10)
	if err != nil || len(hist) != 1 || hist[0].Kind != KindModpack {
		t.Fatalf("history %+v, %v", hist, err)
	}
}

func TestInstallTurnedOff(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.svc.Settings.Set(ctx, KeyEnabled, "false")
	if _, _, err := f.svc.Start(ctx, f.server, f.node, Request{PlanRequest: PlanRequest{ServerType: "FABRIC", Kind: KindMod, ProjectID: "lithium"}}); err == nil {
		t.Fatal("an install started while the feature is off")
	}
	// An old unfinished install reads as interrupted.
	f.db.MustExec(`INSERT INTO phoenix_mod_installs (server_id, kind, project_id, version_id, status, created_at, updated_at) VALUES (1, 'mod', 'x', 'y', 'installing', NOW() - INTERVAL 3 HOUR, NOW() - INTERVAL 3 HOUR)`)
	run, err := f.svc.Running(ctx, 1)
	if err != nil || run != nil {
		t.Fatalf("running %+v, %v", run, err)
	}
	hist, _ := f.svc.History(ctx, 1, 1)
	if hist[0].Status != StatusFailed || hist[0].Error == nil {
		t.Fatalf("history %+v", hist[0])
	}
}
