package client

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/collab"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// fileCollab is Phoenix's live co-editing socket for the file editor: people
// who open the same file share one document and see each other's cursors.
// Reading needs file.read-content; changing the shared document needs the
// permissions the save button needs.
func (h *Handler) fileCollab(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermFileReadContent); err != nil {
		return err
	}
	file := r.URL.Query().Get("file")
	if file == "" {
		return api.Display("ValidationException", "The file field is required.")
	}
	file = path.Clean("/" + file)
	sc, u := srv(r), user(r)
	node, uuid := sc.Node, sc.Server.UUID
	h.collabOnce.Do(func() {
		h.collabHub = &collab.Hub{Log: h.Log, MaxSize: h.maxEditSize()}
		if u, err := url.Parse(h.Cfg.AppURL); err == nil && u.Host != "" {
			// A pattern for path.Match: escape IPv6 brackets and wildcards.
			h.collabHub.Origins = []string{strings.NewReplacer("[", `\[`, "]", `\]`, "*", `\*`, "?", `\?`).Replace(u.Host)}
		}
	})
	h.collabHub.Serve(w, r, collab.Session{
		Key:      uuid + ":" + file,
		UserID:   u.ID,
		Name:     u.Username,
		CanWrite: sc.can(u, PermFileUpdate) && sc.can(u, PermFileCreate),
		Load: func(ctx context.Context) (string, error) {
			resp, body, err := h.Wings.Do(ctx, node, wings.Request{Method: http.MethodGet, Path: "/api/servers/" + uuid + "/files/contents", Query: url.Values{"file": {file}}})
			if err != nil {
				return "", err
			}
			if n, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); n > h.maxEditSize() {
				return "", api.Display("FileSizeTooLargeException", "The file you are attempting to open is too large to view in the file editor.")
			}
			return string(body), nil
		},
	})
	return nil
}
