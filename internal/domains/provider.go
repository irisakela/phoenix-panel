package domains

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Record is a DNS record as Phoenix shows and edits it. Name is the full
// name ("play.example.com"). For SRV records Content is the target host and
// Priority, Weight and Port are set; for MX records Priority is set.
type Record struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  bool   `json:"proxied"`
	Priority *int   `json:"priority"`
	Weight   *int   `json:"weight,omitempty"`
	Port     *int   `json:"port,omitempty"`
}

// Provider manages the records of one DNS zone.
type Provider interface {
	// Zone looks up the provider's ID for a domain and checks that the
	// credentials can edit it.
	Zone(ctx context.Context, domain string) (string, error)
	List(ctx context.Context, zoneID string) ([]Record, error)
	Create(ctx context.Context, zoneID string, rec Record) (Record, error)
	Update(ctx context.Context, zoneID string, rec Record) (Record, error)
	Delete(ctx context.Context, zoneID, recordID string) error
}

// ErrRecordNotFound is returned when the provider no longer has a record.
var ErrRecordNotFound = errors.New("the DNS record does not exist")

// Providers lists the supported DNS providers.
var Providers = []ProviderInfo{
	{ID: "cloudflare", Name: "Cloudflare", CredentialHint: "An API token with Zone:Read and DNS:Edit permission for this zone."},
}

// ProviderInfo describes a provider for the admin pages.
type ProviderInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	CredentialHint string `json:"credential_hint"`
}

// RecordTypes are the record types the record editor allows.
var RecordTypes = []string{"A", "AAAA", "CNAME", "TXT", "SRV", "MX"}

// NewProvider returns the provider with the given ID. baseURL overrides
// the provider's API address (tests); "" uses the real one.
func NewProvider(id, credential, baseURL string, client *http.Client) (Provider, error) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	switch id {
	case "cloudflare":
		if baseURL == "" {
			// The environment can point Phoenix at a proxy or a test API.
			baseURL = cmp.Or(os.Getenv("PHOENIX_CLOUDFLARE_API_URL"), "https://api.cloudflare.com/client/v4")
		}
		return &Cloudflare{Token: credential, BaseURL: strings.TrimRight(baseURL, "/"), Client: client}, nil
	}
	return nil, fmt.Errorf("unknown DNS provider %q", id)
}

// Cloudflare manages records with the Cloudflare API v4 and an API token.
type Cloudflare struct {
	Token   string
	BaseURL string
	Client  *http.Client
}

type cfEnvelope struct {
	Success bool            `json:"success"`
	Errors  []cfMessage     `json:"errors"`
	Result  json.RawMessage `json:"result"`
	Info    *struct {
		Page       int `json:"page"`
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

type cfMessage struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cfRecord struct {
	ID       string  `json:"id,omitempty"`
	Type     string  `json:"type"`
	Name     string  `json:"name"`
	Content  string  `json:"content,omitempty"`
	TTL      int     `json:"ttl"`
	Proxied  *bool   `json:"proxied,omitempty"`
	Priority *int    `json:"priority,omitempty"`
	Data     *cfData `json:"data,omitempty"`
}

type cfData struct {
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
	Port     int    `json:"port"`
	Target   string `json:"target"`
}

func (c *Cloudflare) do(ctx context.Context, method, path string, body any, out any) (*cfEnvelope, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cloudflare could not be reached: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var env cfEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("Cloudflare answered with HTTP %d", res.StatusCode)
	}
	if res.StatusCode == http.StatusNotFound || hasCode(env.Errors, 81044) {
		return nil, ErrRecordNotFound
	}
	if !env.Success || res.StatusCode >= 300 {
		msgs := []string{}
		for _, e := range env.Errors {
			msgs = append(msgs, e.Message)
		}
		if len(msgs) == 0 {
			msgs = append(msgs, "HTTP "+strconv.Itoa(res.StatusCode))
		}
		return nil, fmt.Errorf("Cloudflare refused the request: %s", strings.Join(msgs, "; "))
	}
	if out != nil {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return nil, err
		}
	}
	return &env, nil
}

func hasCode(list []cfMessage, code int) bool {
	for _, m := range list {
		if m.Code == code {
			return true
		}
	}
	return false
}

// Zone finds the zone ID of a domain.
func (c *Cloudflare) Zone(ctx context.Context, domain string) (string, error) {
	var zones []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(domain), nil, &zones); err != nil {
		if errors.Is(err, ErrRecordNotFound) {
			return "", fmt.Errorf("Cloudflare has no zone named %s for this token", domain)
		}
		return "", err
	}
	for _, z := range zones {
		if !strings.EqualFold(z.Name, domain) {
			continue
		}
		// Anyone can add any domain to their Cloudflare account; it only
		// becomes active once its nameservers point at Cloudflare, which
		// takes control of the domain. A pending zone proves nothing, and
		// its records are not served anyway.
		if z.Status != "active" {
			return "", fmt.Errorf("%s is not active on Cloudflare yet (status %q). Point the domain's nameservers at Cloudflare, wait until Cloudflare shows it as active, and try again", domain, z.Status)
		}
		return z.ID, nil
	}
	return "", fmt.Errorf("Cloudflare has no zone named %s for this token", domain)
}

func (c *Cloudflare) records(zoneID string) string {
	return "/zones/" + url.PathEscape(zoneID) + "/dns_records"
}

// List returns every record of the zone.
func (c *Cloudflare) List(ctx context.Context, zoneID string) ([]Record, error) {
	out := []Record{}
	for page := 1; page <= 50; page++ {
		var recs []cfRecord
		env, err := c.do(ctx, http.MethodGet, c.records(zoneID)+"?per_page=500&page="+strconv.Itoa(page), nil, &recs)
		if err != nil {
			return nil, err
		}
		for _, r := range recs {
			out = append(out, fromCF(r))
		}
		if env.Info == nil || page >= env.Info.TotalPages {
			break
		}
	}
	return out, nil
}

func fromCF(r cfRecord) Record {
	rec := Record{ID: r.ID, Type: r.Type, Name: r.Name, Content: r.Content, TTL: r.TTL, Priority: r.Priority}
	if r.Proxied != nil {
		rec.Proxied = *r.Proxied
	}
	if r.Type == "SRV" && r.Data != nil {
		p, w, port := r.Data.Priority, r.Data.Weight, r.Data.Port
		rec.Priority, rec.Weight, rec.Port, rec.Content = &p, &w, &port, r.Data.Target
	}
	return rec
}

func toCF(r Record) cfRecord {
	out := cfRecord{Type: r.Type, Name: r.Name, Content: r.Content, TTL: r.TTL}
	if out.TTL <= 0 {
		out.TTL = 1 // automatic
	}
	switch r.Type {
	case "A", "AAAA", "CNAME":
		p := r.Proxied
		out.Proxied = &p
	case "MX":
		out.Priority = r.Priority
	case "SRV":
		d := &cfData{Target: r.Content}
		if r.Priority != nil {
			d.Priority = *r.Priority
		}
		if r.Weight != nil {
			d.Weight = *r.Weight
		}
		if r.Port != nil {
			d.Port = *r.Port
		}
		out.Content, out.Data = "", d
	}
	return out
}

// Create adds a record.
func (c *Cloudflare) Create(ctx context.Context, zoneID string, rec Record) (Record, error) {
	var out cfRecord
	if _, err := c.do(ctx, http.MethodPost, c.records(zoneID), toCF(rec), &out); err != nil {
		return Record{}, err
	}
	return fromCF(out), nil
}

// Update replaces a record.
func (c *Cloudflare) Update(ctx context.Context, zoneID string, rec Record) (Record, error) {
	var out cfRecord
	if _, err := c.do(ctx, http.MethodPut, c.records(zoneID)+"/"+url.PathEscape(rec.ID), toCF(rec), &out); err != nil {
		return Record{}, err
	}
	return fromCF(out), nil
}

// Delete removes a record. A record that is already gone is not an error.
func (c *Cloudflare) Delete(ctx context.Context, zoneID, recordID string) error {
	_, err := c.do(ctx, http.MethodDelete, c.records(zoneID)+"/"+url.PathEscape(recordID), nil, nil)
	if errors.Is(err, ErrRecordNotFound) {
		return nil
	}
	return err
}
