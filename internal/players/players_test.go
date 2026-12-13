package players

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

func TestParseList(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  Online
	}{
		{"paper", []string{"[12:00:00 INFO]: Done (3.2s)!", "[12:00:01 INFO]: There are 2 of a max of 20 players online: Steve, Alex_99"},
			Online{true, 2, 20, []string{"Steve", "Alex_99"}}},
		{"vanilla empty", []string{"[12:00:00] [Server thread/INFO]: There are 0 of a max of 10 players online: "},
			Online{true, 0, 10, []string{}}},
		{"forge", []string{"[12:00:00] [Server thread/INFO] [minecraft/DedicatedServer]: There are 1 of a max of 20 players online: Notch"},
			Online{true, 1, 20, []string{"Notch"}}},
		{"ansi", []string{"\x1b[0m[12:00:00 INFO]: There are 1 of a max of 20 players online: \x1b[33mSteve\x1b[0m"},
			Online{true, 1, 20, []string{"Steve"}}},
		{"legacy", []string{"[12:00:00 INFO]: There are 2/20 players online:", "[12:00:00 INFO]: Steve, Alex"},
			Online{true, 2, 20, []string{"Steve", "Alex"}}},
		{"essentials", []string{
			"[12:00:00 INFO]: There are §c3§6 out of maximum §c20§6 players online.",
			"[12:00:00 INFO]: §6Admins§r: [AFK]Steve",
			"[12:00:00 INFO]: §6default§r: Alex, ~Bob",
			"[12:00:01 INFO]: Something else: happened",
		}, Online{true, 3, 20, []string{"Steve", "Alex", "Bob"}}},
		{"geyser", []string{"[12:00:00 INFO]: There are 1 of a max of 20 players online: .BedrockGuy"},
			Online{true, 1, 20, []string{".BedrockGuy"}}},
		{"latest wins", []string{
			"[12:00:00 INFO]: There are 1 of a max of 20 players online: Old",
			"[12:00:05 INFO]: There are 1 of a max of 20 players online: New",
		}, Online{true, 1, 20, []string{"New"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := ParseList(c.lines)
			if !ok || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseList = %+v, %v; want %+v", got, ok, c.want)
			}
		})
	}
	if _, ok := ParseList([]string{"[12:00:00 INFO]: Steve joined the game"}); ok {
		t.Fatal("found a list in unrelated output")
	}
}

func TestNewLines(t *testing.T) {
	if got := newLines([]string{"a", "b"}, []string{"a", "b", "c"}); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatal(got)
	}
	if got := newLines([]string{"a", "b"}, []string{"b", "c"}); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatal(got)
	}
	if got := newLines([]string{"x", "b"}, []string{"a", "b", "c", "b"}); len(got) != 4 {
		t.Fatalf("a repeated line was taken as the old end: %v", got)
	}
	if got := newLines([]string{"a", "b"}, []string{"a", "b"}); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestCommand(t *testing.T) {
	ok := map[Action]string{
		Kick: "kick Steve Be nice", BanPlayer: "ban Steve Be nice", Pardon: "pardon Steve",
		WhitelistAdd: "whitelist add Steve", WhitelistRemove: "whitelist remove Steve",
		WhitelistOn: "whitelist on", WhitelistOff: "whitelist off", Op: "op Steve", Deop: "deop Steve",
	}
	for a, want := range ok {
		got, err := Command(a, "Steve", "Be\nnice")
		if a != Kick && a != BanPlayer {
			got, err = Command(a, "Steve", "")
		}
		if err != nil || got != want {
			t.Errorf("Command(%s) = %q, %v; want %q", a, got, err, want)
		}
	}
	for _, bad := range []string{"", "Steve op", "Steve\nstop", "a;b", "@a", "@e[type=player]", strings.Repeat("a", 30)} {
		if _, err := Command(Op, bad, ""); err == nil {
			t.Errorf("Command accepted %q", bad)
		}
	}
	if got := CleanReason(strings.Repeat("é", 250) + "\r\nstop"); len([]rune(got)) != 200 || strings.ContainsAny(got, "\r\n") {
		t.Errorf("CleanReason = %q", got)
	}
}

// fakeWings answers like Wings: "list" adds the answer to the console a
// little later.
type fakeWings struct {
	mu       sync.Mutex
	logs     []string
	commands []string
	files    map[string]string
	answer   string
}

func (f *fakeWings) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/logs"):
		_ = json.NewEncoder(w).Encode(map[string]any{"data": f.logs})
	case strings.HasSuffix(r.URL.Path, "/commands"):
		var body struct{ Commands []string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.commands = append(f.commands, body.Commands...)
		if len(body.Commands) == 1 && body.Commands[0] == "list" && f.answer != "" {
			answer := f.answer
			time.AfterFunc(50*time.Millisecond, func() {
				f.mu.Lock()
				f.logs = append(f.logs, answer)
				f.mu.Unlock()
			})
		}
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(r.URL.Path, "/files/contents"):
		c, ok := f.files[r.URL.Query().Get("file")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"The requested resource does not exist on this instance."}`)
			return
		}
		_, _ = io.WriteString(w, c)
	default:
		http.NotFound(w, r)
	}
}

func setup(t *testing.T, f *fakeWings) (*Service, *models.Node) {
	enc, err := laravel.New("base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	token, _ := enc.EncryptString("token")
	n := &models.Node{Scheme: "http", FQDN: u.Hostname(), DaemonListen: uint16(port), DaemonToken: token}
	return &Service{Wings: &wings.Client{Enc: enc}, Wait: time.Second, Poll: 20 * time.Millisecond}, n
}

func TestOnline(t *testing.T) {
	f := &fakeWings{
		logs:   []string{"[12:00:00 INFO]: There are 1 of a max of 20 players online: Stale"},
		answer: "[12:00:09 INFO]: There are 2 of a max of 20 players online: Steve, Alex",
	}
	s, n := setup(t, f)
	got, err := s.Online(context.Background(), n, "srv")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Online{true, 2, 20, []string{"Steve", "Alex"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("Online = %+v, want %+v", got, want)
	}
	// A second look within CacheFor reuses the answer.
	if _, err := s.Online(context.Background(), n, "srv"); err != nil {
		t.Fatal(err)
	}
	if len(f.commands) != 1 {
		t.Fatalf("commands = %v, want one list", f.commands)
	}
	// A kick forgets it.
	if err := s.Run(context.Background(), n, "srv", Kick, "Steve", ""); err != nil {
		t.Fatal(err)
	}
	f.answer = "[12:00:10 INFO]: There are 1 of a max of 20 players online: Alex"
	got, _ = s.Online(context.Background(), n, "srv")
	if !reflect.DeepEqual(got.Players, []string{"Alex"}) || !reflect.DeepEqual(f.commands, []string{"list", "kick Steve", "list"}) {
		t.Fatalf("after kick: %+v, commands %v", got, f.commands)
	}
}

func TestOnlineNoAnswer(t *testing.T) {
	f := &fakeWings{logs: []string{"[12:00:00 INFO]: There are 1 of a max of 20 players online: Stale"}}
	s, n := setup(t, f)
	s.Wait = 100 * time.Millisecond
	got, err := s.Online(context.Background(), n, "srv")
	if err != nil {
		t.Fatal(err)
	}
	if got.Known || len(got.Players) != 0 {
		t.Fatalf("an old answer was used: %+v", got)
	}
}

func TestLists(t *testing.T) {
	f := &fakeWings{files: map[string]string{
		"/whitelist.json":      `[{"uuid":"u1","name":"Steve"}]`,
		"/ops.json":            `[{"uuid":"u2","name":"Alex","level":4,"bypassesPlayerLimit":false}]`,
		"/banned-players.json": `[{"uuid":"u3","name":"Griefer","created":"2026-01-01 10:00:00 +0000","source":"Server","expires":"forever","reason":"Griefing"}]`,
		"/server.properties":   "#Minecraft server properties\nmotd=Hi\nwhite-list=true\n",
	}}
	s, n := setup(t, f)
	got := s.Lists(context.Background(), n, "srv")
	if got.WhitelistEnabled == nil || !*got.WhitelistEnabled {
		t.Fatal("whitelist not read as on")
	}
	if len(got.Whitelist) != 1 || got.Whitelist[0].Name != "Steve" || got.Operators[0].Level != 4 || got.Banned[0].Reason != "Griefing" {
		t.Fatalf("Lists = %+v", got)
	}

	f.mu.Lock()
	f.files = map[string]string{}
	f.mu.Unlock()
	empty := s.Lists(context.Background(), n, "srv")
	if empty.WhitelistEnabled != nil || empty.Whitelist == nil || empty.Operators == nil || empty.Banned == nil {
		t.Fatalf("missing files: %+v", empty)
	}
}
