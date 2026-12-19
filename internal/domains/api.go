package domains

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/privacy"
)

// ZoneView is a domain as the API shows it; the API token is never sent
// back.
type ZoneView struct {
	ID           uint32     `json:"id"`
	Domain       string     `json:"domain"`
	Provider     string     `json:"provider"`
	Owner        *uint32    `json:"owner_id"`
	OwnerName    *string    `json:"owner_name,omitempty"`
	AllowServers bool       `json:"allow_servers"`
	Verified     bool       `json:"verified"`
	VerifiedAt   *time.Time `json:"verified_at"`
	// VerifyRecord is the TXT record that proves a manual domain is the
	// user's, until it is verified.
	VerifyRecord *Record    `json:"verify_record"`
	DomainsCount int        `json:"domains_count"`
	CreatedAt    *time.Time `json:"created_at"`
}

// DomainView is a server domain as the API shows it.
type DomainView struct {
	ID               uint32     `json:"id"`
	Name             string     `json:"name"`
	Subdomain        string     `json:"subdomain"`
	ZoneID           uint32     `json:"zone_id"`
	Zone             string     `json:"zone"`
	Manual           bool       `json:"manual"`
	Kind             string     `json:"kind"`
	HTTPS            bool       `json:"https"`
	AllocationID     *uint32    `json:"allocation_id"`
	Address          string     `json:"address"`
	Port             uint32     `json:"port"`
	RecordType       *string    `json:"record_type"`
	Target           *string    `json:"target"`
	SRVService       *string    `json:"srv_service"`
	Status           string     `json:"status"`
	LastError        *string    `json:"last_error"`
	SyncedAt         *time.Time `json:"synced_at"`
	CreatedAt        *time.Time `json:"created_at"`
	ServerID         uint32     `json:"server_id"`
	ServerName       *string    `json:"server_name,omitempty"`
	ServerIdentifier *string    `json:"server_identifier,omitempty"`
	// Records are the DNS records the domain needs. For a manual domain
	// its owner adds them at their DNS provider.
	Records []Record `json:"records"`
}

type domainRow struct {
	Domain
	ZoneDomain       string  `db:"zone_domain"`
	ZoneProvider     string  `db:"zone_provider"`
	ServerName       *string `db:"server_name"`
	ServerIdentifier *string `db:"server_identifier"`
}

const domainSelect = `SELECT d.*, z.domain AS zone_domain, z.provider AS zone_provider, s.name AS server_name, s.uuidShort AS server_identifier
	FROM phoenix_server_domains d JOIN phoenix_dns_zones z ON z.id = d.zone_id LEFT JOIN servers s ON s.id = d.server_id`

func (s *Service) domainViews(ctx context.Context, where string, args ...any) ([]DomainView, error) {
	var rows []domainRow
	if err := s.DB.SelectContext(ctx, &rows, domainSelect+" "+where+" ORDER BY d.id", args...); err != nil {
		return nil, err
	}
	out := make([]DomainView, 0, len(rows))
	for i := range rows {
		d := &rows[i]
		z := &Zone{ID: d.ZoneID, Domain: d.ZoneDomain, Provider: d.ZoneProvider}
		v := DomainView{ID: d.ID, Name: d.FQDN(z), Subdomain: d.Subdomain, ZoneID: d.ZoneID, Zone: d.ZoneDomain, Manual: z.Manual(),
			Kind: d.Kind, HTTPS: d.HTTPS, AllocationID: d.AllocationID, RecordType: d.RecordType, Target: d.RecordTarget,
			SRVService: d.SRVService, Status: d.State, LastError: d.LastError, SyncedAt: d.SyncedAt, CreatedAt: d.CreatedAt,
			ServerID: d.ServerID, ServerName: d.ServerName, ServerIdentifier: d.ServerIdentifier, Records: []Record{}}
		t, err := s.Desired(ctx, &d.Domain, z)
		if err != nil {
			v.Status = StateError
			if v.LastError == nil {
				v.LastError = ptr(err.Error())
			}
		} else {
			v.Address, v.Port, v.Records = t.Address, t.Port, WantedRecords(&d.Domain, z, t)
			if v.Status == StateActive && !UpToDate(&d.Domain, t) {
				v.Status = StatePending
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Service) zoneViews(ctx context.Context, where string, args ...any) ([]ZoneView, error) {
	var rows []struct {
		Zone
		Count     int     `db:"domains_count"`
		OwnerName *string `db:"owner_name"`
	}
	if err := s.DB.SelectContext(ctx, &rows, `SELECT z.*, u.username AS owner_name,
		(SELECT COUNT(*) FROM phoenix_server_domains d WHERE d.zone_id = z.id) AS domains_count
		FROM phoenix_dns_zones z LEFT JOIN users u ON u.id = z.user_id `+where+` ORDER BY z.domain`, args...); err != nil {
		return nil, err
	}
	out := make([]ZoneView, 0, len(rows))
	for _, z := range rows {
		v := ZoneView{ID: z.ID, Domain: z.Domain, Provider: z.Provider, Owner: z.UserID, OwnerName: z.OwnerName,
			AllowServers: z.AllowServers, Verified: z.VerifiedAt != nil, VerifiedAt: z.VerifiedAt, DomainsCount: z.Count, CreatedAt: z.CreatedAt}
		if z.VerifiedAt == nil {
			v.VerifyRecord = &Record{Type: "TXT", Name: VerifyLabel + "." + z.Domain, Content: z.VerifyToken, TTL: 1}
		}
		out = append(out, v)
	}
	return out, nil
}

func fieldError(field, detail string) error {
	return api.MergeValidation(nil, []api.ErrorObject{{Code: "ValidationException", Status: "422", Detail: detail,
		Meta: api.ValidationMeta{SourceField: field, Rule: "invalid"}}})
}

func displayError(err error) error {
	var e *api.Error
	if errors.As(err, &e) {
		return err
	}
	return api.Display("DisplayException", err.Error())
}

func paramID(r *http.Request, name string) (uint32, error) {
	id, err := strconv.ParseUint(chi.URLParam(r, name), 10, 32)
	if err != nil {
		return 0, api.ErrNotFound
	}
	return uint32(id), nil
}

func writeData(w http.ResponseWriter, v any) {
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": v})
}

func (s *Service) panelHost() string {
	if u, err := url.Parse(s.AppURL); err == nil {
		return strings.ToLower(u.Hostname())
	}
	return ""
}

// settingsView is what the pages need to know about the panel's setup.
func (s *Service) settingsView(ctx context.Context) map[string]any {
	panel := ""
	if t, err := s.PanelTarget(ctx); err == nil {
		panel = t.Value
	}
	return map[string]any{"enabled": s.Enabled(ctx), "user_domains": s.UserDomains(ctx), "https_available": s.HTTPS,
		"max_per_server": s.MaxPerServer(ctx), "max_per_user": s.MaxPerUser(ctx), "panel_target": panel,
		"panel_address": s.Settings.Get(ctx, KeyPanelAddress)}
}

// connect checks a Cloudflare token against a domain and returns the
// provider's zone ID and the encrypted token.
func (s *Service) connect(ctx context.Context, provider, domain, cred string) (*string, *string, error) {
	if provider == ProviderManual {
		return nil, nil, nil
	}
	if cred == "" {
		return nil, nil, fieldError("credential", "The API token is required.")
	}
	p, err := s.newProvider(provider, cred)
	if err != nil {
		return nil, nil, err
	}
	zoneID, err := p.Zone(ctx, domain)
	if err != nil {
		return nil, nil, displayError(err)
	}
	enc, err := s.Enc.EncryptString(cred)
	if err != nil {
		return nil, nil, err
	}
	return &zoneID, &enc, nil
}

// addZone adds a domain for a user (userID set) or the panel.
func (s *Service) addZone(r *http.Request, userID *uint32) (*Zone, error) {
	ctx := r.Context()
	in, err := api.ReadInput(r)
	if err != nil {
		return nil, err
	}
	providers := []string{ProviderCloudflare}
	if userID != nil {
		providers = append(providers, ProviderManual)
	}
	if err := (&api.Validator{DB: s.DB}).Validate(ctx, in, api.Rules{
		{Field: "domain", Rules: "required|string|max:255"},
		{Field: "provider", Rules: "required|string|in:" + strings.Join(providers, ",")},
		{Field: "credential", Rules: "sometimes|nullable|string|max:500"},
		{Field: "allow_servers", Rules: "sometimes|boolean"},
	}); err != nil {
		return nil, err
	}
	domain := NormalizeDomain(in.String("domain"))
	if !ValidDomain(domain) {
		return nil, fieldError("domain", "Enter a domain name such as example.com.")
	}
	if ph := s.panelHost(); ph != "" && (domain == ph || strings.HasSuffix(ph, "."+domain)) && userID != nil {
		return nil, fieldError("domain", "This domain is used by the panel itself.")
	}
	var existing Zone
	err = s.DB.GetContext(ctx, &existing, "SELECT * FROM phoenix_dns_zones WHERE domain = ?", domain)
	switch {
	case err == nil && existing.VerifiedAt == nil && existing.UserID != nil && (userID == nil || *existing.UserID != *userID):
		// An unverified claim does not block the real owner.
		if err := s.RemoveZone(ctx, &existing); err != nil {
			return nil, err
		}
	case err == nil:
		return nil, fieldError("domain", "This domain is already connected to the panel.")
	case !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}
	if userID != nil {
		var n int64
		if err := s.DB.GetContext(ctx, &n, "SELECT COUNT(*) FROM phoenix_dns_zones WHERE user_id = ?", *userID); err != nil {
			return nil, err
		}
		if n >= s.MaxPerUser(ctx) {
			return nil, api.Display("DisplayException", "You already have the most domains you can connect ("+strconv.FormatInt(s.MaxPerUser(ctx), 10)+").")
		}
	}
	provider := in.String("provider")
	zoneID, enc, err := s.connect(ctx, provider, domain, strings.TrimSpace(in.String("credential")))
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var verified *time.Time
	if provider != ProviderManual {
		verified = &now // the token can edit the zone, so the domain is theirs
	}
	allow := userID == nil
	if userID == nil && in.Has("allow_servers") {
		allow = in.Bool("allow_servers")
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO phoenix_dns_zones (user_id, domain, provider, provider_zone_id, credential, allow_servers, verify_token, verified_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, userID, domain, provider, zoneID, enc, allow, NewToken(), verified, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	z, err := s.Zone(ctx, uint32(id))
	if err == nil && z.Manual() {
		_ = s.Verify(ctx, z) // the TXT record may already be there
	}
	return z, err
}

// updateZone changes a domain's provider or token, and for panel domains
// whether server owners can use it.
func (s *Service) updateZone(r *http.Request, z *Zone, admin bool) error {
	ctx := r.Context()
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	providers := []string{ProviderCloudflare}
	if z.UserID != nil {
		providers = append(providers, ProviderManual)
	}
	if err := (&api.Validator{DB: s.DB}).Validate(ctx, in, api.Rules{
		{Field: "provider", Rules: "sometimes|required|string|in:" + strings.Join(providers, ",")},
		{Field: "credential", Rules: "sometimes|nullable|string|max:500"},
		{Field: "allow_servers", Rules: "sometimes|boolean"},
	}); err != nil {
		return err
	}
	if admin && z.UserID == nil && in.Has("allow_servers") {
		z.AllowServers = in.Bool("allow_servers")
	}
	provider := z.Provider
	if in.Has("provider") {
		provider = in.String("provider")
	}
	cred := strings.TrimSpace(in.String("credential"))
	switch {
	case provider == ProviderManual && z.Provider != ProviderManual:
		var n int
		if err := s.DB.GetContext(ctx, &n, "SELECT COUNT(*) FROM phoenix_server_domains WHERE zone_id = ?", z.ID); err != nil {
			return err
		}
		if n > 0 {
			return api.Display("DisplayException", "Remove this domain's server links before switching it to manual records.")
		}
		z.Provider, z.ProviderZoneID, z.Credential = provider, nil, nil
	case provider != ProviderManual && (cred != "" || z.Provider == ProviderManual):
		zoneID, enc, err := s.connect(ctx, provider, z.Domain, cred)
		if err != nil {
			return err
		}
		z.Provider, z.ProviderZoneID, z.Credential = provider, zoneID, enc
		if z.VerifiedAt == nil {
			z.VerifiedAt = ptr(s.now().UTC())
		}
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE phoenix_dns_zones SET provider = ?, provider_zone_id = ?, credential = ?, allow_servers = ?, verified_at = ?, updated_at = ? WHERE id = ?`,
		z.Provider, z.ProviderZoneID, z.Credential, z.AllowServers, z.VerifiedAt, s.now().UTC(), z.ID); err != nil {
		return err
	}
	// The records move to the new provider on the next sync.
	var links []Domain
	if err := s.DB.SelectContext(ctx, &links, "SELECT * FROM phoenix_server_domains WHERE zone_id = ?", z.ID); err == nil {
		for i := range links {
			links[i].RecordID, links[i].SRVRecordID = nil, nil
			_ = s.Sync(ctx, &links[i], z)
		}
	}
	return nil
}

// ---------------------------------------------------------------------
// DNS record editor, for Cloudflare domains: admins for every domain, users
// for their own.

// RecordView is a provider record with the server domain that manages it.
type RecordView struct {
	Record
	ManagedBy *DomainView `json:"managed_by"`
}

type zoneLoader func(r *http.Request) (*Zone, error)

func (s *Service) recordRoutes(r chi.Router, load zoneLoader) {
	w := func(f func(http.ResponseWriter, *http.Request, *Zone) error) http.HandlerFunc {
		return api.Wrap(s.Log, func(w http.ResponseWriter, r *http.Request) error {
			z, err := load(r)
			if err != nil {
				return err
			}
			if z.Manual() {
				return api.Display("DisplayException", "The records of "+z.Domain+" are managed at its DNS provider. Connect it with a Cloudflare token to edit them here.")
			}
			return f(w, r, z)
		})
	}
	r.Get("/records", w(s.listRecords))
	r.Post("/records", w(s.storeRecord))
	r.Put("/records/{record}", w(s.updateRecord))
	r.Delete("/records/{record}", w(s.deleteRecord))
}

func (s *Service) managed(ctx context.Context, zoneID uint32) (map[string]*DomainView, error) {
	views, err := s.domainViews(ctx, "WHERE d.zone_id = ?", zoneID)
	if err != nil {
		return nil, err
	}
	var rows []Domain
	if err := s.DB.SelectContext(ctx, &rows, "SELECT * FROM phoenix_server_domains WHERE zone_id = ?", zoneID); err != nil {
		return nil, err
	}
	byID := map[uint32]*DomainView{}
	for i := range views {
		byID[views[i].ID] = &views[i]
	}
	out := map[string]*DomainView{}
	for _, d := range rows {
		for _, id := range []*string{d.RecordID, d.SRVRecordID} {
			if id != nil {
				out[*id] = byID[d.ID]
			}
		}
	}
	return out, nil
}

func (s *Service) listRecords(w http.ResponseWriter, r *http.Request, z *Zone) error {
	ctx := r.Context()
	p, err := s.ProviderFor(z)
	if err != nil {
		return displayError(err)
	}
	recs, err := p.List(ctx, z.providerZone())
	if err != nil {
		return displayError(err)
	}
	managed, err := s.managed(ctx, z.ID)
	if err != nil {
		return err
	}
	out := make([]RecordView, 0, len(recs))
	for _, rec := range recs {
		out = append(out, RecordView{Record: rec, ManagedBy: managed[rec.ID]})
	}
	slices.SortStableFunc(out, func(a, b RecordView) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Type, b.Type)
	})
	writeData(w, map[string]any{"zone": map[string]any{"id": z.ID, "domain": z.Domain, "provider": z.Provider},
		"records": out, "record_types": RecordTypes})
	return nil
}

// readRecord validates a record from the record editor. Name may be "@",
// a name relative to the zone or the full name.
func readRecord(r *http.Request, z *Zone, v *api.Validator) (Record, error) {
	in, err := api.ReadInput(r)
	if err != nil {
		return Record{}, err
	}
	if err := v.Validate(r.Context(), in, api.Rules{
		{Field: "type", Rules: "required|string|in:" + strings.Join(RecordTypes, ",")},
		{Field: "name", Rules: "required|string|max:191"},
		{Field: "content", Rules: "required|string|max:2048"},
		{Field: "ttl", Rules: "sometimes|nullable|integer|between:1,86400"},
		{Field: "proxied", Rules: "sometimes|boolean"},
		{Field: "priority", Rules: "sometimes|nullable|integer|between:0,65535"},
		{Field: "weight", Rules: "sometimes|nullable|integer|between:0,65535"},
		{Field: "port", Rules: "sometimes|nullable|integer|between:0,65535"},
	}); err != nil {
		return Record{}, err
	}
	rec := Record{Type: in.String("type"), Content: strings.TrimSpace(in.String("content")), TTL: 1, Proxied: in.Bool("proxied")}
	if t := in.IntPtr("ttl"); t != nil {
		rec.TTL = int(*t)
		if rec.TTL != 1 && rec.TTL < 60 {
			return Record{}, fieldError("ttl", "The TTL must be 1 (automatic) or at least 60 seconds.")
		}
	}
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(in.String("name"))), ".")
	switch {
	case name == "@" || name == z.Domain:
		name = z.Domain
	case strings.HasSuffix(name, "."+z.Domain):
	default:
		name += "." + z.Domain
	}
	rel := strings.TrimSuffix(strings.TrimSuffix(name, z.Domain), ".")
	for _, l := range strings.Split(rel, ".") {
		if rel != "" && (l == "" || len(l) > 63 || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz0123456789-_*") != "") {
			return Record{}, fieldError("name", "The name is not a valid DNS name.")
		}
	}
	rec.Name = name
	intp := func(k string) *int {
		if p := in.IntPtr(k); p != nil {
			v := int(*p)
			return &v
		}
		return nil
	}
	switch rec.Type {
	case "A", "AAAA":
		ip, err := netip.ParseAddr(rec.Content)
		if err != nil || ip.Is4() != (rec.Type == "A") {
			want := "IPv6"
			if rec.Type == "A" {
				want = "IPv4"
			}
			return Record{}, fieldError("content", "The content must be an "+want+" address.")
		}
	case "CNAME":
		if !isHostname(rec.Content) {
			return Record{}, fieldError("content", "The target must be a host name.")
		}
	case "MX":
		if !isHostname(rec.Content) {
			return Record{}, fieldError("content", "The mail server must be a host name.")
		}
		if rec.Priority = intp("priority"); rec.Priority == nil {
			rec.Priority = ptr(10)
		}
	case "SRV":
		if !isHostname(rec.Content) {
			return Record{}, fieldError("content", "The target must be a host name.")
		}
		if !strings.HasPrefix(name, "_") {
			return Record{}, fieldError("name", "An SRV record's name starts with the service, such as _minecraft._tcp.")
		}
		rec.Priority, rec.Weight, rec.Port = intp("priority"), intp("weight"), intp("port")
		if rec.Port == nil {
			return Record{}, fieldError("port", "The port is required for SRV records.")
		}
		if rec.Priority == nil {
			rec.Priority = ptr(0)
		}
		if rec.Weight == nil {
			rec.Weight = ptr(5)
		}
	}
	if rec.Type != "A" && rec.Type != "AAAA" && rec.Type != "CNAME" {
		rec.Proxied = false
	}
	return rec, nil
}

func (s *Service) refuseManaged(ctx context.Context, z *Zone, recordID string) error {
	m, err := s.managed(ctx, z.ID)
	if err != nil {
		return err
	}
	if d := m[recordID]; d != nil {
		return api.Display("DisplayException", "This record belongs to the server domain "+d.Name+". Change or remove it on the server's Domains tab.")
	}
	return nil
}

func (s *Service) storeRecord(w http.ResponseWriter, r *http.Request, z *Zone) error {
	rec, err := readRecord(r, z, &api.Validator{DB: s.DB})
	if err != nil {
		return err
	}
	p, err := s.ProviderFor(z)
	if err != nil {
		return displayError(err)
	}
	out, err := p.Create(r.Context(), z.providerZone(), rec)
	if err != nil {
		return displayError(err)
	}
	writeData(w, out)
	return nil
}

func (s *Service) updateRecord(w http.ResponseWriter, r *http.Request, z *Zone) error {
	id := chi.URLParam(r, "record")
	if err := s.refuseManaged(r.Context(), z, id); err != nil {
		return err
	}
	rec, err := readRecord(r, z, &api.Validator{DB: s.DB})
	if err != nil {
		return err
	}
	rec.ID = id
	p, err := s.ProviderFor(z)
	if err != nil {
		return displayError(err)
	}
	out, err := p.Update(r.Context(), z.providerZone(), rec)
	if errors.Is(err, ErrRecordNotFound) {
		return api.ErrNotFound
	}
	if err != nil {
		return displayError(err)
	}
	writeData(w, out)
	return nil
}

func (s *Service) deleteRecord(w http.ResponseWriter, r *http.Request, z *Zone) error {
	id := chi.URLParam(r, "record")
	if err := s.refuseManaged(r.Context(), z, id); err != nil {
		return err
	}
	p, err := s.ProviderFor(z)
	if err != nil {
		return displayError(err)
	}
	if err := p.Delete(r.Context(), z.providerZone(), id); err != nil {
		return displayError(err)
	}
	api.NoContent(w)
	return nil
}

// ---------------------------------------------------------------------
// Admin API: /api/phoenix/admin/domains

// AdminRoutes registers the admin endpoints. The caller requires a root
// admin.
func (s *Service) AdminRoutes(r chi.Router) {
	w := func(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(s.Log, f) }
	load := func(r *http.Request) (*Zone, error) {
		id, err := paramID(r, "zone")
		if err != nil {
			return nil, err
		}
		z, err := s.Zone(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, api.ErrNotFound
		}
		return z, err
	}
	r.Get("/", w(s.adminOverview))
	r.Post("/zones", w(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.addZone(r, nil); err != nil {
			return err
		}
		return s.adminOverview(w, r)
	}))
	r.Route("/zones/{zone}", func(r chi.Router) {
		r.Patch("/", w(func(w http.ResponseWriter, r *http.Request) error {
			z, err := load(r)
			if err != nil {
				return err
			}
			if err := s.updateZone(r, z, true); err != nil {
				return err
			}
			api.NoContent(w)
			return nil
		}))
		r.Delete("/", w(func(w http.ResponseWriter, r *http.Request) error {
			z, err := load(r)
			if err != nil {
				return err
			}
			if err := s.RemoveZone(r.Context(), z); err != nil {
				return displayError(err)
			}
			api.NoContent(w)
			return nil
		}))
		s.recordRoutes(r, load)
	})
	r.Post("/server-domains/{domain}/sync", w(func(w http.ResponseWriter, r *http.Request) error {
		d, z, err := s.loadDomain(r, nil)
		if err != nil {
			return err
		}
		return s.syncResponse(w, r, d, z)
	}))
	r.Delete("/server-domains/{domain}", w(func(w http.ResponseWriter, r *http.Request) error {
		d, z, err := s.loadDomain(r, nil)
		if err != nil {
			return err
		}
		if err := s.Remove(r.Context(), d, z); err != nil {
			return displayError(err)
		}
		api.NoContent(w)
		return nil
	}))
}

func (s *Service) adminOverview(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	zones, err := s.zoneViews(ctx, "")
	if err != nil {
		return err
	}
	domains, err := s.domainViews(ctx, "")
	if err != nil {
		return err
	}
	writeData(w, map[string]any{"zones": zones, "domains": domains, "providers": Providers, "services": Services,
		"settings": s.settingsView(ctx)})
	return nil
}

func (s *Service) loadDomain(r *http.Request, serverID *uint32) (*Domain, *Zone, error) {
	id, err := paramID(r, "domain")
	if err != nil {
		return nil, nil, err
	}
	q, args := "SELECT * FROM phoenix_server_domains WHERE id = ?", []any{id}
	if serverID != nil {
		q, args = q+" AND server_id = ?", append(args, *serverID)
	}
	var d Domain
	if err := s.DB.GetContext(r.Context(), &d, q, args...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, api.ErrNotFound
		}
		return nil, nil, err
	}
	z, err := s.Zone(r.Context(), d.ZoneID)
	if err != nil {
		return nil, nil, err
	}
	return &d, z, nil
}

func (s *Service) domainResponse(w http.ResponseWriter, r *http.Request, id uint32) error {
	views, err := s.domainViews(r.Context(), "WHERE d.id = ?", id)
	if err != nil || len(views) == 0 {
		return err
	}
	writeData(w, views[0])
	return nil
}

// syncResponse syncs a domain and returns it. A manual domain whose
// records are not there yet is not an error: the view says what is
// missing.
func (s *Service) syncResponse(w http.ResponseWriter, r *http.Request, d *Domain, z *Zone) error {
	err := s.Sync(r.Context(), d, z)
	var waiting *ErrWaiting
	switch {
	case errors.Is(err, ErrServerGone):
		return api.ErrNotFound
	case err != nil && !errors.As(err, &waiting):
		return displayError(err)
	}
	return s.domainResponse(w, r, d.ID)
}

// ---------------------------------------------------------------------
// Account API: /api/client/account/domains — a user's own domains.

// UserFunc returns the ID of the signed-in user.
type UserFunc func(r *http.Request) uint32

// AccountRoutes registers GET /, POST /, POST /{zone}/verify,
// PATCH /{zone}, DELETE /{zone} and the record editor under /{zone}.
func (s *Service) AccountRoutes(r chi.Router, userID UserFunc) {
	w := func(f api.HandlerFunc) http.HandlerFunc {
		return api.Wrap(s.Log, func(w http.ResponseWriter, r *http.Request) error {
			if !s.UserDomains(r.Context()) {
				return api.Forbidden("Connecting your own domains is turned off on this panel.")
			}
			return f(w, r)
		})
	}
	load := func(r *http.Request) (*Zone, error) {
		id, err := paramID(r, "zone")
		if err != nil {
			return nil, err
		}
		z, err := s.Zone(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (z.UserID == nil || *z.UserID != userID(r))) {
			return nil, api.ErrNotFound
		}
		return z, err
	}
	list := func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		uid := userID(r)
		zones, err := s.zoneViews(ctx, "WHERE z.user_id = ?", uid)
		if err != nil {
			return err
		}
		links, err := s.domainViews(ctx, "WHERE z.user_id = ?", uid)
		if err != nil {
			return err
		}
		writeData(w, map[string]any{"zones": zones, "domains": links, "providers": Providers, "settings": s.settingsView(ctx)})
		return nil
	}
	r.Get("/", w(list))
	r.Post("/", w(func(w http.ResponseWriter, r *http.Request) error {
		uid := userID(r)
		if _, err := s.addZone(r, &uid); err != nil {
			return err
		}
		return list(w, r)
	}))
	r.Route("/{zone}", func(r chi.Router) {
		r.Post("/verify", w(func(w http.ResponseWriter, r *http.Request) error {
			z, err := load(r)
			if err != nil {
				return err
			}
			if err := s.Verify(r.Context(), z); err != nil {
				return displayError(err)
			}
			return list(w, r)
		}))
		r.Patch("/", w(func(w http.ResponseWriter, r *http.Request) error {
			z, err := load(r)
			if err != nil {
				return err
			}
			if err := s.updateZone(r, z, false); err != nil {
				return err
			}
			return list(w, r)
		}))
		r.Delete("/", w(func(w http.ResponseWriter, r *http.Request) error {
			z, err := load(r)
			if err != nil {
				return err
			}
			if err := s.RemoveZone(r.Context(), z); err != nil {
				return displayError(err)
			}
			api.NoContent(w)
			return nil
		}))
		s.recordRoutes(r, load)
	})
}

// ---------------------------------------------------------------------
// Client API: /api/client/servers/{server}/domains

// Access is what a request may do with a server's domains.
type Access struct {
	ServerID uint32
	// UserID is the signed-in user, whose own domains they can link.
	UserID uint32
	// Write allows adding, syncing and removing domains.
	Write bool
	// Admin skips the panel's limits and may use every domain.
	Admin bool
}

// Scope resolves the server of a request and what the user may do. It
// returns an error to refuse the request.
type Scope func(r *http.Request) (Access, error)

// OnChange is called after a domain is added or removed, for the
// activity log. event is "create" or "delete".
type OnChange func(r *http.Request, event, name string)

// ServerRoutes registers GET /, POST /, POST /{domain}/sync and
// DELETE /{domain} for one server.
func (s *Service) ServerRoutes(r chi.Router, scope Scope, onChange OnChange) {
	w := func(write bool, f func(http.ResponseWriter, *http.Request, Access) error) http.HandlerFunc {
		return api.Wrap(s.Log, func(w http.ResponseWriter, r *http.Request) error {
			a, err := scope(r)
			if err != nil {
				return err
			}
			if !a.Admin && !s.Enabled(r.Context()) {
				return api.Forbidden("Domains are turned off on this panel.")
			}
			if write && !a.Write {
				return api.Forbidden("This action is unauthorized.")
			}
			return f(w, r, a)
		})
	}
	if onChange == nil {
		onChange = func(*http.Request, string, string) {}
	}
	r.Get("/", w(false, s.serverList))
	r.Post("/", w(true, func(w http.ResponseWriter, r *http.Request, a Access) error { return s.serverStore(w, r, a, onChange) }))
	r.Post("/{domain}/sync", w(true, func(w http.ResponseWriter, r *http.Request, a Access) error {
		d, z, err := s.loadDomain(r, &a.ServerID)
		if err != nil {
			return err
		}
		return s.syncResponse(w, r, d, z)
	}))
	r.Delete("/{domain}", w(true, func(w http.ResponseWriter, r *http.Request, a Access) error {
		d, z, err := s.loadDomain(r, &a.ServerID)
		if err != nil {
			return err
		}
		if err := s.Remove(r.Context(), d, z); err != nil {
			return displayError(err)
		}
		onChange(r, "delete", d.FQDN(z))
		api.NoContent(w)
		return nil
	}))
}

type zoneOption struct {
	ID       uint32 `db:"id" json:"id"`
	Domain   string `db:"domain" json:"domain"`
	Own      bool   `db:"own" json:"own"`
	Provider string `db:"provider" json:"provider"`
}

// zoneOptions are the domains a user can link: their own verified domains
// and the panel domains offered to servers (every domain for admins).
func (s *Service) zoneOptions(ctx context.Context, a Access) ([]zoneOption, error) {
	out := []zoneOption{}
	q := `SELECT id, domain, provider, user_id IS NOT NULL AS own FROM phoenix_dns_zones
		WHERE verified_at IS NOT NULL AND (user_id = ? OR (user_id IS NULL AND (allow_servers = 1 OR ?)))
		ORDER BY user_id IS NULL, domain`
	return out, s.DB.SelectContext(ctx, &out, q, a.UserID, a.Admin)
}

func (s *Service) serverList(w http.ResponseWriter, r *http.Request, a Access) error {
	ctx := r.Context()
	domains, err := s.domainViews(ctx, "WHERE d.server_id = ?", a.ServerID)
	if err != nil {
		return err
	}
	for i := range domains {
		domains[i].ServerName, domains[i].ServerIdentifier = nil, nil
	}
	zones, err := s.zoneOptions(ctx, a)
	if err != nil {
		return err
	}
	var primary uint32
	if err := s.DB.GetContext(ctx, &primary, "SELECT allocation_id FROM servers WHERE id = ?", a.ServerID); err != nil {
		return err
	}
	type alloc struct {
		ID      uint32  `db:"id" json:"id"`
		IP      string  `db:"ip" json:"ip"`
		Alias   *string `db:"ip_alias" json:"alias"`
		Port    uint32  `db:"port" json:"port"`
		Primary bool    `db:"-" json:"primary"`
	}
	allocs := []alloc{}
	if err := s.DB.SelectContext(ctx, &allocs, "SELECT id, ip, ip_alias, port FROM allocations WHERE server_id = ? ORDER BY ip, port", a.ServerID); err != nil {
		return err
	}
	hideIP := !a.Admin && s.Settings != nil && s.Settings.Bool(ctx, privacy.KeyHideIPs)
	for i := range allocs {
		allocs[i].Primary = allocs[i].ID == primary
		allocs[i].IP = privacy.IP(allocs[i].IP, hideIP)
		allocs[i].Alias = privacy.IPPtr(allocs[i].Alias, hideIP)
	}
	maxDomains := s.MaxPerServer(ctx)
	if a.Admin {
		maxDomains = 100
	}
	writeData(w, map[string]any{"domains": domains, "zones": zones, "allocations": allocs, "services": Services,
		"max_domains": maxDomains, "can_write": a.Write, "settings": s.settingsView(ctx)})
	return nil
}

func (s *Service) serverStore(w http.ResponseWriter, r *http.Request, a Access, onChange OnChange) error {
	ctx := r.Context()
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	svcIDs := []string{}
	for _, x := range Services {
		svcIDs = append(svcIDs, x.ID)
	}
	if err := (&api.Validator{DB: s.DB}).Validate(ctx, in, api.Rules{
		{Field: "zone_id", Rules: "required|integer"},
		{Field: "subdomain", Rules: "present|nullable|string|max:120"},
		{Field: "kind", Rules: "sometimes|string|in:game,website"},
		{Field: "https", Rules: "sometimes|boolean"},
		{Field: "allocation_id", Rules: "sometimes|nullable|integer"},
		{Field: "srv_service", Rules: "sometimes|nullable|string|in:" + strings.Join(svcIDs, ",")},
	}); err != nil {
		return err
	}
	z, err := s.Zone(ctx, uint32(in.Int("zone_id")))
	if errors.Is(err, sql.ErrNoRows) {
		return fieldError("zone_id", "The selected domain is not available.")
	}
	if err != nil {
		return err
	}
	opts, err := s.zoneOptions(ctx, a)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(opts, func(o zoneOption) bool { return o.ID == z.ID }) {
		return fieldError("zone_id", "The selected domain is not available.")
	}
	sub := strings.Trim(strings.ToLower(strings.TrimSpace(in.String("subdomain"))), ".")
	if sub == "@" {
		sub = ""
	}
	if z.UserID == nil {
		if err := ValidSubdomain(sub); err != nil {
			return fieldError("subdomain", "The subdomain "+err.Error()+".")
		}
	} else if err := ValidOwnSubdomain(sub); err != nil {
		return fieldError("subdomain", "The subdomain "+err.Error()+".")
	}
	fqdn := hostName(sub, z.Domain)
	if fqdn == s.panelHost() {
		return fieldError("subdomain", fqdn+" is the panel's own address.")
	}
	kind := KindGame
	if in.String("kind") == KindWebsite {
		kind = KindWebsite
	}
	https := kind == KindWebsite && in.Bool("https")
	if https && !s.HTTPS {
		return fieldError("https", "HTTPS needs the panel's built-in HTTPS with Let's Encrypt. Ask an administrator to turn it on, or use HTTP.")
	}
	var count int
	if err := s.DB.GetContext(ctx, &count, "SELECT COUNT(*) FROM phoenix_server_domains WHERE server_id = ?", a.ServerID); err != nil {
		return err
	}
	if !a.Admin && int64(count) >= s.MaxPerServer(ctx) {
		return api.Display("DisplayException", "This server already has the most domains it can have ("+strconv.FormatInt(s.MaxPerServer(ctx), 10)+").")
	}
	var taken int
	if err := s.DB.GetContext(ctx, &taken, "SELECT COUNT(*) FROM phoenix_server_domains WHERE zone_id = ? AND subdomain = ?", z.ID, sub); err != nil {
		return err
	}
	if taken > 0 {
		return fieldError("subdomain", fqdn+" is already linked to a server.")
	}
	var allocID *uint32
	if id := in.IntPtr("allocation_id"); id != nil && *id > 0 {
		var owner *uint32
		if err := s.DB.GetContext(ctx, &owner, "SELECT server_id FROM allocations WHERE id = ?", *id); err != nil || owner == nil || *owner != a.ServerID {
			return fieldError("allocation_id", "The selected allocation does not belong to this server.")
		}
		allocID = ptr(uint32(*id))
	}
	var srv *string
	if v := in.String("srv_service"); v != "" && kind == KindGame {
		srv = &v
	}
	if !z.Manual() {
		// Don't take over a name that is already in use at the provider.
		p, err := s.ProviderFor(z)
		if err != nil {
			return displayError(err)
		}
		recs, err := p.List(ctx, z.providerZone())
		if err != nil {
			return displayError(err)
		}
		for _, rec := range recs {
			n := strings.ToLower(rec.Name)
			clash := n == fqdn && rec.Type != "TXT" && rec.Type != "MX" && rec.Type != "NS"
			srvClash := rec.Type == "SRV" && srv != nil && (strings.HasSuffix(n, "._tcp."+fqdn) || strings.HasSuffix(n, "._udp."+fqdn))
			if clash || srvClash {
				return fieldError("subdomain", fqdn+" already has a "+rec.Type+" record. Remove it first or pick another name.")
			}
		}
	}
	now := s.now().UTC()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO phoenix_server_domains (server_id, zone_id, subdomain, kind, https, allocation_id, srv_service, state, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.ServerID, z.ID, sub, kind, https, allocID, srv, StatePending, now, now)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	var d Domain
	if err := s.DB.GetContext(ctx, &d, "SELECT * FROM phoenix_server_domains WHERE id = ?", id); err != nil {
		return err
	}
	var waiting *ErrWaiting
	if err := s.Sync(ctx, &d, z); err != nil && !errors.As(err, &waiting) {
		// Undo: a domain that can't work is not kept.
		if rmErr := s.Remove(context.WithoutCancel(ctx), &d, z); rmErr != nil {
			s.Log.Warn("removing a failed server domain failed", "domain", fqdn, "error", rmErr)
		}
		return displayError(err)
	}
	onChange(r, "create", fqdn)
	return s.domainResponse(w, r, d.ID)
}
