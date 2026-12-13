package extensions

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
)

// Handler serves the extension endpoints.
type Handler struct {
	Registry *Registry
	Log      *slog.Logger
}

// PublicEntry is an enabled extension as the frontend loads it.
type PublicEntry struct {
	Identifier string         `json:"identifier"`
	Name       string         `json:"name"`
	Version    string         `json:"version"`
	Script     string         `json:"script,omitempty"`
	CSS        string         `json:"css,omitempty"`
	Settings   map[string]any `json:"settings"`
}

// AdminEntry is an installed extension on the admin page.
type AdminEntry struct {
	Info     Info           `json:"info"`
	Enabled  bool           `json:"enabled"`
	IconURL  string         `json:"icon_url,omitempty"`
	HasUI    bool           `json:"has_ui"`
	Schema   []Setting      `json:"schema"`
	Settings map[string]any `json:"settings"`
	// Permissions are what the extension asks for; NeedsApproval is set
	// while they wait for an admin, and the extension does not run.
	Permissions   Permissions `json:"permissions"`
	NeedsApproval bool        `json:"needs_approval"`
}

// Preview is what an uploaded package would install.
type Preview struct {
	Info        Info        `json:"info"`
	HasUI       bool        `json:"has_ui"`
	Permissions Permissions `json:"permissions"`
	// Installed is the version already installed, if any.
	Installed string `json:"installed,omitempty"`
}

// assetURL is the URL of a file in an extension's web/ folder. The query
// string changes whenever the extension is updated.
func assetURL(e *Extension, file string) string {
	if file == "" {
		return ""
	}
	return fmt.Sprintf("/extensions/%s/%s?v=%s-%d", e.Manifest.Info.Identifier, file, e.Manifest.Info.Version, e.Updated.Unix())
}

// List serves GET /api/phoenix/extensions: the enabled extensions and
// their public settings. It needs no login, so extensions can add to the
// login page.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	exts, _ := h.Registry.List()
	out := []PublicEntry{}
	for _, e := range exts {
		if !h.Registry.Enabled(r.Context(), e.Manifest.Info.Identifier) {
			continue
		}
		out = append(out, PublicEntry{
			Identifier: e.Manifest.Info.Identifier,
			Name:       e.Manifest.Info.Name,
			Version:    e.Manifest.Info.Version,
			Script:     assetURL(e, e.Manifest.Web.Script),
			CSS:        assetURL(e, e.Manifest.Web.CSS),
			Settings:   h.Registry.Values(r.Context(), e, true),
		})
	}
	w.Header().Set("Cache-Control", "no-cache")
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
}

// Assets serves GET /extensions/{identifier}/*: the files in web/ of an
// enabled extension.
func (h *Handler) Assets(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "identifier")
	e := h.Registry.Get(id)
	if e == nil || !h.Registry.Enabled(r.Context(), id) {
		http.NotFound(w, r)
		return
	}
	name, ok := webPath(chi.URLParam(r, "*"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(e.Dir, WebDir, filepath.FromSlash(name))
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	// Files never run as pages of the panel's origin.
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFile(w, r, full)
}

// AdminRoutes registers the admin endpoints under /api/phoenix/admin. The
// caller requires a root admin.
func (h *Handler) AdminRoutes(r chi.Router) {
	wrap := func(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }
	r.Get("/extensions", wrap(h.adminList))
	r.Post("/extensions", wrap(h.install))
	r.Post("/extensions/reload", wrap(h.reload))
	r.Patch("/extensions/{identifier}", wrap(h.update))
	r.Delete("/extensions/{identifier}", wrap(h.remove))
}

func (h *Handler) adminEntry(r *http.Request, e *Extension) AdminEntry {
	m := e.Manifest
	schema := m.Settings
	if schema == nil {
		schema = []Setting{}
	}
	return AdminEntry{
		Info:          m.Info,
		Enabled:       h.Registry.SwitchedOn(r.Context(), m.Info.Identifier),
		Permissions:   m.Permissions,
		NeedsApproval: h.Registry.NeedsApproval(r.Context(), e),
		IconURL:       assetURL(e, m.Info.Icon),
		HasUI:         m.Web.Script != "",
		Schema:        schema,
		Settings:      h.Registry.Values(r.Context(), e, false),
	}
}

func (h *Handler) adminList(w http.ResponseWriter, r *http.Request) error {
	exts, broken := h.Registry.List()
	out := []AdminEntry{}
	for _, e := range exts {
		out = append(out, h.adminEntry(r, e))
	}
	if broken == nil {
		broken = []Broken{}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": out, "broken": broken, "directory": h.Registry.Dir})
	return nil
}

func (h *Handler) reload(w http.ResponseWriter, r *http.Request) error {
	if err := h.Registry.Load(); err != nil {
		return err
	}
	return h.adminList(w, r)
}

func (h *Handler) install(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, MaxPackageSize+1<<20)
	file, _, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return api.NewError(http.StatusRequestEntityTooLarge, "PayloadTooLargeHttpException",
				fmt.Sprintf("Extension packages may be at most %d MiB.", MaxPackageSize>>20))
		}
		return api.BadRequest("Upload the extension package as the \"file\" field of a multipart form.")
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, MaxPackageSize+1))
	if err != nil {
		return err
	}
	if len(b) > MaxPackageSize {
		return api.NewError(http.StatusRequestEntityTooLarge, "PayloadTooLargeHttpException",
			fmt.Sprintf("Extension packages may be at most %d MiB.", MaxPackageSize>>20))
	}
	if r.URL.Query().Get("inspect") == "1" {
		m, err := Inspect(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return api.Display("InvalidExtensionException", err.Error())
		}
		p := Preview{Info: m.Info, HasUI: m.Web.Script != "", Permissions: m.Permissions}
		if old := h.Registry.Get(m.Info.Identifier); old != nil {
			p.Installed = old.Manifest.Info.Version
		}
		api.WriteJSON(w, http.StatusOK, map[string]any{"data": p})
		return nil
	}
	m, err := h.Registry.Install(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return api.Display("InvalidExtensionException", err.Error())
	}
	h.Log.Info("extension installed", "identifier", m.Info.Identifier, "version", m.Info.Version, "network", m.Permissions.Network)
	e := h.Registry.Get(m.Info.Identifier)
	if e == nil {
		return api.ErrNotFound
	}
	// The admin saw the permissions in the upload dialog and accepted them.
	if r.FormValue("approve") == "1" {
		if err := h.Registry.Approve(r.Context(), e); err != nil {
			return err
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": h.adminEntry(r, e)})
	return nil
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) error {
	e := h.Registry.Get(chi.URLParam(r, "identifier"))
	if e == nil {
		return api.ErrNotFound
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	if raw, ok := in["settings"]; ok {
		values, ok := raw.(map[string]any)
		if !ok {
			return validation("settings", "The settings field must be an object.")
		}
		if err := h.Registry.SaveValues(ctx, e, values); err != nil {
			var fe *FieldError
			if errors.As(err, &fe) {
				return validation("settings."+fe.Key, fmt.Sprintf("The %s setting %s.", fe.Key, fe.Err))
			}
			return err
		}
	}
	if raw, ok := in["approve"]; ok {
		if on, _ := raw.(bool); on {
			if err := h.Registry.Approve(ctx, e); err != nil {
				return err
			}
			h.Log.Info("extension permissions approved", "identifier", e.Manifest.Info.Identifier, "network", e.Manifest.Permissions.Network)
		}
	}
	if raw, ok := in["enabled"]; ok {
		on, ok := raw.(bool)
		if !ok {
			return validation("enabled", "The enabled field must be true or false.")
		}
		if err := h.Registry.SetEnabled(ctx, e.Manifest.Info.Identifier, on); err != nil {
			return err
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": h.adminEntry(r, e)})
	return nil
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request) error {
	id := chi.URLParam(r, "identifier")
	if err := h.Registry.Remove(r.Context(), id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return api.ErrNotFound
		}
		return err
	}
	h.Log.Info("extension removed", "identifier", id)
	api.NoContent(w)
	return nil
}

func validation(field, detail string) error {
	e := api.NewError(http.StatusUnprocessableEntity, "ValidationException", detail)
	e.Meta = api.ValidationMeta{SourceField: field, Rule: "valid"}
	return e
}

// IsAssetPath reports whether p is under /extensions/.
func IsAssetPath(p string) bool { return strings.HasPrefix(path.Clean(p), "/extensions/") }
