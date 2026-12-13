package collab

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type testClient struct {
	t  *testing.T
	ws *websocket.Conn
}

func dial(t *testing.T, srv *httptest.Server, user string) *testClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/?user="+user, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.SetReadLimit(1 << 24)
	t.Cleanup(func() { _ = ws.CloseNow() })
	return &testClient{t, ws}
}

func (c *testClient) read() (websocket.MessageType, []byte) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	typ, data, err := c.ws.Read(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	return typ, data
}

func (c *testClient) readJSON() map[string]any {
	c.t.Helper()
	typ, data := c.read()
	if typ != websocket.MessageText {
		c.t.Fatalf("got binary %v, want text", data)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		c.t.Fatal(err)
	}
	return m
}

func (c *testClient) readBinary(kind byte) []byte {
	c.t.Helper()
	typ, data := c.read()
	if typ != websocket.MessageBinary || len(data) == 0 || data[0] != kind {
		c.t.Fatalf("got %v %q, want binary type %d", typ, data, kind)
	}
	return data[1:]
}

func (c *testClient) write(typ websocket.MessageType, data []byte) {
	c.t.Helper()
	if err := c.ws.Write(context.Background(), typ, data); err != nil {
		c.t.Fatal(err)
	}
}

// join reads the welcome, the sync and (with others present) the awareness
// frames up to "synced".
func (c *testClient) join() (welcome map[string]any, updates [][]byte) {
	c.t.Helper()
	welcome = c.readJSON()
	if welcome["type"] != "welcome" {
		c.t.Fatalf("first message %v", welcome)
	}
	r := &reader{b: c.readBinary(msgSync)}
	for r.pos < len(r.b) {
		u, err := r.varBytes()
		if err != nil {
			c.t.Fatal(err)
		}
		updates = append(updates, u)
	}
	for {
		typ, data := c.read()
		if typ == websocket.MessageText && strings.Contains(string(data), `"synced"`) {
			return welcome, updates
		}
	}
}

func newTestServer(t *testing.T, content string) (*Hub, *httptest.Server, *atomic.Int32) {
	hub := &Hub{Grace: 50 * time.Millisecond}
	var loads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := r.URL.Query().Get("user")
		hub.Serve(w, r, Session{
			Key: "srv:/file.txt", UserID: uint32(len(user)), Name: user, CanWrite: user != "viewer",
			Load: func(context.Context) (string, error) { loads.Add(1); return content, nil },
		})
	}))
	t.Cleanup(srv.Close)
	return hub, srv, &loads
}

func TestRoomSyncAndRelay(t *testing.T) {
	hub, srv, loads := newTestServer(t, "line one\r\nline two")
	alice := dial(t, srv, "alice")
	welcome, updates := alice.join()
	if welcome["readOnly"] != false || welcome["savedHash"] != hashString("line one\nline two") {
		t.Fatalf("welcome %v", welcome)
	}
	if len(updates) != 1 || !bytes.Contains(updates[0], []byte("line one\nline two")) {
		t.Fatalf("seed %q", updates)
	}

	bob := dial(t, srv, "bob")
	_, updates = bob.join()
	if len(updates) != 1 || loads.Load() != 1 {
		t.Fatalf("bob got %d updates, %d loads", len(updates), loads.Load())
	}

	// An update from alice reaches bob, and later joiners get it too.
	alice.write(websocket.MessageBinary, []byte{msgSync, 9, 9, 9})
	got := bob.readBinary(msgSync)
	if !bytes.Equal(got, []byte{3, 9, 9, 9}) {
		t.Fatalf("relayed %v", got)
	}

	// Awareness: the user field is replaced with the server's.
	aw := encodeAwareness([]awarenessEntry{{client: 42, clock: 1, state: []byte(`{"user":{"name":"mallory","color":"red\" onload=x"},"cursor":null}`)}})
	alice.write(websocket.MessageBinary, append([]byte{msgAwareness}, aw...))
	entries, err := parseAwareness(bob.readBinary(msgAwareness))
	if err != nil || len(entries) != 1 || entries[0].client != 42 {
		t.Fatalf("awareness %v %v", entries, err)
	}
	var state struct {
		User   User `json:"user"`
		Cursor any  `json:"cursor"`
	}
	_ = json.Unmarshal(entries[0].state, &state)
	if state.User.Name != "alice" || !strings.HasPrefix(state.User.Color, "#") {
		t.Fatalf("state %s", entries[0].state)
	}

	// Saving tells the others.
	alice.write(websocket.MessageText, []byte(`{"type":"saved","hash":"abcd1234"}`))
	if m := bob.readJSON(); m["type"] != "saved" || m["by"] != "alice" || m["hash"] != "abcd1234" {
		t.Fatalf("saved %v", m)
	}

	carol := dial(t, srv, "carol")
	welcome, updates = carol.join()
	if len(updates) != 2 || welcome["savedHash"] != "abcd1234" {
		t.Fatalf("carol: %d updates, %v", len(updates), welcome)
	}

	// Leaving removes alice's cursor for the others.
	_ = alice.ws.Close(websocket.StatusNormalClosure, "")
	entries, _ = parseAwareness(bob.readBinary(msgAwareness))
	if len(entries) != 1 || entries[0].client != 42 || entries[0].clock != 2 || string(entries[0].state) != "null" {
		t.Fatalf("removal %+v", entries)
	}

	_ = bob.ws.Close(websocket.StatusNormalClosure, "")
	_ = carol.ws.Close(websocket.StatusNormalClosure, "")
	deadline := time.Now().Add(2 * time.Second)
	for hub.Rooms() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.Rooms() != 0 {
		t.Fatal("room was not closed after everyone left")
	}
}

func TestReadOnlyCannotChange(t *testing.T) {
	_, srv, _ := newTestServer(t, "x")
	viewer := dial(t, srv, "viewer")
	if w, _ := viewer.join(); w["readOnly"] != true {
		t.Fatalf("welcome %v", w)
	}
	editor := dial(t, srv, "editor")
	editor.join()
	viewer.write(websocket.MessageBinary, []byte{msgSync, 1, 2, 3})
	viewer.write(websocket.MessageText, []byte(`{"type":"saved","hash":"00000000"}`))
	// The next thing the editor hears is the viewer's cursor, not the update.
	aw := encodeAwareness([]awarenessEntry{{client: 7, clock: 1, state: []byte(`{}`)}})
	viewer.write(websocket.MessageBinary, append([]byte{msgAwareness}, aw...))
	entries, err := parseAwareness(editor.readBinary(msgAwareness))
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if !strings.Contains(string(entries[0].state), `"readOnly":true`) {
		t.Fatalf("state %s", entries[0].state)
	}
}

func TestCompaction(t *testing.T) {
	hub, srv, _ := newTestServer(t, "seed")
	alice := dial(t, srv, "alice")
	alice.join()
	for i := 1; i < compactAfter; i++ {
		alice.write(websocket.MessageBinary, []byte{msgSync, byte(i)})
	}
	if m := alice.readJSON(); m["type"] != "compact" {
		t.Fatalf("got %v", m)
	}
	alice.write(websocket.MessageBinary, []byte{msgSync, 0xee}) // arrives after the request
	alice.write(websocket.MessageBinary, []byte{msgSnapshot, 0xaa, 0xbb})
	// The hub reads alice's messages on its own goroutine: wait until it has
	// taken the snapshot before bob joins, or bob gets the uncompacted log.
	compacted := func() bool {
		hub.mu.Lock()
		rm := hub.rooms["srv:/file.txt"]
		hub.mu.Unlock()
		if rm == nil {
			return false
		}
		rm.mu.Lock()
		defer rm.mu.Unlock()
		return rm.compact == nil && len(rm.log) == 2
	}
	for deadline := time.Now().Add(5 * time.Second); !compacted(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the hub never took the snapshot")
		}
	}
	bob := dial(t, srv, "bob")
	_, updates := bob.join()
	if len(updates) != 2 || !bytes.Equal(updates[0], []byte{0xaa, 0xbb}) || !bytes.Equal(updates[1], []byte{0xee}) {
		t.Fatalf("after compaction: %v", updates)
	}
}

func TestOtherOriginRefused(t *testing.T) {
	_, srv, _ := newTestServer(t, "x")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/?user=a", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://evil.example"}}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin dial: %v %v", resp, err)
	}
}

func TestSeedUpdateAndAwarenessRoundTrip(t *testing.T) {
	if seedUpdate(1, "") != nil {
		t.Fatal("empty file should need no update")
	}
	// Byte for byte what Yjs writes for doc.getText("content").insert(0, "héllo 😀\nworld")
	// from client 12345.
	want := "0101b96000040107636f6e74656e741168c3a96c6c6f20f09f98800a776f726c6400"
	if got := hexString(seedUpdate(12345, "héllo 😀\nworld")); got != want {
		t.Fatalf("seed %s, want %s", got, want)
	}
	in := []awarenessEntry{{client: 1 << 40, clock: 300, state: []byte(`{"a":1}`)}, {client: 2, clock: 0, state: []byte("null")}}
	out, err := parseAwareness(encodeAwareness(in))
	if err != nil || len(out) != 2 || out[0].client != 1<<40 || out[0].clock != 300 || string(out[1].state) != "null" {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := parseAwareness([]byte{1, 1}); err == nil {
		t.Fatal("truncated update accepted")
	}
}

func hexString(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}
