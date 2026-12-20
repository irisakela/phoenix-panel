// Package eggcatalog is the egg browser: it lists the eggs published on
// https://eggs.pterodactyl.io and downloads one for import. The site is
// built from Pterodactyl's egg repositories on GitHub (game-eggs,
// application-eggs and generic-eggs), so the list is read from those:
// one GitHub API call per repository for the file tree, then each egg file
// from raw.githubusercontent.com for its name and description. The result
// is cached, so GitHub sees a handful of requests every few hours.
package eggcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/version"
)

// Defaults for Client. PHOENIX_EGG_CATALOG_API_URL and
// PHOENIX_EGG_CATALOG_RAW_URL replace the two GitHub URLs, for a mirror.
const (
	DefaultAPIURL = "https://api.github.com"
	DefaultRawURL = "https://raw.githubusercontent.com"
	DefaultOwner  = "pterodactyl"
	DefaultBranch = "main"
	SiteURL       = "https://eggs.pterodactyl.io"
)

// Source is one egg repository and the site category it is shown under.
type Source struct {
	Repo     string `json:"repo"`
	Category string `json:"category"`
}

// Sources are the repositories eggs.pterodactyl.io lists.
var Sources = []Source{
	{Repo: "game-eggs", Category: "games"},
	{Repo: "application-eggs", Category: "applications"},
	{Repo: "generic-eggs", Category: "generic"},
}

// Entry is one egg in the catalog.
type Entry struct {
	// ID is "<repo>/<path>", which Fetch takes back.
	ID          string   `json:"id"`
	Repo        string   `json:"repo"`
	Path        string   `json:"path"`
	Category    string   `json:"category"`
	Group       string   `json:"group"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Author      string   `json:"author"`
	Images      []string `json:"images"`
	Features    []string `json:"features"`
	Variables   int      `json:"variables"`
	SiteURL     string   `json:"site_url"`
	SourceURL   string   `json:"source_url"`
}

// Catalog is the list Client.List returns.
type Catalog struct {
	Eggs      []Entry   `json:"eggs"`
	FetchedAt time.Time `json:"fetched_at"`
	// Failed names the repositories that could not be read this time.
	Failed []string `json:"failed"`
}

// Client reads and caches the catalog.
type Client struct {
	APIURL, RawURL, Owner, Branch string
	Sources                       []Source
	HTTP                          *http.Client
	// TTL is how long a list is kept; 0 means 6 hours.
	TTL time.Duration
	// Workers is how many egg files are downloaded at once; 0 means 12.
	Workers int

	mu      sync.Mutex
	cat     *Catalog
	loading chan struct{}
	lastErr error
	errAt   time.Time
}

// maxEggSize caps one egg file; the largest real ones are well under 100 KB.
const maxEggSize = 2 << 20

var eggFile = regexp.MustCompile(`(^|/)egg-[^/]+\.json$`)

func (c *Client) or(v, def string) string {
	if v = strings.TrimRight(strings.TrimSpace(v), "/"); v != "" {
		return v
	}
	return def
}

func (c *Client) apiURL() string {
	return c.or(c.APIURL, c.or(os.Getenv("PHOENIX_EGG_CATALOG_API_URL"), DefaultAPIURL))
}

func (c *Client) rawURL() string {
	return c.or(c.RawURL, c.or(os.Getenv("PHOENIX_EGG_CATALOG_RAW_URL"), DefaultRawURL))
}

func (c *Client) sources() []Source {
	if len(c.Sources) > 0 {
		return c.Sources
	}
	return Sources
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// List returns the catalog, reading it again when it is older than the TTL
// or refresh is set. A failed refresh keeps serving the previous list.
func (c *Client) List(ctx context.Context, refresh bool) (*Catalog, error) {
	ttl := c.TTL
	if ttl <= 0 {
		ttl = 6 * time.Hour
	}
	for {
		c.mu.Lock()
		if c.cat != nil && !refresh && time.Since(c.cat.FetchedAt) < ttl {
			cat := c.cat
			c.mu.Unlock()
			return cat, nil
		}
		// Do not hammer GitHub after a failure.
		if c.cat == nil && c.lastErr != nil && time.Since(c.errAt) < time.Minute && !refresh {
			err := c.lastErr
			c.mu.Unlock()
			return nil, err
		}
		if wait := c.loading; wait != nil {
			c.mu.Unlock()
			select {
			case <-wait:
				refresh = false
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		c.loading = done
		prev := c.cat
		c.mu.Unlock()

		// The load outlives a cancelled request so the next one finds it done.
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		cat, err := c.load(lctx)
		cancel()

		c.mu.Lock()
		c.loading = nil
		close(done)
		if err != nil {
			c.lastErr, c.errAt = err, time.Now()
			c.mu.Unlock()
			if prev != nil {
				return prev, nil
			}
			return nil, err
		}
		c.cat, c.lastErr = cat, nil
		c.mu.Unlock()
		return cat, nil
	}
}

// unavailable is the error shown when GitHub cannot be read.
func unavailable(err error) error {
	return api.NewError(http.StatusBadGateway, "EggCatalogUnavailable",
		"The egg catalog could not be loaded from GitHub ("+err.Error()+"). Check that the panel can reach api.github.com and raw.githubusercontent.com, or upload an egg file instead.")
}

func (c *Client) load(ctx context.Context) (*Catalog, error) {
	type job struct {
		src  Source
		path string
	}
	var jobs []job
	cat := &Catalog{Eggs: []Entry{}, Failed: []string{}}
	var firstErr error
	for _, src := range c.sources() {
		paths, err := c.tree(ctx, src.Repo)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			cat.Failed = append(cat.Failed, src.Repo)
			continue
		}
		for _, p := range paths {
			jobs = append(jobs, job{src, p})
		}
	}
	if len(jobs) == 0 {
		if firstErr == nil {
			firstErr = errors.New("no eggs found")
		}
		return nil, unavailable(firstErr)
	}

	workers := c.Workers
	if workers <= 0 {
		workers = 12
	}
	entries := make([]*Entry, len(jobs))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(workers, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				raw, err := c.raw(ctx, jobs[i].src.Repo, jobs[i].path)
				if err != nil {
					continue
				}
				if e, err := c.entry(jobs[i].src, jobs[i].path, raw); err == nil {
					entries[i] = e
				}
			}
		}()
	}
	for i := range jobs {
		next <- i
	}
	close(next)
	wg.Wait()

	for _, e := range entries {
		if e != nil {
			cat.Eggs = append(cat.Eggs, *e)
		}
	}
	if len(cat.Eggs) == 0 {
		return nil, unavailable(errors.New("no egg file could be downloaded"))
	}
	slices.SortFunc(cat.Eggs, func(a, b Entry) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	cat.FetchedAt = time.Now()
	return cat, nil
}

func (c *Client) get(ctx context.Context, url string, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "sylphiras/phoenix-panel/"+version.Version+" (egg catalog)")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	res, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests {
			return nil, fmt.Errorf("GitHub rate limit reached, try again later (HTTP %d)", res.StatusCode)
		}
		return nil, fmt.Errorf("HTTP %d from %s", res.StatusCode, req.URL.Host)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxEggSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxEggSize {
		return nil, errors.New("file too large")
	}
	return body, nil
}

// tree lists a repository's egg files.
func (c *Client) tree(ctx context.Context, repo string) ([]string, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/git/trees/%s?recursive=1",
		c.apiURL(), c.or(c.Owner, DefaultOwner), repo, c.or(c.Branch, DefaultBranch))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "sylphiras/phoenix-panel/"+version.Version+" (egg catalog)")
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests {
			return nil, fmt.Errorf("GitHub rate limit reached, try again later (HTTP %d)", res.StatusCode)
		}
		return nil, fmt.Errorf("HTTP %d from %s", res.StatusCode, req.URL.Host)
	}
	var body struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"tree"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&body); err != nil {
		return nil, err
	}
	var out []string
	for _, t := range body.Tree {
		if t.Type == "blob" && eggFile.MatchString(t.Path) {
			out = append(out, t.Path)
		}
	}
	return out, nil
}

func (c *Client) raw(ctx context.Context, repo, path string) ([]byte, error) {
	return c.get(ctx, fmt.Sprintf("%s/%s/%s/%s/%s", c.rawURL(), c.or(c.Owner, DefaultOwner), repo, c.or(c.Branch, DefaultBranch), escapePath(path)), "")
}

// entry reads the fields the browser shows from an egg file.
func (c *Client) entry(src Source, path string, raw []byte) (*Entry, error) {
	var f struct {
		Meta struct {
			Version string `json:"version"`
		} `json:"meta"`
		Name         string            `json:"name"`
		Description  string            `json:"description"`
		Author       string            `json:"author"`
		Features     []string          `json:"features"`
		DockerImages json.RawMessage   `json:"docker_images"`
		Images       []string          `json:"images"`
		Image        string            `json:"image"`
		Variables    []json.RawMessage `json:"variables"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	if f.Meta.Version != "PTDL_v1" && f.Meta.Version != "PTDL_v2" || strings.TrimSpace(f.Name) == "" {
		return nil, errors.New("not an egg")
	}
	images := imageNames(f.DockerImages)
	if len(images) == 0 {
		images = f.Images
		if len(images) == 0 && f.Image != "" {
			images = []string{f.Image}
		}
	}
	if images == nil {
		images = []string{}
	}
	features := f.Features
	if features == nil {
		features = []string{}
	}
	owner, branch := c.or(c.Owner, DefaultOwner), c.or(c.Branch, DefaultBranch)
	group, _, _ := strings.Cut(path, "/")
	return &Entry{
		ID:          src.Repo + "/" + path,
		Repo:        src.Repo,
		Path:        path,
		Category:    src.Category,
		Group:       group,
		Name:        strings.TrimSpace(f.Name),
		Description: strings.TrimSpace(f.Description),
		Author:      f.Author,
		Images:      images,
		Features:    features,
		Variables:   len(f.Variables),
		SiteURL:     SiteURL + "/egg/" + src.Category + "-" + Slug(f.Name),
		SourceURL:   fmt.Sprintf("https://github.com/%s/%s/blob/%s/%s", owner, src.Repo, branch, escapePath(path)),
	}, nil
}

// imageNames returns the display names of a PTDL_v2 docker_images object
// in file order.
func imageNames(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return out
		}
		var v any
		if dec.Decode(&v) != nil {
			return out
		}
		if s, ok := k.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// escapePath escapes each segment of a repository path ("c#/egg.json").
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slug is how eggs.pterodactyl.io names an egg's page ("Big Brother Bot"
// is /egg/applications-big-brother-bot).
func Slug(name string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// Fetch downloads the egg file with the given catalog ID. Only files that
// are in the catalog can be fetched.
func (c *Client) Fetch(ctx context.Context, id string) ([]byte, *Entry, error) {
	cat, err := c.List(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(cat.Eggs, func(e Entry) bool { return e.ID == id })
	if i < 0 {
		return nil, nil, api.NewError(http.StatusNotFound, "NotFoundHttpException", "That egg is not in the catalog. Refresh the list and try again.")
	}
	e := cat.Eggs[i]
	raw, err := c.raw(ctx, e.Repo, e.Path)
	if err != nil {
		return nil, nil, unavailable(err)
	}
	return raw, &e, nil
}
