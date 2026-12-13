package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// WingsFS is a server's files on its Wings node, through the same Wings
// endpoints the file manager uses.
type WingsFS struct {
	Wings  *wings.Client
	Node   *models.Node
	Server string // UUID

	// listed caches directory listings for the length of one request:
	// a PROPFIND stats a folder through its parent's listing.
	listed map[string][]FileInfo
}

func (f *WingsFS) path(op string) string { return "/api/servers/" + f.Server + "/files/" + op }

// notFound reports Wings errors that mean the path does not exist.
func notFound(err error) bool {
	var ae *api.Error
	return errors.As(err, &ae) && (ae.Status == http.StatusNotFound || ae.Status == http.StatusBadRequest)
}

func (f *WingsFS) do(ctx context.Context, method, op string, query url.Values, payload any) ([]byte, error) {
	f.listed = nil
	_, body, err := f.Wings.Do(ctx, f.Node, wings.Request{Method: method, Path: f.path(op), Query: query, JSON: payload, Timeout: 5 * time.Minute})
	return body, err
}

type wingsStat struct {
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	Modified time.Time `json:"modified"`
	Size     int64     `json:"size"`
	File     bool      `json:"file"`
	Mime     string    `json:"mime"`
}

// List is GET files/list-directory.
func (f *WingsFS) List(ctx context.Context, dir string) ([]FileInfo, error) {
	if l, ok := f.listed[dir]; ok {
		return l, nil
	}
	_, body, err := f.Wings.Do(ctx, f.Node, wings.Request{Method: http.MethodGet, Path: f.path("list-directory"), Query: url.Values{"directory": {dir}}})
	if err != nil {
		if notFound(err) {
			return nil, ErrNotExist
		}
		return nil, err
	}
	var items []wingsStat
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&items); err != nil {
		return nil, err
	}
	out := make([]FileInfo, 0, len(items))
	for _, it := range items {
		out = append(out, FileInfo{Name: it.Name, Size: it.Size, Dir: !it.File, Modified: it.Modified, Created: it.Created, Mime: it.Mime})
	}
	if f.listed == nil {
		f.listed = map[string][]FileInfo{}
	}
	f.listed[dir] = out
	return out, nil
}

// Stat finds p in its parent's listing; Wings has no stat endpoint.
func (f *WingsFS) Stat(ctx context.Context, p string) (*FileInfo, error) {
	if p == "/" {
		return &FileInfo{Name: "", Dir: true}, nil
	}
	items, err := f.List(ctx, path.Dir(p))
	if err != nil {
		return nil, err
	}
	name := path.Base(p)
	for i := range items {
		if items[i].Name == name {
			fi := items[i]
			return &fi, nil
		}
	}
	return nil, ErrNotExist
}

// Read is GET files/contents, streamed.
func (f *WingsFS) Read(ctx context.Context, p string) (io.ReadCloser, int64, error) {
	resp, err := f.Wings.Stream(ctx, f.Node, wings.StreamRequest{Method: http.MethodGet, Path: f.path("contents"), Query: url.Values{"file": {p}}})
	if err != nil {
		if notFound(err) {
			return nil, 0, ErrNotExist
		}
		return nil, 0, err
	}
	return resp.Body, resp.ContentLength, nil
}

// Write is POST files/write, streamed.
func (f *WingsFS) Write(ctx context.Context, p string, body io.Reader, size int64) error {
	f.listed = nil
	resp, err := f.Wings.Stream(ctx, f.Node, wings.StreamRequest{Method: http.MethodPost, Path: f.path("write"), Query: url.Values{"file": {p}}, Body: body, ContentLength: size})
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}

// Mkdir is POST files/create-directory.
func (f *WingsFS) Mkdir(ctx context.Context, p string) error {
	_, err := f.do(ctx, http.MethodPost, "create-directory", nil, map[string]any{"name": path.Base(p), "path": path.Dir(p)})
	return err
}

// Remove is POST files/delete.
func (f *WingsFS) Remove(ctx context.Context, p string) error {
	_, err := f.do(ctx, http.MethodPost, "delete", nil, map[string]any{"root": "/", "files": []string{rel(p)}})
	return err
}

// Rename is PUT files/rename.
func (f *WingsFS) Rename(ctx context.Context, from, to string) error {
	_, err := f.do(ctx, http.MethodPut, "rename", nil, map[string]any{"root": "/", "files": []map[string]string{{"from": rel(from), "to": rel(to)}}})
	return err
}
