package modrinth

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// fakeModrinth serves a few projects shaped like Modrinth's API.
type fakeModrinth struct {
	*httptest.Server
	host     string
	pack     []byte
	searches []url.Values
	// updateTypes are the release channels update checks asked for.
	updateTypes []string
}

func sha1Hex(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func ptr(s string) *string { return &s }

func newFake(t *testing.T) *fakeModrinth {
	f := &fakeModrinth{}
	mux := http.NewServeMux()
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	projects := map[string]Project{
		"lithium":   {ID: "lithium", Title: "Lithium", ProjectType: "mod", ServerSide: "optional", Environment: []string{"client_and_server"}},
		"fabricapi": {ID: "fabricapi", Title: "Fabric API", ProjectType: "mod", ServerSide: "required"},
		"sodium":    {ID: "sodium", Title: "Sodium", ProjectType: "mod", ServerSide: "unsupported", Environment: []string{"client_only"}},
		"modmenu":   {ID: "modmenu", Title: "Mod Menu", ProjectType: "mod", ServerSide: "unsupported"},
		"cloth":     {ID: "cloth", Title: "Cloth Config", ProjectType: "mod", ServerSide: "optional"},
		"forgeonly": {ID: "forgeonly", Title: "Forge Only", ProjectType: "mod", ServerSide: "required"},
		"pack":      {ID: "pack", Title: "Server Pack", ProjectType: "modpack", ServerSide: "required"},
		"clientpack": {ID: "clientpack", Title: "Pretty Pack", ProjectType: "modpack", ServerSide: "unsupported",
			Environment: []string{"client_only"}},
	}
	file := func(name string) []File {
		return []File{{URL: f.URL + "/data/" + name, Filename: name, Primary: true, Size: 100}}
	}
	versions := map[string][]Version{
		"lithium": {
			{ID: "lith2", ProjectID: "lithium", VersionNumber: "0.13-beta", VersionType: "beta", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"}, Files: file("lithium-beta.jar")},
			{ID: "lith1", ProjectID: "lithium", VersionNumber: "0.12", VersionType: "release", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"}, Files: file("lithium.jar"), DatePublished: "2024-06-01T00:00:00Z",
				Dependencies: []Dependency{
					{ProjectID: ptr("fabricapi"), DependencyType: "required"},
					{ProjectID: ptr("sodium"), DependencyType: "required"},
					{VersionID: ptr("modmenu1"), DependencyType: "required"},
					{ProjectID: ptr("cloth"), DependencyType: "optional"},
					{ProjectID: ptr("forgeonly"), DependencyType: "required"},
					{FileName: ptr("custom.jar"), DependencyType: "required"},
					{ProjectID: ptr("lithium"), DependencyType: "embedded"},
				}},
		},
		"fabricapi": {{ID: "fapi1", ProjectID: "fabricapi", VersionNumber: "0.100", VersionType: "release", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"}, Files: file("fabric-api.jar"), DatePublished: "2024-05-01T00:00:00Z",
			Dependencies: []Dependency{{ProjectID: ptr("lithium"), DependencyType: "required"}}}},
		"sodium": {{ID: "sod1", ProjectID: "sodium", VersionNumber: "0.6", VersionType: "release", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"}, Files: file("sodium.jar")}},
		"cloth":  {{ID: "cloth1", ProjectID: "cloth", VersionNumber: "15", VersionType: "release", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"}, Files: file("cloth.jar")}},
		"pack": {{ID: "pack1", ProjectID: "pack", VersionNumber: "2.0", VersionType: "release", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"},
			Files: []File{{URL: f.URL + "/data/pack.mrpack", Filename: "pack.mrpack", Primary: true}}}},
		"clientpack": {{ID: "cp1", ProjectID: "clientpack", VersionNumber: "1", VersionType: "release", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"}, Files: file("c.mrpack")}},
	}
	byID := map[string]Version{
		"modmenu1": {ID: "modmenu1", ProjectID: "modmenu", VersionNumber: "11", VersionType: "release", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"}, Files: file("modmenu.jar")},
	}
	for _, list := range versions {
		for _, v := range list {
			byID[v.ID] = v
		}
	}
	writeJSON := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("/v2/search", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "sylphiras/phoenix-panel/") {
			http.Error(w, "no user agent", http.StatusBadRequest)
			return
		}
		f.searches = append(f.searches, r.URL.Query())
		writeJSON(w, map[string]any{"total_hits": 3, "offset": 0, "limit": 20, "hits": []Hit{
			{ProjectID: "lithium", Title: "Lithium", ServerSide: "optional", Environment: []string{"client_and_server"}},
			{ProjectID: "sodium", Title: "Sodium", ServerSide: "optional", Environment: []string{"client_only"}},
			{ProjectID: "plugin", Title: "Plugin", ServerSide: "unknown"},
		}})
	})
	mux.HandleFunc("/v2/project/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := projects[r.PathValue("id")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, p)
	})
	mux.HandleFunc("/v2/project/{id}/version", func(w http.ResponseWriter, r *http.Request) {
		var loaders, games []string
		json.Unmarshal([]byte(r.URL.Query().Get("loaders")), &loaders)
		json.Unmarshal([]byte(r.URL.Query().Get("game_versions")), &games)
		out := []Version{}
		for _, v := range versions[r.PathValue("id")] {
			if (len(loaders) == 0 || sharesLoader(&v, Kind{Loaders: loaders})) && (len(games) == 0 || contains(v.GameVersions, games[0])) {
				out = append(out, v)
			}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("/v2/version/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := byID[r.PathValue("id")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, v)
	})
	// Installed files, by the SHA-1 of their contents.
	byID["lith0"] = Version{ID: "lith0", ProjectID: "lithium", VersionNumber: "0.11", VersionType: "release", GameVersions: []string{"1.21.1"}, Loaders: []string{"fabric"}, Files: file("lithium-old.jar"), DatePublished: "2024-01-01T00:00:00Z"}
	hashed := map[string]string{sha1Hex("lith-old"): "lith0", sha1Hex("fapi"): "fapi1"}
	latest := map[string]string{"lithium": "lith1", "fabricapi": "fapi1"}
	mux.HandleFunc("POST /v2/version_files", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Hashes []string }
		json.NewDecoder(r.Body).Decode(&body)
		out := map[string]Version{}
		for _, h := range body.Hashes {
			if id, ok := hashed[h]; ok {
				out[h] = byID[id]
			}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("POST /v2/version_files/update", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Hashes       []string
			VersionTypes []string `json:"version_types"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		f.updateTypes = append(f.updateTypes, body.VersionTypes...)
		out := map[string]Version{}
		for _, h := range body.Hashes {
			if id, ok := hashed[h]; ok {
				out[h] = byID[latest[byID[id].ProjectID]]
			}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("/v2/projects", func(w http.ResponseWriter, r *http.Request) {
		var ids []string
		json.Unmarshal([]byte(r.URL.Query().Get("ids")), &ids)
		out := []Project{}
		for _, id := range ids {
			if p, ok := projects[id]; ok {
				out = append(out, p)
			}
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("/data/pack.mrpack", func(w http.ResponseWriter, r *http.Request) { w.Write(f.pack) })
	f.host = strings.TrimPrefix(f.URL, "http://")
	return f
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (f *fakeModrinth) client() *Client {
	return &Client{BaseURL: func(context.Context) string { return f.URL + "/v2" }, TestHosts: []string{f.host, "cdn.modrinth.com"}}
}

func TestRunsOnServer(t *testing.T) {
	cases := []struct {
		side string
		env  []string
		want bool
	}{
		{"required", nil, true},
		{"optional", nil, true},
		{"unknown", nil, true},
		{"unsupported", nil, false},
		{"optional", []string{"client_only"}, false},
		{"unsupported", []string{"singleplayer_only"}, false},
		{"optional", []string{"client_only", "client_and_server"}, true},
		{"optional", []string{"client_only_server_optional"}, true},
		{"unsupported", []string{"unknown"}, false},
		{"required", []string{"dedicated_server_only"}, true},
	}
	for _, c := range cases {
		if got := RunsOnServer(c.side, c.env); got != c.want {
			t.Errorf("RunsOnServer(%q, %v) = %v, want %v", c.side, c.env, got, c.want)
		}
	}
}

func TestKinds(t *testing.T) {
	if k := KindsFor("paper"); len(k) != 1 || k[0].ID != KindPlugin || k[0].Dir != "plugins" || k[0].ProjectType != "mod" {
		t.Fatalf("paper kinds %+v", k)
	}
	if k := KindsFor("NEOFORGE"); len(k) != 2 || k[0].Dir != "mods" || k[1].ID != KindModpack {
		t.Fatalf("neoforge kinds %+v", k)
	}
	if k := KindsFor("VANILLA"); len(k) != 0 {
		t.Fatalf("vanilla kinds %+v", k)
	}
	if _, ok := KindFor("PAPER", KindMod); ok {
		t.Fatal("paper can install mods")
	}
}

func TestSearchHidesClientOnly(t *testing.T) {
	f := newFake(t)
	kind, _ := KindFor("FABRIC", KindMod)
	res, err := f.client().Search(context.Background(), SearchQuery{Query: "lith", Kind: kind, GameVersion: "1.21.1", Index: "downloads"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 || res.Hits[0].ProjectID != "lithium" || res.Hits[1].ProjectID != "plugin" || res.Hidden != 1 {
		t.Fatalf("hits %+v hidden %d", res.Hits, res.Hidden)
	}
	q := f.searches[0]
	if q.Get("facets") != `[["project_type:mod"],["categories:fabric"],["versions:1.21.1"],["server_side!=unsupported"]]` || q.Get("index") != "downloads" || q.Get("query") != "lith" {
		t.Fatalf("search query %v", q)
	}
}

func names(files []PlannedFile) string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return strings.Join(out, ",")
}

func skipped(s []Skipped) string {
	var out []string
	for _, x := range s {
		out = append(out, x.Name+"="+x.Reason)
	}
	return strings.Join(out, ",")
}

func TestPlanModSkipsClientOnlyDependencies(t *testing.T) {
	f := newFake(t)
	c := f.client()
	plan, err := c.Plan(context.Background(), PlanRequest{ServerType: "FABRIC", Kind: KindMod, ProjectID: "lithium", GameVersion: "1.21.1"})
	if err != nil {
		t.Fatal(err)
	}
	// The release is preferred over the newer beta; Fabric API comes
	// along, the client-only and Forge-only ones do not.
	if got := names(plan.Files); got != "mods/lithium.jar,mods/fabric-api.jar" {
		t.Fatalf("files %s", got)
	}
	if !plan.Files[1].Dependency || plan.Files[0].Dependency || plan.Version.ID != "lith1" || plan.TotalSize != 200 {
		t.Fatalf("plan %+v", plan)
	}
	if got := skipped(plan.Skipped); got != "Sodium=client_only,Mod Menu=client_only,Cloth Config=optional_dependency,Forge Only=no_version,custom.jar=external" {
		t.Fatalf("skipped %s", got)
	}

	// Files already in the folder are not downloaded again.
	plan, err = c.Plan(context.Background(), PlanRequest{ServerType: "FABRIC", Kind: KindMod, ProjectID: "lithium", GameVersion: "1.21.1", Existing: map[string]bool{"fabric-api.jar": true}})
	if err != nil || names(plan.Files) != "mods/lithium.jar" || !strings.HasSuffix(skipped(plan.Skipped), "Fabric API=installed") {
		t.Fatalf("plan %+v, %v", plan, err)
	}

	// A chosen version must fit the server.
	if _, err := c.Plan(context.Background(), PlanRequest{ServerType: "FABRIC", Kind: KindMod, ProjectID: "lithium", VersionID: "sod1"}); err == nil {
		t.Fatal("another project's version was accepted")
	}
	if _, err := c.Plan(context.Background(), PlanRequest{ServerType: "FABRIC", Kind: KindMod, ProjectID: "lithium", VersionID: "lith2", GameVersion: "1.20.1"}); err == nil {
		t.Fatal("a version for another Minecraft version was accepted")
	}
	plan, err = c.Plan(context.Background(), PlanRequest{ServerType: "FABRIC", Kind: KindMod, ProjectID: "lithium", VersionID: "lith2"})
	if err != nil || names(plan.Files) != "mods/lithium-beta.jar" {
		t.Fatalf("plan %+v, %v", plan, err)
	}
}

func TestPlanRefusesClientOnlyAndWrongKinds(t *testing.T) {
	f := newFake(t)
	c := f.client()
	ctx := context.Background()
	for _, req := range []PlanRequest{
		{ServerType: "FABRIC", Kind: KindMod, ProjectID: "sodium"},
		{ServerType: "FABRIC", Kind: KindModpack, ProjectID: "clientpack"},
		{ServerType: "FABRIC", Kind: KindModpack, ProjectID: "lithium"},
		{ServerType: "FABRIC", Kind: KindMod, ProjectID: "pack"},
		{ServerType: "PAPER", Kind: KindMod, ProjectID: "lithium"},
		{ServerType: "VANILLA", Kind: KindMod, ProjectID: "lithium"},
		{ServerType: "FORGE", Kind: KindMod, ProjectID: "lithium"},
		{ServerType: "FABRIC", Kind: KindMod, ProjectID: "missing"},
		{ServerType: "FABRIC", Kind: KindMod, ProjectID: "../search"},
	} {
		if p, err := c.Plan(ctx, req); err == nil {
			t.Errorf("request %+v was planned: %+v", req, p)
		}
	}
}

func buildPack(t *testing.T, host string, extra map[string]string) []byte {
	index := map[string]any{
		"formatVersion": 1, "game": "minecraft", "versionId": "2.0", "name": "Server Pack",
		"dependencies": map[string]string{"minecraft": "1.21.1", "fabric-loader": "0.16.5"},
		"files": []map[string]any{
			{"path": "mods/lithium.jar", "downloads": []string{"https://cdn.modrinth.com/data/a/lithium.jar"}, "fileSize": 10, "env": map[string]string{"client": "required", "server": "required"}},
			{"path": "mods/sodium.jar", "downloads": []string{"https://cdn.modrinth.com/data/b/sodium.jar"}, "fileSize": 20, "env": map[string]string{"client": "required", "server": "unsupported"}},
			{"path": "mods/spark.jar", "downloads": []string{"https://evil.example/spark.jar", "http://" + host + "/spark.jar"}, "fileSize": 30, "env": map[string]string{"client": "optional", "server": "optional"}},
			{"path": "mods/noenv.jar", "downloads": []string{"https://cdn.modrinth.com/data/c/noenv.jar"}, "fileSize": 40},
			{"path": "../escape.jar", "downloads": []string{"https://cdn.modrinth.com/data/d/escape.jar"}},
			{"path": "mods/elsewhere.jar", "downloads": []string{"https://evil.example/elsewhere.jar"}},
		},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("modrinth.index.json")
	json.NewEncoder(w).Encode(index)
	files := map[string]string{
		"overrides/config/lithium.properties":         "both",
		"overrides/server.properties":                 "motd=pack",
		"server-overrides/server.properties":          "motd=server",
		"client-overrides/options.txt":                "client",
		"overrides/../../etc/passwd":                  "x",
		"overrides/config/":                           "",
		"client-overrides/config/sodium-options.json": "{}",
	}
	for k, v := range extra {
		files[k] = v
	}
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func TestPlanModpackKeepsServerFiles(t *testing.T) {
	f := newFake(t)
	f.pack = buildPack(t, f.host, nil)
	plan, err := f.client().Plan(context.Background(), PlanRequest{ServerType: "FABRIC", Kind: KindModpack, ProjectID: "pack", GameVersion: "1.21.1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(plan.Files); got != "mods/lithium.jar,mods/spark.jar,mods/noenv.jar" {
		t.Fatalf("files %s", got)
	}
	if !plan.Files[1].Optional || plan.Files[1].URL != "http://"+f.host+"/spark.jar" || plan.TotalSize != 80 {
		t.Fatalf("files %+v", plan.Files)
	}
	if got := skipped(plan.Skipped); !strings.Contains(got, "sodium.jar=client_only") || !strings.Contains(got, "escape.jar=unsafe") ||
		!strings.Contains(got, "elsewhere.jar=unsafe") || !strings.Contains(got, "passwd=unsafe") {
		t.Fatalf("skipped %s", got)
	}
	if plan.Pack == nil || plan.Pack.Minecraft != "1.21.1" || plan.Pack.Loader != "fabric" || plan.Pack.LoaderVersion != "0.16.5" {
		t.Fatalf("pack %+v", plan.Pack)
	}
	// Server overrides come after the shared ones so they win; client
	// overrides are left out.
	var got []string
	for _, o := range plan.overrides {
		b, err := readOverride(o)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, o.path+"="+string(b))
	}
	joined := strings.Join(got, ",")
	if len(got) != 3 || !strings.HasSuffix(joined, "server.properties=motd=server") || strings.Contains(joined, "options.txt") || strings.Contains(joined, "sodium-options") {
		t.Fatalf("overrides %s", joined)
	}
	if plan.Pack.Overrides != 3 {
		t.Fatalf("override count %d", plan.Pack.Overrides)
	}
}

func TestPlanModpackRejectsDamagedFiles(t *testing.T) {
	f := newFake(t)
	f.pack = []byte("not a zip")
	if _, err := f.client().Plan(context.Background(), PlanRequest{ServerType: "FABRIC", Kind: KindModpack, ProjectID: "pack"}); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("a damaged pack was planned: %v", err)
	}
}

func TestAllowedURL(t *testing.T) {
	c := &Client{}
	for u, want := range map[string]bool{
		"https://cdn.modrinth.com/data/x.jar":      true,
		"https://CDN.modrinth.com/data/x.jar":      true,
		"http://cdn.modrinth.com/data/x.jar":       false,
		"https://cdn.modrinth.com:8443/data/x.jar": false,
		"https://user@cdn.modrinth.com/x.jar":      false,
		"https://cdn.modrinth.com.evil.io/x.jar":   false,
		"https://github.com/x/y/releases/x.jar":    false,
	} {
		if got := c.allowedURL(u, projectHosts); got != want {
			t.Errorf("allowedURL(%s) = %v", u, got)
		}
	}
	if !c.allowedURL("https://github.com/x/y/releases/x.jar", packHosts) {
		t.Error("github downloads are refused in modpacks")
	}
}
