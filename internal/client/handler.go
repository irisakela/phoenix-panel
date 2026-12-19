// Package client implements Pterodactyl's Client API (/api/client): the
// endpoints the panel frontend and user API keys (ptlc_) use.
package client

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/alerts"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/backups"
	"github.com/sylphiras/phoenix-panel/internal/collab"
	"github.com/sylphiras/phoenix-panel/internal/config"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/databases"
	"github.com/sylphiras/phoenix-panel/internal/domains"
	"github.com/sylphiras/phoenix-panel/internal/drive"
	"github.com/sylphiras/phoenix-panel/internal/hashids"
	"github.com/sylphiras/phoenix-panel/internal/mcversions"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/modrinth"
	"github.com/sylphiras/phoenix-panel/internal/notify"
	"github.com/sylphiras/phoenix-panel/internal/players"
	"github.com/sylphiras/phoenix-panel/internal/schedules"
	"github.com/sylphiras/phoenix-panel/internal/session"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Handler serves the Client API.
type Handler struct {
	DB       *sqlx.DB
	Enc      *laravel.Encrypter
	Log      *slog.Logger
	Activity *activity.Logger
	Settings *settings.Store
	Sessions *session.Store
	Cfg      *config.Config
	Auth     *auth.Authenticator
	Wings    *wings.Client
	// RateLimit is the api.client throttle, applied after authentication.
	RateLimit func(http.Handler) http.Handler
	// Revoke disconnects a user from Wings after a password change.
	Revoke func(ctx context.Context, userID uint32)

	// Notify sends the subuser emails.
	Notify *notify.Notifier
	// Backups creates and deletes backups.
	Backups *backups.Service
	// Schedules runs schedules.
	Schedules *schedules.Runner
	// Databases manages server databases.
	Databases *databases.Manager
	// Alerts manages alert webhooks (nil disables the routes).
	Alerts *alerts.Service
	// Domains links subdomains to servers (nil disables the routes).
	Domains *domains.Service
	// Versions switches Minecraft versions (Phoenix).
	Versions *mcversions.Service
	// Mods installs from Modrinth (Phoenix).
	Mods *modrinth.Service
	// Drive mounts servers as a network drive (nil disables the routes).
	Drive *drive.Service
	// Players is the Minecraft player manager (Phoenix); nil uses one
	// built on Wings.
	Players *players.Service

	hashidsOnce sync.Once
	hashidsEnc  *hashids.Hashids

	playersOnce sync.Once

	collabOnce sync.Once
	collabHub  *collab.Hub

	emailLimiter  *api.Attempts
	routeThrottle *api.RateLimiter
}

func (h *Handler) w(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }

// Routes registers the routes of routes/api-client.php. Authentication is
// applied here because a few account routes skip the 2FA requirement.
func (h *Handler) Routes(r chi.Router) {
	h.emailLimiter = &api.Attempts{Name: "email-change", Max: 3, Decay: 24 * time.Hour}
	// The bare "throttle" middleware: 60 requests a minute per user.
	h.routeThrottle = &api.RateLimiter{Name: "client-route", Limit: 60, Period: time.Minute, Key: func(r *http.Request) string {
		if p := auth.FromContext(r.Context()); p != nil {
			return "u" + p.User.UUID
		}
		return auth.ClientIP(r)
	}}

	// Account routes that work before 2FA has been set up.
	r.Group(func(r chi.Router) {
		r.Use(h.Auth.MiddlewareSkipTwoFactor, h.RateLimit, auth.RequireClientKey)
		r.Get("/account", h.w(h.account))
		r.Get("/account/two-factor", h.w(h.twoFactorSetup))
		r.Post("/account/two-factor", h.w(h.twoFactorEnable))
		r.Post("/account/two-factor/disable", h.w(h.twoFactorDisable))
	})

	r.Group(func(r chi.Router) {
		r.Use(h.Auth.Middleware, h.RateLimit, auth.RequireClientKey)
		r.With(h.routeThrottle.Middleware).Put("/account/email", h.w(h.updateEmail))
		r.Put("/account/password", h.w(h.updatePassword))
		r.Get("/account/activity", h.w(h.accountActivity))
		r.Get("/account/api-keys", h.w(h.listAPIKeys))
		r.Post("/account/api-keys", h.w(h.storeAPIKey))
		r.Delete("/account/api-keys/{identifier}", h.w(h.deleteAPIKey))
		r.Get("/account/ssh-keys", h.w(h.listSSHKeys))
		r.Post("/account/ssh-keys", h.w(h.storeSSHKey))
		r.Post("/account/ssh-keys/remove", h.w(h.deleteSSHKey))
		r.Get("/account/dashboard-layout", h.w(h.dashboardLayout))
		r.Put("/account/dashboard-layout", h.w(h.updateDashboardLayout))
		h.accountDomainRoutes(r)
		r.Get("/permissions", h.w(h.permissions))
		r.Get("/", h.w(h.listServers))
		r.Route("/servers/{server}", h.serverRoutes)
	})
}

// resourceLimit is ResourceLimit::middleware(): a per-server throttle.
func resourceLimit(name string, limit int, period time.Duration) func(http.Handler) http.Handler {
	l := &api.RateLimiter{Name: "resource", Limit: limit, Period: period, Key: func(r *http.Request) string { return name + ":" + srv(r).Server.UUID }}
	return l.Middleware
}

func (h *Handler) serverRoutes(r chi.Router) {
	r.Use(h.serverAccess(r))
	r.Get("/", h.w(h.viewServer))
	r.With(resourceLimit("websocket", 5, time.Minute)).Get("/websocket", h.w(h.websocket))
	r.Get("/resources", h.w(h.resources))
	r.Get("/activity", h.w(h.serverActivity))
	r.Post("/command", h.w(h.command))
	r.Post("/power", h.w(h.power))

	r.Route("/network/allocations", func(r chi.Router) {
		r.Get("/", h.w(h.listAllocations))
		r.With(resourceLimit("allocation", 2, time.Minute)).Post("/", h.w(h.storeAllocation))
		r.Post("/{allocation}", h.w(h.updateAllocation))
		r.Post("/{allocation}/primary", h.w(h.setPrimaryAllocation))
		r.Delete("/{allocation}", h.w(h.deleteAllocation))
	})

	r.Get("/startup", h.w(h.startup))
	r.Put("/startup/variable", h.w(h.updateStartupVariable))
	r.Post("/settings/rename", h.w(h.renameServer))
	r.Post("/settings/reinstall", h.w(h.reinstallServer))
	r.Put("/settings/docker-image", h.w(h.setDockerImage))

	r.Route("/files", func(r chi.Router) {
		r.Get("/list", h.w(h.listFiles))
		r.Get("/contents", h.w(h.fileContents))
		r.Get("/collab", h.w(h.fileCollab)) // Phoenix: live co-editing
		r.Get("/download", h.w(h.downloadFile))
		r.Put("/rename", h.w(h.renameFiles))
		r.Post("/copy", h.w(h.copyFile))
		r.Post("/write", h.w(h.writeFile))
		r.Post("/compress", h.w(h.compressFiles))
		r.Post("/decompress", h.w(h.decompressFile))
		r.Post("/delete", h.w(h.deleteFiles))
		r.Post("/create-folder", h.w(h.createFolder))
		r.Post("/chmod", h.w(h.chmodFiles))
		r.With(resourceLimit("filepull", 5, 10*time.Minute)).Post("/pull", h.w(h.pullFile))
		r.Get("/upload", h.w(h.uploadURL))
	})

	r.Route("/schedules", func(r chi.Router) {
		r.Get("/", h.w(h.listSchedules))
		r.With(resourceLimit("schedule", 2, time.Minute)).Post("/", h.w(h.storeSchedule))
		r.Get("/{schedule}", h.w(h.viewSchedule))
		r.Post("/{schedule}", h.w(h.updateSchedule))
		r.Post("/{schedule}/execute", h.w(h.executeSchedule))
		r.Delete("/{schedule}", h.w(h.deleteSchedule))
		r.Post("/{schedule}/tasks", h.w(h.storeTask))
		r.Post("/{schedule}/tasks/{task}", h.w(h.updateTask))
		r.Delete("/{schedule}/tasks/{task}", h.w(h.deleteTask))
	})

	r.Route("/backups", func(r chi.Router) {
		r.Get("/", h.w(h.listBackups))
		r.Post("/", h.w(h.storeBackup))
		r.Get("/{backup}", h.w(h.viewBackup))
		r.Get("/{backup}/download", h.w(h.downloadBackup))
		r.Post("/{backup}/lock", h.w(h.toggleBackupLock))
		r.With(resourceLimit("backup", 3, 15*time.Minute)).Post("/{backup}/restore", h.w(h.restoreBackup))
		r.Delete("/{backup}", h.w(h.deleteBackup))
	})

	r.Route("/users", func(r chi.Router) {
		r.Get("/", h.w(h.listSubusers))
		r.With(resourceLimit("subuser", 10, 15*time.Minute)).Post("/", h.w(h.storeSubuser))
		r.Get("/{user}", h.w(h.viewSubuser))
		r.Post("/{user}", h.w(h.updateSubuser))
		r.Delete("/{user}", h.w(h.deleteSubuser))
	})

	// Phoenix: server splitting.
	r.Get("/splits", h.w(h.listSplits))
	r.With(resourceLimit("split", 3, time.Minute)).Post("/splits", h.w(h.storeSplit))
	r.Delete("/splits/{split}", h.w(h.deleteSplit))

	// Phoenix: resource graphs and alert webhooks.
	r.Get("/stats", h.w(h.serverStats))
	h.alertRoutes(r)
	// Phoenix: Minecraft version switcher.
	r.Route("/versions", h.versionRoutes)
	// Phoenix: Modrinth mod, plugin and modpack browser.
	r.Route("/mods", h.modRoutes)
	// Phoenix: Minecraft player manager.
	r.Route("/players", h.playerRoutes)
	// Phoenix: domain manager.
	h.domainRoutes(r)
	// Phoenix: mount as drive.
	h.driveRoutes(r)

	r.Route("/databases", func(r chi.Router) {
		r.Get("/", h.w(h.listDatabases))
		r.With(resourceLimit("database", 2, time.Minute)).Post("/", h.w(h.storeDatabase))
		r.Post("/{database}/rotate-password", h.w(h.rotateDatabasePassword))
		r.Delete("/{database}", h.w(h.deleteDatabase))
	})
}

func (h *Handler) validator() *api.Validator { return &api.Validator{DB: h.DB} }

func user(r *http.Request) *models.User { return auth.FromContext(r.Context()).User }

// accountEvent starts an activity entry for /account routes, where the
// AccountSubject middleware makes the user both actor and subject.
func accountEvent(r *http.Request, event string) *activity.Entry {
	u := user(r)
	return activity.FromRequest(r, event).Actor(u.ID).Subject(models.MorphUser, uint64(u.ID))
}

func (h *Handler) log(r *http.Request, e *activity.Entry) {
	if err := h.Activity.Log(context.WithoutCancel(r.Context()), e); err != nil {
		h.Log.Error("writing activity log failed", "event", e.Event, "error", err)
	}
}
