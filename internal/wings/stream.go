package wings

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/models"
)

// StreamRequest is a call to Wings whose request or response body is
// passed through instead of held in memory: file transfers for the drive.
type StreamRequest struct {
	Method string
	Path   string
	Query  url.Values
	// Body is sent with ContentLength (Wings refuses unknown lengths).
	Body          io.Reader
	ContentLength int64
}

// streamClients keeps one connection pool per client setting, so
// transfers reuse connections to Wings.
var streamClients sync.Map

type streamKey struct {
	insecure bool
	connect  time.Duration
}

func (c *Client) streamClient() *http.Client {
	ct := c.ConnectTimeout
	if ct == 0 {
		ct = 5 * time.Second
	}
	// No overall timeout: a transfer takes as long as it takes and ends
	// with the request's context. Wings must start answering in time.
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: ct}).DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: c.InsecureTLS}, //nolint:gosec // matches Do
		ResponseHeaderTimeout: 5 * time.Minute,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   8,
	}}
}

// Stream sends a request and returns the response with its body open; the
// caller closes it. Error statuses are returned as errors shaped like Do's,
// with the body already read and closed.
func (c *Client) Stream(ctx context.Context, n *models.Node, req StreamRequest) (*http.Response, error) {
	token, err := c.Enc.DecryptString(n.DaemonToken)
	if err != nil {
		return nil, fmt.Errorf("decrypting daemon token of node %d: %w", n.ID, err)
	}
	u := BaseURL(n) + req.Path
	if len(req.Query) > 0 {
		u += "?" + req.Query.Encode()
	}
	hr, err := http.NewRequestWithContext(ctx, req.Method, u, req.Body)
	if err != nil {
		return nil, err
	}
	if req.Body != nil {
		hr.ContentLength = req.ContentLength
		if req.ContentLength == 0 {
			hr.Body = http.NoBody
		}
	}
	hr.Header.Set("Authorization", "Bearer "+token)
	hr.Header.Set("Accept", "application/json")
	hr.Header.Set("User-Agent", "Pterodactyl Panel/v1.0 (Phoenix)")

	key := streamKey{c.InsecureTLS, c.ConnectTimeout}
	cl, ok := streamClients.Load(key)
	if !ok {
		cl, _ = streamClients.LoadOrStore(key, c.streamClient())
	}
	resp, err := cl.(*http.Client).Do(hr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, connectionError(nil, nil)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, connectionError(resp, data)
	}
	return resp, nil
}
