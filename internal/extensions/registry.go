package extensions

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/settings"
)

// Limits for uploaded packages.
const (
	MaxPackageSize   = 64 << 20  // compressed upload
	maxUnpackedSize  = 256 << 20 // all files together
	maxPackagedFiles = 5000
)

// Settings is the part of settings.Store the registry uses.
type Settings interface {
	Raw(ctx context.Context, key string) (string, bool)
	Set(ctx context.Context, key, value string) error
	DeletePrefix(ctx context.Context, prefix string) error
}

var _ Settings = (*settings.Store)(nil)

// Extension is an installed extension.
type Extension struct {
	Manifest *Manifest
	// Dir is the extension's folder.
	Dir string
	// Updated is when extension.yml last changed, used to bust caches.
	Updated time.Time
}

// Broken is a folder in the extensions directory that could not be loaded.
type Broken struct {
	Folder string `json:"folder"`
	Error  string `json:"error"`
}

// Registry holds the extensions found in Dir.
type Registry struct {
	Dir      string
	Settings Settings

	mu     sync.RWMutex
	exts   map[string]*Extension
	broken []Broken
}

// Load scans Dir. A missing Dir means no extensions.
func (r *Registry) Load() error {
	exts := map[string]*Extension{}
	var broken []Broken
	entries, err := os.ReadDir(r.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(r.Dir, e.Name())
		ext, err := loadDir(dir)
		if err == nil && ext.Manifest.Info.Identifier != e.Name() {
			err = fmt.Errorf("folder name must match info.identifier %q", ext.Manifest.Info.Identifier)
		}
		if err != nil {
			broken = append(broken, Broken{Folder: e.Name(), Error: err.Error()})
			continue
		}
		exts[e.Name()] = ext
	}
	r.mu.Lock()
	r.exts, r.broken = exts, broken
	r.mu.Unlock()
	return nil
}

func loadDir(dir string) (*Extension, error) {
	p := filepath.Join(dir, ManifestFile)
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", ManifestFile, err)
	}
	m, err := ParseManifest(b)
	if err != nil {
		return nil, err
	}
	for _, f := range []string{m.Web.Script, m.Web.CSS, m.Info.Icon} {
		if f == "" {
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, WebDir, filepath.FromSlash(f))); err != nil || st.IsDir() {
			return nil, fmt.Errorf("%s/%s is missing", WebDir, f)
		}
	}
	st, _ := os.Stat(p)
	return &Extension{Manifest: m, Dir: dir, Updated: st.ModTime()}, nil
}

// List returns the extensions sorted by name, and the folders that failed
// to load.
func (r *Registry) List() ([]*Extension, []Broken) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Extension, 0, len(r.exts))
	for _, e := range r.exts {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Manifest.Info.Name) < strings.ToLower(out[j].Manifest.Info.Name)
	})
	return out, append([]Broken(nil), r.broken...)
}

// Get returns an extension by identifier.
func (r *Registry) Get(id string) *Extension {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.exts[id]
}

func key(id, name string) string { return "phoenix:extensions:" + id + ":" + name }

// Enabled reports whether an extension is turned on. Extensions are on
// unless an admin turned them off, so one copied into the folder by hand
// works after a restart.
func (r *Registry) Enabled(ctx context.Context, id string) bool {
	if !r.SwitchedOn(ctx, id) {
		return false
	}
	e := r.Get(id)
	return e == nil || !r.NeedsApproval(ctx, e)
}

// SwitchedOn reports whether an admin left the extension turned on, whether
// or not it still waits for approval.
func (r *Registry) SwitchedOn(ctx context.Context, id string) bool {
	v, ok := r.Settings.Raw(ctx, "settings::"+key(id, "enabled"))
	return !ok || v != "false"
}

// Approved returns the network origins an admin approved for an extension.
func (r *Registry) Approved(ctx context.Context, id string) []string {
	var out []string
	if raw, ok := r.Settings.Raw(ctx, "settings::"+key(id, "approved_network")); ok {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// NeedsApproval reports whether the extension asks for permissions an admin
// has not approved yet, for example after an update added a network origin.
// Such an extension does not run until it is approved.
func (r *Registry) NeedsApproval(ctx context.Context, e *Extension) bool {
	want := e.Manifest.Permissions.Network
	if len(want) == 0 {
		return false
	}
	have := r.Approved(ctx, e.Manifest.Info.Identifier)
	for _, o := range want {
		if !slices.Contains(have, o) {
			return true
		}
	}
	return false
}

// Approve records the extension's current permissions as approved.
func (r *Registry) Approve(ctx context.Context, e *Extension) error {
	b, _ := json.Marshal(append([]string{}, e.Manifest.Permissions.Network...))
	return r.Settings.Set(ctx, key(e.Manifest.Info.Identifier, "approved_network"), string(b))
}

// NetworkOrigins lists the approved origins of every enabled extension, for
// the panel's Content-Security-Policy.
func (r *Registry) NetworkOrigins(ctx context.Context) []string {
	exts, _ := r.List()
	var out []string
	for _, e := range exts {
		if len(e.Manifest.Permissions.Network) == 0 || !r.Enabled(ctx, e.Manifest.Info.Identifier) {
			continue
		}
		for _, o := range e.Manifest.Permissions.Network {
			if !slices.Contains(out, o) {
				out = append(out, o)
			}
		}
	}
	sort.Strings(out)
	return out
}

// SetEnabled turns an extension on or off.
func (r *Registry) SetEnabled(ctx context.Context, id string, on bool) error {
	return r.Settings.Set(ctx, key(id, "enabled"), fmt.Sprint(on))
}

// Values returns the extension's settings, with defaults for unset ones.
// With publicOnly, settings not marked public are left out.
func (r *Registry) Values(ctx context.Context, e *Extension, publicOnly bool) map[string]any {
	stored := map[string]any{}
	if raw, ok := r.Settings.Raw(ctx, "settings::"+key(e.Manifest.Info.Identifier, "settings")); ok {
		_ = json.Unmarshal([]byte(raw), &stored)
	}
	out := map[string]any{}
	for i := range e.Manifest.Settings {
		s := &e.Manifest.Settings[i]
		if publicOnly && !s.Public {
			continue
		}
		out[s.Key] = s.Default
		if v, ok := stored[s.Key]; ok {
			if c, err := s.Coerce(v); err == nil {
				out[s.Key] = c
			}
		}
	}
	return out
}

// FieldError is a rejected settings value.
type FieldError struct {
	Key string
	Err error
}

func (e *FieldError) Error() string { return fmt.Sprintf("%s %s", e.Key, e.Err) }

// SaveValues validates and stores settings. Keys that are not sent keep
// their value; unknown keys are an error.
func (r *Registry) SaveValues(ctx context.Context, e *Extension, in map[string]any) error {
	values := r.Values(ctx, e, false)
	for k, v := range in {
		var decl *Setting
		for i := range e.Manifest.Settings {
			if e.Manifest.Settings[i].Key == k {
				decl = &e.Manifest.Settings[i]
			}
		}
		if decl == nil {
			return &FieldError{k, errors.New("is not a setting of this extension")}
		}
		c, err := decl.Coerce(v)
		if err != nil {
			return &FieldError{k, err}
		}
		values[k] = c
	}
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	return r.Settings.Set(ctx, key(e.Manifest.Info.Identifier, "settings"), string(b))
}

// Remove deletes an extension's folder and its stored settings.
func (r *Registry) Remove(ctx context.Context, id string) error {
	e := r.Get(id)
	if e == nil {
		return os.ErrNotExist
	}
	if err := os.RemoveAll(e.Dir); err != nil {
		return err
	}
	if err := r.Settings.DeletePrefix(ctx, "phoenix:extensions:"+id+":"); err != nil {
		return err
	}
	return r.Load()
}

// Inspect reads the manifest of a zipped extension without installing it,
// so an admin can see what it asks for first.
func Inspect(ra io.ReaderAt, size int64) (*Manifest, error) {
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return nil, fmt.Errorf("the file is not a zip archive: %w", err)
	}
	prefix, err := archiveRoot(zr)
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if strings.ReplaceAll(f.Name, `\`, "/") != prefix+ManifestFile {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, 1<<20))
		if err != nil {
			return nil, err
		}
		return ParseManifest(b)
	}
	return nil, fmt.Errorf("the archive has no %s", ManifestFile)
}

// Install unpacks a zipped extension (a .phx file) into Dir, replacing an
// installed copy with the same identifier. Settings and the enabled state
// of an update are kept. extension.yml may be at the root of the archive
// or inside a single top-level folder.
func (r *Registry) Install(ra io.ReaderAt, size int64) (*Manifest, error) {
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return nil, fmt.Errorf("the file is not a zip archive: %w", err)
	}
	if len(zr.File) > maxPackagedFiles {
		return nil, fmt.Errorf("the archive has more than %d files", maxPackagedFiles)
	}
	prefix, err := archiveRoot(zr)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(r.Dir, ".install-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	var total int64
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		rel := strings.TrimPrefix(name, prefix)
		if rel == "" {
			continue
		}
		clean := path.Clean("/" + rel)[1:]
		if clean == "" || strings.HasPrefix(rel, "/") || strings.Contains(clean, ":") || containsDotDot(rel) {
			return nil, fmt.Errorf("the archive contains an unsafe path %q", f.Name)
		}
		dst := filepath.Join(tmp, filepath.FromSlash(clean))
		mode := f.Mode()
		switch {
		case mode.IsDir():
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return nil, err
			}
			continue
		case !mode.IsRegular():
			return nil, fmt.Errorf("the archive contains %q, which is not a regular file", f.Name)
		}
		total += int64(f.UncompressedSize64)
		if total > maxUnpackedSize {
			return nil, fmt.Errorf("the archive unpacks to more than %d MiB", maxUnpackedSize>>20)
		}
		if err := extractFile(f, dst, maxUnpackedSize); err != nil {
			return nil, err
		}
	}

	ext, err := loadDir(tmp)
	if err != nil {
		return nil, err
	}
	id := ext.Manifest.Info.Identifier
	final := filepath.Join(r.Dir, id)
	old := filepath.Join(r.Dir, ".old-"+id)
	_ = os.RemoveAll(old)
	if _, err := os.Stat(final); err == nil {
		if err := os.Rename(final, old); err != nil {
			return nil, err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Rename(old, final)
		return nil, err
	}
	_ = os.RemoveAll(old)
	// The manifest's mtime comes from the archive; touch it so browsers
	// fetch the new files.
	now := time.Now()
	_ = os.Chtimes(filepath.Join(final, ManifestFile), now, now)
	return ext.Manifest, r.Load()
}

// archiveRoot finds the folder of the archive that holds extension.yml.
func archiveRoot(zr *zip.Reader) (string, error) {
	var roots []string
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		if path.Base(name) != ManifestFile {
			continue
		}
		dir := path.Dir(name)
		switch {
		case dir == ".":
			return "", nil
		case !strings.Contains(dir, "/"):
			roots = append(roots, dir+"/")
		}
	}
	if len(roots) != 1 {
		return "", fmt.Errorf("the archive must contain one %s, at its root or in a single top-level folder", ManifestFile)
	}
	return roots[0], nil
}

func extractFile(f *zip.File, dst string, limit int64) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(rc, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = fmt.Errorf("%q is too large", f.Name)
	}
	return err
}

func containsDotDot(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}
