package collab

import (
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// The few pieces of the Yjs and y-protocols binary formats the server needs
// (lib0 encoding: unsigned LEB128 integers, strings as length + UTF-8). The
// server never merges document updates; it only writes the first one (the
// file's contents) and reads awareness updates to put the user's real name
// on their cursor.

var errMalformed = errors.New("collab: malformed message")

func appendVarUint(b []byte, n uint64) []byte {
	for n >= 0x80 {
		b = append(b, byte(n)|0x80)
		n >>= 7
	}
	return append(b, byte(n))
}

func appendVarString(b []byte, s string) []byte {
	b = appendVarUint(b, uint64(len(s)))
	return append(b, s...)
}

type reader struct {
	b   []byte
	pos int
}

func (r *reader) varUint() (uint64, error) {
	var n uint64
	for shift := uint(0); shift < 64; shift += 7 {
		if r.pos >= len(r.b) {
			return 0, errMalformed
		}
		c := r.b[r.pos]
		r.pos++
		n |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return n, nil
		}
	}
	return 0, errMalformed
}

func (r *reader) varBytes() ([]byte, error) {
	n, err := r.varUint()
	if err != nil || n > uint64(len(r.b)-r.pos) {
		return nil, errMalformed
	}
	s := r.b[r.pos : r.pos+int(n)]
	r.pos += int(n)
	return s, nil
}

// textName is the name of the shared Y.Text that holds the file.
const textName = "content"

// seedUpdate encodes a Yjs (v1) update in which client inserts text as the
// whole of the root Y.Text textName: one Item with a ContentString, no
// origins, and an empty delete set.
func seedUpdate(client uint32, text string) []byte {
	if text == "" {
		return nil
	}
	b := make([]byte, 0, len(text)+32)
	b = appendVarUint(b, 1)              // one client
	b = appendVarUint(b, 1)              // one struct
	b = appendVarUint(b, uint64(client)) // client id
	b = appendVarUint(b, 0)              // starting clock
	b = append(b, 4)                     // info: ContentString, no origins, no parentSub
	b = appendVarUint(b, 1)              // parent is a root type, named by key
	b = appendVarString(b, textName)
	b = appendVarString(b, text)
	return appendVarUint(b, 0) // empty delete set
}

// awarenessEntry is one client's state in an awareness update.
type awarenessEntry struct {
	client uint64
	clock  uint64
	state  []byte // JSON; "null" when the client left
}

func parseAwareness(b []byte) ([]awarenessEntry, error) {
	r := &reader{b: b}
	n, err := r.varUint()
	if err != nil || n > 64 {
		return nil, errMalformed
	}
	out := make([]awarenessEntry, 0, n)
	for range n {
		var e awarenessEntry
		if e.client, err = r.varUint(); err != nil {
			return nil, err
		}
		if e.clock, err = r.varUint(); err != nil {
			return nil, err
		}
		if e.state, err = r.varBytes(); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if r.pos != len(b) {
		return nil, errMalformed
	}
	return out, nil
}

func encodeAwareness(entries []awarenessEntry) []byte {
	b := appendVarUint(nil, uint64(len(entries)))
	for _, e := range entries {
		b = appendVarUint(b, e.client)
		b = appendVarUint(b, e.clock)
		b = appendVarUint(b, uint64(len(e.state)))
		b = append(b, e.state...)
	}
	return b
}

// User is how a person appears to the others in the room.
type User struct {
	Name       string `json:"name"`
	Color      string `json:"color"`
	ColorLight string `json:"colorLight"`
	ReadOnly   bool   `json:"readOnly,omitempty"`
}

// stampUser replaces the "user" field of an awareness state with the one
// the server knows, so nobody can show up under someone else's name or
// put markup in the cursor label's style.
func stampUser(state []byte, u User) ([]byte, error) {
	if string(state) == "null" {
		return state, nil
	}
	if !utf8.Valid(state) {
		return nil, errMalformed
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(state, &m); err != nil || m == nil {
		return nil, errMalformed
	}
	enc, err := json.Marshal(u)
	if err != nil {
		return nil, err
	}
	m["user"] = enc
	return json.Marshal(m)
}

// fnv32 is FNV-1a over the UTF-8 bytes, matching the browser's hash of the
// saved text, so everyone can tell whether their copy matches the file.
func fnv32(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}
