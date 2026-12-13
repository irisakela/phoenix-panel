package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/malware"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Phoenix: malware scanning of uploads. With scanning on, GET files/upload
// points the browser at POST files/upload instead of a signed Wings URL, so
// every upload passes through the scanner before it reaches the node.

// maxScannedUploadFiles caps the files in one scanned upload.
const maxScannedUploadFiles = 100

// scannedUploadURL answers GET files/upload while scanning is on.
func (h *Handler) scannedUploadURL(w http.ResponseWriter, r *http.Request) {
	u := strings.TrimRight(h.Cfg.AppURL, "/") + "/api/client/servers/" + chi.URLParam(r, "server") + "/files/upload"
	api.WriteJSON(w, http.StatusOK, map[string]any{
		"object":     "signed_url",
		"attributes": map[string]any{"url": u, "scan": true},
	})
}

// scannedUpload is POST files/upload: it stores the multipart "files"
// fields in a temp folder, scans each one and forwards them to Wings only
// when none is infected.
func (h *Handler) scannedUpload(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermFileCreate); err != nil {
		return err
	}
	ctx := r.Context()
	if !h.Malware.Enabled(ctx) {
		return api.BadRequest("Upload scanning is not enabled. Request an upload URL from GET files/upload instead.")
	}
	sc, u := srv(r), user(r)
	directory := r.URL.Query().Get("directory")
	if directory == "" {
		directory = "/"
	}
	limit := int64(sc.Node.UploadSize) << 20
	if limit <= 0 {
		limit = 100 << 20
	}

	mr, err := r.MultipartReader()
	if err != nil {
		return api.BadRequest("Send the files as the \"files\" fields of a multipart form.")
	}
	dir, err := os.MkdirTemp("", "phoenix-upload-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	var files []*malware.File
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return api.BadRequest("The upload could not be read.")
		}
		name := part.FileName()
		if part.FormName() != "files" || name == "" {
			part.Close()
			continue
		}
		if len(files) >= maxScannedUploadFiles {
			part.Close()
			return api.NewError(http.StatusRequestEntityTooLarge, "TooManyFilesException",
				fmt.Sprintf("Upload at most %d files at a time.", maxScannedUploadFiles))
		}
		f, tooLarge, err := malware.TempFile(dir, name, part, limit)
		part.Close()
		if err != nil {
			return err
		}
		if tooLarge {
			return api.NewError(http.StatusRequestEntityTooLarge, "FileSizeTooLargeException",
				fmt.Sprintf("%s is larger than this node's %d MB upload limit.", name, limit>>20))
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		return api.BadRequest("Send the files as the \"files\" fields of a multipart form.")
	}

	if err := h.scanFiles(r, files, "upload"); err != nil {
		return err
	}

	token, err := h.nodeJWT(sc.Node, jwtOptions{
		Expires: time.Now().Add(15 * time.Minute), User: u, IdentifiedBy: strconv.FormatUint(uint64(u.ID), 10) + sc.Server.UUID,
		Claims: [][2]any{{"server_uuid", sc.Server.UUID}}, Scope: "file-upload",
	})
	if err != nil {
		return err
	}
	up := make([]wings.UploadFile, len(files))
	for i, f := range files {
		up[i] = wings.UploadFile{Name: f.Name, Path: f.Path}
	}
	if err := h.Wings.UploadFiles(ctx, sc.Node, token, directory, up); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// scanFiles scans files and returns an error that blocks the request when
// one is infected or could not be scanned. Blocked files are logged to the
// server's activity log as server:file.upload-blocked.
func (h *Handler) scanFiles(r *http.Request, files []*malware.File, via string) error {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	var blocked []malware.Result
	for _, f := range files {
		res, err := h.Malware.Scan(ctx, f)
		var unavailable *malware.UnavailableError
		if errors.As(err, &unavailable) {
			h.Log.Warn("upload blocked: it could not be scanned", "server", srv(r).Server.UUID, "file", f.Name, "reason", unavailable.Reason)
			return api.NewError(http.StatusServiceUnavailable, "MalwareScanUnavailableException",
				fmt.Sprintf("%s could not be checked for malware (%s), so it was not saved. Try again later or ask an administrator.", f.Name, unavailable.Reason))
		}
		if err != nil {
			return err
		}
		if res.Infected {
			blocked = append(blocked, res)
		}
	}
	if len(blocked) == 0 {
		return nil
	}
	names := make([]string, len(blocked))
	logged := make([]map[string]string, len(blocked))
	for i, b := range blocked {
		names[i] = fmt.Sprintf("%s (%s)", b.File, b.Summary())
		logged[i] = map[string]string{"file": b.File, "detections": b.Summary()}
	}
	h.Log.Warn("upload blocked: malware detected", "server", srv(r).Server.UUID, "user", user(r).ID, "via", via, "files", strings.Join(names, "; "))
	h.log(r, serverEvent(r, "server:file.upload-blocked").Property("via", via).Property("files", logged))
	return api.NewError(http.StatusUnprocessableEntity, "MalwareDetectedException",
		"Malware was found, so nothing was saved: "+strings.Join(names, "; ")+".")
}

// scanWrite scans a file saved from the editor.
func (h *Handler) scanWrite(r *http.Request, name string, content []byte) error {
	if h.Malware == nil || !h.Malware.ScanEdits(r.Context()) {
		return nil
	}
	dir, err := os.MkdirTemp("", "phoenix-write-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	f, err := malware.FromBytes(dir, name, content)
	if err != nil {
		return err
	}
	return h.scanFiles(r, []*malware.File{f}, "editor")
}
