package drive

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// WebDAV locks (RFC 4918 section 6, 9.10, 9.11, 10.4). Finder and Windows
// Explorer only write to drives that support them. Locks live in the
// panel's memory and only bind drive users: the file manager and SFTP do
// not know about them. They are capped at an hour, so a client that went
// away without unlocking only blocks others for a while.

type lockInfo struct {
	XMLName   xml.Name `xml:"DAV: lockinfo"`
	LockScope struct {
		Exclusive *struct{} `xml:"DAV: exclusive"`
		Shared    *struct{} `xml:"DAV: shared"`
	} `xml:"DAV: lockscope"`
	Owner struct {
		Inner string `xml:",innerxml"`
	} `xml:"DAV: owner"`
}

type davLock struct {
	token   string
	path    string
	shared  bool
	deep    bool
	owner   string
	timeout time.Duration
	expires time.Time
}

// covers reports whether the lock applies to p.
func (l *davLock) covers(p string) bool {
	return l.path == p || (l.deep && under(p, l.path))
}

// under reports whether p is inside dir.
func under(p, dir string) bool {
	return dir == "/" && p != "/" || strings.HasPrefix(p, dir+"/")
}

type lockStore struct {
	mu    sync.Mutex
	locks map[string]*davLock
}

const maxLockTimeout = time.Hour

func (ls *lockStore) live() map[string]*davLock {
	now := time.Now()
	for k, l := range ls.locks {
		if now.After(l.expires) {
			delete(ls.locks, k)
		}
	}
	if ls.locks == nil {
		ls.locks = map[string]*davLock{}
	}
	return ls.locks
}

var errLocked = fail(http.StatusLocked, "The file is locked by another program.")

// conflict reports a lock that blocks changing p (and, when deep, what is
// inside it) without one of the given tokens.
func (ls *lockStore) conflict(p string, deep bool, tokens []string) error {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	for _, l := range ls.live() {
		if !(l.covers(p) || deep && under(l.path, p)) {
			continue
		}
		held := false
		for _, t := range tokens {
			if t == l.token {
				held = true
				break
			}
		}
		if !held {
			return errLocked
		}
	}
	return nil
}

// add grants a lock unless an existing lock is in the way.
func (ls *lockStore) add(l *davLock) error {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	for _, o := range ls.live() {
		overlap := o.covers(l.path) || l.deep && under(o.path, l.path)
		if overlap && !(o.shared && l.shared) {
			return errLocked
		}
	}
	ls.locks[l.token] = l
	return nil
}

func (ls *lockStore) refresh(token, p string, timeout time.Duration) *davLock {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	l := ls.live()[token]
	if l == nil || !l.covers(p) {
		return nil
	}
	l.timeout = timeout
	l.expires = time.Now().Add(timeout)
	c := *l
	return &c
}

// remove drops a lock that applies to p.
func (ls *lockStore) remove(token, p string) bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	l := ls.live()[token]
	if l == nil || !l.covers(p) {
		return false
	}
	delete(ls.locks, token)
	return true
}

// valid reports whether token is a live lock that applies to p.
func (ls *lockStore) valid(token, p string) bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	l := ls.live()[token]
	return l != nil && l.covers(p)
}

// release drops the locks on p and inside it, after it was deleted or
// moved away.
func (ls *lockStore) release(p string) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	for k, l := range ls.live() {
		if l.path == p || under(l.path, p) {
			delete(ls.locks, k)
		}
	}
}

func (ls *lockStore) discovery(p string) string {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	var b strings.Builder
	for _, l := range ls.live() {
		if l.covers(p) {
			b.WriteString(activeLock(l))
		}
	}
	return b.String()
}

func activeLock(l *davLock) string {
	scope := "<D:exclusive/>"
	if l.shared {
		scope = "<D:shared/>"
	}
	depth := "0"
	if l.deep {
		depth = "infinity"
	}
	var b strings.Builder
	b.WriteString("<D:activelock><D:locktype><D:write/></D:locktype><D:lockscope>" + scope + "</D:lockscope><D:depth>" + depth + "</D:depth>")
	if l.owner != "" {
		b.WriteString("<D:owner>" + l.owner + "</D:owner>")
	}
	fmt.Fprintf(&b, "<D:timeout>Second-%d</D:timeout><D:locktoken><D:href>", int(l.timeout.Seconds()))
	xmlText(&b, l.token)
	b.WriteString("</D:href></D:locktoken><D:lockroot><D:href>")
	xmlText(&b, l.path)
	b.WriteString("</D:href></D:lockroot></D:activelock>")
	return b.String()
}

func lockTimeout(header string) time.Duration {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "Second-"); ok {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return min(time.Duration(n)*time.Second, maxLockTimeout)
			}
		}
	}
	return maxLockTimeout
}

// sanitizeOwner keeps the owner element only when it is well-formed XML,
// since it is echoed back into responses.
func sanitizeOwner(inner string) string {
	inner = strings.TrimSpace(inner)
	if inner == "" || len(inner) > 1024 {
		return ""
	}
	d := xml.NewDecoder(strings.NewReader("<x>" + inner + "</x>"))
	for {
		if _, err := d.Token(); err != nil {
			if errors.Is(err, io.EOF) {
				return inner
			}
			return ""
		}
	}
}

// ---- If header (RFC 4918 10.4) ----

type ifCond struct {
	not   bool
	token string // a state token, or
	etag  string // an entity tag
}

type ifList struct {
	resource string // tagged lists name their resource; "" is the request's
	conds    []ifCond
}

// parseIf parses an If header. ok is false when it is malformed.
func parseIf(h string) (lists []ifList, ok bool) {
	s := strings.TrimSpace(h)
	tag := ""
	for s != "" {
		switch s[0] {
		case '<':
			end := strings.IndexByte(s, '>')
			if end < 0 {
				return nil, false
			}
			tag = s[1:end]
			s = strings.TrimSpace(s[end+1:])
		case '(':
			end := strings.IndexByte(s, ')')
			if end < 0 {
				return nil, false
			}
			conds, ok := parseConds(s[1:end])
			if !ok {
				return nil, false
			}
			lists = append(lists, ifList{resource: tag, conds: conds})
			s = strings.TrimSpace(s[end+1:])
		default:
			return nil, false
		}
	}
	return lists, len(lists) > 0
}

func parseConds(s string) ([]ifCond, bool) {
	var out []ifCond
	s = strings.TrimSpace(s)
	for s != "" {
		c := ifCond{}
		if rest, ok := strings.CutPrefix(s, "Not"); ok {
			c.not = true
			s = strings.TrimSpace(rest)
		}
		if s == "" {
			return nil, false
		}
		var closer byte
		switch s[0] {
		case '<':
			closer = '>'
		case '[':
			closer = ']'
		default:
			return nil, false
		}
		end := strings.IndexByte(s, closer)
		if end < 0 {
			return nil, false
		}
		if closer == '>' {
			c.token = s[1:end]
		} else {
			c.etag = s[1:end]
		}
		out = append(out, c)
		s = strings.TrimSpace(s[end+1:])
	}
	return out, len(out) > 0
}

// ifTokens lists the lock tokens an If header submits.
func ifTokens(lists []ifList) []string {
	var out []string
	for _, l := range lists {
		for _, c := range l.conds {
			if c.token != "" && !c.not {
				out = append(out, c.token)
			}
		}
	}
	return out
}

// checkIf evaluates the If header: one of its lists must hold, else the
// request fails with 412. It returns the submitted lock tokens.
func (h *Handler) checkIf(ctx context.Context, r *http.Request, s *Session, prefix, p string) ([]string, error) {
	header := r.Header.Get("If")
	if header == "" {
		return nil, nil
	}
	lists, ok := parseIf(header)
	if !ok {
		return nil, fail(http.StatusBadRequest, "The If header is malformed.")
	}
	etagOf := map[string]string{}
	currentETag := func(rp string) string {
		if e, ok := etagOf[rp]; ok {
			return e
		}
		e := ""
		if fi, err := s.FS.Stat(ctx, rp); err == nil {
			e = etag(*fi)
		}
		etagOf[rp] = e
		return e
	}
	for _, l := range lists {
		rp := p
		if l.resource != "" {
			u, err := url.Parse(l.resource)
			if err != nil {
				continue
			}
			var ok bool
			if rp, ok = davPath(u.Path, prefix); !ok {
				continue
			}
		}
		holds := true
		for _, c := range l.conds {
			var v bool
			if c.token != "" {
				v = h.locks.valid(c.token, rp)
			} else {
				v = currentETag(rp) == c.etag && c.etag != ""
			}
			if v == c.not {
				holds = false
				break
			}
		}
		if holds {
			return ifTokens(lists), nil
		}
	}
	return nil, fail(http.StatusPreconditionFailed, "A condition in the If header does not hold.")
}

// ---- LOCK / UNLOCK ----

func (h *Handler) lock(w http.ResponseWriter, r *http.Request, s *Session, p string, tokens []string) error {
	ctx := r.Context()
	if !s.Can(PermRead) {
		return errForbidden
	}
	timeout := lockTimeout(r.Header.Get("Timeout"))
	var info lockInfo
	has, err := readXML(r, &info)
	if err != nil {
		return err
	}
	var l *davLock
	status := http.StatusOK
	if !has {
		// A refresh names its lock in the If header.
		for _, t := range tokens {
			if l = h.locks.refresh(t, p, timeout); l != nil {
				break
			}
		}
		if l == nil {
			return fail(http.StatusPreconditionFailed, "The lock to refresh was not found.")
		}
	} else {
		depth := r.Header.Get("Depth")
		if depth != "" && depth != "0" && depth != "infinity" {
			return fail(http.StatusBadRequest, "Depth must be 0 or infinity.")
		}
		_, err := s.FS.Stat(ctx, p)
		missing := errors.Is(err, ErrNotExist)
		if err != nil && !missing {
			return err
		}
		if missing {
			// Locking a new name creates an empty file (RFC 4918 9.10.4).
			if !s.Can(PermCreate) || p == "/" {
				return errForbidden
			}
			if err := requireDir(ctx, s.FS, parent(p)); err != nil {
				return err
			}
		}
		l = &davLock{
			token:   "opaquelocktoken:" + uuid.NewString(),
			path:    p,
			shared:  info.LockScope.Shared != nil,
			deep:    depth != "0",
			owner:   sanitizeOwner(info.Owner.Inner),
			timeout: timeout,
			expires: time.Now().Add(timeout),
		}
		if err := h.locks.add(l); err != nil {
			return err
		}
		if missing {
			if err := s.FS.Write(ctx, p, strings.NewReader(""), 0); err != nil {
				h.locks.remove(l.token, p)
				return err
			}
			status = http.StatusCreated
		}
		w.Header().Set("Lock-Token", "<"+l.token+">")
	}
	body := `<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<D:prop xmlns:D="DAV:"><D:lockdiscovery>` + activeLock(l) + "</D:lockdiscovery></D:prop>\n"
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
	return nil
}

func (h *Handler) unlock(w http.ResponseWriter, r *http.Request, p string) error {
	token := strings.Trim(strings.TrimSpace(r.Header.Get("Lock-Token")), "<>")
	if token == "" {
		return fail(http.StatusBadRequest, "The Lock-Token header is missing.")
	}
	if !h.locks.remove(token, p) {
		return fail(http.StatusConflict, "That lock does not exist or is not for this file.")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
