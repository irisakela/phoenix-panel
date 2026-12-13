package client

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/orderedmap"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// rawInput returns a top level JSON body field with its key order kept,
// for activity properties that log input as given.
func rawInput(r *http.Request, in api.Input, key string) any {
	if r.Body != nil {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if decoded, err := orderedmap.Decode(body); err == nil {
			if m, ok := decoded.(*orderedmap.Map); ok {
				if v, ok := m.Get(key); ok {
					return v
				}
				return nil
			}
		}
	}
	return in[key]
}

// fileObject is FileObjectTransformer.
func (h *Handler) fileObject(item map[string]any) api.Item {
	get := func(k string, def any) any {
		if v, ok := item[k]; ok {
			return v
		}
		return def
	}
	parse := func(k string) string {
		s, _ := item[k].(string)
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.Format("2006-01-02T15:04:05-07:00")
		}
		return time.Now().In(h.location()).Format("2006-01-02T15:04:05-07:00")
	}
	attrs := orderedmap.New()
	attrs.Set("name", get("name", nil))
	attrs.Set("mode", get("mode", nil))
	attrs.Set("mode_bits", get("mode_bits", nil))
	attrs.Set("size", get("size", nil))
	attrs.Set("is_file", get("file", true))
	attrs.Set("is_symlink", get("symlink", false))
	attrs.Set("mimetype", get("mime", "application/octet-stream"))
	attrs.Set("created_at", parse("created"))
	attrs.Set("modified_at", parse("modified"))
	return api.NewItem("file_object", attrs)
}

func (h *Handler) wingsFiles(r *http.Request, method, op string, query url.Values, payload any, timeout time.Duration) (*http.Response, []byte, error) {
	sc := srv(r)
	return h.Wings.Do(r.Context(), sc.Node, wings.Request{Method: method, Path: "/api/servers/" + sc.Server.UUID + "/files/" + op, Query: query, JSON: payload, Timeout: timeout})
}

// fileInput validates the request after checking the permission.
func (h *Handler) fileInput(r *http.Request, permission string, rules api.Rules) (api.Input, error) {
	if err := authorize(r, permission); err != nil {
		return nil, err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return nil, err
	}
	if len(rules) > 0 {
		if err := h.validator().Validate(r.Context(), in, rules); err != nil {
			return nil, err
		}
	}
	return in, nil
}

func rootOr(in api.Input) string {
	if s, ok := in["root"].(string); ok {
		return s
	}
	return "/"
}

func (h *Handler) listFiles(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileRead, api.Rules{{Field: "directory", Rules: "sometimes|nullable|string"}})
	if err != nil {
		return err
	}
	dir := "/"
	if s, ok := in["directory"].(string); ok {
		dir = s
	}
	_, body, err := h.wingsFiles(r, http.MethodGet, "list-directory", url.Values{"directory": {dir}}, nil, 0)
	if err != nil {
		return err
	}
	var items []map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&items); err != nil {
		return err
	}
	list := api.List{}
	for _, it := range items {
		list.Data = append(list.Data, h.fileObject(it))
	}
	api.WriteJSON(w, http.StatusOK, list)
	return nil
}

func (h *Handler) maxEditSize() int64 {
	if h.Cfg.FilesMaxEditSize > 0 {
		return h.Cfg.FilesMaxEditSize
	}
	return 4 * 1024 * 1024
}

func (h *Handler) fileContents(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileReadContent, api.Rules{{Field: "file", Rules: "required|string"}})
	if err != nil {
		return err
	}
	file := in.String("file")
	resp, body, err := h.wingsFiles(r, http.MethodGet, "contents", url.Values{"file": {file}}, nil, 0)
	if err != nil {
		return err
	}
	if n, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); n > h.maxEditSize() {
		return api.Display("FileSizeTooLargeException", "The file you are attempting to open is too large to view in the file editor.")
	}
	h.log(r, serverEvent(r, "server:file.read").Property("file", file))
	w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	return nil
}

func (h *Handler) signedURL(w http.ResponseWriter, u string) {
	api.WriteJSON(w, http.StatusOK, struct {
		Object     string            `json:"object"`
		Attributes map[string]string `json:"attributes"`
	}{"signed_url", map[string]string{"url": u}})
}

func (h *Handler) downloadFile(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileReadContent, api.Rules{{Field: "file", Rules: "required|string"}})
	if err != nil {
		return err
	}
	sc, u := srv(r), user(r)
	file := in.String("file")
	path, err := url.PathUnescape(file)
	if err != nil {
		path = file
	}
	token, err := h.nodeJWT(sc.Node, jwtOptions{
		Expires: time.Now().Add(15 * time.Minute), User: u, IdentifiedBy: strconv.FormatUint(uint64(u.ID), 10) + sc.Server.UUID,
		Claims: [][2]any{{"file_path", path}, {"server_uuid", sc.Server.UUID}}, Scope: "file-download",
	})
	if err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.download").Property("file", file))
	h.signedURL(w, wings.BaseURL(sc.Node)+"/download/file?token="+token)
	return nil
}

func (h *Handler) uploadURL(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermFileCreate); err != nil {
		return err
	}
	// Phoenix: with malware scanning on, uploads go through the panel and
	// no signed Wings URL is handed out.
	if h.Malware.Enabled(r.Context()) {
		h.scannedUploadURL(w, r)
		return nil
	}
	sc, u := srv(r), user(r)
	token, err := h.nodeJWT(sc.Node, jwtOptions{
		Expires: time.Now().Add(15 * time.Minute), User: u, IdentifiedBy: strconv.FormatUint(uint64(u.ID), 10) + sc.Server.UUID,
		Claims: [][2]any{{"server_uuid", sc.Server.UUID}}, Scope: "file-upload",
	})
	if err != nil {
		return err
	}
	h.signedURL(w, wings.BaseURL(sc.Node)+"/upload/file?token="+token)
	return nil
}

func (h *Handler) writeFile(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermFileCreate); err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<30))
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "file", Rules: "required|string"}}); err != nil {
		return err
	}
	sc := srv(r)
	file := in.String("file")
	if err := h.scanWrite(r, path.Base(file), body); err != nil {
		return err
	}
	if _, _, err := h.Wings.Do(r.Context(), sc.Node, wings.Request{Method: http.MethodPost, Path: "/api/servers/" + sc.Server.UUID + "/files/write", Query: url.Values{"file": {file}}, Body: body}); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.write").Property("file", file))
	api.NoContent(w)
	return nil
}

func (h *Handler) createFolder(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileCreate, api.Rules{{Field: "root", Rules: "sometimes|nullable|string"}, {Field: "name", Rules: "required|string"}})
	if err != nil {
		return err
	}
	root := "/"
	if v, ok := in["root"]; ok && v != nil {
		root = in.String("root")
	}
	if _, _, err := h.wingsFiles(r, http.MethodPost, "create-directory", nil, map[string]any{"name": in.String("name"), "path": root}, 0); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.create-directory").Property("name", in.String("name")).Property("directory", in["root"]))
	api.NoContent(w)
	return nil
}

func (h *Handler) renameFiles(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileUpdate, api.Rules{
		{Field: "root", Rules: "required|nullable|string"},
		{Field: "files", Rules: "required|array"},
		{Field: "files.*", Rules: "array"},
		{Field: "files.*.to", Rules: "required|string"},
		{Field: "files.*.from", Rules: "required|string"},
	})
	if err != nil {
		return err
	}
	files := rawInput(r, in, "files")
	if _, _, err := h.wingsFiles(r, http.MethodPut, "rename", nil, map[string]any{"root": rootOr(in), "files": files}, 0); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.rename").Property("directory", in["root"]).Property("files", files))
	api.NoContent(w)
	return nil
}

func (h *Handler) copyFile(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileCreate, api.Rules{{Field: "location", Rules: "required|string"}})
	if err != nil {
		return err
	}
	if _, _, err := h.wingsFiles(r, http.MethodPost, "copy", nil, map[string]any{"location": in.String("location")}, 0); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.copy").Property("file", in.String("location")))
	api.NoContent(w)
	return nil
}

func (h *Handler) compressFiles(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileArchive, api.Rules{
		{Field: "root", Rules: "sometimes|nullable|string"},
		{Field: "files", Rules: "required|array"},
		{Field: "files.*", Rules: "string"},
	})
	if err != nil {
		return err
	}
	files := rawInput(r, in, "files")
	_, body, err := h.wingsFiles(r, http.MethodPost, "compress", nil, map[string]any{"root": rootOr(in), "files": files}, 15*time.Minute)
	if err != nil {
		return err
	}
	var item map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&item); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.compress").Property("directory", in["root"]).Property("files", files))
	api.WriteJSON(w, http.StatusOK, h.fileObject(item))
	return nil
}

func (h *Handler) decompressFile(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileCreate, api.Rules{{Field: "root", Rules: "sometimes|nullable|string"}, {Field: "file", Rules: "required|string"}})
	if err != nil {
		return err
	}
	if _, _, err := h.wingsFiles(r, http.MethodPost, "decompress", nil, map[string]any{"root": rootOr(in), "file": in.String("file")}, 15*time.Minute); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.decompress").Property("directory", in["root"]).Property("files", in.String("file")))
	api.NoContent(w)
	return nil
}

func (h *Handler) deleteFiles(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileDelete, api.Rules{
		{Field: "root", Rules: "required|nullable|string"},
		{Field: "files", Rules: "required|array"},
		{Field: "files.*", Rules: "string"},
	})
	if err != nil {
		return err
	}
	files := rawInput(r, in, "files")
	if _, _, err := h.wingsFiles(r, http.MethodPost, "delete", nil, map[string]any{"root": rootOr(in), "files": files}, 0); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.delete").Property("directory", in["root"]).Property("files", files))
	api.NoContent(w)
	return nil
}

func (h *Handler) chmodFiles(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileUpdate, api.Rules{
		{Field: "root", Rules: "required|nullable|string"},
		{Field: "files", Rules: "required|array"},
		{Field: "files.*.file", Rules: "required|string"},
		{Field: "files.*.mode", Rules: "required|numeric"},
	})
	if err != nil {
		return err
	}
	if _, _, err := h.wingsFiles(r, http.MethodPost, "chmod", nil, map[string]any{"root": rootOr(in), "files": rawInput(r, in, "files")}, 0); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

func (h *Handler) pullFile(w http.ResponseWriter, r *http.Request) error {
	in, err := h.fileInput(r, PermFileCreate, api.Rules{
		{Field: "url", Rules: "required|string|url"},
		{Field: "directory", Rules: "nullable|string"},
		{Field: "filename", Rules: "nullable|string"},
		{Field: "use_header", Rules: "boolean"},
		{Field: "foreground", Rules: "boolean"},
	})
	if err != nil {
		return err
	}
	payload := orderedmap.New()
	payload.Set("url", in.String("url"))
	if s, ok := in["directory"].(string); ok {
		payload.Set("root", s)
	} else {
		payload.Set("root", "/")
	}
	for _, k := range [][2]string{{"filename", "file_name"}, {"use_header", "use_header"}, {"foreground", "foreground"}} {
		if v, ok := in[k[0]]; ok && v != nil {
			payload.Set(k[1], v)
		}
	}
	if _, _, err := h.wingsFiles(r, http.MethodPost, "pull", nil, payload, 0); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:file.pull").Property("directory", in["directory"]).Property("url", in.String("url")))
	api.NoContent(w)
	return nil
}
