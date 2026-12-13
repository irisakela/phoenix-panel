// Package domains is the domain manager. Users connect their own domains,
// either through Cloudflare (Phoenix manages the records with an API
// token) or with any DNS provider (the user adds the records Phoenix shows
// and Phoenix checks them), and link host names of those domains to their
// servers:
//
//   - a game address points at the server's allocation, optionally with an
//     SRV record (such as _minecraft._tcp) so players can join without the
//     port;
//   - a website points at the panel, which passes the requests on to one of
//     the server's ports, over HTTPS with a Let's Encrypt certificate when
//     the panel uses its built-in HTTPS (see sites.go).
//
// Administrators can also offer panel domains that server owners take
// subdomains of. Domains live in phoenix_dns_zones and links in
// phoenix_server_domains. Loop keeps the records in step when a server's
// address changes, checks the records of manual domains, and removes the
// records of deleted servers.
package domains

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/settings"
)

// Setting keys.
const (
	KeyEnabled      = "phoenix:domains:enabled"
	KeyUserDomains  = "phoenix:domains:user_domains"
	KeyMaxPerServer = "phoenix:domains:max_per_server"
	KeyMaxPerUser   = "phoenix:domains:max_per_user"
	KeyPanelAddress = "phoenix:domains:panel_address"
)

func init() {
	settings.RegisterDefaults(map[string]string{
		KeyEnabled:      "true",
		KeyUserDomains:  "true",
		KeyMaxPerServer: "5",
		KeyMaxPerUser:   "10",
		KeyPanelAddress: "",
	})
}

// Providers.
const (
	ProviderCloudflare = "cloudflare"
	ProviderManual     = "manual"
)

// Kinds of server domain.
const (
	KindGame    = "game"
	KindWebsite = "website"
)

// States of a server domain.
const (
	StatePending = "pending" // not synced yet
	StateActive  = "active"  // records are in place
	StateWaiting = "waiting" // a manual domain whose records are not there yet
	StateError   = "error"
)

// VerifyLabel is the TXT record name that proves a manual domain is the
// user's: _phoenix-verify.example.com.
const VerifyLabel = "_phoenix-verify"

// SRVService is an SRV record a game address can have.
type SRVService struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Label   string `json:"label"` // "_minecraft._tcp"
	Service string `json:"-"`
	Proto   string `json:"-"`
}

// Services lists the SRV records users can add.
var Services = []SRVService{
	{ID: "minecraft", Name: "Minecraft: Java Edition", Label: "_minecraft._tcp", Service: "minecraft", Proto: "tcp"},
	{ID: "ts3", Name: "TeamSpeak 3", Label: "_ts3._udp", Service: "ts3", Proto: "udp"},
}

func service(id string) (SRVService, bool) {
	for _, s := range Services {
		if s.ID == id {
			return s, true
		}
	}
	return SRVService{}, false
}

// Reserved subdomains of panel domains that server owners cannot take.
var Reserved = []string{"www", "mail", "smtp", "imap", "pop", "pop3", "webmail", "ftp", "ns", "ns1", "ns2", "ns3", "ns4", "mx",
	"panel", "api", "admin", "autodiscover", "autoconfig", "cpanel", "status", "_dmarc", "_domainkey"}

// Zone is a row of phoenix_dns_zones.
type Zone struct {
	ID             uint32     `db:"id"`
	UserID         *uint32    `db:"user_id"`
	Domain         string     `db:"domain"`
	Provider       string     `db:"provider"`
	ProviderZoneID *string    `db:"provider_zone_id"`
	Credential     *string    `db:"credential"`
	AllowServers   bool       `db:"allow_servers"`
	VerifyToken    string     `db:"verify_token"`
	VerifiedAt     *time.Time `db:"verified_at"`
	CreatedAt      *time.Time `db:"created_at"`
	UpdatedAt      *time.Time `db:"updated_at"`
}

// Manual reports whether the owner manages the records themselves.
func (z *Zone) Manual() bool { return z.Provider == ProviderManual }

func (z *Zone) providerZone() string {
	if z.ProviderZoneID == nil {
		return ""
	}
	return *z.ProviderZoneID
}

// Domain is a row of phoenix_server_domains.
type Domain struct {
	ID           uint32     `db:"id"`
	ServerID     uint32     `db:"server_id"`
	ZoneID       uint32     `db:"zone_id"`
	Subdomain    string     `db:"subdomain"`
	Kind         string     `db:"kind"`
	HTTPS        bool       `db:"https"`
	AllocationID *uint32    `db:"allocation_id"`
	SRVService   *string    `db:"srv_service"`
	State        string     `db:"state"`
	RecordType   *string    `db:"record_type"`
	RecordID     *string    `db:"record_id"`
	RecordTarget *string    `db:"record_target"`
	SRVRecordID  *string    `db:"srv_record_id"`
	SRVPort      *uint32    `db:"srv_port"`
	LastError    *string    `db:"last_error"`
	SyncedAt     *time.Time `db:"synced_at"`
	CreatedAt    *time.Time `db:"created_at"`
	UpdatedAt    *time.Time `db:"updated_at"`
}

// FQDN is the domain's full name.
func (d *Domain) FQDN(z *Zone) string { return hostName(d.Subdomain, z.Domain) }

func hostName(sub, domain string) string {
	if sub == "" {
		return domain
	}
	return sub + "." + domain
}

// Resolver looks up DNS records; *net.Resolver is one.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Service manages domains and server domains.
type Service struct {
	DB       *sqlx.DB
	Enc      *laravel.Encrypter
	Settings *settings.Store
	Log      *slog.Logger
	// AppURL is the panel's address; its host is where websites point
	// unless the panel address setting says otherwise.
	AppURL string
	// HTTPS reports whether the panel can get certificates for websites
	// (built-in HTTPS with Let's Encrypt).
	HTTPS bool
	// Provider builds a provider; nil uses NewProvider.
	Provider func(id, credential string) (Provider, error)
	// Resolver checks manual domains; nil is net.DefaultResolver.
	Resolver Resolver
	// Interval is how often Loop checks the records; 0 is 5 minutes.
	Interval time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	sites siteCache
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) resolver() Resolver {
	if s.Resolver != nil {
		return s.Resolver
	}
	return net.DefaultResolver
}

func (s *Service) newProvider(id, credential string) (Provider, error) {
	if s.Provider != nil {
		return s.Provider(id, credential)
	}
	return NewProvider(id, credential, "", nil)
}

// ProviderFor returns the provider of a Cloudflare zone.
func (s *Service) ProviderFor(z *Zone) (Provider, error) {
	if z.Manual() || z.Credential == nil {
		return nil, errors.New("this domain's records are managed at its DNS provider")
	}
	cred, err := s.Enc.DecryptString(*z.Credential)
	if err != nil {
		return nil, errors.New("the domain's API token cannot be decrypted; enter it again")
	}
	return s.newProvider(z.Provider, cred)
}

// MaxPerServer is how many domains one server can have.
func (s *Service) MaxPerServer(ctx context.Context) int64 {
	return max(0, min(100, s.Settings.Int(ctx, KeyMaxPerServer, 5)))
}

// MaxPerUser is how many own domains one user can connect.
func (s *Service) MaxPerUser(ctx context.Context) int64 {
	return max(0, min(100, s.Settings.Int(ctx, KeyMaxPerUser, 10)))
}

// Enabled reports whether users can link domains to servers.
func (s *Service) Enabled(ctx context.Context) bool { return s.Settings.Bool(ctx, KeyEnabled) }

// UserDomains reports whether users can connect their own domains.
func (s *Service) UserDomains(ctx context.Context) bool {
	return s.Enabled(ctx) && s.Settings.Bool(ctx, KeyUserDomains)
}

var (
	labelRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
)

// ValidSubdomain checks a subdomain of a panel domain ("play").
func ValidSubdomain(label string) error {
	if !labelRe.MatchString(label) {
		return errors.New("may only contain lowercase letters, numbers and dashes, and cannot start or end with a dash")
	}
	if slices.Contains(Reserved, label) {
		return errors.New("is reserved")
	}
	return nil
}

// ValidOwnSubdomain checks a host name under a user's own domain: empty
// (the domain itself) or labels such as "play" or "mc.eu".
func ValidOwnSubdomain(sub string) error {
	if sub == "" {
		return nil
	}
	if len(sub) > 120 {
		return errors.New("is too long")
	}
	for _, l := range strings.Split(sub, ".") {
		if !labelRe.MatchString(l) {
			return errors.New("may only contain lowercase letters, numbers, dashes and dots")
		}
	}
	return nil
}

// ValidDomain checks a domain ("example.com").
func ValidDomain(domain string) bool { return len(domain) <= 191 && domainRe.MatchString(domain) }

// NormalizeDomain lowercases a domain and drops a scheme, path, port and
// trailing dot, so a pasted "https://Example.com/" works.
func NormalizeDomain(in string) string {
	d := strings.ToLower(strings.TrimSpace(in))
	if i := strings.Index(d, "://"); i >= 0 {
		d = d[i+3:]
	}
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	if h, _, err := net.SplitHostPort(d); err == nil {
		d = h
	}
	return strings.TrimSuffix(d, ".")
}

// Target is where a server domain's record points.
type Target struct {
	Type  string // A, AAAA or CNAME
	Value string
	Port  uint32
	// Address is what players or visitors use ("1.2.3.4:25565" for a
	// game, "https://map.example.com" for a website).
	Address string
}

// usableIP reports whether s is an IP a DNS record can point at; public
// reports whether it is reachable from the internet.
func usableIP(s string) (ip netip.Addr, ok, public bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
		return netip.Addr{}, false, false
	}
	ip = ip.Unmap()
	return ip, true, !ip.IsPrivate()
}

func isHostname(s string) bool {
	s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	return s != "" && s != "localhost" && domainRe.MatchString(s)
}

func ipTarget(a netip.Addr, port uint32) Target {
	t := Target{Type: "A", Value: a.String(), Port: port, Address: net.JoinHostPort(a.String(), strconv.Itoa(int(port)))}
	if a.Is6() {
		t.Type = "AAAA"
	}
	return t
}

func hostTarget(host string, port uint32) Target {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return Target{Type: "CNAME", Value: host, Port: port, Address: net.JoinHostPort(host, strconv.Itoa(int(port)))}
}

// ResolveTarget works out the record for an allocation on a node: its
// alias or IP when that is a public address, otherwise the node's FQDN (an
// A/AAAA record if it is an IP, a CNAME if it is a hostname). A private
// IP is used only when nothing public is known.
func ResolveTarget(ip string, alias *string, port uint32, nodeFQDN string) (Target, error) {
	cands := []string{}
	if alias != nil {
		cands = append(cands, *alias)
	}
	cands = append(cands, ip, nodeFQDN)
	var private *netip.Addr
	for _, c := range cands {
		if a, ok, public := usableIP(c); ok {
			if public {
				return ipTarget(a, port), nil
			}
			if private == nil {
				private = &a
			}
		}
	}
	if isHostname(nodeFQDN) {
		return hostTarget(nodeFQDN, port), nil
	}
	if alias != nil && isHostname(*alias) {
		return hostTarget(*alias, port), nil
	}
	if private != nil {
		return ipTarget(*private, port), nil
	}
	return Target{}, errors.New("the server's allocation has no public IP and its node has no domain name to point at")
}

// PanelTarget is where websites point: the panel address setting, or the
// host of APP_URL.
func (s *Service) PanelTarget(ctx context.Context) (Target, error) {
	host := strings.TrimSpace(s.Settings.Get(ctx, KeyPanelAddress))
	if host == "" {
		if u, err := url.Parse(s.AppURL); err == nil {
			host = u.Hostname()
		}
	}
	host = NormalizeDomain(host)
	if a, ok, _ := usableIP(host); ok {
		return ipTarget(a, 0), nil
	}
	if isHostname(host) {
		return hostTarget(host, 0), nil
	}
	return Target{}, errors.New("the panel has no public address for websites; an administrator can set one under Admin → Domains")
}

// ErrServerGone means a server domain's server was deleted.
var ErrServerGone = errors.New("the server no longer exists")

type allocRow struct {
	ID       uint32  `db:"id"`
	IP       string  `db:"ip"`
	IPAlias  *string `db:"ip_alias"`
	Port     uint32  `db:"port"`
	ServerID *uint32 `db:"server_id"`
	FQDN     string  `db:"fqdn"`
}

const allocQuery = `SELECT allocations.id, allocations.ip, allocations.ip_alias, allocations.port, allocations.server_id, nodes.fqdn
	FROM allocations JOIN nodes ON nodes.id = allocations.node_id WHERE allocations.id = ?`

// allocation is a domain's chosen allocation while it still belongs to
// the server, otherwise the server's primary allocation.
func (s *Service) allocation(ctx context.Context, d *Domain) (allocRow, error) {
	var a allocRow
	var primary uint32
	if err := s.DB.GetContext(ctx, &primary, "SELECT allocation_id FROM servers WHERE id = ?", d.ServerID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return a, ErrServerGone
		}
		return a, err
	}
	if d.AllocationID != nil {
		err := s.DB.GetContext(ctx, &a, allocQuery, *d.AllocationID)
		if err == nil && a.ServerID != nil && *a.ServerID == d.ServerID {
			return a, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return a, err
		}
	}
	if err := s.DB.GetContext(ctx, &a, allocQuery, primary); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return a, errors.New("the server has no allocation")
		}
		return a, err
	}
	return a, nil
}

// Upstream is the address the panel passes a website's requests to: the
// allocation's IP (the panel may reach a private one), else its alias,
// else the node's FQDN.
func Upstream(a allocRow) string {
	host := a.FQDN
	if _, ok, _ := usableIP(a.IP); ok {
		host = a.IP
	} else if a.IPAlias != nil && strings.TrimSpace(*a.IPAlias) != "" {
		host = strings.TrimSpace(*a.IPAlias)
	}
	return net.JoinHostPort(host, strconv.Itoa(int(a.Port)))
}

// Desired works out where a server domain should point.
func (s *Service) Desired(ctx context.Context, d *Domain, z *Zone) (Target, error) {
	a, err := s.allocation(ctx, d)
	if err != nil {
		return Target{}, err
	}
	var t Target
	if d.Kind == KindWebsite {
		if t, err = s.PanelTarget(ctx); err != nil {
			return Target{}, err
		}
		t.Port = a.Port
		t.Address = websiteURL(d, z)
	} else if t, err = ResolveTarget(a.IP, a.IPAlias, a.Port, a.FQDN); err != nil {
		return Target{}, err
	}
	// Most DNS providers can't put a CNAME on the domain itself: point it
	// at the target's address instead.
	if t.Type == "CNAME" && d.Subdomain == "" && z.Manual() {
		addrs, err := s.resolver().LookupHost(ctx, t.Value)
		if err != nil || len(addrs) == 0 {
			return Target{}, fmt.Errorf("%s has no address to point %s at", t.Value, z.Domain)
		}
		slices.SortFunc(addrs, func(a, b string) int { return strings.Count(a, ":") - strings.Count(b, ":") }) // IPv4 first
		ip, _ := netip.ParseAddr(addrs[0])
		addr := t.Address
		t = ipTarget(ip.Unmap(), t.Port)
		if d.Kind == KindWebsite {
			t.Address = addr
		}
	}
	return t, nil
}

func websiteURL(d *Domain, z *Zone) string {
	if d.HTTPS {
		return "https://" + d.FQDN(z)
	}
	return "http://" + d.FQDN(z)
}

// UpToDate reports whether a domain's stored records match the target.
func UpToDate(d *Domain, t Target) bool {
	if d.RecordType == nil || d.RecordTarget == nil || *d.RecordType != t.Type || *d.RecordTarget != t.Value {
		return false
	}
	if d.SRVService != nil && d.Kind == KindGame {
		return d.SRVPort != nil && *d.SRVPort == t.Port
	}
	return d.SRVRecordID == nil
}

func ptr[T any](v T) *T { return &v }

// mainRecord is a domain's A, AAAA or CNAME record.
func mainRecord(d *Domain, z *Zone, t Target) Record {
	return Record{Type: t.Type, Name: d.FQDN(z), Content: t.Value, TTL: 1}
}

// srvRecord is the SRV record of a game address, pointing at the host
// itself (or straight at the CNAME target, since SRV targets must not be
// CNAMEs).
func srvRecord(d *Domain, z *Zone, t Target, svc SRVService) Record {
	target := d.FQDN(z)
	if t.Type == "CNAME" {
		target = t.Value
	}
	port := int(t.Port)
	return Record{Type: "SRV", Name: svc.Label + "." + d.FQDN(z), Content: target, TTL: 1, Priority: ptr(0), Weight: ptr(5), Port: &port}
}

// WantedRecords lists the records a domain needs, for the owner of a
// manual domain to add.
func WantedRecords(d *Domain, z *Zone, t Target) []Record {
	out := []Record{mainRecord(d, z, t)}
	if d.Kind == KindGame && d.SRVService != nil {
		if svc, ok := service(*d.SRVService); ok {
			out = append(out, srvRecord(d, z, t, svc))
		}
	}
	return out
}

// upsert creates a record, or updates it when id is set. A record that
// was deleted at the provider, or whose type changed, is made again.
func upsert(ctx context.Context, p Provider, zoneID string, id *string, oldType *string, rec Record) (string, error) {
	if id != nil && (oldType == nil || *oldType == rec.Type) {
		rec.ID = *id
		out, err := p.Update(ctx, zoneID, rec)
		if err == nil {
			return out.ID, nil
		}
		if !errors.Is(err, ErrRecordNotFound) {
			return "", err
		}
	} else if id != nil {
		if err := p.Delete(ctx, zoneID, *id); err != nil {
			return "", err
		}
	}
	out, err := p.Create(ctx, zoneID, rec)
	if err != nil {
		return "", err
	}
	return out.ID, nil
}

// ErrWaiting means a manual domain's records are not in DNS yet.
type ErrWaiting struct{ Msg string }

func (e *ErrWaiting) Error() string { return e.Msg }

// Sync creates or updates a domain's records (or, for a manual domain,
// checks them in DNS) and saves the outcome on the row.
func (s *Service) Sync(ctx context.Context, d *Domain, z *Zone) error {
	err := s.sync(ctx, d, z)
	var waiting *ErrWaiting
	switch {
	case err == nil:
		d.State, d.LastError, d.SyncedAt = StateActive, nil, ptr(s.now().UTC())
	case errors.As(err, &waiting):
		d.State, d.LastError = StateWaiting, ptr(trim(err.Error()))
	default:
		d.State, d.LastError = StateError, ptr(trim(err.Error()))
	}
	if _, dbErr := s.DB.ExecContext(ctx, `UPDATE phoenix_server_domains SET state = ?, record_type = ?, record_id = ?, record_target = ?,
		srv_record_id = ?, srv_port = ?, last_error = ?, synced_at = ?, updated_at = ? WHERE id = ?`,
		d.State, d.RecordType, d.RecordID, d.RecordTarget, d.SRVRecordID, d.SRVPort, d.LastError, d.SyncedAt, s.now().UTC(), d.ID); dbErr != nil {
		return dbErr
	}
	s.sites.invalidate()
	return err
}

func trim(msg string) string {
	if len(msg) > 191 {
		return msg[:190] + "…"
	}
	return msg
}

func (s *Service) sync(ctx context.Context, d *Domain, z *Zone) error {
	t, err := s.Desired(ctx, d, z)
	if err != nil {
		return err
	}
	if z.Manual() {
		d.RecordType, d.RecordTarget, d.RecordID, d.SRVRecordID, d.SRVPort = ptr(t.Type), ptr(t.Value), nil, nil, nil
		if d.Kind == KindGame && d.SRVService != nil {
			d.SRVPort = &t.Port
		}
		return s.checkDNS(ctx, d, z, t)
	}
	p, err := s.ProviderFor(z)
	if err != nil {
		return err
	}
	id, err := upsert(ctx, p, z.providerZone(), d.RecordID, d.RecordType, mainRecord(d, z, t))
	if err != nil {
		return err
	}
	d.RecordID, d.RecordType, d.RecordTarget = &id, ptr(t.Type), ptr(t.Value)
	svc, wantSRV := SRVService{}, false
	if d.Kind == KindGame && d.SRVService != nil {
		if svc, wantSRV = service(*d.SRVService); !wantSRV {
			return fmt.Errorf("unknown SRV service %q", *d.SRVService)
		}
	}
	if !wantSRV {
		if d.SRVRecordID != nil {
			if err := p.Delete(ctx, z.providerZone(), *d.SRVRecordID); err != nil {
				return err
			}
			d.SRVRecordID, d.SRVPort = nil, nil
		}
		return nil
	}
	srvID, err := upsert(ctx, p, z.providerZone(), d.SRVRecordID, nil, srvRecord(d, z, t, svc))
	if err != nil {
		return err
	}
	d.SRVRecordID, d.SRVPort = &srvID, &t.Port
	return nil
}

// checkDNS looks up a manual domain's records.
func (s *Service) checkDNS(ctx context.Context, d *Domain, z *Zone, t Target) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r := s.resolver()
	name := d.FQDN(z)
	missing := func(rec string) error {
		return &ErrWaiting{"Waiting for DNS: " + rec + " is not set up yet. Changes can take a few minutes to show."}
	}
	switch t.Type {
	case "CNAME":
		cname, _ := r.LookupCNAME(ctx, name)
		if !strings.EqualFold(strings.TrimSuffix(cname, "."), t.Value) {
			// Flattened or proxied: accept the same addresses.
			got, _ := r.LookupHost(ctx, name)
			want, _ := r.LookupHost(ctx, t.Value)
			if len(got) == 0 || !overlap(got, want) {
				return missing("the CNAME record for " + name)
			}
		}
	default:
		got, _ := r.LookupHost(ctx, name)
		if !slices.ContainsFunc(got, func(a string) bool { return sameIP(a, t.Value) }) {
			return missing("the " + t.Type + " record for " + name)
		}
	}
	if d.Kind == KindGame && d.SRVService != nil {
		svc, ok := service(*d.SRVService)
		if !ok {
			return fmt.Errorf("unknown SRV service %q", *d.SRVService)
		}
		_, srvs, _ := r.LookupSRV(ctx, svc.Service, svc.Proto, name)
		if !slices.ContainsFunc(srvs, func(x *net.SRV) bool { return uint32(x.Port) == t.Port }) {
			return missing("the SRV record " + svc.Label + "." + name)
		}
	}
	return nil
}

func sameIP(a, b string) bool {
	x, err1 := netip.ParseAddr(a)
	y, err2 := netip.ParseAddr(b)
	return err1 == nil && err2 == nil && x.Unmap() == y.Unmap()
}

func overlap(a, b []string) bool {
	for _, x := range a {
		if slices.ContainsFunc(b, func(y string) bool { return sameIP(x, y) }) {
			return true
		}
	}
	return false
}

// Remove deletes a domain's records at the provider and then the row.
// Manual domains have nothing to delete at the provider: their owner
// removes the records.
func (s *Service) Remove(ctx context.Context, d *Domain, z *Zone) error {
	if !z.Manual() {
		p, err := s.ProviderFor(z)
		if err != nil {
			return err
		}
		for _, id := range []*string{d.SRVRecordID, d.RecordID} {
			if id != nil {
				if err := p.Delete(ctx, z.providerZone(), *id); err != nil {
					return err
				}
			}
		}
	}
	_, err := s.DB.ExecContext(ctx, "DELETE FROM phoenix_server_domains WHERE id = ?", d.ID)
	s.sites.invalidate()
	return err
}

// RemoveZone removes a zone's server domains (and their records) and then
// the zone.
func (s *Service) RemoveZone(ctx context.Context, z *Zone) error {
	var list []Domain
	if err := s.DB.SelectContext(ctx, &list, "SELECT * FROM phoenix_server_domains WHERE zone_id = ?", z.ID); err != nil {
		return err
	}
	for i := range list {
		if err := s.Remove(ctx, &list[i], z); err != nil {
			return err
		}
	}
	_, err := s.DB.ExecContext(ctx, "DELETE FROM phoenix_dns_zones WHERE id = ?", z.ID)
	return err
}

// Zone loads a zone.
func (s *Service) Zone(ctx context.Context, id uint32) (*Zone, error) {
	var z Zone
	if err := s.DB.GetContext(ctx, &z, "SELECT * FROM phoenix_dns_zones WHERE id = ?", id); err != nil {
		return nil, err
	}
	return &z, nil
}

// NewToken returns a random verification token.
func NewToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "phoenix-" + hex.EncodeToString(b)
}

// Verify checks a manual domain's TXT record and marks it verified.
func (s *Service) Verify(ctx context.Context, z *Zone) error {
	if z.VerifiedAt != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	txts, _ := s.resolver().LookupTXT(ctx, VerifyLabel+"."+z.Domain)
	if !slices.ContainsFunc(txts, func(v string) bool { return strings.TrimSpace(v) == z.VerifyToken }) {
		return &ErrWaiting{"The TXT record " + VerifyLabel + "." + z.Domain + " was not found yet. DNS changes can take a few minutes to show."}
	}
	now := s.now().UTC()
	if _, err := s.DB.ExecContext(ctx, "UPDATE phoenix_dns_zones SET verified_at = ?, updated_at = ? WHERE id = ?", now, now, z.ID); err != nil {
		return err
	}
	z.VerifiedAt = &now
	return nil
}

// Check verifies pending manual domains, syncs every server domain whose
// records are out of date or not confirmed yet, and removes the domains of
// deleted servers.
func (s *Service) Check(ctx context.Context) {
	var pending []Zone
	if err := s.DB.SelectContext(ctx, &pending, "SELECT * FROM phoenix_dns_zones WHERE verified_at IS NULL AND created_at > ?",
		s.now().UTC().Add(-7*24*time.Hour)); err == nil {
		for i := range pending {
			_ = s.Verify(ctx, &pending[i])
		}
	}
	var list []Domain
	if err := s.DB.SelectContext(ctx, &list, "SELECT * FROM phoenix_server_domains ORDER BY id"); err != nil {
		s.Log.Warn("listing server domains failed", "error", err)
		return
	}
	zones := map[uint32]*Zone{}
	for i := range list {
		if ctx.Err() != nil {
			return
		}
		d := &list[i]
		z, ok := zones[d.ZoneID]
		if !ok {
			var err error
			if z, err = s.Zone(ctx, d.ZoneID); err != nil {
				s.Log.Warn("loading a domain failed", "zone", d.ZoneID, "error", err)
				continue
			}
			zones[d.ZoneID] = z
		}
		t, err := s.Desired(ctx, d, z)
		switch {
		case errors.Is(err, ErrServerGone):
			if err := s.Remove(ctx, d, z); err != nil {
				s.Log.Warn("removing the DNS records of a deleted server failed", "domain", d.FQDN(z), "error", err)
			}
		case err != nil:
			_ = s.Sync(ctx, d, z) // records the reason on the row
		case z.Manual() || !UpToDate(d, t) || d.State != StateActive:
			if err := s.Sync(ctx, d, z); err != nil && !z.Manual() {
				s.Log.Warn("updating DNS records failed", "domain", d.FQDN(z), "error", err)
			}
		}
	}
}

// Loop runs Check on an interval until ctx ends.
func (s *Service) Loop(ctx context.Context) {
	every := s.Interval
	if every <= 0 {
		every = 5 * time.Minute
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Check(ctx)
		}
	}
}
