package drive

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
)

// This file is a small WebDAV server (RFC 4918, class 1 and 2) over the FS
// interface. It speaks what the clients built into Windows, macOS and Linux
// use: PROPFIND, GET/HEAD (with single byte ranges), PUT, MKCOL, DELETE,
// COPY, MOVE, PROPPATCH (accepted and ignored) and LOCK/UNLOCK. Locks are
// advisory: Finder and Windows Explorer refuse to write without them, but
// Wings has no locks to enforce, so the server hands them out and keeps
// them only to answer refreshes.

// Subuser permissions checked for each method. They are the same ones the
// file manager uses for the same action.
const (
	PermRead        = "file.read"
	PermReadContent = "file.read-content"
	PermCreate      = "file.create"
	PermUpdate      = "file.update"
	PermDelete      = "file.delete"
	// PermMount allows using the drive at all, as it allows SFTP.
	PermMount = "file.sftp"
)

// FileInfo describes one file or directory.
type FileInfo struct {
	Name     string
	Size     int64
	Dir      bool
	Modified time.Time
	Created  time.Time
	Mime     string
}

// FS errors the handler turns into WebDAV statuses.
var (
	ErrNotExist = errors.New("drive: file does not exist")
	ErrNoSpace  = errors.New("drive: not enough disk space")
)

// FS is the server's file system. Paths are clean and absolute: "/" or
// "/a/b".
type FS interface {
	Stat(ctx context.Context, p string) (*FileInfo, error)
	List(ctx context.Context, dir string) ([]FileInfo, error)
	// Read opens a file and returns its size.
	Read(ctx context.Context, p string) (io.ReadCloser, int64, error)
	// Write replaces a file with size bytes from body.
	Write(ctx context.Context, p string, body io.Reader, size int64) error
	Mkdir(ctx context.Context, p string) error
	// Remove deletes a file or a directory with everything in it.
	Remove(ctx context.Context, p string) error
	Rename(ctx context.Context, from, to string) error
}

// Session is one authenticated request.
type Session struct {
	FS FS
	// Can reports whether the user has a subuser permission.
	Can func(permission string) bool
	// Log writes a server activity event.
	Log func(event string, props ...Prop)
	// MaxUpload is the largest file a PUT may send, in bytes; 0 means no
	// limit. Uploads without a length are spooled on the panel's disk
	// until they are measured, so this keeps one from filling it.
	MaxUpload int64
}

// Prop is an activity log property.
type Prop struct {
	Key   string
	Value any
}

// davError is an HTTP status with an optional plain text body.
type davError struct {
	status int
	msg    string
}

func (e *davError) Error() string { return fmt.Sprintf("%d %s", e.status, e.msg) }

func fail(status int, msg string) error { return &davError{status, msg} }

var errForbidden = fail(http.StatusForbidden, "You do not have permission to do this.")

// statusOf maps an error to an HTTP status.
func statusOf(err error) (int, string) {
	var de *davError
	var ae *api.Error
	switch {
	case errors.As(err, &de):
		return de.status, de.msg
	case errors.Is(err, ErrNotExist):
		return http.StatusNotFound, "Not found."
	case errors.Is(err, ErrNoSpace):
		return http.StatusInsufficientStorage, "There is not enough disk space."
	case errors.As(err, &ae):
		switch {
		case ae.Status == http.StatusNotFound:
			return http.StatusNotFound, "Not found."
		case strings.Contains(strings.ToLower(ae.Detail), "disk space"):
			return http.StatusInsufficientStorage, "There is not enough disk space."
		case ae.Status == http.StatusConflict:
			return http.StatusConflict, ae.Detail
		case ae.Status >= 400 && ae.Status < 500:
			return http.StatusForbidden, ae.Detail
		}
		return http.StatusBadGateway, ae.Detail
	case errors.Is(err, context.Canceled):
		return 499, "Canceled."
	}
	return http.StatusBadGateway, "The server's node could not complete the request."
}

// Handler serves WebDAV requests.
type Handler struct {
	locks lockStore
	// TempDir holds uploads sent without a length (chunked) while they are
	// measured. Empty means os.TempDir().
	TempDir string
}

// Methods lists the supported methods for OPTIONS.
const Methods = "OPTIONS, GET, HEAD, PUT, DELETE, PROPFIND, PROPPATCH, MKCOL, COPY, MOVE, LOCK, UNLOCK"

// WriteOptions answers OPTIONS with the WebDAV headers. Windows asks for
// these before it sends credentials, and also on the site root.
func WriteOptions(w http.ResponseWriter) {
	h := w.Header()
	h.Set("DAV", "1, 2")
	h.Set("MS-Author-Via", "DAV")
	h.Set("Allow", Methods)
	h.Set("Content-Length", "0")
	w.WriteHeader(http.StatusOK)
}

// Serve handles one request. prefix is the URL path the drive is served
// at, without a trailing slash ("/dav/1a2b3c4d").
func (h *Handler) Serve(w http.ResponseWriter, r *http.Request, prefix string, s *Session) {
	p, ok := davPath(r.URL.Path, prefix)
	if !ok {
		http.Error(w, "Not found.", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodOptions {
		WriteOptions(w)
		return
	}
	tokens, err := h.checkIf(r.Context(), r, s, prefix, p)
	switch {
	case err != nil:
	case r.Method == "PROPFIND":
		err = h.propfind(w, r, s, prefix, p)
	case r.Method == "PROPPATCH":
		err = h.proppatch(w, r, s, prefix, p, tokens)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		err = h.get(w, r, s, prefix, p)
	case r.Method == http.MethodPut:
		err = h.put(w, r, s, p, tokens)
	case r.Method == "MKCOL":
		err = h.mkcol(w, r, s, p, tokens)
	case r.Method == http.MethodDelete:
		err = h.delete(w, r, s, p, tokens)
	case r.Method == "COPY" || r.Method == "MOVE":
		err = h.copyMove(w, r, s, prefix, p, tokens)
	case r.Method == "LOCK":
		err = h.lock(w, r, s, p, tokens)
	case r.Method == "UNLOCK":
		err = h.unlock(w, r, p)
	default:
		w.Header().Set("Allow", Methods)
		err = fail(http.StatusMethodNotAllowed, "Method not allowed.")
	}
	if err != nil {
		status, msg := statusOf(err)
		if status == 499 {
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, msg+"\n")
		}
	}
}

// davPath returns the clean file path of a request path under prefix.
func davPath(urlPath, prefix string) (string, bool) {
	if urlPath != prefix && !strings.HasPrefix(urlPath, prefix+"/") {
		return "", false
	}
	return path.Clean("/" + strings.TrimPrefix(urlPath, prefix)), true
}

// href is the escaped URL path of p; directories end in a slash.
func href(prefix, p string, dir bool) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	out := prefix + "/" + strings.Join(segs, "/")
	if dir && !strings.HasSuffix(out, "/") {
		out += "/"
	}
	return out
}

func parent(p string) string { return path.Dir(p) }

// rel is p without its leading slash, as Wings' rename and delete take it
// under the root "/".
func rel(p string) string { return strings.TrimPrefix(p, "/") }

// requireDir checks that p exists and is a directory, as the parent of a
// new resource must be (RFC 4918 9.3.1, 9.7.1).
func requireDir(ctx context.Context, fs FS, p string) error {
	fi, err := fs.Stat(ctx, p)
	if errors.Is(err, ErrNotExist) || (err == nil && !fi.Dir) {
		return fail(http.StatusConflict, "The parent folder does not exist.")
	}
	return err
}

// ---- PROPFIND / PROPPATCH ----

type xmlAny struct {
	XMLName xml.Name
}

type propfindBody struct {
	XMLName  xml.Name  `xml:"DAV: propfind"`
	AllProp  *struct{} `xml:"DAV: allprop"`
	PropName *struct{} `xml:"DAV: propname"`
	Prop     *struct {
		Names []xmlAny `xml:",any"`
	} `xml:"DAV: prop"`
}

// readXML decodes an optional request body. An empty body leaves v alone.
func readXML(r *http.Request, v any) (bool, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(string(body)) == "" {
		return false, nil
	}
	if err := xml.Unmarshal(body, v); err != nil {
		return true, fail(http.StatusBadRequest, "The request body is not valid XML.")
	}
	return true, nil
}

type entry struct {
	path string
	info FileInfo
}

func (h *Handler) propfind(w http.ResponseWriter, r *http.Request, s *Session, prefix, p string) error {
	if !s.Can(PermRead) {
		return errForbidden
	}
	var req propfindBody
	has, err := readXML(r, &req)
	if err != nil {
		return err
	}
	mode := "allprop"
	var names []xml.Name
	if has {
		switch {
		case req.PropName != nil:
			mode = "propname"
		case req.Prop != nil:
			mode = "prop"
			for _, n := range req.Prop.Names {
				names = append(names, n.XMLName)
			}
		}
	}
	ctx := r.Context()
	fi, err := s.FS.Stat(ctx, p)
	if err != nil {
		return err
	}
	entries := []entry{{p, *fi}}
	// Depth "infinity" is answered as depth 1: a whole server's tree is
	// too much to list in one response.
	if fi.Dir && r.Header.Get("Depth") != "0" {
		children, err := s.FS.List(ctx, p)
		if err != nil {
			return err
		}
		sort.Slice(children, func(i, j int) bool { return children[i].Name < children[j].Name })
		for _, c := range children {
			entries = append(entries, entry{path.Join(p, c.Name), c})
		}
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<D:multistatus xmlns:D="DAV:">`)
	for _, e := range entries {
		b.WriteString("<D:response><D:href>")
		xmlText(&b, href(prefix, e.path, e.info.Dir))
		b.WriteString("</D:href>")
		writeProps(&b, h.liveProps(e), mode, names)
		b.WriteString("</D:response>")
	}
	b.WriteString("</D:multistatus>\n")
	writeMultistatus(w, b.String())
	return nil
}

func writeMultistatus(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = io.WriteString(w, body)
}

func xmlText(b *strings.Builder, s string) {
	_ = xml.EscapeText(b, []byte(s))
}

// prop is one live property: its DAV: name and its inner XML.
type prop struct {
	name  string
	inner string
}

func etag(fi FileInfo) string {
	return fmt.Sprintf(`"%x-%x"`, fi.Modified.UnixNano(), fi.Size)
}

const supportedLock = `<D:lockentry><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype></D:lockentry>` +
	`<D:lockentry><D:lockscope><D:shared/></D:lockscope><D:locktype><D:write/></D:locktype></D:lockentry>`

func (h *Handler) liveProps(e entry) []prop {
	fi := e.info
	esc := func(s string) string {
		var b strings.Builder
		xmlText(&b, s)
		return b.String()
	}
	name := fi.Name
	if e.path == "/" {
		name = ""
	}
	mod := fi.Modified
	if mod.IsZero() {
		mod = time.Unix(0, 0)
	}
	created := fi.Created
	if created.IsZero() {
		created = mod
	}
	props := []prop{
		{"resourcetype", map[bool]string{true: "<D:collection/>", false: ""}[fi.Dir]},
		{"displayname", esc(name)},
		{"getlastmodified", mod.UTC().Format(http.TimeFormat)},
		{"creationdate", created.UTC().Format(time.RFC3339)},
		{"supportedlock", supportedLock},
		{"lockdiscovery", h.locks.discovery(e.path)},
	}
	if !fi.Dir {
		mime := fi.Mime
		if mime == "" {
			mime = "application/octet-stream"
		}
		props = append(props,
			prop{"getcontentlength", strconv.FormatInt(fi.Size, 10)},
			prop{"getcontenttype", esc(mime)},
			prop{"getetag", esc(etag(fi))},
		)
	}
	return props
}

// writeProps writes the propstat elements of one response.
func writeProps(b *strings.Builder, props []prop, mode string, names []xml.Name) {
	switch mode {
	case "propname":
		b.WriteString("<D:propstat><D:prop>")
		for _, p := range props {
			b.WriteString("<D:" + p.name + "/>")
		}
		b.WriteString("</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>")
		return
	case "allprop":
		b.WriteString("<D:propstat><D:prop>")
		for _, p := range props {
			writeProp(b, p)
		}
		b.WriteString("</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>")
		return
	}
	var found, missing strings.Builder
	for _, n := range names {
		var hit *prop
		if n.Space == "DAV:" {
			for i := range props {
				if props[i].name == n.Local {
					hit = &props[i]
					break
				}
			}
		}
		if hit != nil {
			writeProp(&found, *hit)
		} else {
			writeName(&missing, n)
		}
	}
	if found.Len() > 0 {
		b.WriteString("<D:propstat><D:prop>" + found.String() + "</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat>")
	}
	if missing.Len() > 0 {
		b.WriteString("<D:propstat><D:prop>" + missing.String() + "</D:prop><D:status>HTTP/1.1 404 Not Found</D:status></D:propstat>")
	}
}

func writeProp(b *strings.Builder, p prop) {
	if p.inner == "" {
		b.WriteString("<D:" + p.name + "/>")
		return
	}
	b.WriteString("<D:" + p.name + ">" + p.inner + "</D:" + p.name + ">")
}

// writeName writes an empty element for a property name in any namespace.
func writeName(b *strings.Builder, n xml.Name) {
	local := n.Local
	if !validXMLName(local) {
		return
	}
	if n.Space == "DAV:" {
		b.WriteString("<D:" + local + "/>")
		return
	}
	if n.Space == "" {
		b.WriteString("<" + local + ` xmlns=""/>`)
		return
	}
	b.WriteString("<x:" + local + ` xmlns:x="`)
	_ = xml.EscapeText(b, []byte(n.Space))
	b.WriteString(`"/>`)
}

func validXMLName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		ok := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c > 127 || (i > 0 && (c == '-' || c == '.' || c >= '0' && c <= '9'))
		if !ok {
			return false
		}
	}
	return true
}

type propertyUpdate struct {
	XMLName xml.Name `xml:"DAV: propertyupdate"`
	Items   []struct {
		XMLName xml.Name
		Prop    struct {
			Names []xmlAny `xml:",any"`
		} `xml:"DAV: prop"`
	} `xml:",any"`
}

// proppatch accepts and ignores property changes. Windows sets its file
// times after every upload and reports an error if this fails; Wings has
// nowhere to keep dead properties.
func (h *Handler) proppatch(w http.ResponseWriter, r *http.Request, s *Session, prefix, p string, tokens []string) error {
	if !s.Can(PermRead) {
		return errForbidden
	}
	if err := h.locks.conflict(p, false, tokens); err != nil {
		return err
	}
	var req propertyUpdate
	if _, err := readXML(r, &req); err != nil {
		return err
	}
	fi, err := s.FS.Stat(r.Context(), p)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<D:multistatus xmlns:D="DAV:"><D:response><D:href>`)
	xmlText(&b, href(prefix, p, fi.Dir))
	b.WriteString("</D:href><D:propstat><D:prop>")
	for _, item := range req.Items {
		for _, n := range item.Prop.Names {
			writeName(&b, n.XMLName)
		}
	}
	b.WriteString("</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>\n")
	writeMultistatus(w, b.String())
	return nil
}

// ---- GET / HEAD ----

func (h *Handler) get(w http.ResponseWriter, r *http.Request, s *Session, prefix, p string) error {
	ctx := r.Context()
	if !s.Can(PermRead) {
		return errForbidden
	}
	fi, err := s.FS.Stat(ctx, p)
	if err != nil {
		return err
	}
	if fi.Dir {
		return h.listing(w, r, s, prefix, p)
	}
	if !s.Can(PermReadContent) {
		return errForbidden
	}
	hd := w.Header()
	mime := fi.Mime
	if mime == "" || strings.HasPrefix(mime, "text/html") {
		// Never let a browser render a server file as a panel page.
		mime = "application/octet-stream"
	}
	hd.Set("Content-Type", mime)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "sandbox")
	hd.Set("Last-Modified", fi.Modified.UTC().Format(http.TimeFormat))
	hd.Set("ETag", etag(*fi))
	hd.Set("Accept-Ranges", "bytes")
	if r.Method == http.MethodHead {
		hd.Set("Content-Length", strconv.FormatInt(fi.Size, 10))
		w.WriteHeader(http.StatusOK)
		return nil
	}
	rc, size, err := s.FS.Read(ctx, p)
	if err != nil {
		return err
	}
	defer rc.Close()
	start, length, partial := byteRange(r.Header.Get("Range"), size)
	if partial && r.Header.Get("If-Range") != "" && r.Header.Get("If-Range") != etag(*fi) {
		start, length, partial = 0, size, false
	}
	if start < 0 {
		hd.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		return fail(http.StatusRequestedRangeNotSatisfiable, "The range is not satisfiable.")
	}
	status := http.StatusOK
	if partial {
		// Wings sends files from the start, so skip to the range.
		if _, err := io.CopyN(io.Discard, rc, start); err != nil {
			return fail(http.StatusBadGateway, "Reading the file failed.")
		}
		hd.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+length-1, size))
		status = http.StatusPartialContent
	}
	hd.Set("Content-Length", strconv.FormatInt(length, 10))
	w.WriteHeader(status)
	_, _ = io.CopyN(w, rc, length)
	return nil
}

// byteRange parses a single "bytes=" range. Anything else (no header,
// several ranges, another unit) serves the whole file. start < 0 means the
// range cannot be satisfied.
func byteRange(header string, size int64) (start, length int64, partial bool) {
	spec, ok := strings.CutPrefix(header, "bytes=")
	if !ok || strings.Contains(spec, ",") || size < 0 {
		return 0, size, false
	}
	a, b, ok := strings.Cut(strings.TrimSpace(spec), "-")
	if !ok {
		return 0, size, false
	}
	switch {
	case a == "":
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, size, false
		}
		n = min(n, size)
		if n == 0 {
			return -1, 0, true
		}
		return size - n, n, true
	default:
		s, err := strconv.ParseInt(a, 10, 64)
		if err != nil || s < 0 {
			return 0, size, false
		}
		if s >= size {
			return -1, 0, true
		}
		end := size - 1
		if b != "" {
			e, err := strconv.ParseInt(b, 10, 64)
			if err != nil || e < s {
				return 0, size, false
			}
			end = min(e, size-1)
		}
		return s, end - s + 1, true
	}
}

// listing is a plain page for people who open the address in a browser.
func (h *Handler) listing(w http.ResponseWriter, r *http.Request, s *Session, prefix, p string) error {
	children, err := s.FS.List(r.Context(), p)
	if err != nil {
		return err
	}
	sort.Slice(children, func(i, j int) bool {
		if children[i].Dir != children[j].Dir {
			return children[i].Dir
		}
		return children[i].Name < children[j].Name
	})
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>`)
	b.WriteString(html.EscapeString(p))
	b.WriteString(`</title><style>body{font:14px system-ui,sans-serif;margin:2rem;background:#0b0b0f;color:#ddd}a{color:#f97316;text-decoration:none}li{padding:2px 0}</style></head><body><h1>`)
	b.WriteString(html.EscapeString(p))
	b.WriteString(`</h1><p>This address is meant to be opened as a network drive. Open the Files page of the server in the panel and choose "Mount as drive" for the steps.</p><ul>`)
	if p != "/" {
		b.WriteString(`<li><a href="` + html.EscapeString(href(prefix, parent(p), true)) + `">..</a></li>`)
	}
	for _, c := range children {
		name := c.Name
		if c.Dir {
			name += "/"
		}
		b.WriteString(`<li><a href="` + html.EscapeString(href(prefix, path.Join(p, c.Name), c.Dir)) + `">` + html.EscapeString(name) + `</a></li>`)
	}
	b.WriteString("</ul></body></html>\n")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, b.String())
	}
	return nil
}

// ---- PUT / MKCOL / DELETE ----

func (h *Handler) put(w http.ResponseWriter, r *http.Request, s *Session, p string, tokens []string) error {
	ctx := r.Context()
	if !s.Can(PermCreate) {
		return errForbidden
	}
	if err := h.locks.conflict(p, false, tokens); err != nil {
		return err
	}
	if p == "/" {
		return fail(http.StatusMethodNotAllowed, "The root folder cannot be replaced.")
	}
	fi, err := s.FS.Stat(ctx, p)
	exists := err == nil
	if err != nil && !errors.Is(err, ErrNotExist) {
		return err
	}
	if exists && fi.Dir {
		return fail(http.StatusMethodNotAllowed, "A folder cannot be replaced by a file.")
	}
	if !exists {
		if err := requireDir(ctx, s.FS, parent(p)); err != nil {
			return err
		}
	}
	body, size := io.Reader(r.Body), r.ContentLength
	if s.MaxUpload > 0 && size > s.MaxUpload {
		return errTooLarge
	}
	if size < 0 {
		// Wings needs the length up front; Finder sends chunked uploads.
		f, n, err := h.spool(r.Body, s.MaxUpload)
		if err != nil {
			return err
		}
		defer func() {
			f.Close()
			os.Remove(f.Name())
		}()
		body, size = f, n
	}
	if err := s.FS.Write(ctx, p, body, size); err != nil {
		return err
	}
	s.Log("server:file.write", Prop{"file", p})
	if exists {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
	return nil
}

var errTooLarge = fail(http.StatusRequestEntityTooLarge, "The file is larger than the server's disk space.")

// spool copies an upload of unknown length to a temporary file, reading at
// most limit bytes (0: no limit).
func (h *Handler) spool(body io.Reader, limit int64) (*os.File, int64, error) {
	f, err := os.CreateTemp(h.TempDir, "phoenix-drive-*")
	if err != nil {
		return nil, 0, err
	}
	src := body
	if limit > 0 {
		src = io.LimitReader(body, limit+1)
	}
	n, err := io.Copy(f, src)
	if err == nil && limit > 0 && n > limit {
		err = errTooLarge
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		os.Remove(f.Name())
		if errors.Is(err, errTooLarge) {
			return nil, 0, err
		}
		return nil, 0, fail(http.StatusBadRequest, "The upload was interrupted.")
	}
	return f, n, nil
}

func (h *Handler) mkcol(w http.ResponseWriter, r *http.Request, s *Session, p string, tokens []string) error {
	ctx := r.Context()
	if !s.Can(PermCreate) {
		return errForbidden
	}
	if err := h.locks.conflict(p, false, tokens); err != nil {
		return err
	}
	if r.ContentLength > 0 {
		return fail(http.StatusUnsupportedMediaType, "MKCOL does not take a body.")
	}
	if _, err := s.FS.Stat(ctx, p); err == nil {
		return fail(http.StatusMethodNotAllowed, "That name is already in use.")
	} else if !errors.Is(err, ErrNotExist) {
		return err
	}
	if err := requireDir(ctx, s.FS, parent(p)); err != nil {
		return err
	}
	if err := s.FS.Mkdir(ctx, p); err != nil {
		return err
	}
	s.Log("server:file.create-directory", Prop{"name", rel(p)}, Prop{"directory", "/"})
	w.WriteHeader(http.StatusCreated)
	return nil
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request, s *Session, p string, tokens []string) error {
	ctx := r.Context()
	if !s.Can(PermDelete) {
		return errForbidden
	}
	if p == "/" {
		return fail(http.StatusForbidden, "The root folder cannot be deleted.")
	}
	if err := h.locks.conflict(p, true, tokens); err != nil {
		return err
	}
	if _, err := s.FS.Stat(ctx, p); err != nil {
		return err
	}
	if err := s.FS.Remove(ctx, p); err != nil {
		return err
	}
	h.locks.release(p)
	s.Log("server:file.delete", Prop{"directory", "/"}, Prop{"files", []string{rel(p)}})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---- COPY / MOVE ----

func destination(r *http.Request, prefix string) (string, error) {
	raw := r.Header.Get("Destination")
	if raw == "" {
		return "", fail(http.StatusBadRequest, "The Destination header is missing.")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fail(http.StatusBadRequest, "The Destination header is not a valid URL.")
	}
	dst, ok := davPath(u.Path, prefix)
	if !ok {
		return "", fail(http.StatusBadGateway, "Files can only be copied or moved within the same server.")
	}
	return dst, nil
}

func (h *Handler) copyMove(w http.ResponseWriter, r *http.Request, s *Session, prefix, p string, tokens []string) error {
	ctx := r.Context()
	move := r.Method == "MOVE"
	if move && !s.Can(PermUpdate) || !move && !(s.Can(PermCreate) && s.Can(PermReadContent)) {
		return errForbidden
	}
	dst, err := destination(r, prefix)
	if err != nil {
		return err
	}
	if p == "/" || dst == "/" {
		return fail(http.StatusForbidden, "The root folder cannot be copied or moved.")
	}
	if dst == p {
		return fail(http.StatusForbidden, "The source and destination are the same.")
	}
	if move {
		if err := h.locks.conflict(p, true, tokens); err != nil {
			return err
		}
	}
	if err := h.locks.conflict(dst, true, tokens); err != nil {
		return err
	}
	fi, err := s.FS.Stat(ctx, p)
	if err != nil {
		return err
	}
	if fi.Dir && strings.HasPrefix(dst, p+"/") {
		return fail(http.StatusConflict, "A folder cannot be put inside itself.")
	}
	_, err = s.FS.Stat(ctx, dst)
	exists := err == nil
	if err != nil && !errors.Is(err, ErrNotExist) {
		return err
	}
	if exists {
		if r.Header.Get("Overwrite") == "F" {
			return fail(http.StatusPreconditionFailed, "The destination already exists.")
		}
		if !s.Can(PermDelete) {
			return errForbidden
		}
	} else if err := requireDir(ctx, s.FS, parent(dst)); err != nil {
		return err
	}
	if exists {
		if err := s.FS.Remove(ctx, dst); err != nil {
			return err
		}
		h.locks.release(dst)
	}
	if move {
		if err := s.FS.Rename(ctx, p, dst); err != nil {
			return err
		}
		h.locks.release(p)
		s.Log("server:file.rename", Prop{"directory", "/"}, Prop{"files", []map[string]string{{"from": rel(p), "to": rel(dst)}}})
	} else {
		depth := r.Header.Get("Depth")
		if err := copyTree(ctx, s.FS, p, dst, *fi, depth != "0"); err != nil {
			return err
		}
		s.Log("server:file.copy", Prop{"file", p}, Prop{"to", dst})
	}
	if exists {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
	return nil
}

// copyTree copies a file, or a folder with (when deep) its contents.
// Wings can only copy a file next to itself, so files are streamed
// through the panel.
func copyTree(ctx context.Context, fs FS, from, to string, fi FileInfo, deep bool) error {
	if !fi.Dir {
		rc, size, err := fs.Read(ctx, from)
		if err != nil {
			return err
		}
		defer rc.Close()
		return fs.Write(ctx, to, rc, size)
	}
	if err := fs.Mkdir(ctx, to); err != nil {
		return err
	}
	if !deep {
		return nil
	}
	children, err := fs.List(ctx, from)
	if err != nil {
		return err
	}
	for _, c := range children {
		if err := copyTree(ctx, fs, path.Join(from, c.Name), path.Join(to, c.Name), c, true); err != nil {
			return err
		}
	}
	return nil
}
