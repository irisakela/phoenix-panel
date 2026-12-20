package modrinth

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// The Installed tab: the jars in a server's mods/ or plugins/ folder,
// matched to Modrinth by their SHA-1 hash (the way launchers do it), with
// the newest version that fits the server. Jars Modrinth does not know
// are listed too, so they can be removed.

// KindUpdate is the kind of an install row that updated installed files.
const KindUpdate = "update"

// Limits for reading a folder.
const (
	maxListed   = 400      // jars read from one folder
	maxJarBytes = 64 << 20 // larger jars are not hashed
	hashWorkers = 4
	maxHashMemo = 20000
)

// InstalledProject is the Modrinth project of an installed file.
type InstalledProject struct {
	ID      string `json:"id"`
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	IconURL string `json:"icon_url"`
}

// InstalledVersion is a version shown in the Installed tab.
type InstalledVersion struct {
	ID            string   `json:"id"`
	VersionNumber string   `json:"version_number"`
	VersionType   string   `json:"version_type"`
	GameVersions  []string `json:"game_versions"`
	DatePublished string   `json:"date_published"`
	File          string   `json:"file,omitempty"`
}

// InstalledFile is one jar in the folder.
type InstalledFile struct {
	File     string            `json:"file"`
	Size     int64             `json:"size"`
	Modified string            `json:"modified"`
	Project  *InstalledProject `json:"project"`
	Version  *InstalledVersion `json:"version"`
	// Update is the newer version that fits the server, if any.
	Update *InstalledVersion `json:"update"`
	// Unread is set when the file could not be read to identify it.
	Unread bool `json:"unread,omitempty"`
}

// InstalledList is the folder's contents.
type InstalledList struct {
	Dir   string          `json:"dir"`
	Files []InstalledFile `json:"files"`
	// More counts jars past the listing limit.
	More int `json:"more"`
}

func installedVersion(v *Version) *InstalledVersion {
	out := &InstalledVersion{ID: v.ID, VersionNumber: v.VersionNumber, VersionType: v.VersionType, GameVersions: v.GameVersions, DatePublished: v.DatePublished}
	if f, ok := v.PrimaryFile(); ok {
		out.File = f.Filename
	}
	return out
}

func isJar(name string) bool { return strings.HasSuffix(strings.ToLower(name), ".jar") }

// post sends a JSON body to the API; answers are cached like get's.
func (c *Client) post(ctx context.Context, p string, body any, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	u := c.base(ctx) + p
	key := "POST " + u + " " + string(b)
	c.mu.Lock()
	if e, ok := c.cache[key]; ok && time.Since(e.at) < c.ttl() {
		c.mu.Unlock()
		return json.Unmarshal(e.body, out)
	}
	c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent())
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return unavailable()
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		return unavailable()
	}
	if err := json.Unmarshal(data, out); err != nil {
		return unavailable()
	}
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[string]cached{}
	}
	c.cache[key] = cached{at: time.Now(), body: data}
	c.mu.Unlock()
	return nil
}

// VersionsByHash maps SHA-1 hashes of files to their Modrinth versions.
// Unknown hashes are left out.
func (c *Client) VersionsByHash(ctx context.Context, hashes []string) (map[string]Version, error) {
	out := map[string]Version{}
	if len(hashes) == 0 {
		return out, nil
	}
	err := c.post(ctx, "/version_files", map[string]any{"hashes": hashes, "algorithm": "sha1"}, &out)
	return out, err
}

// LatestByHash maps SHA-1 hashes to the newest version of the same
// project for the loaders, game version (when given) and release
// channels.
func (c *Client) LatestByHash(ctx context.Context, hashes, loaders []string, gameVersion string, types []string) (map[string]Version, error) {
	out := map[string]Version{}
	if len(hashes) == 0 {
		return out, nil
	}
	body := map[string]any{"hashes": hashes, "algorithm": "sha1", "loaders": loaders, "version_types": types}
	if gameVersion != "" {
		body["game_versions"] = []string{gameVersion}
	}
	err := c.post(ctx, "/version_files/update", body, &out)
	return out, err
}

// Projects returns several projects by id.
func (c *Client) Projects(ctx context.Context, ids []string) ([]Project, error) {
	out := []Project{}
	for start := 0; start < len(ids); start += 100 {
		part := ids[start:min(start+100, len(ids))]
		var got []Project
		if err := c.get(ctx, "/projects", url.Values{"ids": {jsonParam(part)}}, &got); err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// hashMemo remembers file hashes by server, name, size and time, so a
// folder is only read again when a file changed.
type hashMemo struct {
	mu sync.Mutex
	m  map[string]string
}

func (h *hashMemo) get(k string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.m[k]
	return v, ok
}

func (h *hashMemo) put(k, v string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.m == nil || len(h.m) >= maxHashMemo {
		h.m = map[string]string{}
	}
	h.m[k] = v
}

type jar struct {
	name     string
	size     int64
	modified string
	hash     string
}

// jars lists the jars of a folder, newest name order, with their hashes.
func (s *Service) jars(ctx context.Context, srv *models.Server, node *models.Node, dir string) ([]jar, int, error) {
	list, err := s.Wings.ListDirectory(ctx, node, srv.UUID, "/"+dir)
	if wings.StatusOf(err) == http.StatusNotFound {
		return []jar{}, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	out := []jar{}
	for _, f := range list {
		name, _ := f["name"].(string)
		if isFile, ok := f["is_file"].(bool); ok && !isFile {
			continue
		}
		if !isJar(name) || !cleanFileName(name) {
			continue
		}
		size, _ := f["size"].(float64)
		mod, _ := f["modified"].(string)
		out = append(out, jar{name: name, size: int64(size), modified: mod})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].name) < strings.ToLower(out[j].name) })
	more := 0
	if len(out) > maxListed {
		more = len(out) - maxListed
		out = out[:maxListed]
	}

	work := make(chan int)
	var wg sync.WaitGroup
	for range hashWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				j := &out[i]
				key := srv.UUID + "\x00" + dir + "/" + j.name + "\x00" + fmt.Sprint(j.size) + "\x00" + j.modified
				if h, ok := s.hashes.get(key); ok {
					j.hash = h
					continue
				}
				if j.size > maxJarBytes {
					continue
				}
				b, err := s.Wings.FileContents(ctx, node, srv.UUID, "/"+dir+"/"+j.name, maxJarBytes)
				if err != nil {
					continue
				}
				sum := sha1.Sum(b)
				j.hash = hex.EncodeToString(sum[:])
				s.hashes.put(key, j.hash)
			}
		}()
	}
	for i := range out {
		if ctx.Err() != nil {
			break
		}
		work <- i
	}
	close(work)
	wg.Wait()
	return out, more, ctx.Err()
}

func published(v *Version) time.Time {
	t, _ := time.Parse(time.RFC3339, v.DatePublished)
	return t
}

// channels are the release channels an update may come from: never a
// less stable one than what is installed.
func channels(installed string) []string {
	switch installed {
	case "alpha":
		return []string{"release", "beta", "alpha"}
	case "beta":
		return []string{"release", "beta"}
	}
	return []string{"release"}
}

// Installed lists the jars in the kind's folder and what updates they
// have.
func (s *Service) Installed(ctx context.Context, srv *models.Server, node *models.Node, serverType, kindID, gameVersion string) (*InstalledList, error) {
	if !s.Enabled(ctx) {
		return nil, api.Forbidden("The mod browser is turned off on this panel.")
	}
	kind, ok := KindFor(serverType, kindID)
	if !ok || kind.Dir == "" {
		return nil, display("This server type has no %s folder.", kindID)
	}
	jars, more, err := s.jars(ctx, srv, node, kind.Dir)
	if err != nil {
		return nil, err
	}
	hashes := []string{}
	for _, j := range jars {
		if j.hash != "" {
			hashes = append(hashes, j.hash)
		}
	}
	current, err := s.Client.VersionsByHash(ctx, hashes)
	if err != nil {
		return nil, err
	}

	// Ask for the newest version per release channel of what is there.
	byChannel := map[string][]string{}
	ids := []string{}
	for _, h := range hashes {
		v, ok := current[h]
		if !ok {
			continue
		}
		ch := strings.Join(channels(v.VersionType), ",")
		byChannel[ch] = append(byChannel[ch], h)
		if !slices.Contains(ids, v.ProjectID) {
			ids = append(ids, v.ProjectID)
		}
	}
	latest := map[string]Version{}
	for ch, hs := range byChannel {
		got, err := s.Client.LatestByHash(ctx, hs, kind.Loaders, gameVersion, strings.Split(ch, ","))
		if err != nil {
			return nil, err
		}
		for h, v := range got {
			latest[h] = v
		}
	}
	projects := map[string]Project{}
	if len(ids) > 0 {
		list, err := s.Client.Projects(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			projects[p.ID] = p
		}
	}

	out := &InstalledList{Dir: kind.Dir, Files: []InstalledFile{}, More: more}
	for _, j := range jars {
		f := InstalledFile{File: j.name, Size: j.size, Modified: j.modified, Unread: j.hash == ""}
		if v, ok := current[j.hash]; ok && j.hash != "" {
			f.Version = installedVersion(&v)
			if p, ok := projects[v.ProjectID]; ok {
				f.Project = &InstalledProject{p.ID, p.Slug, p.Title, p.IconURL}
			} else {
				f.Project = &InstalledProject{ID: v.ProjectID, Title: v.ProjectID}
			}
			if u, ok := latest[j.hash]; ok && newer(&u, &v, gameVersion) && sharesLoader(&u, kind) {
				f.Update = installedVersion(&u)
			}
		}
		out.Files = append(out.Files, f)
	}
	sort.SliceStable(out.Files, func(a, b int) bool {
		return strings.ToLower(title(out.Files[a])) < strings.ToLower(title(out.Files[b]))
	})
	return out, nil
}

func title(f InstalledFile) string {
	if f.Project != nil {
		return f.Project.Title
	}
	return f.File
}

// newer reports whether u is an update of v. Without a known game
// version, the update must share one of v's game versions.
func newer(u, v *Version, gameVersion string) bool {
	if u.ID == v.ID || u.ProjectID != v.ProjectID || !published(u).After(published(v)) {
		return false
	}
	if gameVersion == "" && !slices.ContainsFunc(u.GameVersions, func(g string) bool { return slices.Contains(v.GameVersions, g) }) {
		return false
	}
	return true
}

// UpdateRequest updates installed files to their newest versions.
type UpdateRequest struct {
	ServerType  string
	Kind        string
	GameVersion string
	// Files are the jar names to update; empty updates every one that
	// has an update.
	Files  []string
	Backup bool
	UserID uint32
}

// UpdatePlan is what an update does.
type UpdatePlan struct {
	Updates []UpdateItem  `json:"updates"`
	Files   []PlannedFile `json:"files"`
	Skipped []Skipped     `json:"skipped"`
}

// UpdateItem is one file being replaced.
type UpdateItem struct {
	Title string `json:"title"`
	From  string `json:"from"`
	To    string `json:"to"`
	File  string `json:"file"`
}

// planUpdate works out the downloads of an update: the new versions,
// and new dependencies not already in the folder.
func (s *Service) planUpdate(ctx context.Context, srv *models.Server, node *models.Node, req UpdateRequest) (*Plan, *UpdatePlan, error) {
	kind, ok := KindFor(req.ServerType, req.Kind)
	if !ok || kind.Dir == "" {
		return nil, nil, display("This server type has no %s folder.", req.Kind)
	}
	list, err := s.Installed(ctx, srv, node, req.ServerType, req.Kind, req.GameVersion)
	if err != nil {
		return nil, nil, err
	}
	installedProjects := map[string]bool{}
	existing := map[string]bool{}
	for _, f := range list.Files {
		existing[f.File] = true
		if f.Project != nil {
			installedProjects[f.Project.ID] = true
		}
	}
	var todo []InstalledFile
	for _, f := range list.Files {
		if f.Update != nil && (len(req.Files) == 0 || slices.Contains(req.Files, f.File)) {
			todo = append(todo, f)
		}
	}
	for _, name := range req.Files {
		if !slices.ContainsFunc(todo, func(f InstalledFile) bool { return f.File == name }) {
			return nil, nil, display("%s has no update.", name)
		}
	}
	if len(todo) == 0 {
		return nil, nil, display("Everything is up to date.")
	}
	// Old files are replaced, so the new ones may reuse their names.
	for _, f := range todo {
		delete(existing, f.File)
	}

	plan := &Plan{Kind: KindUpdate, Files: []PlannedFile{}, Skipped: []Skipped{}}
	up := &UpdatePlan{Updates: []UpdateItem{}}
	planned := map[string]bool{}
	for _, f := range todo {
		p, err := s.Client.Plan(ctx, PlanRequest{
			ServerType: req.ServerType, Kind: req.Kind, ProjectID: f.Project.ID, VersionID: f.Update.ID,
			GameVersion: req.GameVersion, Existing: existing,
		})
		if err != nil {
			if len(todo) == 1 {
				return nil, nil, err
			}
			plan.Skipped = append(plan.Skipped, Skipped{Name: f.Project.Title, Path: path.Join(kind.Dir, f.File), Reason: SkipNoVersion})
			continue
		}
		var main *PlannedFile
		for i, pf := range p.Files {
			// Dependencies already in the folder (under any name) stay.
			if pf.Dependency && installedProjects[pf.ProjectID] {
				continue
			}
			if planned[pf.Path] {
				continue
			}
			planned[pf.Path] = true
			plan.Files = append(plan.Files, pf)
			if !pf.Dependency {
				main = &p.Files[i]
			}
		}
		for _, sk := range p.Skipped {
			if sk.Reason == SkipClientOnly || sk.Reason == SkipExternal {
				plan.Skipped = append(plan.Skipped, sk)
			}
		}
		if main == nil {
			continue
		}
		if path.Base(main.Path) != f.File {
			plan.replace = append(plan.replace, f.File)
		}
		up.Updates = append(up.Updates, UpdateItem{Title: f.Project.Title, From: f.Version.VersionNumber, To: f.Update.VersionNumber, File: f.File})
		plan.Project = ProjectSummary{ID: f.Project.ID, Title: f.Project.Title, Slug: f.Project.Slug, IconURL: f.Project.IconURL}
		plan.Version = VersionSummary{ID: f.Update.ID, VersionNumber: f.Update.VersionNumber, VersionType: f.Update.VersionType}
	}
	if len(up.Updates) == 0 {
		return nil, nil, display("None of these updates can be installed.")
	}
	if len(plan.Files) > maxListed {
		return nil, nil, display("That is too many files at once. Update fewer at a time.")
	}
	if len(up.Updates) > 1 {
		plan.Project = ProjectSummary{Title: fmt.Sprintf("%d %ss", len(up.Updates), kind.ID)}
		plan.Version = VersionSummary{}
	}
	plan.replaceDir = kind.Dir
	for _, f := range plan.Files {
		plan.TotalSize += f.Size
	}
	up.Files, up.Skipped = plan.Files, plan.Skipped
	return plan, up, nil
}

// Update downloads the new versions in the background, then deletes the
// old files. It records an install row of kind "update".
func (s *Service) Update(ctx context.Context, srv *models.Server, node *models.Node, req UpdateRequest) (*Install, *UpdatePlan, error) {
	if !s.Enabled(ctx) {
		return nil, nil, api.Forbidden("The mod browser is turned off on this panel.")
	}
	running, err := s.Running(ctx, srv.ID)
	if err != nil {
		return nil, nil, err
	}
	if running != nil {
		return nil, nil, api.Conflict("An install is already running for this server.")
	}
	plan, up, err := s.planUpdate(ctx, srv, node, req)
	if err != nil {
		return nil, nil, err
	}
	inst, err := s.begin(ctx, srv, node, plan, req.Backup, false, req.UserID, fmt.Sprintf("Before updating %s", plan.Project.Title))
	return inst, up, err
}

// Remove deletes jars from the kind's folder. Only names that are in the
// folder are accepted.
func (s *Service) Remove(ctx context.Context, srv *models.Server, node *models.Node, serverType, kindID string, files []string) error {
	if !s.Enabled(ctx) {
		return api.Forbidden("The mod browser is turned off on this panel.")
	}
	kind, ok := KindFor(serverType, kindID)
	if !ok || kind.Dir == "" {
		return display("This server type has no %s folder.", kindID)
	}
	if len(files) == 0 {
		return display("Pick something to remove.")
	}
	running, err := s.Running(ctx, srv.ID)
	if err != nil {
		return err
	}
	if running != nil {
		return api.Conflict("Wait for the install to finish before removing files.")
	}
	list, err := s.Wings.ListDirectory(ctx, node, srv.UUID, "/"+kind.Dir)
	if err != nil {
		return err
	}
	there := map[string]bool{}
	for _, f := range list {
		if name, ok := f["name"].(string); ok && isJar(name) {
			there[name] = true
		}
	}
	for _, name := range files {
		if !cleanFileName(name) || !there[name] {
			return display("%s is not in the %s folder.", name, kind.Dir)
		}
	}
	root := "/" + kind.Dir
	return s.Wings.DeleteFiles(ctx, node, srv.UUID, &root, files)
}

// removeReplaced deletes the old files of an update after the new ones
// are in place.
func (s *Service) removeReplaced(ctx context.Context, srv *models.Server, node *models.Node, plan *Plan) error {
	if len(plan.replace) == 0 {
		return nil
	}
	root := "/" + plan.replaceDir
	if err := s.Wings.DeleteFiles(ctx, node, srv.UUID, &root, plan.replace); err != nil && wings.StatusOf(err) != http.StatusNotFound {
		return fmt.Errorf("The new versions are installed, but the old files could not be removed: %s", errText(err))
	}
	return nil
}
