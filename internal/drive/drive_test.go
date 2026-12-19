package drive

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// fakeWings serves the Wings file endpoints the drive uses from a folder.
func fakeWings(t *testing.T, root string) *httptest.Server {
	t.Helper()
	local := func(p string) string { return filepath.Join(root, filepath.FromSlash(path.Clean("/"+p))) }
	fail := func(w http.ResponseWriter, status int, msg string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			fail(w, http.StatusUnauthorized, "bad token")
			return
		}
		op := path.Base(r.URL.Path)
		var body struct {
			Root  string          `json:"root"`
			Name  string          `json:"name"`
			Path  string          `json:"path"`
			Files json.RawMessage `json:"files"`
		}
		if r.Header.Get("Content-Type") == "application/json" && op != "write" {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		switch op {
		case "list-directory":
			entries, err := os.ReadDir(local(r.URL.Query().Get("directory")))
			if err != nil {
				fail(w, http.StatusNotFound, "not found")
				return
			}
			out := []map[string]any{}
			for _, e := range entries {
				fi, _ := e.Info()
				mt := mime.TypeByExtension(filepath.Ext(e.Name()))
				if e.IsDir() {
					mt = "inode/directory"
				}
				out = append(out, map[string]any{"name": e.Name(), "created": fi.ModTime(), "modified": fi.ModTime(), "size": fi.Size(),
					"file": !e.IsDir(), "symlink": false, "mime": mt, "directory": e.IsDir()})
			}
			_ = json.NewEncoder(w).Encode(out)
		case "contents":
			f, err := os.Open(local(r.URL.Query().Get("file")))
			if err != nil {
				fail(w, http.StatusNotFound, "not found")
				return
			}
			defer f.Close()
			fi, _ := f.Stat()
			w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
			_, _ = io.Copy(w, f)
		case "write":
			if r.ContentLength == -1 {
				fail(w, http.StatusBadRequest, "Missing Content-Length")
				return
			}
			p := local(r.URL.Query().Get("file"))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			f, err := os.Create(p)
			if err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			n, _ := io.Copy(f, r.Body)
			f.Close()
			if n != r.ContentLength {
				fail(w, http.StatusBadRequest, "short body")
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "create-directory":
			if err := os.MkdirAll(local(path.Join(body.Path, body.Name)), 0o755); err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "delete":
			var files []string
			_ = json.Unmarshal(body.Files, &files)
			for _, f := range files {
				_ = os.RemoveAll(local(path.Join(body.Root, f)))
			}
			w.WriteHeader(http.StatusNoContent)
		case "rename":
			var files []struct{ From, To string }
			_ = json.Unmarshal(body.Files, &files)
			for _, f := range files {
				to := local(path.Join(body.Root, f.To))
				if _, err := os.Stat(to); err == nil {
					fail(w, http.StatusBadRequest, "exists")
					return
				}
				if err := os.Rename(local(path.Join(body.Root, f.From)), to); err != nil {
					fail(w, http.StatusNotFound, err.Error())
					return
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			fail(w, http.StatusNotFound, "unknown")
		}
	}))
}

type env struct {
	db   *sqlx.DB
	svc  *Service
	srv  *httptest.Server
	root string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testdb.Open(t, "drive")
	enc, err := laravel.New("base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	fw := fakeWings(t, root)
	t.Cleanup(fw.Close)
	u, _ := url.Parse(fw.URL)
	port, _ := strconv.Atoi(u.Port())
	token, _ := enc.EncryptString("token")
	db.MustExec("INSERT INTO locations (id, short) VALUES (1, 'here')")
	db.MustExec(`INSERT INTO nodes (id, uuid, public, name, location_id, fqdn, scheme, memory, disk, daemon_token_id, daemon_token, daemonListen, daemonSFTP, daemonBase)
		VALUES (1, 'n-uuid', 1, 'node', 1, ?, 'http', 32000, 100000, 'tokenid', ?, ?, 2022, '/srv')`, u.Hostname(), token, port)
	db.MustExec("INSERT INTO allocations (id, node_id, ip, port) VALUES (1, 1, '10.0.0.1', 25565), (2, 1, '10.0.0.1', 25566)")
	db.MustExec("INSERT INTO nests (id, uuid, author, name) VALUES (1, 'nest-uuid', 'a@b.c', 'Minecraft')")
	db.MustExec(`INSERT INTO eggs (id, uuid, nest_id, author, name, docker_images, startup, script_container, script_entry)
		VALUES (1, 'egg1', 1, 'a@b.c', 'Paper', '{}', 'java', 'alpine', 'ash')`)
	db.MustExec(`INSERT INTO users (id, uuid, username, email, password, use_totp) VALUES
		(1, 'u1', 'dana', 'dana@example.com', 'x', 0), (2, 'u2', 'sam', 'sam@example.com', 'x', 0)`)
	db.MustExec(`INSERT INTO servers (id, uuid, uuidShort, node_id, name, description, owner_id, memory, swap, disk, io, cpu, allocation_id, nest_id, egg_id, startup, image)
		VALUES (1, 'aaaaaaaa-0000-0000-0000-000000000000', 'aaaaaaaa', 1, 'One', '', 1, 1024, 0, 1000, 500, 100, 1, 1, 1, 'java', 'img'),
		       (2, 'bbbbbbbb-0000-0000-0000-000000000000', 'bbbbbbbb', 1, 'Two', '', 1, 1024, 0, 1000, 500, 100, 2, 1, 1, 'java', 'img')`)
	st := settings.New(db)
	svc := &Service{DB: db, Settings: st, Wings: &wings.Client{Enc: enc}, Activity: &activity.Logger{DB: db}, Log: testdb.Log(), AppURL: "https://panel.example.com"}
	srv := httptest.NewServer(svc)
	t.Cleanup(srv.Close)
	return &env{db: db, svc: svc, srv: srv, root: root}
}

func (e *env) req(t *testing.T, method, p, user, pass, body string, headers ...string) (*http.Response, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r, _ := http.NewRequest(method, e.srv.URL+p, rd)
	if user != "" {
		r.SetBasicAuth(user, pass)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestDriveEndToEnd(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_ = os.WriteFile(filepath.Join(e.root, "server.properties"), []byte("motd=hi\n"), 0o644)
	_, token, err := e.svc.CreatePassword(ctx, 1, 1, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "pxd_") || len(token) != 52 {
		t.Fatalf("token = %q", token)
	}
	var stored string
	_ = e.db.Get(&stored, "SELECT token_hash FROM phoenix_drive_passwords")
	if strings.Contains(token, stored) {
		t.Fatal("the secret is stored in clear")
	}

	// OPTIONS works without signing in; everything else needs it.
	resp, body := e.req(t, http.MethodOptions, "/dav/aaaaaaaa/", "", "", "")
	want(t, resp, http.StatusOK, body)
	if resp.Header.Get("DAV") != "1, 2" {
		t.Fatalf("DAV header = %q", resp.Header.Get("DAV"))
	}
	resp, body = e.req(t, "PROPFIND", "/dav/aaaaaaaa/", "", "", "")
	want(t, resp, http.StatusUnauthorized, body)
	if !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Basic") {
		t.Fatal("no Basic challenge")
	}

	resp, body = e.req(t, "PROPFIND", "/dav/aaaaaaaa/", "dana", token, "", "Depth", "1")
	want(t, resp, http.StatusMultiStatus, body)
	if !strings.Contains(body, "/dav/aaaaaaaa/server.properties") || !strings.Contains(body, "<D:getcontentlength>8</D:getcontentlength>") {
		t.Fatalf("listing = %s", body)
	}
	// The e-mail address works as the username too, in any case.
	resp, body = e.req(t, "PROPFIND", "/dav/aaaaaaaa/", "Dana@Example.com", token, "", "Depth", "0")
	want(t, resp, http.StatusMultiStatus, body)

	// Upload with and without a length, then read back with a range.
	resp, body = e.req(t, http.MethodPut, "/dav/aaaaaaaa/plugins.txt", "dana", token, "EssentialsX")
	want(t, resp, http.StatusCreated, body)
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("chunked "))
		_, _ = pw.Write([]byte("upload"))
		pw.Close()
	}()
	r, _ := http.NewRequest(http.MethodPut, e.srv.URL+"/dav/aaaaaaaa/chunked.txt", pr)
	r.SetBasicAuth("dana", token)
	cr, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	cr.Body.Close()
	if got, _ := os.ReadFile(filepath.Join(e.root, "chunked.txt")); cr.StatusCode != http.StatusCreated || string(got) != "chunked upload" {
		t.Fatalf("chunked PUT: %d %q", cr.StatusCode, got)
	}
	resp, body = e.req(t, http.MethodGet, "/dav/aaaaaaaa/plugins.txt", "dana", token, "", "Range", "bytes=7-")
	want(t, resp, http.StatusPartialContent, body)
	if body != "alsX" {
		t.Fatalf("range body = %q", body)
	}
	resp, body = e.req(t, "MKCOL", "/dav/aaaaaaaa/world", "dana", token, "")
	want(t, resp, http.StatusCreated, body)
	resp, body = e.req(t, "MOVE", "/dav/aaaaaaaa/plugins.txt", "dana", token, "", "Destination", e.srv.URL+"/dav/aaaaaaaa/world/p.txt")
	want(t, resp, http.StatusCreated, body)
	resp, body = e.req(t, "COPY", "/dav/aaaaaaaa/world", "dana", token, "", "Destination", e.srv.URL+"/dav/aaaaaaaa/world2")
	want(t, resp, http.StatusCreated, body)
	if got, _ := os.ReadFile(filepath.Join(e.root, "world2", "p.txt")); string(got) != "EssentialsX" {
		t.Fatalf("copied file = %q", got)
	}
	resp, body = e.req(t, http.MethodDelete, "/dav/aaaaaaaa/world2", "dana", token, "")
	want(t, resp, http.StatusNoContent, body)
	resp, body = e.req(t, http.MethodGet, "/dav/aaaaaaaa/nope.txt", "dana", token, "")
	want(t, resp, http.StatusNotFound, body)

	// Every change is in the server's activity log, by this user.
	var events []string
	_ = e.db.Select(&events, `SELECT l.event FROM activity_logs l JOIN activity_log_subjects s ON s.activity_log_id = l.id
		WHERE s.subject_type = 'server' AND s.subject_id = 1 AND l.actor_id = 1 AND JSON_VALUE(l.properties, '$.via') = 'drive' ORDER BY l.id`)
	wantEvents := "server:file.write server:file.write server:file.create-directory server:file.rename server:file.copy server:file.delete"
	if strings.Join(events, " ") != wantEvents {
		t.Fatalf("events = %v", events)
	}
	var used int
	_ = e.db.Get(&used, "SELECT COUNT(*) FROM phoenix_drive_passwords WHERE last_used_at IS NOT NULL AND last_used_ip = '127.0.0.1'")
	if used != 1 {
		t.Fatal("last use was not recorded")
	}
}

func TestDriveAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, owner, _ := e.svc.CreatePassword(ctx, 1, 1, "Owner")
	propfind := func(srv, user, pass string) int {
		resp, _ := e.req(t, "PROPFIND", "/dav/"+srv+"/", user, pass, "", "Depth", "0")
		return resp.StatusCode
	}
	// A password only opens the server it was made for, as its user.
	if s := propfind("bbbbbbbb", "dana", owner); s != http.StatusUnauthorized {
		t.Fatalf("other server: %d", s)
	}
	if s := propfind("aaaaaaaa", "sam", owner); s != http.StatusUnauthorized {
		t.Fatalf("other user: %d", s)
	}
	// Change the last character, which can itself be an "x".
	last := "x"
	if strings.HasSuffix(owner, "x") {
		last = "y"
	}
	if s := propfind("aaaaaaaa", "dana", owner[:len(owner)-1]+last); s != http.StatusUnauthorized {
		t.Fatalf("wrong secret: %d", s)
	}

	// Subusers need file.sftp, then each file permission applies.
	e.db.MustExec(`INSERT INTO subusers (user_id, server_id, permissions) VALUES (2, 1, '["file.read"]')`)
	_, sam, _ := e.svc.CreatePassword(ctx, 2, 1, "Sam")
	if s := propfind("aaaaaaaa", "sam", sam); s != http.StatusForbidden {
		t.Fatalf("subuser without file.sftp: %d", s)
	}
	e.db.MustExec(`UPDATE subusers SET permissions = '["file.sftp","file.read"]' WHERE user_id = 2`)
	if s := propfind("aaaaaaaa", "sam", sam); s != http.StatusMultiStatus {
		t.Fatalf("subuser with file.sftp: %d", s)
	}
	resp, body := e.req(t, http.MethodPut, "/dav/aaaaaaaa/x.txt", "sam", sam, "x")
	want(t, resp, http.StatusForbidden, body)
	// Removing the subuser cuts the drive off straight away.
	e.db.MustExec("DELETE FROM subusers WHERE user_id = 2")
	if s := propfind("aaaaaaaa", "sam", sam); s != http.StatusUnauthorized {
		t.Fatalf("removed subuser: %d", s)
	}

	// Suspended servers are refused like in the file manager.
	e.db.MustExec("UPDATE servers SET status = 'suspended' WHERE id = 1")
	if s := propfind("aaaaaaaa", "dana", owner); s != http.StatusServiceUnavailable {
		t.Fatalf("suspended: %d", s)
	}
	e.db.MustExec("UPDATE servers SET status = NULL WHERE id = 1")

	// Turning the feature off stops every drive.
	if err := e.svc.Settings.Set(ctx, KeyEnabled, "false"); err != nil {
		t.Fatal(err)
	}
	if s := propfind("aaaaaaaa", "dana", owner); s != http.StatusNotFound {
		t.Fatalf("disabled: %d", s)
	}
	if err := e.svc.Settings.Set(ctx, KeyEnabled, "true"); err != nil {
		t.Fatal(err)
	}

	// Revoked passwords stop working; deleting servers removes theirs.
	list, _ := e.svc.Passwords(ctx, 1, 1)
	if len(list) != 1 {
		t.Fatalf("passwords = %+v", list)
	}
	if _, err := e.svc.DeletePassword(ctx, 2, 1, list[0].ID); err == nil {
		t.Fatal("another user deleted the password")
	}
	if _, err := e.svc.DeletePassword(ctx, 1, 1, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if s := propfind("aaaaaaaa", "dana", owner); s != http.StatusUnauthorized {
		t.Fatalf("revoked: %d", s)
	}
	for i := 0; i < MaxPasswords; i++ {
		if _, _, err := e.svc.CreatePassword(ctx, 1, 2, "p"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.svc.CreatePassword(ctx, 1, 2, "one too many"); err == nil {
		t.Fatal("password limit not enforced")
	}
	e.db.MustExec("DELETE FROM servers WHERE id = 2")
	var left int
	_ = e.db.Get(&left, "SELECT COUNT(*) FROM phoenix_drive_passwords WHERE server_id = 2")
	if left != 0 {
		t.Fatal("passwords of a deleted server remain")
	}
}

func TestDriveThrottle(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 5; i++ {
		resp, body := e.req(t, "PROPFIND", "/dav/aaaaaaaa/", "dana", "pxd_wrong", "")
		want(t, resp, http.StatusUnauthorized, body)
	}
	resp, body := e.req(t, "PROPFIND", "/dav/aaaaaaaa/", "dana", "pxd_wrong", "")
	want(t, resp, http.StatusTooManyRequests, body)
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
}

// TestDriveLitmus runs litmus through the whole stack: sign-in, Wings
// client and a fake Wings.
func TestDriveLitmus(t *testing.T) {
	if os.Getenv("PHOENIX_LITMUS") == "" {
		t.Skip("PHOENIX_LITMUS not set")
	}
	e := newEnv(t)
	_, token, _ := e.svc.CreatePassword(context.Background(), 1, 1, "litmus")
	cmd := exec.Command("litmus", e.srv.URL+"/dav/aaaaaaaa/", "dana", token)
	cmd.Env = append(os.Environ(), "TESTS=basic copymove locks http")
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
