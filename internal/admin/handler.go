// Package admin implements the parts of Pterodactyl's admin area that the
// Application API does not cover (panel settings, database hosts, mounts,
// nest and egg editing, server transfers and application API keys). They
// are JSON endpoints under /api/phoenix/admin for the Phoenix admin pages;
// each one mirrors the logic of the matching upstream admin controller and
// writes the same tables, so a Phoenix and a Pterodactyl panel can share a
// database.
package admin

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/config"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/eggcatalog"
	"github.com/sylphiras/phoenix-panel/internal/mail"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Handler serves /api/phoenix/admin.
type Handler struct {
	DB       *sqlx.DB
	Enc      *laravel.Encrypter
	Log      *slog.Logger
	Cfg      *config.Config
	Settings *settings.Store
	Mailer   *mail.Mailer
	Wings    *wings.Client
	// Catalog lists eggs.pterodactyl.io; nil uses a shared default client.
	Catalog *eggcatalog.Client
}

var defaultCatalog = &eggcatalog.Client{}

func (h *Handler) catalog() *eggcatalog.Client {
	if h.Catalog != nil {
		return h.Catalog
	}
	return defaultCatalog
}

// Routes registers the admin routes. The caller authenticates the request
// and requires a root admin.
func (h *Handler) Routes(r chi.Router) {
	w := func(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }

	r.Get("/settings", w(h.getSettings))
	r.Patch("/settings", w(h.updateSettings))
	r.Get("/settings/mail", w(h.getMail))
	r.Patch("/settings/mail", w(h.updateMail))
	r.Post("/settings/mail/test", w(h.testMail))
	r.Get("/settings/phoenix", w(h.getPhoenixSettings))
	r.Patch("/settings/phoenix", w(h.updatePhoenixSettings))

	r.Get("/databases", w(h.listHosts))
	r.Post("/databases", w(h.storeHost))
	r.Get("/databases/{host}", w(h.viewHost))
	r.Patch("/databases/{host}", w(h.updateHost))
	r.Delete("/databases/{host}", w(h.deleteHost))

	r.Get("/mounts", w(h.listMounts))
	r.Post("/mounts", w(h.storeMount))
	r.Get("/mounts/{mount}", w(h.viewMount))
	r.Patch("/mounts/{mount}", w(h.updateMount))
	r.Delete("/mounts/{mount}", w(h.deleteMount))
	r.Post("/mounts/{mount}/eggs", w(h.addMountEggs))
	r.Delete("/mounts/{mount}/eggs/{egg}", w(h.deleteMountEgg))
	r.Post("/mounts/{mount}/nodes", w(h.addMountNodes))
	r.Delete("/mounts/{mount}/nodes/{node}", w(h.deleteMountNode))

	r.Post("/nests", w(h.storeNest))
	r.Patch("/nests/{nest}", w(h.updateNest))
	r.Delete("/nests/{nest}", w(h.deleteNest))
	r.Post("/eggs", w(h.storeEgg))
	r.Post("/eggs/import", w(h.importEgg))
	r.Get("/eggs/catalog", w(h.listCatalog))
	r.Post("/eggs/catalog/import", w(h.importFromCatalog))
	r.Get("/eggs/{egg}", w(h.viewEgg))
	r.Patch("/eggs/{egg}", w(h.updateEgg))
	r.Delete("/eggs/{egg}", w(h.deleteEgg))
	r.Patch("/eggs/{egg}/scripts", w(h.updateEggScripts))
	r.Get("/eggs/{egg}/export", w(h.exportEgg))
	r.Put("/eggs/{egg}/import", w(h.updateEggFromImport))
	r.Put("/eggs/{egg}/catalog", w(h.updateEggFromCatalog))
	r.Post("/eggs/{egg}/variables", w(h.storeVariable))
	r.Patch("/eggs/{egg}/variables/{variable}", w(h.updateVariable))
	r.Delete("/eggs/{egg}/variables/{variable}", w(h.deleteVariable))

	r.Get("/version", w(h.versionInfo))
	r.Get("/updates", w(h.updateStatus))
	r.Get("/setup", w(h.getSetup))
	r.Post("/setup/done", w(h.finishSetup))
	r.Post("/updates", w(h.requestUpdate))
	r.Post("/nodes/{node}/deploy-token", w(h.deployToken))

	r.Get("/servers/{server}/mounts", w(h.serverMounts))
	r.Post("/servers/{server}/mounts", w(h.addServerMount))
	r.Delete("/servers/{server}/mounts/{mount}", w(h.deleteServerMount))
	r.Post("/servers/{server}/transfer", w(h.transferServer))
	r.Post("/servers/{server}/toggle-install", w(h.toggleInstall))

	r.Get("/api-keys", w(h.listKeys))
	r.Post("/api-keys", w(h.storeKey))
	r.Delete("/api-keys/{identifier}", w(h.deleteKey))
}

// RequireSessionOrApplicationKey keeps client API keys of admins out of
// the admin endpoints: Pterodactyl's admin area is session-only.
//
// These endpoints can mint new application keys, install extensions (whose
// scripts run on every panel page), change mail and panel settings and edit
// egg install scripts, so they amount to full control of the panel. An
// application key may only use them when it already has read and write
// access to every Application API resource; a key limited to, say, reading
// servers must not be able to grant itself more.
func RequireSessionOrApplicationKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		if p == nil || !p.User.RootAdmin || (p.Key != nil && (p.Key.KeyType != models.APIKeyTypeApplication || !fullAccess(p))) {
			api.WriteError(w, r, nil, api.Forbidden("This account does not have permission to access the API."))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fullAccess reports whether an application key can read and write every
// Application API resource.
func fullAccess(p *auth.Principal) bool {
	for _, res := range keyResources {
		if !p.CanRequest(res, auth.Read) || !p.CanRequest(res, auth.Write) {
			return false
		}
	}
	return true
}

func (h *Handler) validator() *api.Validator { return &api.Validator{DB: h.DB} }

// bind loads a row by a numeric route parameter; a missing row is a 404.
func bind[T any](r *http.Request, db *sqlx.DB, param, query string) (*T, error) {
	id, err := strconv.ParseUint(chi.URLParam(r, param), 10, 32)
	if err != nil {
		return nil, api.ErrNotFound
	}
	var out T
	if err := db.GetContext(r.Context(), &out, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, api.ErrNotFound
		}
		return nil, err
	}
	return &out, nil
}

func param(r *http.Request, name string) (uint32, error) {
	id, err := strconv.ParseUint(chi.URLParam(r, name), 10, 32)
	if err != nil {
		return 0, api.ErrNotFound
	}
	return uint32(id), nil
}

// validate reads and validates the request input, returning only the
// validated fields.
func (h *Handler) validate(r *http.Request, rules api.Rules, attrs map[string]string) (api.Input, error) {
	in, err := api.ReadInput(r)
	if err != nil {
		return nil, err
	}
	v := h.validator()
	v.Attributes = attrs
	if err := v.Validate(r.Context(), in, rules); err != nil {
		return nil, err
	}
	return api.Validated(in, rules), nil
}

func data(w http.ResponseWriter, v any) {
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": v})
}

// nullable returns nil for an empty string.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// boolInput reads a boolean the way Laravel's boolean rule accepts it.
func boolInput(in api.Input, key string) bool {
	switch v := in[key].(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v == "1" || v == "true"
	}
	return false
}
