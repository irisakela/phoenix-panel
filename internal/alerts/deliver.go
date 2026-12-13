package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Formats a webhook can use.
const (
	FormatDiscord = "discord"
	FormatJSON    = "json"
)

var colors = map[string]int{
	LevelCritical: 0xE5484D,
	LevelWarning:  0xF5A524,
	LevelResolved: 0x30A46C,
	LevelInfo:     0xF97316,
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Payload builds the request body for a webhook format.
func Payload(format string, a Alert, appName string) ([]byte, error) {
	if format == FormatJSON {
		return json.Marshal(struct {
			Alert
			Panel string `json:"panel"`
		}{a, appName})
	}
	type field struct {
		Name   string `json:"name"`
		Value  string `json:"value"`
		Inline bool   `json:"inline"`
	}
	fields := []field{}
	if a.Server != nil {
		fields = append(fields, field{"Server", truncate(a.Server.Name, 1000), true})
	}
	if a.Node != nil {
		fields = append(fields, field{"Node", truncate(a.Node.Name, 1000), true})
	}
	if a.Value != nil && a.Threshold != nil {
		fields = append(fields, field{"Usage", fmt.Sprintf("%.0f%% (threshold %.0f%%)", *a.Value, *a.Threshold), true})
	}
	embed := map[string]any{
		"title":       truncate(a.Title, 256),
		"description": truncate(a.Message, 4000),
		"color":       colors[a.Level],
		"timestamp":   a.Time.UTC().Format(time.RFC3339),
		"fields":      fields,
		"footer":      map[string]string{"text": truncate(appName, 2000)},
	}
	if strings.HasPrefix(a.URL, "https://") || strings.HasPrefix(a.URL, "http://") {
		embed["url"] = a.URL
	}
	return json.Marshal(map[string]any{
		"username":         truncate(appName, 80),
		"embeds":           []any{embed},
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
}

// ValidateURL checks a webhook URL. Server owners must use https and a
// public host; administrators may also use http and private addresses.
func ValidateURL(raw string, serverOwned bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("must be a full http or https URL")
	}
	if u.User != nil {
		return errors.New("must not contain a user name or password")
	}
	if !serverOwned {
		return nil
	}
	if u.Scheme != "https" {
		return errors.New("must use https")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return errors.New("must point to a public address")
	}
	if ip, err := netip.ParseAddr(host); err == nil && !publicIP(ip) {
		return errors.New("must point to a public address")
	}
	return nil
}

// publicIP reports whether an address is on the public internet.
func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("2001:db8::/32"),
}

// errPrivate is returned when a server webhook resolves to a private
// address.
var errPrivate = errors.New("the webhook address is not a public address")

// PublicOnlyClient returns an HTTP client that refuses to connect to
// private, loopback and link-local addresses, checked after DNS
// resolution, and does not follow redirects. It does not use a proxy, so
// the check sees the real address.
func PublicOnlyClient() *http.Client {
	d := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !publicIP(ap.Addr()) {
				return errPrivate
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 10, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var defaultClient = &http.Client{Timeout: 10 * time.Second}

var publicClient = PublicOnlyClient()

func (s *Service) client(h *Webhook) *http.Client {
	if h.ServerID != nil {
		if s.ServerClient != nil {
			return s.ServerClient
		}
		return publicClient
	}
	if s.Client != nil {
		return s.Client
	}
	return defaultClient
}

// Result is the outcome of sending to one webhook.
type Result struct {
	Status int    `json:"status"`
	Error  string `json:"error,omitempty"`
}

// Send posts an alert to one webhook and records the outcome on it.
func (s *Service) Send(ctx context.Context, h *Webhook, a Alert) Result {
	res := s.post(ctx, h, a)
	var errText *string
	if res.Error != "" {
		e := truncate(res.Error, 191)
		errText = &e
	}
	var status *int
	if res.Status > 0 {
		status = &res.Status
	}
	if _, err := s.DB.ExecContext(context.WithoutCancel(ctx), "UPDATE phoenix_alert_webhooks SET last_sent_at = ?, last_status = ?, last_error = ? WHERE id = ?",
		s.now().UTC(), status, errText, h.ID); err != nil {
		s.Log.Warn("saving webhook result failed", "webhook", h.ID, "error", err)
	}
	return res
}

func (s *Service) post(ctx context.Context, h *Webhook, a Alert) Result {
	raw, err := s.Enc.DecryptString(h.URL)
	if err != nil {
		return Result{Error: "the webhook URL could not be decrypted; save it again"}
	}
	body, err := Payload(h.Format, a, s.appName(ctx))
	if err != nil {
		return Result{Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, bytes.NewReader(body))
	if err != nil {
		return Result{Error: "the webhook URL is not valid"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Phoenix-Panel-Alerts/1.0")
	if h.Format == FormatJSON {
		ts := strconv.FormatInt(s.now().Unix(), 10)
		req.Header.Set("X-Phoenix-Timestamp", ts)
		req.Header.Set("X-Phoenix-Signature", Sign(s.Secret(h), ts, body))
	}
	resp, err := s.client(h).Do(req)
	if err != nil {
		if errors.Is(err, errPrivate) {
			return Result{Error: errPrivate.Error()}
		}
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			return Result{Error: "the webhook did not answer in time"}
		}
		return Result{Error: "the webhook could not be reached"}
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	if resp.StatusCode >= 300 {
		msg := fmt.Sprintf("the webhook answered with HTTP %d", resp.StatusCode)
		if t := strings.TrimSpace(string(snippet)); t != "" && resp.StatusCode < 500 {
			msg += ": " + t
		}
		return Result{Status: resp.StatusCode, Error: msg}
	}
	return Result{Status: resp.StatusCode}
}

// Dispatch records an alert and sends it to webhooks in the background.
func (s *Service) Dispatch(ctx context.Context, a Alert, hooks []Webhook) {
	s.init()
	if len(hooks) == 0 {
		return
	}
	var serverID, nodeID *uint32
	if a.Server != nil {
		serverID = &a.Server.ID
	}
	if a.Node != nil {
		nodeID = &a.Node.ID
	}
	if _, err := s.DB.ExecContext(ctx, "INSERT INTO phoenix_alert_log (server_id, node_id, event, title, message, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		serverID, nodeID, a.Kind, truncate(a.Title, 191), a.Message, a.Time.UTC()); err != nil {
		s.Log.Warn("saving alert failed", "error", err)
	}
	bg := context.WithoutCancel(ctx)
	for i := range hooks {
		h := hooks[i]
		s.inflight.Add(1)
		go func() {
			defer s.inflight.Done()
			s.sem <- struct{}{}
			defer func() { <-s.sem }()
			if r := s.Send(bg, &h, a); r.Error != "" {
				s.Log.Warn("sending alert failed", "webhook", h.ID, "event", a.Kind, "error", r.Error)
			}
		}()
	}
}

// Secret is the key a JSON webhook's requests are signed with. It is
// derived from APP_KEY and the webhook's id, so nothing extra is stored;
// the webhook's settings show it.
func (s *Service) Secret(h *Webhook) string {
	if len(s.SigningKey) == 0 {
		return ""
	}
	m := hmac.New(sha256.New, s.SigningKey)
	fmt.Fprintf(m, "phoenix-webhook:%d", h.ID)
	return "whsec_" + hex.EncodeToString(m.Sum(nil))
}

// Sign returns the X-Phoenix-Signature header for a request body:
// "sha256=" and the hex HMAC-SHA256 of "<timestamp>.<body>" keyed with the
// webhook's secret. Receivers recompute it and compare, and reject old
// timestamps to stop replays.
func Sign(secret, timestamp string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(timestamp + "."))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}
