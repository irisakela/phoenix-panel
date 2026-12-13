// Package collab lets several people edit the same file at once in the
// panel's file editor and see each other's cursors, like Google Docs.
//
// The browsers keep the file in a Yjs document (a CRDT) and talk to the
// panel over a websocket. The panel is a relay: it keeps the list of
// document updates for each open file (a "room") and passes every update
// and cursor change on to the others in the room. It never merges updates
// itself; Yjs updates can be applied in any order and more than once.
// Saving still goes through the normal file write route to Wings.
//
// Protocol. Binary frames start with a type byte:
//
//	0 sync       server→client: varuint-length-prefixed Yjs updates (any number)
//	             client→server: one Yjs update (the rest of the frame)
//	1 awareness  a y-protocols awareness update (cursors and names)
//	2 snapshot   client→server: the client's whole document, in answer to "compact"
//
// Text frames are JSON objects with a "type":
//
//	welcome  server→client, first: {room, first, user, readOnly, savedHash}
//	synced   server→client: the room's document and cursors have been sent
//	saved    client→server {hash} after saving; server→others {by, hash}
//	compact  server→client: send a snapshot so the update list can shrink
//	error    server→client: {message}, then the server closes the socket
//
// The first update of a room is written by the server from the file's
// contents on disk, so two people opening the file together cannot both
// insert it. Rooms live in this process's memory and close a minute after
// the last person leaves, which loses unsaved changes like closing the
// editor did before.
package collab

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	msgSync      = 0
	msgAwareness = 1
	msgSnapshot  = 2

	// compactAfter is the number of updates after which the server asks a
	// client to replace the list with one snapshot.
	compactAfter = 256
	// sendQueue is how many frames may wait for a slow client before the
	// server drops it; it reconnects and syncs again.
	sendQueue = 1024
	// awarenessLimit caps one awareness frame.
	awarenessLimit = 64 << 10
)

// Hub holds the open rooms.
type Hub struct {
	Log *slog.Logger
	// Grace is how long an empty room is kept, so a reload or a brief
	// disconnect does not lose unsaved changes. Default one minute.
	Grace time.Duration
	// MaxSize is the largest file the editor opens (bytes); messages and
	// room sizes are limited from it. Default 4 MiB.
	MaxSize int64
	// Origins are extra browser origins (host[:port]) allowed besides the
	// request's own Host, such as the panel's APP_URL host for proxies that
	// rewrite the Host header.
	Origins []string

	mu    sync.Mutex
	rooms map[string]*room
}

// Session describes one person joining a room.
type Session struct {
	// Key names the room: the server and the file.
	Key string
	// UserID tells people apart for colours; Name is shown on the cursor.
	UserID uint32
	Name   string
	// CanWrite allows changing the document; others only watch.
	CanWrite bool
	// Load reads the file when the room is opened.
	Load func(ctx context.Context) (string, error)
}

type room struct {
	key   string
	id    string
	refs  int // joined or joining, guarded by Hub.mu
	timer *time.Timer

	ready   chan struct{}
	loadErr error

	mu        sync.Mutex
	conns     map[*conn]struct{}
	log       [][]byte
	logBytes  int
	savedHash string
	compact   *compactRequest
	joined    int
}

type compactRequest struct {
	from *conn
	upto int
}

type conn struct {
	ws       *websocket.Conn
	out      chan frame
	cancel   context.CancelFunc
	user     User
	canWrite bool

	// Guarded by room.mu.
	clientID  uint64
	hasClient bool
	awareness *awarenessEntry
}

type frame struct {
	typ  websocket.MessageType
	data []byte
}

func (h *Hub) maxSize() int64 {
	if h.MaxSize > 0 {
		return h.MaxSize
	}
	return 4 << 20
}

func (h *Hub) grace() time.Duration {
	if h.Grace > 0 {
		return h.Grace
	}
	return time.Minute
}

func (h *Hub) logger() *slog.Logger {
	if h.Log != nil {
		return h.Log
	}
	return slog.Default()
}

// NormalizeText converts line endings to "\n", like the code editor does,
// so positions in the shared text match the editor's.
func NormalizeText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// Serve upgrades the request to a websocket and runs the session until
// either side closes it. The request must already be authorized.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, s Session) {
	// Accept checks that the Origin matches the Host (or Origins), so
	// other sites cannot use a visitor's session cookie to join.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.Origins})
	if err != nil {
		return
	}
	ws.SetReadLimit(h.maxSize()*4 + 1<<20)
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()

	rm := h.join(s)
	defer h.leave(rm)
	select {
	case <-rm.ready:
	case <-ctx.Done():
		return
	}
	if rm.loadErr != nil {
		msg, _ := json.Marshal(map[string]string{"type": "error", "message": rm.loadErr.Error()})
		_ = ws.Write(ctx, websocket.MessageText, msg)
		_ = ws.Close(websocket.StatusInternalError, "could not open the file")
		return
	}

	c := &conn{ws: ws, out: make(chan frame, sendQueue), cancel: cancel, canWrite: s.CanWrite}
	rm.add(c, s)
	defer rm.remove(c)

	go c.writeLoop(ctx)
	go c.keepAlive(ctx)
	err = h.readLoop(ctx, rm, c)
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway:
	default:
		if err != nil && !errors.Is(err, context.Canceled) {
			h.logger().Debug("collab connection closed", "room", rm.key, "error", err)
		}
	}
	_ = ws.CloseNow()
}

// join finds or opens the room and loads the file for a new one.
func (h *Hub) join(s Session) *room {
	h.mu.Lock()
	if h.rooms == nil {
		h.rooms = map[string]*room{}
	}
	rm := h.rooms[s.Key]
	if rm != nil {
		rm.refs++
		if rm.timer != nil {
			rm.timer.Stop()
			rm.timer = nil
		}
		h.mu.Unlock()
		return rm
	}
	rm = &room{key: s.Key, id: randomID(), refs: 1, ready: make(chan struct{}), conns: map[*conn]struct{}{}}
	h.rooms[s.Key] = rm
	h.mu.Unlock()

	go func() {
		defer close(rm.ready)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		text, err := s.Load(ctx)
		if err == nil && int64(len(text)) > h.maxSize() {
			err = errors.New("The file you are attempting to open is too large to view in the file editor.")
		}
		if err != nil {
			rm.loadErr = err
			// Let the next visitor try again.
			h.mu.Lock()
			if h.rooms[s.Key] == rm {
				delete(h.rooms, s.Key)
			}
			h.mu.Unlock()
			return
		}
		text = NormalizeText(text)
		if u := seedUpdate(randomClient(), text); u != nil {
			rm.log = [][]byte{u}
			rm.logBytes = len(u)
		}
		rm.savedHash = hashString(text)
	}()
	return rm
}

func (h *Hub) leave(rm *room) {
	h.mu.Lock()
	defer h.mu.Unlock()
	rm.refs--
	if rm.refs > 0 || h.rooms[rm.key] != rm {
		return
	}
	rm.timer = time.AfterFunc(h.grace(), func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if rm.refs == 0 && h.rooms[rm.key] == rm {
			delete(h.rooms, rm.key)
		}
	})
}

// Rooms reports how many rooms are open (for tests and diagnostics).
func (h *Hub) Rooms() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rooms)
}

var palette = []string{"#f97316", "#38bdf8", "#a3e635", "#f472b6", "#facc15", "#a78bfa", "#2dd4bf", "#fb7185", "#4ade80", "#e879f9"}

func (rm *room) add(c *conn, s Session) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	// The first colour nobody in the room has, starting from one picked by
	// the user's id so a person tends to keep their colour.
	used := map[string]bool{}
	for o := range rm.conns {
		used[o.user.Color] = true
	}
	color := palette[int(s.UserID)%len(palette)]
	for i := range palette {
		if p := palette[(int(s.UserID)+i)%len(palette)]; !used[p] {
			color = p
			break
		}
	}
	c.user = User{Name: s.Name, Color: color, ColorLight: color + "33", ReadOnly: !s.CanWrite}
	rm.conns[c] = struct{}{}

	// "first" marks the first person in a new room: after the panel lost a
	// room, only they put their unsaved copy back, so it is not doubled.
	rm.joined++
	c.sendJSON(map[string]any{"type": "welcome", "room": rm.id, "first": rm.joined == 1, "user": c.user, "readOnly": !s.CanWrite, "savedHash": rm.savedHash})
	sync := []byte{msgSync}
	for _, u := range rm.log {
		sync = appendVarUint(sync, uint64(len(u)))
		sync = append(sync, u...)
	}
	c.send(frame{websocket.MessageBinary, sync})
	var states []awarenessEntry
	for o := range rm.conns {
		if o.awareness != nil {
			states = append(states, *o.awareness)
		}
	}
	if len(states) > 0 {
		c.send(frame{websocket.MessageBinary, append([]byte{msgAwareness}, encodeAwareness(states)...)})
	}
	c.sendJSON(map[string]string{"type": "synced"})
}

func (rm *room) remove(c *conn) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	delete(rm.conns, c)
	if rm.compact != nil && rm.compact.from == c {
		rm.compact = nil
	}
	if c.awareness != nil {
		// Tell the others the cursor is gone (a null state, one clock later).
		gone := awarenessEntry{client: c.awareness.client, clock: c.awareness.clock + 1, state: []byte("null")}
		rm.broadcast(c, frame{websocket.MessageBinary, append([]byte{msgAwareness}, encodeAwareness([]awarenessEntry{gone})...)})
	}
}

// broadcast sends f to everyone in the room but from. rm.mu must be held.
func (rm *room) broadcast(from *conn, f frame) {
	for o := range rm.conns {
		if o != from {
			o.send(f)
		}
	}
}

func (h *Hub) readLoop(ctx context.Context, rm *room, c *conn) error {
	for {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			return err
		}
		if typ == websocket.MessageText {
			if err := h.control(rm, c, data); err != nil {
				return err
			}
			continue
		}
		if len(data) == 0 {
			continue
		}
		switch data[0] {
		case msgSync:
			if err := h.update(rm, c, data[1:]); err != nil {
				return err
			}
		case msgAwareness:
			if err := rm.awareness(c, data[1:]); err != nil {
				return err
			}
		case msgSnapshot:
			rm.snapshot(c, data[1:])
		}
	}
}

func (h *Hub) update(rm *room, c *conn, u []byte) error {
	if !c.canWrite || len(u) == 0 {
		// Read-only people cannot change the document; their editor is
		// read-only too, so this only happens to hand-made clients.
		return nil
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if int64(rm.logBytes+len(u)) > h.maxSize()*16+16<<20 {
		c.sendJSON(map[string]string{"type": "error", "message": "The file has changed too much without being reopened. Save it and open it again."})
		return errors.New("room too large")
	}
	u = append([]byte(nil), u...)
	rm.log = append(rm.log, u)
	rm.logBytes += len(u)
	msg := appendVarUint([]byte{msgSync}, uint64(len(u)))
	rm.broadcast(c, frame{websocket.MessageBinary, append(msg, u...)})
	// The sender has every update up to and including its own, so it can
	// answer for all of them.
	if len(rm.log) >= compactAfter && rm.compact == nil {
		rm.compact = &compactRequest{from: c, upto: len(rm.log)}
		c.sendJSON(map[string]string{"type": "compact"})
	}
	return nil
}

func (rm *room) snapshot(c *conn, snap []byte) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	req := rm.compact
	if req == nil || req.from != c || len(snap) == 0 {
		return
	}
	rm.compact = nil
	rest := rm.log[req.upto:]
	log := make([][]byte, 0, len(rest)+1)
	log = append(log, append([]byte(nil), snap...))
	log = append(log, rest...)
	rm.log = log
	rm.logBytes = 0
	for _, u := range log {
		rm.logBytes += len(u)
	}
}

func (rm *room) awareness(c *conn, data []byte) error {
	if len(data) > awarenessLimit {
		return errors.New("awareness update too large")
	}
	entries, err := parseAwareness(data)
	if err != nil {
		return err
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	out := entries[:0]
	for _, e := range entries {
		// Each connection speaks only for its own Yjs client, fixed by its
		// first awareness update.
		if !c.hasClient {
			for o := range rm.conns {
				if o != c && o.hasClient && o.clientID == e.client {
					return fmt.Errorf("client id %d is taken", e.client)
				}
			}
			c.clientID, c.hasClient = e.client, true
		}
		if e.client != c.clientID {
			continue
		}
		if e.state, err = stampUser(e.state, c.user); err != nil {
			return err
		}
		stored := e
		c.awareness = &stored
		out = append(out, e)
	}
	if len(out) > 0 {
		rm.broadcast(c, frame{websocket.MessageBinary, append([]byte{msgAwareness}, encodeAwareness(out)...)})
	}
	return nil
}

func (h *Hub) control(rm *room, c *conn, data []byte) error {
	var m struct {
		Type string `json:"type"`
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	switch m.Type {
	case "saved":
		if !c.canWrite || len(m.Hash) > 16 {
			return nil
		}
		rm.mu.Lock()
		rm.savedHash = m.Hash
		rm.broadcast(c, jsonFrame(map[string]string{"type": "saved", "by": c.user.Name, "hash": m.Hash}))
		rm.mu.Unlock()
	}
	return nil
}

func jsonFrame(v any) frame {
	b, _ := json.Marshal(v)
	return frame{websocket.MessageText, b}
}

func (c *conn) sendJSON(v any) { c.send(jsonFrame(v)) }

// send queues a frame; a client that has fallen this far behind is dropped.
func (c *conn) send(f frame) {
	select {
	case c.out <- f:
	default:
		c.cancel()
	}
}

func (c *conn) writeLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-c.out:
			wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := c.ws.Write(wctx, f.typ, f.data)
			cancel()
			if err != nil {
				c.cancel()
				return
			}
		}
	}
}

func (c *conn) keepAlive(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			err := c.ws.Ping(pctx)
			cancel()
			if err != nil {
				c.cancel()
				return
			}
		}
	}
}

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// randomClient is a Yjs client id for the server's own first update.
func randomClient() uint32 {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return binary.LittleEndian.Uint32(b) >> 1
}

func hashString(s string) string { return fmt.Sprintf("%08x", fnv32(s)) }
