package eggcatalog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const paperEgg = `{
  "meta": {"version": "PTDL_v2"},
  "name": "Paper",
  "author": "parker@pterodactyl.io",
  "description": "High performance Spigot fork.",
  "features": ["eula", "java_version"],
  "docker_images": {"Java 21": "ghcr.io/pterodactyl/yolks:java_21", "Java 17": "ghcr.io/pterodactyl/yolks:java_17"},
  "variables": [{"env_variable": "SERVER_JARFILE"}, {"env_variable": "BUILD_NUMBER"}]
}`

const botEgg = `{"meta": {"version": "PTDL_v1"}, "name": "Big Brother Bot", "description": "Bot", "image": "quay.io/x:latest", "variables": []}`

func fake(t *testing.T) (*Client, *atomic.Int32) {
	t.Helper()
	var trees atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/pterodactyl/game-eggs/git/trees/main", func(w http.ResponseWriter, r *http.Request) {
		trees.Add(1)
		if r.URL.Query().Get("recursive") != "1" {
			t.Errorf("tree not recursive")
		}
		json.NewEncoder(w).Encode(map[string]any{"tree": []map[string]string{
			{"path": "minecraft", "type": "tree"},
			{"path": "minecraft/java/paper/egg-paper.json", "type": "blob"},
			{"path": "minecraft/java/paper/README.md", "type": "blob"},
			{"path": "minecraft/java/server.properties", "type": "blob"},
			{"path": "broken/egg-broken.json", "type": "blob"},
		}})
	})
	mux.HandleFunc("/repos/pterodactyl/application-eggs/git/trees/main", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"tree": []map[string]string{
			{"path": "b3/egg-big-brother-bot.json", "type": "blob"},
			{"path": "c#/egg-generic-c.json", "type": "blob"},
		}})
	})
	mux.HandleFunc("/repos/pterodactyl/generic-eggs/git/trees/main", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	})
	mux.HandleFunc("/pterodactyl/game-eggs/main/minecraft/java/paper/egg-paper.json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(paperEgg))
	})
	mux.HandleFunc("/pterodactyl/game-eggs/main/broken/egg-broken.json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"not": "an egg"}`))
	})
	mux.HandleFunc("/pterodactyl/application-eggs/main/b3/egg-big-brother-bot.json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(botEgg))
	})
	mux.HandleFunc("/pterodactyl/application-eggs/main/c%23/egg-generic-c.json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"meta": {"version": "PTDL_v2"}, "name": "Generic C#", "docker_images": {}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{APIURL: srv.URL, RawURL: srv.URL, HTTP: srv.Client()}, &trees
}

func TestListAndFetch(t *testing.T) {
	c, trees := fake(t)
	ctx := context.Background()
	cat, err := c.List(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Eggs) != 3 {
		t.Fatalf("got %d eggs, want 3: %+v", len(cat.Eggs), cat.Eggs)
	}
	if len(cat.Failed) != 1 || cat.Failed[0] != "generic-eggs" {
		t.Errorf("failed = %v", cat.Failed)
	}
	bot, csharp, paper := cat.Eggs[0], cat.Eggs[1], cat.Eggs[2]
	if csharp.SourceURL != "https://github.com/pterodactyl/application-eggs/blob/main/c%23/egg-generic-c.json" {
		t.Errorf("c# source = %s", csharp.SourceURL)
	}
	if paper.Name != "Paper" || paper.Category != "games" || paper.Group != "minecraft" || paper.Variables != 2 {
		t.Errorf("paper = %+v", paper)
	}
	if strings.Join(paper.Images, ",") != "Java 21,Java 17" {
		t.Errorf("images = %v (want file order)", paper.Images)
	}
	if paper.SiteURL != "https://eggs.pterodactyl.io/egg/games-paper" {
		t.Errorf("site = %s", paper.SiteURL)
	}
	if paper.SourceURL != "https://github.com/pterodactyl/game-eggs/blob/main/minecraft/java/paper/egg-paper.json" {
		t.Errorf("source = %s", paper.SourceURL)
	}
	if bot.SiteURL != "https://eggs.pterodactyl.io/egg/applications-big-brother-bot" || len(bot.Images) != 1 {
		t.Errorf("bot = %+v", bot)
	}

	// Cached: no second tree request.
	if _, err := c.List(ctx, false); err != nil || trees.Load() != 1 {
		t.Errorf("list not cached (trees=%d, err=%v)", trees.Load(), err)
	}
	if _, err := c.List(ctx, true); err != nil || trees.Load() != 2 {
		t.Errorf("refresh did not reload (trees=%d, err=%v)", trees.Load(), err)
	}

	raw, e, err := c.Fetch(ctx, "game-eggs/minecraft/java/paper/egg-paper.json")
	if err != nil || e.Name != "Paper" || string(raw) != paperEgg {
		t.Fatalf("fetch: %v %+v", err, e)
	}
	for _, id := range []string{"game-eggs/broken/egg-broken.json", "game-eggs/../../etc/passwd", "other/egg.json"} {
		if _, _, err := c.Fetch(ctx, id); err == nil {
			t.Errorf("fetch %q: want error", id)
		}
	}
}

func TestListUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer srv.Close()
	c := &Client{APIURL: srv.URL, RawURL: srv.URL, HTTP: srv.Client()}
	_, err := c.List(context.Background(), false)
	if err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("err = %v", err)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Paper":              "paper",
		"Code-Server":        "code-server",
		"Big Brother Bot":    "big-brother-bot",
		"Counter-Strike 2":   "counter-strike-2",
		"5e Tools":           "5e-tools",
		"  Forge (Enhanced)": "forge-enhanced",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}
