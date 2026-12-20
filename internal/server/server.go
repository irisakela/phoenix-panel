// Package server wires up the HTTP routes of the panel.
package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/admin"
	"github.com/sylphiras/phoenix-panel/internal/alerts"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/application"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/backups"
	"github.com/sylphiras/phoenix-panel/internal/client"
	"github.com/sylphiras/phoenix-panel/internal/config"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/databases"
	"github.com/sylphiras/phoenix-panel/internal/demo"
	"github.com/sylphiras/phoenix-panel/internal/domains"
	"github.com/sylphiras/phoenix-panel/internal/drive"
	"github.com/sylphiras/phoenix-panel/internal/extensions"
	"github.com/sylphiras/phoenix-panel/internal/infra"
	"github.com/sylphiras/phoenix-panel/internal/mail"
	"github.com/sylphiras/phoenix-panel/internal/maintenance"
	"github.com/sylphiras/phoenix-panel/internal/mcversions"
	"github.com/sylphiras/phoenix-panel/internal/metrics"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/modrinth"
	"github.com/sylphiras/phoenix-panel/internal/nodehealth"
	"github.com/sylphiras/phoenix-panel/internal/notify"
	"github.com/sylphiras/phoenix-panel/internal/passkeys"
	"github.com/sylphiras/phoenix-panel/internal/privacy"
	"github.com/sylphiras/phoenix-panel/internal/remote"
	"github.com/sylphiras/phoenix-panel/internal/s3"
	"github.com/sylphiras/phoenix-panel/internal/schedules"
	"github.com/sylphiras/phoenix-panel/internal/session"
	"github.com/sylphiras/phoenix-panel/internal/settings"
	"github.com/sylphiras/phoenix-panel/internal/splits"
	"github.com/sylphiras/phoenix-panel/internal/sso"
	"github.com/sylphiras/phoenix-panel/internal/stats"
	"github.com/sylphiras/phoenix-panel/internal/theme"
	"github.com/sylphiras/phoenix-panel/internal/users"
	"github.com/sylphiras/phoenix-panel/internal/version"
	"github.com/sylphiras/phoenix-panel/internal/webauth"
	"github.com/sylphiras/phoenix-panel/internal/webui"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Server holds the dependencies shared by HTTP handlers.
type Server struct {
	cfg *config.Config
	db  *sqlx.DB
	log *slog.Logger

	enc        *laravel.Encrypter
	settings   *settings.Store
	wings      *wings.Client
	activity   *activity.Logger
	databases  *databases.Manager
	auth       *auth.Authenticator
	sessions   *session.Store
	notify     *notify.Notifier
	schedules  *schedules.Runner
	backups    *backups.Service
	mailer     *mail.Mailer
	nodeHealth *nodehealth.Monitor
	stats      *stats.Collector
	alerts     *alerts.Service
	versions   *mcversions.Service
	mods       *modrinth.Service
	domains    *domains.Service
	drive      *drive.Service
	sso        *sso.Handler
	passkeys   *passkeys.Handler
	exts       *extensions.Handler

	csp     cspCache
	metrics *metrics.Metrics
}

// New creates a Server. db may be nil in tests, which disables the APIs that
// need it.
func New(cfg *config.Config, db *sqlx.DB, log *slog.Logger) *Server {
	s := &Server{cfg: cfg, db: db, log: log, metrics: &metrics.Metrics{DB: db, Token: cfg.MetricsToken, Log: log}}
	demo.Configure(cfg.Demo.Enabled, cfg.Demo.Username)
	if db == nil {
		return s
	}
	enc, err := laravel.New(cfg.AppKey)
	if err != nil {
		log.Error("APP_KEY is invalid; the APIs are disabled until it is set", "error", err)
		return s
	}
	s.enc = enc
	users.AppKey = cfg.AppKey
	if langs := webui.Languages(); len(langs) > 0 {
		users.Languages = langs
	}
	s.settings = settings.New(db)
	if cfg.RateLimitStore != "memory" {
		api.Limits = &api.DBLimits{DB: db, Log: log}
	}
	reg := &extensions.Registry{Dir: cfg.ExtensionsDir, Settings: s.settings}
	if err := reg.Load(); err != nil {
		log.Error("reading the extensions folder failed", "dir", cfg.ExtensionsDir, "error", err)
	}
	s.exts = &extensions.Handler{Registry: reg, Log: log}
	s.wings = &wings.Client{Enc: enc, InsecureTLS: cfg.Env != "production"}
	s.activity = &activity.Logger{DB: db}
	s.databases = &databases.Manager{DB: db, Enc: enc, Enabled: cfg.ClientDatabasesEnabled, AllowRandom: cfg.ClientDatabasesAllowRandom}
	s.sessions = &session.Store{DB: db, Enc: enc, Cookie: cfg.SessionCookie, Lifetime: cfg.SessionLifetime,
		Secure: cfg.SessionSecure, SameSite: cfg.SessionSameSite}
	s.auth = &auth.Authenticator{DB: db, Encrypter: enc, Settings: s.settings, Sessions: session.Resolver}
	appName := func(ctx context.Context) string { return s.settings.Get(ctx, "app:name") }
	s.mailer = &mail.Mailer{Settings: s.settings, Enc: enc, Log: log, AppName: appName, AppURL: cfg.AppURL}
	s.notify = &notify.Notifier{DB: db, AppURL: cfg.AppURL, AppName: appName, Mailer: s.mailer}
	users.Revoke = s.revokeUser
	loc := time.UTC
	if l, err := time.LoadLocation(cfg.Timezone); err == nil && cfg.Timezone != "" {
		loc = l
	}
	s.backups = &backups.Service{DB: db, Wings: s.wings, Default: cfg.BackupDriver, ThrottleLimit: cfg.BackupThrottleLimit,
		ThrottlePeriod: cfg.BackupThrottlePeriod, Loc: loc}
	if cfg.S3Bucket != "" {
		s.backups.S3 = &s3.Client{Cfg: s3.Config{Region: cfg.S3Region, Key: cfg.S3Key, Secret: cfg.S3Secret, Bucket: cfg.S3Bucket,
			Endpoint: cfg.S3Endpoint, PathStyle: cfg.S3PathStyle, Accelerate: cfg.S3Accelerate, StorageClass: cfg.S3StorageClass}}
	}
	s.alerts = &alerts.Service{DB: db, Enc: enc, Settings: s.settings, Log: log, AppURL: cfg.AppURL, AppName: appName, SigningKey: []byte(cfg.AppKey)}
	s.activity.OnLog = s.alerts.OnActivity
	s.nodeHealth = &nodehealth.Monitor{DB: db, Wings: s.wings, Settings: s.settings, Log: log, OnCheck: s.alerts.OnNodeCheck}
	s.stats = &stats.Collector{DB: db, Wings: s.wings, Settings: s.settings, Log: log, OnSamples: s.alerts.OnSamples}
	s.versions = &mcversions.Service{DB: db, Wings: s.wings, Backups: s.backups, Settings: s.settings, Log: log,
		Catalog: &mcversions.Catalog{BaseURL: func(ctx context.Context) string { return s.settings.Get(ctx, mcversions.KeyCatalogURL) }}}
	s.mods = &modrinth.Service{DB: db, Wings: s.wings, Backups: s.backups, Settings: s.settings, Log: log,
		Client: &modrinth.Client{BaseURL: func(ctx context.Context) string { return s.settings.Get(ctx, modrinth.KeyAPIURL) }}}
	s.domains = &domains.Service{DB: db, Enc: enc, Settings: s.settings, Log: log, AppURL: cfg.AppURL, HTTPS: cfg.TLS.ACME}
	s.drive = &drive.Service{DB: db, Settings: s.settings, Wings: s.wings, Activity: s.activity, Log: log, AppURL: cfg.AppURL}
	s.sso = &sso.Handler{DB: db, Enc: enc, Settings: s.settings, Activity: s.activity, Log: log, AppURL: cfg.AppURL}
	s.passkeys = &passkeys.Handler{DB: db, Activity: s.activity, Log: log, AppURL: cfg.AppURL, AppName: cfg.AppName, UserView: webauth.VueUser}
	s.schedules = &schedules.Runner{DB: db, Wings: s.wings, Log: log, Loc: loc, Backup: func(ctx context.Context, srv *models.Server, ignored []string) error {
		_, err := s.backups.Initiate(ctx, srv, backups.Options{Ignored: ignored, Override: true})
		return err
	}}
	return s
}

// Background runs periodic housekeeping until ctx ends.
func (s *Server) Background(ctx context.Context) {
	if s.schedules != nil {
		go s.schedules.Loop(ctx)
	}
	if s.db != nil {
		go maintenance.Loop(ctx, s.db, s.log, s.cfg.BackupPruneAge, s.cfg.ActivityPruneDays)
	}
	if s.nodeHealth != nil {
		go s.nodeHealth.Loop(ctx)
	}
	if s.stats != nil {
		go s.stats.Loop(ctx)
	}
	if s.domains != nil {
		go s.domains.Loop(ctx)
	}
	if s.sessions == nil {
		return
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := s.sessions.Expired(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("removing expired sessions failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// revokeUser disconnects a user from websockets and SFTP on every node that
// hosts a server they can access (RevocationListener).
func (s *Server) revokeUser(ctx context.Context, userID uint32) {
	var uuid string
	if err := s.db.GetContext(ctx, &uuid, "SELECT uuid FROM users WHERE id = ?", userID); err != nil {
		return
	}
	var nodeList []models.Node
	if err := s.db.SelectContext(ctx, &nodeList, `SELECT DISTINCT nodes.* FROM nodes WHERE nodes.id IN (
		SELECT servers.node_id FROM servers LEFT JOIN subusers ON subusers.server_id = servers.id
		WHERE servers.owner_id = ? OR subusers.user_id = ?)`, userID, userID); err != nil {
		return
	}
	for i := range nodeList {
		n := nodeList[i]
		go func() {
			c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.wings.DeauthorizeUser(c, &n, uuid, nil); err != nil {
				s.log.Warn("revoking user access on node failed", "node", n.ID, "error", err)
			}
		}()
	}
}

func (s *Server) rateLimiter(name string, limit int) *api.RateLimiter {
	return &api.RateLimiter{Name: name, Limit: limit, Period: time.Minute, Key: func(r *http.Request) string {
		if p := auth.FromContext(r.Context()); p != nil {
			return p.User.UUID
		}
		return auth.ClientIP(r)
	}}
}

// Routes returns the root HTTP handler.
//
// Route layout mirrors Pterodactyl so existing integrations keep working:
//
//	/api/application/*  Application API (admin, API keys with key_type 2)
//	/api/client/*       Client API (users, API keys with key_type 1)
//	/api/remote/*       Endpoints Wings calls on the panel
//	/api/phoenix/*      Phoenix-only endpoints
//	/*                  The web UI
func (s *Server) Routes() http.Handler {
	return s.Sites(s.davRoutes(s.routes()))
}

// davRoutes serves the WebDAV drives at /dav/ ahead of the other routes,
// without their sessions, CSRF checks and compression.
func (s *Server) davRoutes(next http.Handler) http.Handler {
	if s.drive == nil {
		return next
	}
	dav := middleware.RequestID(middleware.RealIP(middleware.Recoverer(securityHeaders(s.drive))))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == drive.Prefix || strings.HasPrefix(r.URL.Path, drive.Prefix+"/") {
			dav.ServeHTTP(w, r)
			return
		}
		// Windows asks the site root whether it speaks WebDAV before it
		// opens a drive. Browsers' CORS checks carry an Origin header.
		if r.Method == http.MethodOptions && r.URL.Path == "/" && r.Header.Get("Origin") == "" && s.drive.Enabled(r.Context()) {
			drive.WriteOptions(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Sites serves the websites users link to their servers (by host name)
// and hands every other request to next.
func (s *Server) Sites(next http.Handler) http.Handler {
	if s.domains == nil {
		return next
	}
	return s.domains.Sites(next)
}

// HTTPSHost reports whether the built-in HTTPS may get a certificate for
// host besides the panel's own: a website with HTTPS turned on.
func (s *Server) HTTPSHost(ctx context.Context, host string) error {
	if s.domains == nil {
		return fmt.Errorf("unknown host %q", host)
	}
	return s.domains.HTTPSHost(ctx, host)
}

func (s *Server) routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(s.requestLogger)
	r.Use(middleware.Recoverer)
	r.Use(s.metrics.Middleware)
	r.Use(middleware.Compress(5))
	r.Use(s.securityHeaders)
	if s.sso != nil && s.sessions != nil {
		// SSO callbacks can be configured at any path, so they are
		// matched before routing.
		r.Use(s.sso.Intercept(s.sessions.Middleware()))
	}
	// Prometheus scrapes /metrics with PHOENIX_METRICS_TOKEN as a bearer
	// token; without the variable it is not found.
	r.Get("/metrics", s.metrics.ServeHTTP)

	r.Route("/api", func(r chi.Router) {
		r.Route("/phoenix", func(r chi.Router) {
			r.Get("/health", s.health)
			r.Get("/meta", s.meta)
			if s.exts != nil {
				r.Get("/extensions", s.exts.List)
			}
			if s.auth != nil {
				adm := &admin.Handler{DB: s.db, Enc: s.enc, Log: s.log, Cfg: s.cfg, Settings: s.settings, Mailer: s.mailer, Wings: s.wings}
				r.Route("/admin", func(r chi.Router) {
					r.Use(s.statefulSession, s.auth.Middleware, admin.RequireSessionOrApplicationKey, s.rateLimiter("application", s.cfg.ApplicationRateLimit).Middleware)
					adm.Routes(r)
					s.exts.AdminRoutes(r)
					r.Route("/nodes/health", s.nodeHealth.AdminRoutes)
					r.Route("/infrastructure", (&infra.Handler{DB: s.db, Settings: s.settings, Log: s.log}).AdminRoutes)
					r.Route("/alerts/webhooks", func(r chi.Router) {
						s.alerts.Routes(r, func(*http.Request) (*uint32, error) { return nil, nil })
					})
					r.Route("/domains", s.domains.AdminRoutes)
				})
				r.Group(func(r chi.Router) {
					r.Use(s.statefulSession, s.auth.Middleware, auth.RequireClientKey, s.rateLimiter("client", s.cfg.ClientRateLimit).Middleware)
					r.Route("/nodes/health", s.nodeHealth.Routes)
					r.Route("/account/sso", s.sso.AccountRoutes)
					r.Route("/account/passkeys", s.passkeys.AccountRoutes)
					r.Route("/account/privacy", (&privacy.Handler{DB: s.db, Log: s.log}).AccountRoutes)
				})
			}
		})

		if s.auth != nil {
			app := &application.Handler{
				DB: s.db, Enc: s.enc, Log: s.log, Activity: s.activity, Cfg: s.cfg,
				Wings: s.wings, Databases: s.databases, Notify: s.notify,
			}
			r.Route("/application", func(r chi.Router) {
				// Like Pterodactyl's "api" group, the admin pages may use their session.
				if s.sessions != nil {
					r.Use(s.statefulSession)
				}
				r.Use(s.auth.Middleware, auth.RequireAdmin, s.rateLimiter("phoenix-admin", s.cfg.ApplicationRateLimit).Middleware)
				app.Routes(r)
			})
		}
		if s.auth != nil {
			cl := &client.Handler{
				DB: s.db, Enc: s.enc, Log: s.log, Activity: s.activity, Settings: s.settings, Sessions: s.sessions,
				Cfg: s.cfg, Auth: s.auth, Wings: s.wings, Databases: s.databases, Notify: s.notify, Schedules: s.schedules, Backups: s.backups, Alerts: s.alerts, Versions: s.versions, Mods: s.mods, Domains: s.domains, Drive: s.drive, Revoke: s.revokeUser, RateLimit: s.rateLimiter("phoenix-client", s.cfg.ClientRateLimit).Middleware,
			}
			r.Route("/client", func(r chi.Router) {
				r.Use(s.statefulSession)
				cl.Routes(r)
				r.NotFound(func(w http.ResponseWriter, r *http.Request) {
					writeError(w, http.StatusNotImplemented, "NotImplementedHttpException", "This endpoint is not implemented in Phoenix yet.")
				})
			})
		}
		if s.enc != nil {
			rm := &remote.Handler{
				DB: s.db, Enc: s.enc, Log: s.log, Cfg: s.cfg, Activity: s.activity,
				Wings: s.wings, Backups: s.backups, Notify: s.notify,
			}
			r.Route("/remote", rm.Routes)
		}

		r.NotFound(func(w http.ResponseWriter, r *http.Request) {
			api.WriteError(w, r, nil, api.RouteNotFound(r.URL.Path))
		})
		r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			api.WriteError(w, r, nil, api.NewError(http.StatusMethodNotAllowed, "MethodNotAllowedHttpException",
				fmt.Sprintf("The %s method is not supported for route %s.", r.Method, strings.TrimPrefix(r.URL.Path, "/"))))
		})
	})

	if s.sessions == nil {
		r.Handle("/*", webui.Handler(s.themeHead))
		return r
	}
	index := webui.Handler(s.themeHead)
	if s.exts != nil {
		r.Get("/extensions/{identifier}/*", s.exts.Assets)
	}
	r.Route("/auth", func(r chi.Router) {
		r.Use(s.sessions.Middleware())
		s.sso.Routes(r)
		s.passkeys.Routes(r, (&api.RateLimiter{Name: "passkey", Limit: 10, Period: time.Minute, Key: auth.ClientIP}).Middleware)
		(&webauth.Handler{
			DB: s.db, Enc: s.enc, Settings: s.settings, Activity: s.activity, Notify: s.notify,
			Sessions: s.sessions, Log: s.log, AppURL: s.cfg.AppURL, TwoFactorWindow: s.cfg.TwoFactorWindow, Index: index,
		}).Routes(r)
	})
	r.With(s.sessions.Middleware()).Handle("/*", s.webPages(index))
	return r
}

// statefulSession mirrors Pterodactyl's EnsureStatefulRequests: requests
// that carry the session cookie, or come from the panel's own pages
// (Referer/Origin), get a session with CSRF protection. Other requests,
// such as API clients using a bearer token, are stateless.
func (s *Server) statefulSession(next http.Handler) http.Handler {
	withSession := s.sessions.Middleware()(next)
	appHost := ""
	if u, err := url.Parse(s.cfg.AppURL); err == nil {
		appHost = u.Host
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stateful := false
		if _, err := r.Cookie(s.cfg.SessionCookie); err == nil {
			stateful = true
		} else {
			ref := r.Header.Get("Referer")
			if ref == "" {
				ref = r.Header.Get("Origin")
			}
			if u, err := url.Parse(ref); err == nil && u.Host != "" && (u.Host == appHost || u.Host == r.Host) {
				stateful = true
			}
		}
		if stateful {
			withSession.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// webPages serves the frontend. Pages need a logged-in user (the "auth" and
// RequireTwoFactorAuthentication middleware of routes/base.php); built
// files are public.
func (s *Server) webPages(index http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if webui.IsFile(r.URL.Path) || r.URL.Path == "/locales/locale.json" {
			index.ServeHTTP(w, r)
			return
		}
		u, err := session.From(r).User(r.Context())
		if err != nil {
			api.WriteError(w, r, s.log, err)
			return
		}
		if u == nil {
			http.Redirect(w, r, s.cfg.AppURL+"/auth/login", http.StatusFound)
			return
		}
		if r.URL.Path != "/account" && !strings.HasPrefix(r.URL.Path, "/account/") && s.auth.TwoFactorMissing(r.Context(), u) {
			http.Redirect(w, r, s.cfg.AppURL+"/account", http.StatusFound)
			return
		}
		index.ServeHTTP(w, r)
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	status := map[string]string{"status": "ok", "database": "ok"}
	code := http.StatusOK
	if s.db == nil {
		status["database"] = "not configured"
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.db.PingContext(ctx); err != nil {
			s.log.Error("health check: database unreachable", "error", err)
			status["status"], status["database"] = "degraded", "unreachable"
			code = http.StatusServiceUnavailable
		}
	}
	writeJSON(w, code, status)
}

// staticDefaults reads only the built-in defaults (no database).
type staticDefaults struct{}

func (staticDefaults) Get(_ context.Context, k string) string { return theme.Defaults[k] }

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	type recaptcha struct {
		Enabled bool   `json:"enabled"`
		SiteKey string `json:"site_key"`
	}
	type provider struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	type demoAccount struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	type features struct {
		ServerSplitting bool `json:"server_splitting"`
		NodeHealth      bool `json:"node_health"`
		NodeHealthUsers bool `json:"node_health_users"`
		Graphs          bool `json:"graphs"`
		ServerAlerts    bool `json:"server_alerts"`
		VersionSwitcher bool `json:"version_switcher"`
		ModBrowser      bool `json:"mod_browser"`
		Domains         bool `json:"domains"`
		UserDomains     bool `json:"user_domains"`
		Drive           bool `json:"drive"`
		HideIPs         bool `json:"hide_ips"`
	}
	out := struct {
		Name          string      `json:"name"`
		LogoURL       string      `json:"logo_url"`
		Theme         theme.Theme `json:"theme"`
		Version       string      `json:"version"`
		DefaultLocale string      `json:"default_locale"`
		Recaptcha     recaptcha   `json:"recaptcha"`
		SSO           []provider  `json:"sso"`
		Features      features    `json:"features"`
		// Demo holds the public demo account's sign-in details, or null.
		Demo *demoAccount `json:"demo"`
	}{Name: s.cfg.AppName, Version: version.Version, DefaultLocale: s.cfg.Locale, SSO: []provider{}, Theme: theme.Load(r.Context(), staticDefaults{})}
	if demo.Enabled() {
		out.Demo = &demoAccount{Username: s.cfg.Demo.Username, Password: s.cfg.Demo.Password}
	}
	if s.settings != nil {
		ctx := r.Context()
		out.Name = s.settings.Get(ctx, "app:name")
		out.LogoURL = s.settings.Get(ctx, admin.KeyLogoURL)
		out.Theme = theme.Load(ctx, s.settings)
		out.DefaultLocale = s.settings.Get(ctx, "app:locale")
		out.Recaptcha = recaptcha{s.settings.Bool(ctx, "recaptcha:enabled"), s.settings.Get(ctx, "recaptcha:website_key")}
		out.Features = features{
			ServerSplitting: s.settings.Bool(ctx, splits.KeyEnabled),
			NodeHealth:      s.settings.Bool(ctx, nodehealth.KeyEnabled),
			NodeHealthUsers: s.settings.Bool(ctx, nodehealth.KeyEnabled) && s.settings.Bool(ctx, nodehealth.KeyPublic),
			Graphs:          s.settings.Bool(ctx, stats.KeyEnabled),
			ServerAlerts:    s.settings.Bool(ctx, alerts.KeyEnabled) && s.settings.Bool(ctx, alerts.KeyServerWebhooks),
			VersionSwitcher: s.settings.Bool(ctx, mcversions.KeyEnabled),
			ModBrowser:      s.settings.Bool(ctx, modrinth.KeyEnabled),
			Domains:         s.settings.Bool(ctx, domains.KeyEnabled),
			UserDomains:     s.settings.Bool(ctx, domains.KeyEnabled) && s.settings.Bool(ctx, domains.KeyUserDomains),
			Drive:           s.settings.Bool(ctx, drive.KeyEnabled),
			HideIPs:         s.settings.Bool(ctx, privacy.KeyHideIPs),
		}
		if s.sso != nil {
			for _, p := range s.sso.Enabled(ctx) {
				out.SSO = append(out.SSO, provider{p.ID, p.Name})
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// themeHead adds the panel's theme to every page so it paints with the
// right colors before the app loads.
func (s *Server) themeHead(r *http.Request) string {
	if s.settings == nil {
		return ""
	}
	return theme.Load(r.Context(), s.settings).Head()
}

func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		next.ServeHTTP(ww, r)
		s.log.Debug("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", ww.Status(),
			"duration", time.Since(start),
			"request_id", middleware.GetReqID(r.Context()),
		)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
