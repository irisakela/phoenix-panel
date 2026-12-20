package modrinth

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/sylphiras/phoenix-panel/internal/api"
)

// Limits that keep a bad project or modpack from overloading the panel.
const (
	maxFiles         = 64        // mods or plugins installed at once (with dependencies)
	maxPackFiles     = 2000      // files in a modpack
	maxPackSize      = 256 << 20 // the .mrpack file
	maxOverrides     = 10000     // override files in a modpack
	maxOverrideBytes = 512 << 20 // unpacked override files
	maxDepth         = 6         // dependency levels followed
)

// projectHosts serve Modrinth's own version files.
var projectHosts = []string{"cdn.modrinth.com"}

// packHosts are the download hosts the modpack format allows.
var packHosts = []string{"cdn.modrinth.com", "github.com", "raw.githubusercontent.com", "gitlab.com"}

// Skip reasons.
const (
	SkipClientOnly = "client_only"
	SkipOptional   = "optional_dependency"
	SkipNoVersion  = "no_version"
	SkipInstalled  = "installed"
	SkipExternal   = "external"
	SkipUnsafe     = "unsafe"
)

// PlannedFile is a file Wings downloads into the server.
type PlannedFile struct {
	ProjectID    string `json:"project_id,omitempty"`
	ProjectTitle string `json:"title"`
	VersionName  string `json:"version,omitempty"`
	// Path is relative to the server root, e.g. "mods/sodium.jar".
	Path string `json:"path"`
	URL  string `json:"-"`
	Size int64  `json:"size"`
	// Dependency is set for files another project needs.
	Dependency bool `json:"dependency"`
	// Optional is set for modpack files the pack marks optional on
	// servers.
	Optional bool `json:"optional"`
}

// Skipped is something left out, with why.
type Skipped struct {
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

// PackInfo describes a modpack.
type PackInfo struct {
	Minecraft     string `json:"minecraft"`
	Loader        string `json:"loader"`
	LoaderVersion string `json:"loader_version"`
	Overrides     int    `json:"overrides"`
	OverrideBytes int64  `json:"override_bytes"`
}

// ProjectSummary is the project shown in a plan.
type ProjectSummary struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	ProjectType string `json:"project_type"`
	IconURL     string `json:"icon_url"`
	ServerSide  string `json:"server_side"`
	ClientSide  string `json:"client_side"`
}

// VersionSummary is the version shown in a plan.
type VersionSummary struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	VersionNumber string   `json:"version_number"`
	VersionType   string   `json:"version_type"`
	GameVersions  []string `json:"game_versions"`
	Loaders       []string `json:"loaders"`
}

// Plan is everything an install does.
type Plan struct {
	Kind      string         `json:"kind"`
	Project   ProjectSummary `json:"project"`
	Version   VersionSummary `json:"version"`
	Files     []PlannedFile  `json:"files"`
	Skipped   []Skipped      `json:"skipped"`
	Pack      *PackInfo      `json:"pack"`
	TotalSize int64          `json:"total_size"`

	overrides []override
	// replace are old file names in replaceDir an update deletes once
	// the new files are in place.
	replace    []string
	replaceDir string
}

type override struct {
	path string
	file *zip.File
}

// PlanRequest asks what installing a project would do.
type PlanRequest struct {
	ServerType  string
	Kind        string
	ProjectID   string
	VersionID   string
	GameVersion string
	// Existing are the file names already in the kind's folder.
	Existing map[string]bool
}

func display(msg string, args ...any) error {
	return api.Display("DisplayException", fmt.Sprintf(msg, args...))
}

func summary(p *Project) ProjectSummary {
	return ProjectSummary{p.ID, p.Slug, p.Title, p.ProjectType, p.IconURL, p.ServerSide, p.ClientSide}
}

func versionSummary(v *Version) VersionSummary {
	return VersionSummary{v.ID, v.Name, v.VersionNumber, v.VersionType, v.GameVersions, v.Loaders}
}

func sharesLoader(v *Version, k Kind) bool {
	for _, l := range v.Loaders {
		if slices.Contains(k.Loaders, l) {
			return true
		}
	}
	return false
}

// allowedURL checks that a download is https from one of hosts.
func (c *Client) allowedURL(raw string, hosts []string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" {
		return false
	}
	if c.TestHosts != nil {
		return slices.Contains(c.TestHosts, u.Host)
	}
	return u.Scheme == "https" && u.Port() == "" && slices.Contains(hosts, strings.ToLower(u.Hostname()))
}

// cleanRel checks a relative path inside the server folder and returns
// it cleaned, without a leading slash.
func cleanRel(p string) (string, error) {
	if p == "" || strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("unsafe path %q", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", fmt.Errorf("unsafe path %q", p)
		}
	}
	c := strings.TrimPrefix(path.Clean("/"+p), "/")
	if c == "" {
		return "", fmt.Errorf("unsafe path %q", p)
	}
	return c, nil
}

// cleanFileName checks a plain file name.
func cleanFileName(name string) bool {
	return name != "" && len(name) <= 200 && !strings.ContainsAny(name, "/\\\x00") && !strings.HasPrefix(name, ".")
}

// Plan works out an install. Nothing is downloaded to the server.
func (c *Client) Plan(ctx context.Context, req PlanRequest) (*Plan, error) {
	kind, ok := KindFor(req.ServerType, req.Kind)
	if !ok {
		return nil, display("This server type cannot install %ss.", req.Kind)
	}
	project, err := c.Project(ctx, req.ProjectID)
	if errors.Is(err, api.ErrNotFound) {
		return nil, display("That Modrinth project was not found.")
	}
	if err != nil {
		return nil, err
	}
	if project.ProjectType != kind.ProjectType {
		return nil, display("%s is not a %s.", project.Title, kind.ID)
	}
	v, err := c.pickVersion(ctx, project, kind, req)
	if err != nil {
		return nil, err
	}
	if !versionRunsOnServer(v, project) {
		return nil, display("%s only runs on the player's game, not on servers, so it cannot be installed here.", project.Title)
	}
	plan := &Plan{Kind: kind.ID, Project: summary(project), Version: versionSummary(v), Files: []PlannedFile{}, Skipped: []Skipped{}}
	if kind.ID == KindModpack {
		err = c.planPack(ctx, plan, v)
	} else {
		err = c.planProject(ctx, plan, kind, project, v, req)
	}
	if err != nil {
		return nil, err
	}
	for _, f := range plan.Files {
		plan.TotalSize += f.Size
	}
	return plan, nil
}

func (c *Client) pickVersion(ctx context.Context, project *Project, kind Kind, req PlanRequest) (*Version, error) {
	if req.VersionID == "" {
		v, err := c.BestVersion(ctx, project.ID, kind, req.GameVersion)
		if errors.Is(err, errNoVersion) {
			if req.GameVersion != "" {
				return nil, display("%s has no version for %s on Minecraft %s.", project.Title, kind.Loaders[0], req.GameVersion)
			}
			return nil, display("%s has no version for %s.", project.Title, kind.Loaders[0])
		}
		return v, err
	}
	v, err := c.Version(ctx, req.VersionID)
	if errors.Is(err, api.ErrNotFound) || (err == nil && v.ProjectID != project.ID) {
		return nil, display("That version of %s was not found.", project.Title)
	}
	if err != nil {
		return nil, err
	}
	if !sharesLoader(v, kind) {
		return nil, display("%s %s does not support %s.", project.Title, v.VersionNumber, kind.Loaders[0])
	}
	if req.GameVersion != "" && !slices.Contains(v.GameVersions, req.GameVersion) {
		return nil, display("%s %s does not support Minecraft %s.", project.Title, v.VersionNumber, req.GameVersion)
	}
	return v, nil
}

// planProject adds a mod or plugin and the dependencies it needs.
func (c *Client) planProject(ctx context.Context, plan *Plan, kind Kind, project *Project, root *Version, req PlanRequest) error {
	type item struct {
		project *Project
		version *Version
		dep     bool
		depth   int
	}
	seen := map[string]bool{project.ID: true}
	queue := []item{{project, root, false, 0}}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		f, ok := it.version.PrimaryFile()
		if !ok || !cleanFileName(f.Filename) || !c.allowedURL(f.URL, projectHosts) {
			if !it.dep {
				return display("%s %s has no file that can be installed.", it.project.Title, it.version.VersionNumber)
			}
			plan.Skipped = append(plan.Skipped, Skipped{Name: it.project.Title, Reason: SkipUnsafe})
			continue
		}
		p := path.Join(kind.Dir, f.Filename)
		if req.Existing[f.Filename] {
			plan.Skipped = append(plan.Skipped, Skipped{Name: it.project.Title, Path: p, Reason: SkipInstalled})
		} else {
			if len(plan.Files) >= maxFiles {
				return display("%s needs more than %d files. Install it in parts or by hand.", project.Title, maxFiles)
			}
			plan.Files = append(plan.Files, PlannedFile{
				ProjectID: it.project.ID, ProjectTitle: it.project.Title, VersionName: it.version.VersionNumber,
				Path: p, URL: f.URL, Size: f.Size, Dependency: it.dep,
			})
		}
		if it.depth >= maxDepth {
			continue
		}
		for _, d := range it.version.Dependencies {
			if d.DependencyType != "required" && d.DependencyType != "optional" {
				continue // embedded and incompatible
			}
			pid := ""
			if d.ProjectID != nil {
				pid = *d.ProjectID
			}
			var dv *Version
			if pid == "" && d.VersionID != nil {
				v, err := c.Version(ctx, *d.VersionID)
				if err != nil && !errors.Is(err, api.ErrNotFound) {
					return err
				}
				if v != nil {
					pid, dv = v.ProjectID, v
				}
			}
			if pid == "" {
				name := "?"
				if d.FileName != nil {
					name = *d.FileName
				}
				if d.DependencyType == "required" {
					plan.Skipped = append(plan.Skipped, Skipped{Name: name, Reason: SkipExternal})
				}
				continue
			}
			if seen[pid] {
				continue
			}
			seen[pid] = true
			dp, err := c.Project(ctx, pid)
			if errors.Is(err, api.ErrNotFound) {
				plan.Skipped = append(plan.Skipped, Skipped{Name: pid, Reason: SkipNoVersion})
				continue
			}
			if err != nil {
				return err
			}
			if d.DependencyType == "optional" {
				if it.depth == 0 && RunsOnServer(dp.ServerSide, dp.Environment) {
					plan.Skipped = append(plan.Skipped, Skipped{Name: dp.Title, Reason: SkipOptional})
				}
				continue
			}
			// A pinned version is used when it fits this server.
			if dv == nil && d.VersionID != nil {
				v, err := c.Version(ctx, *d.VersionID)
				if err != nil && !errors.Is(err, api.ErrNotFound) {
					return err
				}
				dv = v
			}
			if dv != nil && (!sharesLoader(dv, kind) || (req.GameVersion != "" && !slices.Contains(dv.GameVersions, req.GameVersion))) {
				dv = nil
			}
			if dv == nil {
				dv, err = c.BestVersion(ctx, pid, kind, req.GameVersion)
				if errors.Is(err, errNoVersion) {
					plan.Skipped = append(plan.Skipped, Skipped{Name: dp.Title, Reason: SkipNoVersion})
					continue
				}
				if err != nil {
					return err
				}
			}
			if !versionRunsOnServer(dv, dp) {
				plan.Skipped = append(plan.Skipped, Skipped{Name: dp.Title, Reason: SkipClientOnly})
				continue
			}
			queue = append(queue, item{dp, dv, true, it.depth + 1})
		}
	}
	return nil
}

// packIndex is modrinth.index.json of a .mrpack.
type packIndex struct {
	FormatVersion int    `json:"formatVersion"`
	Game          string `json:"game"`
	Name          string `json:"name"`
	Files         []struct {
		Path   string            `json:"path"`
		Hashes map[string]string `json:"hashes"`
		Env    *struct {
			Client string `json:"client"`
			Server string `json:"server"`
		} `json:"env"`
		Downloads []string `json:"downloads"`
		FileSize  int64    `json:"fileSize"`
	} `json:"files"`
	Dependencies map[string]string `json:"dependencies"`
}

var packLoaders = []struct{ key, name string }{
	{"fabric-loader", "fabric"},
	{"quilt-loader", "quilt"},
	{"forge", "forge"},
	{"neoforge", "neoforge"},
}

// planPack reads a modpack and keeps only its server files.
func (c *Client) planPack(ctx context.Context, plan *Plan, v *Version) error {
	f, ok := v.PrimaryFile()
	if !ok || !strings.HasSuffix(strings.ToLower(f.Filename), ".mrpack") || !c.allowedURL(f.URL, projectHosts) {
		return display("%s %s has no Modrinth modpack file.", plan.Project.Title, v.VersionNumber)
	}
	zr, err := c.downloadPack(ctx, f.URL)
	if err != nil {
		return err
	}
	var index packIndex
	var entries []*zip.File
	for _, zf := range zr.File {
		if zf.Name == "modrinth.index.json" {
			rc, err := zf.Open()
			if err != nil {
				return display("The modpack file is damaged.")
			}
			err = json.NewDecoder(io.LimitReader(rc, 16<<20)).Decode(&index)
			rc.Close()
			if err != nil {
				return display("The modpack file is damaged.")
			}
			continue
		}
		entries = append(entries, zf)
	}
	if index.FormatVersion != 1 || index.Game != "minecraft" {
		return display("This modpack uses a format Phoenix does not know.")
	}
	if len(index.Files) > maxPackFiles {
		return display("This modpack has more than %d files.", maxPackFiles)
	}
	info := &PackInfo{Minecraft: index.Dependencies["minecraft"]}
	for _, l := range packLoaders {
		if ver, ok := index.Dependencies[l.key]; ok {
			info.Loader, info.LoaderVersion = l.name, ver
			break
		}
	}
	plan.Pack = info

	for _, pf := range index.Files {
		name := path.Base(pf.Path)
		p, err := cleanRel(pf.Path)
		if err != nil {
			plan.Skipped = append(plan.Skipped, Skipped{Name: name, Path: pf.Path, Reason: SkipUnsafe})
			continue
		}
		if pf.Env != nil && pf.Env.Server == SideUnsupported {
			plan.Skipped = append(plan.Skipped, Skipped{Name: name, Path: p, Reason: SkipClientOnly})
			continue
		}
		dl := ""
		for _, u := range pf.Downloads {
			if c.allowedURL(u, packHosts) {
				dl = u
				break
			}
		}
		if dl == "" || !cleanFileName(path.Base(p)) {
			plan.Skipped = append(plan.Skipped, Skipped{Name: name, Path: p, Reason: SkipUnsafe})
			continue
		}
		plan.Files = append(plan.Files, PlannedFile{
			ProjectTitle: name, Path: p, URL: dl, Size: pf.FileSize,
			Optional: pf.Env != nil && pf.Env.Server == SideOptional,
		})
	}

	// overrides/ apply to both sides, server-overrides/ win over them on
	// servers; client-overrides/ are for players only.
	var total uint64
	for _, prefix := range []string{"overrides/", "server-overrides/"} {
		for _, zf := range entries {
			if !strings.HasPrefix(zf.Name, prefix) || zf.FileInfo().IsDir() {
				continue
			}
			p, err := cleanRel(strings.TrimPrefix(zf.Name, prefix))
			if err != nil {
				plan.Skipped = append(plan.Skipped, Skipped{Name: path.Base(zf.Name), Path: zf.Name, Reason: SkipUnsafe})
				continue
			}
			total += zf.UncompressedSize64
			if len(plan.overrides) >= maxOverrides || total > maxOverrideBytes {
				return display("This modpack's config files are too large to install here.")
			}
			plan.overrides = append(plan.overrides, override{path: p, file: zf})
		}
	}
	info.Overrides = len(plan.overrides)
	info.OverrideBytes = int64(total)
	return nil
}

func (c *Client) downloadPack(ctx context.Context, u string) (*zip.Reader, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent())
	hc := c.PackHTTP
	if hc == nil {
		hc = &http.Client{Timeout: 0}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, unavailable()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, unavailable()
	}
	if resp.ContentLength > maxPackSize {
		return nil, display("This modpack is too large to install here.")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPackSize+1))
	if err != nil {
		return nil, unavailable()
	}
	if len(body) > maxPackSize {
		return nil, display("This modpack is too large to install here.")
	}
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, display("The modpack file is damaged.")
	}
	return zr, nil
}

// readOverride returns an override file's bytes, refusing ones that are
// larger than the archive says.
func readOverride(o override) ([]byte, error) {
	rc, err := o.file.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, int64(o.file.UncompressedSize64)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(b)) > o.file.UncompressedSize64 {
		return nil, errors.New("an override file is larger than the modpack says")
	}
	return b, nil
}
