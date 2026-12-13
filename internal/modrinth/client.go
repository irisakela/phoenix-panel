// Package modrinth is the one-click mod, plugin and modpack browser. It
// searches Modrinth (https://modrinth.com, the only source it uses), works
// out what a server needs (the project, its required dependencies, or a
// modpack's server files) and has Wings download those files into the
// server, optionally after a backup. Client-only content is never
// installed: projects, dependencies and modpack files that do not run on
// a server are left out and listed as skipped. Installs are recorded in
// phoenix_mod_installs.
package modrinth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/version"
)

// DefaultAPIURL is Modrinth's public API.
const DefaultAPIURL = "https://api.modrinth.com/v2"

// Client reads the Modrinth API and caches answers for a while.
type Client struct {
	// BaseURL returns the API's base URL; empty means DefaultAPIURL.
	BaseURL func(ctx context.Context) string
	HTTP    *http.Client
	// PackHTTP downloads modpack files; nil uses a client without a
	// timeout (the request's context still applies).
	PackHTTP *http.Client
	TTL      time.Duration
	// TestHosts, when set, replaces the https download host checks (for
	// tests with a local fake).
	TestHosts []string

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	at   time.Time
	body []byte
}

func (c *Client) base(ctx context.Context) string {
	b := ""
	if c.BaseURL != nil {
		b = strings.TrimSpace(c.BaseURL(ctx))
	}
	if b == "" {
		b = DefaultAPIURL
	}
	return strings.TrimRight(b, "/")
}

func (c *Client) ttl() time.Duration {
	if c.TTL > 0 {
		return c.TTL
	}
	return 10 * time.Minute
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// userAgent follows Modrinth's rule that every client names itself.
func userAgent() string {
	return "sylphiras/phoenix-panel/" + version.Version + " (mod browser)"
}

func unavailable() error {
	return api.NewError(http.StatusBadGateway, "DisplayException", "Modrinth could not be reached. Please try again in a moment.")
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	u := c.base(ctx) + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	c.mu.Lock()
	if e, ok := c.cache[u]; ok && time.Since(e.at) < c.ttl() {
		c.mu.Unlock()
		return json.Unmarshal(e.body, out)
	}
	c.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent())
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return unavailable()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return api.ErrNotFound
	case resp.StatusCode == http.StatusBadRequest:
		return api.Display("DisplayException", "Modrinth did not accept that search.")
	case err != nil || resp.StatusCode != http.StatusOK:
		return unavailable()
	}
	if err := json.Unmarshal(body, out); err != nil {
		return unavailable()
	}
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[string]cached{}
	}
	// Keep the cache small: drop expired entries when it grows.
	if len(c.cache) > 500 {
		for k, e := range c.cache {
			if time.Since(e.at) >= c.ttl() {
				delete(c.cache, k)
			}
		}
	}
	c.cache[u] = cached{at: time.Now(), body: body}
	c.mu.Unlock()
	return nil
}

// Project is the part of a Modrinth project the panel uses.
type Project struct {
	ID          string   `json:"id"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	ProjectType string   `json:"project_type"`
	Categories  []string `json:"categories"`
	Loaders     []string `json:"loaders"`
	ClientSide  string   `json:"client_side"`
	ServerSide  string   `json:"server_side"`
	// Environment lists the environments of every version of the
	// project (Modrinth's newer replacement for client_side/server_side).
	Environment []string `json:"environment"`
	Downloads   int64    `json:"downloads"`
	IconURL     string   `json:"icon_url"`
}

// Hit is one search result.
type Hit struct {
	ProjectID         string   `json:"project_id"`
	Slug              string   `json:"slug"`
	Title             string   `json:"title"`
	Description       string   `json:"description"`
	Author            string   `json:"author"`
	ProjectType       string   `json:"project_type"`
	Categories        []string `json:"categories"`
	DisplayCategories []string `json:"display_categories"`
	Versions          []string `json:"versions"`
	Downloads         int64    `json:"downloads"`
	Follows           int64    `json:"follows"`
	IconURL           string   `json:"icon_url"`
	ClientSide        string   `json:"client_side"`
	ServerSide        string   `json:"server_side"`
	Environment       []string `json:"environment"`
	DateModified      string   `json:"date_modified"`
	LatestVersion     string   `json:"latest_version"`
}

// File is one downloadable file of a version.
type File struct {
	URL      string            `json:"url"`
	Filename string            `json:"filename"`
	Primary  bool              `json:"primary"`
	Size     int64             `json:"size"`
	Hashes   map[string]string `json:"hashes"`
	FileType *string           `json:"file_type"`
}

// Dependency is a version's link to another project or version.
type Dependency struct {
	VersionID      *string `json:"version_id"`
	ProjectID      *string `json:"project_id"`
	FileName       *string `json:"file_name"`
	DependencyType string  `json:"dependency_type"`
}

// Version is one release of a project.
type Version struct {
	ID            string       `json:"id"`
	ProjectID     string       `json:"project_id"`
	Name          string       `json:"name"`
	VersionNumber string       `json:"version_number"`
	VersionType   string       `json:"version_type"`
	GameVersions  []string     `json:"game_versions"`
	Loaders       []string     `json:"loaders"`
	Environment   string       `json:"environment"`
	Dependencies  []Dependency `json:"dependencies"`
	Files         []File       `json:"files"`
	DatePublished string       `json:"date_published"`
	Downloads     int64        `json:"downloads"`
	Status        string       `json:"status"`
}

// PrimaryFile is the version's main file: the one marked primary, or the
// first one.
func (v *Version) PrimaryFile() (File, bool) {
	for _, f := range v.Files {
		if f.Primary {
			return f, true
		}
	}
	if len(v.Files) > 0 {
		return v.Files[0], true
	}
	return File{}, false
}

// GameVersion is an entry of Modrinth's Minecraft version list.
type GameVersion struct {
	Version     string `json:"version"`
	VersionType string `json:"version_type"`
	Date        string `json:"date"`
	Major       bool   `json:"major"`
}

// SearchQuery is a search for server content.
type SearchQuery struct {
	Query string
	// Kind picks the project type and loaders; see Kinds.
	Kind        Kind
	GameVersion string
	// Index is relevance, downloads, follows, newest or updated.
	Index  string
	Offset int
	Limit  int
}

// SearchResult is a page of search hits.
type SearchResult struct {
	Hits      []Hit `json:"hits"`
	Offset    int   `json:"offset"`
	Limit     int   `json:"limit"`
	TotalHits int   `json:"total_hits"`
	// Hidden counts hits on this page left out as client-only.
	Hidden int `json:"hidden"`
}

func jsonParam(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

var indexes = map[string]bool{"relevance": true, "downloads": true, "follows": true, "newest": true, "updated": true}

// Search looks for projects of a kind that run on a server.
func (c *Client) Search(ctx context.Context, q SearchQuery) (*SearchResult, error) {
	facets := [][]string{{"project_type:" + q.Kind.ProjectType}}
	var loaders []string
	for _, l := range q.Kind.Loaders {
		loaders = append(loaders, "categories:"+l)
	}
	facets = append(facets, loaders)
	if q.GameVersion != "" {
		facets = append(facets, []string{"versions:" + q.GameVersion})
	}
	// Leave out what Modrinth marks as not running on servers. The
	// environment check below catches what this older facet misses.
	facets = append(facets, []string{"server_side!=unsupported"})
	params := url.Values{"facets": {jsonParam(facets)}}
	if s := strings.TrimSpace(q.Query); s != "" {
		params.Set("query", s)
	}
	if indexes[q.Index] {
		params.Set("index", q.Index)
	}
	limit := q.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	params.Set("limit", fmt.Sprint(limit))
	if q.Offset > 0 {
		params.Set("offset", fmt.Sprint(q.Offset))
	}
	var out SearchResult
	if err := c.get(ctx, "/search", params, &out); err != nil {
		return nil, err
	}
	hits := make([]Hit, 0, len(out.Hits))
	for _, h := range out.Hits {
		if !RunsOnServer(h.ServerSide, h.Environment) {
			out.Hidden++
			continue
		}
		hits = append(hits, h)
	}
	out.Hits = hits
	return &out, nil
}

// Project returns one project by id or slug.
func (c *Client) Project(ctx context.Context, id string) (*Project, error) {
	if !validID(id) {
		return nil, api.ErrNotFound
	}
	var p Project
	if err := c.get(ctx, "/project/"+url.PathEscape(id), nil, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Versions lists a project's versions for loaders and a game version,
// newest first. Empty filters are left out.
func (c *Client) Versions(ctx context.Context, projectID string, loaders []string, gameVersion string) ([]Version, error) {
	if !validID(projectID) {
		return nil, api.ErrNotFound
	}
	params := url.Values{"include_changelog": {"false"}}
	if len(loaders) > 0 {
		params.Set("loaders", jsonParam(loaders))
	}
	if gameVersion != "" {
		params.Set("game_versions", jsonParam([]string{gameVersion}))
	}
	var out []Version
	if err := c.get(ctx, "/project/"+url.PathEscape(projectID)+"/version", params, &out); err != nil {
		return nil, err
	}
	listed := out[:0]
	for _, v := range out {
		if v.Status == "" || v.Status == "listed" || v.Status == "archived" {
			listed = append(listed, v)
		}
	}
	return listed, nil
}

// Version returns one version by id.
func (c *Client) Version(ctx context.Context, id string) (*Version, error) {
	if !validID(id) {
		return nil, api.ErrNotFound
	}
	var v Version
	if err := c.get(ctx, "/version/"+url.PathEscape(id), nil, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// GameVersions lists Minecraft versions, newest first.
func (c *Client) GameVersions(ctx context.Context) ([]GameVersion, error) {
	var out []GameVersion
	if err := c.get(ctx, "/tag/game_version", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// validID accepts Modrinth ids and slugs, which never hold a slash.
func validID(id string) bool {
	if id == "" || len(id) > 100 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return id != "." && id != ".."
}

// errNoVersion says a project has nothing for the server.
var errNoVersion = errors.New("no matching version")

// BestVersion picks the newest release (or, without releases, the newest
// version) of a project for the kind's loaders and the game version.
func (c *Client) BestVersion(ctx context.Context, projectID string, kind Kind, gameVersion string) (*Version, error) {
	list, err := c.Versions(ctx, projectID, kind.Loaders, gameVersion)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].VersionType == "release" {
			return &list[i], nil
		}
	}
	if len(list) > 0 {
		return &list[0], nil
	}
	return nil, errNoVersion
}
