package players

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Service reads and changes a server's players through Wings.
type Service struct {
	Wings *wings.Client
	// Wait is how long to wait for the answer to "list" (3s), Poll how
	// often to read the console meanwhile (300ms) and CacheFor how long an
	// answer is reused (5s), so several people on the page do not flood
	// the console.
	Wait, Poll, CacheFor time.Duration

	online sync.Map // server UUID -> *onlineEntry
}

type onlineEntry struct {
	mu  sync.Mutex
	at  time.Time
	val Online
}

func (s *Service) wait() time.Duration  { return or(s.Wait, 3*time.Second) }
func (s *Service) poll() time.Duration  { return or(s.Poll, 300*time.Millisecond) }
func (s *Service) cache() time.Duration { return or(s.CacheFor, 5*time.Second) }

func or(d, def time.Duration) time.Duration {
	if d == 0 {
		return def
	}
	return d
}

// Online sends "list" to a running server and reads the answer from the
// console. When the server does not answer in time, Known is false.
func (s *Service) Online(ctx context.Context, n *models.Node, serverUUID string) (Online, error) {
	v, _ := s.online.LoadOrStore(serverUUID, &onlineEntry{})
	e := v.(*onlineEntry)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.at.IsZero() && time.Since(e.at) < s.cache() {
		return e.val, nil
	}
	before, err := s.Wings.Logs(ctx, n, serverUUID, 100)
	if err != nil {
		return Online{}, err
	}
	if err := s.command(ctx, n, serverUUID, "list"); err != nil {
		return Online{}, err
	}
	deadline := time.Now().Add(s.wait())
	result := Online{Players: []string{}}
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return Online{}, ctx.Err()
		case <-time.After(s.poll()):
		}
		after, err := s.Wings.Logs(ctx, n, serverUUID, 100)
		if err != nil {
			return Online{}, err
		}
		if o, ok := ParseList(newLines(before, after)); ok {
			result = o
			break
		}
	}
	e.val, e.at = result, time.Now()
	return result, nil
}

// Forget drops the cached online list, after a kick or ban.
func (s *Service) Forget(serverUUID string) { s.online.Delete(serverUUID) }

func (s *Service) command(ctx context.Context, n *models.Node, serverUUID, cmd string) error {
	err := s.Wings.Commands(ctx, n, serverUUID, []string{cmd})
	if err != nil && wings.StatusOf(err) == http.StatusBadGateway {
		return api.NewError(http.StatusBadGateway, "HttpException", "Server must be online in order to send commands.")
	}
	return err
}

// Player is an entry of whitelist.json.
type Player struct {
	Name string `json:"name"`
	UUID string `json:"uuid"`
}

// Operator is an entry of ops.json.
type Operator struct {
	Name  string `json:"name"`
	UUID  string `json:"uuid"`
	Level int    `json:"level"`
}

// Ban is an entry of banned-players.json.
type Ban struct {
	Name    string `json:"name"`
	UUID    string `json:"uuid"`
	Reason  string `json:"reason"`
	Source  string `json:"source"`
	Created string `json:"created"`
	Expires string `json:"expires"`
}

// Lists are the server's whitelist, operators and bans.
type Lists struct {
	// WhitelistEnabled is white-list in server.properties (nil when the
	// file cannot be read).
	WhitelistEnabled *bool      `json:"whitelist_enabled"`
	Whitelist        []Player   `json:"whitelist"`
	Operators        []Operator `json:"operators"`
	Banned           []Ban      `json:"banned"`
}

// maxFile is the most read of one list file; a server with a million bans
// can use the console.
const maxFile = 4 << 20

// Lists reads the list files from the server's directory. Missing or
// unreadable files are empty lists: a new server has none yet.
func (s *Service) Lists(ctx context.Context, n *models.Node, serverUUID string) Lists {
	out := Lists{Whitelist: []Player{}, Operators: []Operator{}, Banned: []Ban{}}
	var wg sync.WaitGroup
	read := func(file string, into any) {
		defer wg.Done()
		b, err := s.Wings.FileContents(ctx, n, serverUUID, file, maxFile)
		if err != nil || len(b) == 0 {
			return
		}
		_ = json.Unmarshal(b, into)
	}
	wg.Add(3)
	go read("/whitelist.json", &out.Whitelist)
	go read("/ops.json", &out.Operators)
	go read("/banned-players.json", &out.Banned)
	var props []byte
	wg.Add(1)
	go func() {
		defer wg.Done()
		props, _ = s.Wings.FileContents(ctx, n, serverUUID, "/server.properties", 1<<20)
	}()
	wg.Wait()
	if props != nil {
		v := property(string(props), "white-list") == "true"
		out.WhitelistEnabled = &v
	}
	// A broken file can unmarshal to null.
	if out.Whitelist == nil {
		out.Whitelist = []Player{}
	}
	if out.Operators == nil {
		out.Operators = []Operator{}
	}
	if out.Banned == nil {
		out.Banned = []Ban{}
	}
	return out
}

func property(file, key string) string {
	for _, line := range strings.Split(file, "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Action is something the player manager can do.
type Action string

const (
	Kick            Action = "kick"
	BanPlayer       Action = "ban"
	Pardon          Action = "pardon"
	WhitelistAdd    Action = "whitelist-add"
	WhitelistRemove Action = "whitelist-remove"
	WhitelistOn     Action = "whitelist-on"
	WhitelistOff    Action = "whitelist-off"
	Op              Action = "op"
	Deop            Action = "deop"
)

// Actions lists every action.
var Actions = []Action{Kick, BanPlayer, Pardon, WhitelistAdd, WhitelistRemove, WhitelistOn, WhitelistOff, Op, Deop}

// NeedsPlayer reports whether the action is about one player.
func (a Action) NeedsPlayer() bool { return a != WhitelistOn && a != WhitelistOff }

// CleanReason makes a kick or ban reason safe to put on a command line:
// one line of printable text, at most 200 characters.
func CleanReason(reason string) string {
	reason = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, reason)
	reason = strings.Join(strings.Fields(reason), " ")
	if r := []rune(reason); len(r) > 200 {
		reason = string(r[:200])
	}
	return reason
}

// Command builds the console command for an action. player must pass
// ValidName when the action needs one.
func Command(a Action, player, reason string) (string, error) {
	if a.NeedsPlayer() && !ValidName(player) {
		return "", fmt.Errorf("invalid player name %q", player)
	}
	reason = CleanReason(reason)
	withReason := func(cmd string) string {
		if reason == "" {
			return cmd
		}
		return cmd + " " + reason
	}
	switch a {
	case Kick:
		return withReason("kick " + player), nil
	case BanPlayer:
		return withReason("ban " + player), nil
	case Pardon:
		return "pardon " + player, nil
	case WhitelistAdd:
		return "whitelist add " + player, nil
	case WhitelistRemove:
		return "whitelist remove " + player, nil
	case WhitelistOn:
		return "whitelist on", nil
	case WhitelistOff:
		return "whitelist off", nil
	case Op:
		return "op " + player, nil
	case Deop:
		return "deop " + player, nil
	}
	return "", fmt.Errorf("unknown action %q", a)
}

// Run sends the command for an action.
func (s *Service) Run(ctx context.Context, n *models.Node, serverUUID string, a Action, player, reason string) error {
	cmd, err := Command(a, player, reason)
	if err != nil {
		return err
	}
	if err := s.command(ctx, n, serverUUID, cmd); err != nil {
		return err
	}
	s.Forget(serverUUID)
	return nil
}
