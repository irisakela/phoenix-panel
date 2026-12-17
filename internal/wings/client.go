// Package wings is the panel's HTTP client for the Wings daemon, matching the
// requests Pterodactyl's Daemon*Repository classes make.
package wings

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/models"
)

// Client talks to Wings nodes.
type Client struct {
	Enc *laravel.Encrypter
	// Timeout and ConnectTimeout mirror pterodactyl.guzzle.* (15s and 5s).
	Timeout        time.Duration
	ConnectTimeout time.Duration
	// InsecureTLS skips certificate verification. Pterodactyl verifies only in
	// production, so this follows APP_ENV.
	InsecureTLS bool
}

// transports keeps one connection pool per client setting. Each call used
// to build its own http.Transport, which was never closed: every request to
// Wings left a keep-alive connection open on both ends for good (Wings sets
// no idle timeout), until the node ran out of file descriptors or a
// firewall's connection table filled up and new connections were refused.
// The node then showed as offline until Wings was restarted.
var transports sync.Map

type transportKey struct {
	insecure bool
	connect  time.Duration
}

func (c *Client) transport() *http.Transport {
	ct := c.ConnectTimeout
	if ct == 0 {
		ct = 5 * time.Second
	}
	key := transportKey{c.InsecureTLS, ct}
	if t, ok := transports.Load(key); ok {
		return t.(*http.Transport)
	}
	t, _ := transports.LoadOrStore(key, &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: ct, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: c.InsecureTLS}, //nolint:gosec // matches Pterodactyl's non-production behaviour
		TLSHandshakeTimeout: ct,
		// Idle connections are closed after a while, so one that a NAT or
		// firewall dropped silently is not reused forever.
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 8,
	})
	return t.(*http.Transport)
}

func (c *Client) httpClient(timeout time.Duration) *http.Client {
	if timeout == 0 {
		timeout = c.Timeout
	}
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{Timeout: timeout, Transport: c.transport()}
}

// BaseURL is Node::getConnectionAddress.
func BaseURL(n *models.Node) string {
	return fmt.Sprintf("%s://%s:%d", n.Scheme, n.FQDN, n.DaemonListen)
}

// Request describes one call to Wings.
type Request struct {
	Method  string
	Path    string
	Query   url.Values
	JSON    any
	Body    []byte
	Timeout time.Duration
}

// Do sends a request to a node and returns the response body. Errors are
// *api.Error values shaped like DaemonConnectionException.
func (c *Client) Do(ctx context.Context, n *models.Node, req Request) (*http.Response, []byte, error) {
	token, err := c.Enc.DecryptString(n.DaemonToken)
	if err != nil {
		return nil, nil, fmt.Errorf("decrypting daemon token of node %d: %w", n.ID, err)
	}
	u := BaseURL(n) + req.Path
	if len(req.Query) > 0 {
		u += "?" + req.Query.Encode()
	}
	var body io.Reader
	if req.JSON != nil {
		b, err := json.Marshal(req.JSON)
		if err != nil {
			return nil, nil, err
		}
		body = bytes.NewReader(b)
	} else if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	hr, err := http.NewRequestWithContext(ctx, req.Method, u, body)
	if err != nil {
		return nil, nil, err
	}
	hr.Header.Set("Authorization", "Bearer "+token)
	hr.Header.Set("Accept", "application/json")
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("User-Agent", "Pterodactyl Panel/v1.0 (Phoenix)")

	resp, err := c.httpClient(req.Timeout).Do(hr)
	if err != nil {
		return nil, nil, connectionError(nil, nil)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp, nil, connectionError(nil, nil)
	}
	if resp.StatusCode >= 400 {
		return resp, data, connectionError(resp, data)
	}
	return resp, data, nil
}

// connectionError mirrors DaemonConnectionException.
func connectionError(resp *http.Response, body []byte) *api.Error {
	status := http.StatusGatewayTimeout
	msg := "Could not establish a connection to the machine running this server. Please try again."
	if resp != nil {
		status = resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		// getHeaderLine() returns "" for a missing header, so "<nil>" is
		// never shown once Wings answered.
		shown := resp.Header.Get("X-Request-Id")
		msg = fmt.Sprintf("There was an error while communicating with the machine running this server. This error has been logged, please try again. (code: %d) (request_id: %s)", resp.StatusCode, shown)
		if status < 500 {
			var b struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(body, &b)
			e := b.Error
			if e == "" {
				e = msg
			}
			msg = fmt.Sprintf("An error occurred on the remote host: %s. (request id: %s)", e, shown)
		}
	}
	return api.NewError(status, "DaemonConnectionException", msg)
}

func (c *Client) call(ctx context.Context, n *models.Node, method, path string, payload any) error {
	_, _, err := c.Do(ctx, n, Request{Method: method, Path: path, JSON: payload})
	return err
}

// ---- Servers (DaemonServerRepository) ----

// ServerDetails is GET /api/servers/{uuid}.
func (c *Client) ServerDetails(ctx context.Context, n *models.Node, serverUUID string) (map[string]any, error) {
	_, body, err := c.Do(ctx, n, Request{Method: http.MethodGet, Path: "/api/servers/" + serverUUID})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(body, &out)
}

// CreateServer is POST /api/servers.
func (c *Client) CreateServer(ctx context.Context, n *models.Node, serverUUID string, startOnCompletion bool) error {
	return c.call(ctx, n, http.MethodPost, "/api/servers", map[string]any{"uuid": serverUUID, "start_on_completion": startOnCompletion})
}

// SyncServer is POST /api/servers/{uuid}/sync.
func (c *Client) SyncServer(ctx context.Context, n *models.Node, serverUUID string) error {
	return c.call(ctx, n, http.MethodPost, "/api/servers/"+serverUUID+"/sync", nil)
}

// DeleteServer is DELETE /api/servers/{uuid}.
func (c *Client) DeleteServer(ctx context.Context, n *models.Node, serverUUID string) error {
	return c.call(ctx, n, http.MethodDelete, "/api/servers/"+serverUUID, nil)
}

// ReinstallServer is POST /api/servers/{uuid}/reinstall.
func (c *Client) ReinstallServer(ctx context.Context, n *models.Node, serverUUID string) error {
	return c.call(ctx, n, http.MethodPost, "/api/servers/"+serverUUID+"/reinstall", nil)
}

// RevokeJTIs is POST /api/servers/{uuid}/ws/deny.
func (c *Client) RevokeJTIs(ctx context.Context, n *models.Node, serverUUID string, jtis []string) error {
	return c.call(ctx, n, http.MethodPost, "/api/servers/"+serverUUID+"/ws/deny", map[string]any{"jtis": jtis})
}

// Power is POST /api/servers/{uuid}/power.
func (c *Client) Power(ctx context.Context, n *models.Node, serverUUID, action string) error {
	return c.call(ctx, n, http.MethodPost, "/api/servers/"+serverUUID+"/power", map[string]any{"action": action})
}

// Commands is POST /api/servers/{uuid}/commands.
func (c *Client) Commands(ctx context.Context, n *models.Node, serverUUID string, commands []string) error {
	return c.call(ctx, n, http.MethodPost, "/api/servers/"+serverUUID+"/commands", map[string]any{"commands": commands})
}

// Logs is GET /api/servers/{uuid}/logs: the last size console lines (Wings
// caps it at 100).
func (c *Client) Logs(ctx context.Context, n *models.Node, serverUUID string, size int) ([]string, error) {
	_, body, err := c.Do(ctx, n, Request{Method: http.MethodGet, Path: "/api/servers/" + serverUUID + "/logs", Query: url.Values{"size": {fmt.Sprint(size)}}})
	if err != nil {
		return nil, err
	}
	var out struct {
		Data []string `json:"data"`
	}
	return out.Data, json.Unmarshal(body, &out)
}

// SystemInformation is GET /api/system.
func (c *Client) SystemInformation(ctx context.Context, n *models.Node, version int) (map[string]any, error) {
	path := "/api/system"
	if version > 0 {
		path += fmt.Sprintf("?v=%d", version)
	}
	_, body, err := c.Do(ctx, n, Request{Method: http.MethodGet, Path: path})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(body, &out)
}

// UpdateConfiguration is POST /api/update.
func (c *Client) UpdateConfiguration(ctx context.Context, n *models.Node, cfg any) error {
	return c.call(ctx, n, http.MethodPost, "/api/update", cfg)
}

// DeauthorizeUser is POST /api/deauthorize-user.
func (c *Client) DeauthorizeUser(ctx context.Context, n *models.Node, userUUID string, servers []string) error {
	if servers == nil {
		servers = []string{}
	}
	return c.call(ctx, n, http.MethodPost, "/api/deauthorize-user", map[string]any{"user": userUUID, "servers": servers})
}

// Transfer is POST /api/servers/{uuid}/transfer on the source node.
func (c *Client) Transfer(ctx context.Context, source, target *models.Node, serverUUID, token string) error {
	return c.call(ctx, source, http.MethodPost, "/api/servers/"+serverUUID+"/transfer", map[string]any{
		"server_id": serverUUID,
		"url":       BaseURL(target) + "/api/transfers",
		"token":     "Bearer " + token,
		"server":    map[string]any{"uuid": serverUUID, "start_on_completion": false},
	})
}

// ---- Backups (DaemonBackupRepository) ----

// Backup is POST /api/servers/{uuid}/backup.
func (c *Client) Backup(ctx context.Context, n *models.Node, serverUUID, adapter, backupUUID, ignore string) error {
	return c.call(ctx, n, http.MethodPost, "/api/servers/"+serverUUID+"/backup", map[string]any{"adapter": adapter, "uuid": backupUUID, "ignore": ignore})
}

// RestoreBackup is POST /api/servers/{uuid}/backup/{backup}/restore.
func (c *Client) RestoreBackup(ctx context.Context, n *models.Node, serverUUID, backupUUID, adapter, downloadURL string, truncate bool) error {
	return c.call(ctx, n, http.MethodPost, "/api/servers/"+serverUUID+"/backup/"+backupUUID+"/restore", map[string]any{
		"adapter": adapter, "truncate_directory": truncate, "download_url": downloadURL,
	})
}

// DeleteBackup is DELETE /api/servers/{uuid}/backup/{backup}.
func (c *Client) DeleteBackup(ctx context.Context, n *models.Node, serverUUID, backupUUID string) error {
	return c.call(ctx, n, http.MethodDelete, "/api/servers/"+serverUUID+"/backup/"+backupUUID, nil)
}

// StatusOf returns the HTTP status Wings answered with for an error from
// this client, or 0 when Wings could not be reached.
func StatusOf(err error) int {
	var ae *api.Error
	if errors.As(err, &ae) && ae.Code == "DaemonConnectionException" && ae.Status != http.StatusGatewayTimeout {
		return ae.Status
	}
	return 0
}
