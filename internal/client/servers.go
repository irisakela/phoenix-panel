package client

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/demo"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/orderedmap"
	"github.com/sylphiras/phoenix-panel/internal/privacy"
	"github.com/sylphiras/phoenix-panel/internal/servers"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Subuser permission names (Permission::ACTION_*).
const (
	PermWebsocketConnect  = "websocket.connect"
	PermControlConsole    = "control.console"
	PermControlStart      = "control.start"
	PermControlStop       = "control.stop"
	PermControlRestart    = "control.restart"
	PermDatabaseRead      = "database.read"
	PermDatabaseCreate    = "database.create"
	PermDatabaseUpdate    = "database.update"
	PermDatabaseDelete    = "database.delete"
	PermDatabasePassword  = "database.view_password"
	PermScheduleRead      = "schedule.read"
	PermScheduleCreate    = "schedule.create"
	PermScheduleUpdate    = "schedule.update"
	PermScheduleDelete    = "schedule.delete"
	PermUserRead          = "user.read"
	PermUserCreate        = "user.create"
	PermUserUpdate        = "user.update"
	PermUserDelete        = "user.delete"
	PermBackupRead        = "backup.read"
	PermBackupCreate      = "backup.create"
	PermBackupDelete      = "backup.delete"
	PermBackupDownload    = "backup.download"
	PermBackupRestore     = "backup.restore"
	PermAllocationRead    = "allocation.read"
	PermAllocationCreate  = "allocation.create"
	PermAllocationUpdate  = "allocation.update"
	PermAllocationDelete  = "allocation.delete"
	PermFileRead          = "file.read"
	PermFileReadContent   = "file.read-content"
	PermFileCreate        = "file.create"
	PermFileUpdate        = "file.update"
	PermFileDelete        = "file.delete"
	PermFileArchive       = "file.archive"
	PermFileSFTP          = "file.sftp"
	PermStartupRead       = "startup.read"
	PermStartupUpdate     = "startup.update"
	PermStartupDockerImg  = "startup.docker-image"
	PermSettingsRename    = "settings.rename"
	PermSettingsReinstall = "settings.reinstall"
	PermActivityRead      = "activity.read"
)

type serverCtxKey struct{}

// serverCtx is the bound server with what the middleware loaded for it.
type serverCtx struct {
	Server  *models.Server
	Node    *models.Node
	Subuser *models.Subuser
	// Transfer is the active transfer, if any.
	Transfer *models.ServerTransfer

	// Route-bound resources (SubstituteClientBindings).
	Database   *models.Database
	Schedule   *models.Schedule
	Task       *models.Task
	Backup     *models.Backup
	Allocation *models.Allocation
	// Target is the {user} subuser.
	Target     *models.Subuser
	TargetUser *models.User
}

func srv(r *http.Request) *serverCtx { return r.Context().Value(serverCtxKey{}).(*serverCtx) }

// can is ServerPolicy: admins and the owner can do everything, subusers
// what their permission list allows.
func (sc *serverCtx) can(u *models.User, permission string) bool {
	if demo.IsUser(u) {
		return slices.Contains(userPermissions(sc, u), permission)
	}
	if u.RootAdmin || sc.Server.OwnerID == u.ID {
		return true
	}
	if sc.Subuser == nil || permission == "" {
		return false
	}
	return slices.Contains(subuserPermissions(sc.Subuser), permission)
}

func subuserPermissions(s *models.Subuser) []string {
	var perms []string
	_ = json.Unmarshal(s.Permissions, &perms)
	return perms
}

// authorize fails with Laravel's AuthorizationException.
func authorize(r *http.Request, permission string) error {
	if !srv(r).can(user(r), permission) {
		return api.ErrUnauthorized
	}
	return nil
}

// bindServer mirrors SubstituteClientBindings for {server}: a "serv_"
// identifier, an 8 character uuidShort or a full UUID.
func (h *Handler) bindServer(ctx context.Context, value string) (*models.Server, error) {
	var s models.Server
	var err error
	switch {
	case strings.HasPrefix(value, "serv_"):
		u, ok := models.ParseIdentifier("serv", value)
		if !ok {
			return nil, api.ErrNotFound
		}
		err = h.DB.GetContext(ctx, &s, "SELECT * FROM servers WHERE uuid = ? LIMIT 1", u)
	case len(value) == 8:
		err = h.DB.GetContext(ctx, &s, "SELECT * FROM servers WHERE uuidShort = ? LIMIT 1", value)
	default:
		err = h.DB.GetContext(ctx, &s, "SELECT * FROM servers WHERE uuid = ? LIMIT 1", value)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, api.ErrNotFound
	}
	return &s, err
}

// serverAccess combines the route binding, AuthenticateServerAccess and
// ServerSubject for /api/client/servers/{server}.
func (h *Handler) serverAccess(routes chi.Routes) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := h.loadServer(w, r, routes, next); err != nil {
				api.WriteError(w, r, h.Log, err)
			}
		})
	}
}

// bindResources resolves the other route parameters of the matched route
// in order, as Laravel's route model binding does before any route
// middleware runs. The client routes use scopeBindings(), so implicitly
// bound models are looked up through their parent (server->allocations(),
// schedule->tasks()); {database} and {user} have explicit binders.
func (h *Handler) bindResources(ctx context.Context, r *http.Request, routes chi.Routes, sc *serverCtx) error {
	rctx := chi.RouteContext(ctx)
	if rctx == nil || routes == nil {
		return nil
	}
	path := rctx.RoutePath
	if path == "" {
		path = "/"
	}
	tctx := chi.NewRouteContext()
	if !routes.Match(tctx, r.Method, path) {
		return nil
	}
	one := func(dest any, q string, args ...any) error {
		err := h.DB.GetContext(ctx, dest, q, args...)
		if errors.Is(err, sql.ErrNoRows) {
			return api.ErrNotFound
		}
		return err
	}
	for i, key := range tctx.URLParams.Keys {
		val := tctx.URLParams.Values[i]
		switch key {
		case "database":
			var id any = val
			if !isDigits(val) {
				n, ok := h.hashids().DecodeFirst(val)
				if !ok {
					return api.ErrNotFound
				}
				id = n
			}
			sc.Database = &models.Database{}
			if err := one(sc.Database, "SELECT * FROM `databases` WHERE id = ? LIMIT 1", id); err != nil {
				return err
			}
		case "schedule":
			sc.Schedule = &models.Schedule{}
			if err := one(sc.Schedule, "SELECT * FROM schedules WHERE server_id = ? AND id = ? LIMIT 1", sc.Server.ID, val); err != nil {
				return err
			}
		case "task":
			sc.Task = &models.Task{}
			if sc.Schedule == nil {
				return api.ErrNotFound
			}
			if err := one(sc.Task, "SELECT * FROM tasks WHERE schedule_id = ? AND id = ? LIMIT 1", sc.Schedule.ID, val); err != nil {
				return err
			}
		case "backup":
			sc.Backup = &models.Backup{}
			if err := one(sc.Backup, "SELECT * FROM backups WHERE server_id = ? AND uuid = ? AND deleted_at IS NULL LIMIT 1", sc.Server.ID, val); err != nil {
				return err
			}
		case "allocation":
			sc.Allocation = &models.Allocation{}
			if err := one(sc.Allocation, "SELECT * FROM allocations WHERE server_id = ? AND id = ? LIMIT 1", sc.Server.ID, val); err != nil {
				return err
			}
		case "user":
			sc.Target = &models.Subuser{}
			if err := one(sc.Target, "SELECT subusers.* FROM subusers JOIN users ON users.id = subusers.user_id WHERE subusers.server_id = ? AND users.uuid = ? LIMIT 1", sc.Server.ID, val); err != nil {
				return err
			}
			sc.TargetUser = &models.User{}
			if err := one(sc.TargetUser, "SELECT * FROM users WHERE id = ?", sc.Target.UserID); err != nil {
				return err
			}
		}
	}
	return nil
}

// belongsToServer is ResourceBelongsToServer.
func belongsToServer(sc *serverCtx) error {
	id := sc.Server.ID
	notFound := api.NewError(http.StatusNotFound, "NotFoundHttpException", "The requested resource was not found for this server.")
	if (sc.Database != nil && sc.Database.ServerID != id) ||
		(sc.Schedule != nil && sc.Schedule.ServerID != id) ||
		(sc.Backup != nil && sc.Backup.ServerID != id) ||
		(sc.Allocation != nil && (sc.Allocation.ServerID == nil || *sc.Allocation.ServerID != id)) {
		return notFound
	}
	if sc.Task != nil && (sc.Schedule == nil || sc.Task.ScheduleID != sc.Schedule.ID || sc.Schedule.ServerID != id) {
		return notFound
	}
	return nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (h *Handler) loadServer(w http.ResponseWriter, r *http.Request, routes chi.Routes, next http.Handler) error {
	ctx := r.Context()
	s, err := h.bindServer(ctx, chi.URLParam(r, "server"))
	if err != nil {
		return err
	}
	u := user(r)
	sc := &serverCtx{Server: s}
	if err := h.bindResources(ctx, r, routes, sc); err != nil {
		return err
	}
	var sub models.Subuser
	err = h.DB.GetContext(ctx, &sub, "SELECT * FROM subusers WHERE server_id = ? AND user_id = ? LIMIT 1", s.ID, u.ID)
	if err == nil {
		sc.Subuser = &sub
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	notFound := api.NewError(http.StatusNotFound, "NotFoundHttpException", "The requested resource does not exist on this server.")
	if u.ID != s.OwnerID && !u.RootAdmin && sc.Subuser == nil {
		return notFound
	}
	var node models.Node
	if err := h.DB.GetContext(ctx, &node, "SELECT * FROM nodes WHERE id = ?", s.NodeID); err != nil {
		return err
	}
	sc.Node = &node
	var tr models.ServerTransfer
	// Server::transfer(): the latest transfer that has not finished.
	err = h.DB.GetContext(ctx, &tr, "SELECT * FROM server_transfers WHERE server_id = ? AND successful IS NULL ORDER BY id DESC LIMIT 1", s.ID)
	if err == nil {
		sc.Transfer = &tr
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	if conflict := stateConflict(sc); conflict != nil {
		route := routeName(r)
		if route != "view" {
			if (servers.IsSuspended(s) || node.MaintenanceMode) && route != "resources" {
				return conflict
			}
			if !u.RootAdmin || route != "ws" {
				return conflict
			}
		}
	}
	if err := belongsToServer(sc); err != nil {
		return err
	}
	next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, serverCtxKey{}, sc)))
	return nil
}

// routeName identifies the named routes AuthenticateServerAccess checks.
func routeName(r *http.Request) string {
	rest := strings.TrimPrefix(r.URL.Path, "/api/client/servers/"+chi.URLParam(r, "server"))
	switch strings.TrimSuffix(rest, "/") {
	case "":
		return "view"
	case "/websocket":
		return "ws"
	case "/resources":
		return "resources"
	}
	return ""
}

// stateConflict mirrors Server::validateCurrentState.
func stateConflict(sc *serverCtx) error {
	s := sc.Server
	msg := ""
	switch {
	case servers.IsSuspended(s):
		msg = "This server is currently suspended and the functionality requested is unavailable."
	case sc.Node.MaintenanceMode:
		msg = "The node of this server is currently under maintenance and the functionality requested is unavailable."
	case !servers.IsInstalled(s):
		msg = "This server has not yet completed its installation process, please try again later."
	case s.Status != nil && *s.Status == models.ServerStatusRestoringBackup:
		msg = "This server is currently restoring from a backup, please try again later."
	case sc.Transfer != nil:
		msg = "This server is currently being transferred to a new machine, please try again later."
	default:
		return nil
	}
	return api.NewError(http.StatusConflict, "ServerStateConflictException", msg)
}

// serverEvent starts an activity entry for a server route (ServerSubject).
func serverEvent(r *http.Request, event string) *activity.Entry {
	return activity.FromRequest(r, event).Actor(user(r).ID).Subject(models.MorphServer, uint64(srv(r).Server.ID))
}

// --- Transformers ---

type sftpDetails struct {
	IP   string `json:"ip"`
	Port uint16 `json:"port"`
}

type clientLimits struct {
	Memory      uint32  `json:"memory"`
	Swap        int32   `json:"swap"`
	Disk        uint32  `json:"disk"`
	IO          uint32  `json:"io"`
	CPU         uint32  `json:"cpu"`
	Threads     *string `json:"threads"`
	OOMDisabled bool    `json:"oom_disabled"`
}

type clientFeatureLimits struct {
	Databases   *uint32 `json:"databases"`
	Allocations *uint32 `json:"allocations"`
	Backups     uint32  `json:"backups"`
}

type clientServerAttrs struct {
	ServerOwner            bool                `json:"server_owner"`
	Identifier             string              `json:"identifier"`
	DeprecatedUUIDShort    string              `json:"__deprecated_uuid_short"`
	ServerIdentifier       string              `json:"server_identifier"`
	InternalID             uint32              `json:"internal_id"`
	UUID                   string              `json:"uuid"`
	Name                   string              `json:"name"`
	Node                   string              `json:"node"`
	IsNodeUnderMaintenance bool                `json:"is_node_under_maintenance"`
	SFTPDetails            sftpDetails         `json:"sftp_details"`
	Description            string              `json:"description"`
	Limits                 clientLimits        `json:"limits"`
	Invocation             string              `json:"invocation"`
	DockerImage            string              `json:"docker_image"`
	EggFeatures            json.RawMessage     `json:"egg_features"`
	FeatureLimits          clientFeatureLimits `json:"feature_limits"`
	Status                 *string             `json:"status"`
	IsSuspended            bool                `json:"is_suspended"`
	IsInstalling           bool                `json:"is_installing"`
	IsTransferring         bool                `json:"is_transferring"`
	SkipScripts            bool                `json:"skip_scripts"`
}

type clientAllocationAttrs struct {
	ID        uint32  `json:"id"`
	IP        string  `json:"ip"`
	IPAlias   *string `json:"ip_alias"`
	Port      uint32  `json:"port"`
	Notes     *string `json:"notes"`
	IsDefault bool    `json:"is_default"`
}

// allocationItem is the client AllocationTransformer. hideIP withholds IP
// addresses (privacy.KeyHideIPs); a host name alias stays visible.
func allocationItem(a *models.Allocation, s *models.Server, hideIP bool) api.Item {
	return api.NewItem("allocation", clientAllocationAttrs{a.ID, privacy.IP(a.IP, hideIP), privacy.IPPtr(a.IPAlias, hideIP), a.Port, a.Notes, s.AllocationID == a.ID})
}

type clientVariableAttrs struct {
	Name         string  `json:"name"`
	Description  string  `json:"description"`
	EnvVariable  string  `json:"env_variable"`
	DefaultValue string  `json:"default_value"`
	ServerValue  *string `json:"server_value"`
	IsEditable   bool    `json:"is_editable"`
	Rules        *string `json:"rules"`
}

func variableItem(v *servers.Variable) api.Item {
	return api.NewItem("egg_variable", clientVariableAttrs{v.Name, v.Description, v.EnvVariable, v.DefaultValue, v.ServerValue, v.UserEditable, v.Rules})
}

// hideIPs reports whether the request's user must not see IP addresses.
func (h *Handler) hideIPs(r *http.Request) bool {
	return privacy.HideIPsFor(r.Context(), h.Settings, user(r))
}

// maskedAllocation returns a, or a copy without its IP address when hide is
// set, for showing {{SERVER_IP}} in the startup command.
func maskedAllocation(a *models.Allocation, hide bool) *models.Allocation {
	if a == nil || !hide {
		return a
	}
	c := *a
	c.IP = privacy.IP(c.IP, true)
	return &c
}

// invocation is StartupCommandService::handle.
func invocation(s *models.Server, primary *models.Allocation, vars []servers.Variable, hideAll bool) string {
	pairs := []string{"{{SERVER_MEMORY}}", strconv.FormatUint(uint64(s.Memory), 10)}
	ip, port := "", ""
	if primary != nil {
		ip, port = primary.IP, strconv.FormatUint(uint64(primary.Port), 10)
	}
	pairs = append(pairs, "{{SERVER_IP}}", ip, "{{SERVER_PORT}}", port)
	for _, v := range vars {
		val := "[hidden]"
		if v.UserViewable && !hideAll {
			if v.ServerValue != nil {
				val = *v.ServerValue
			} else {
				val = v.DefaultValue
			}
		}
		pairs = append(pairs, "{{"+v.EnvVariable+"}}", val)
	}
	// str_replace with arrays replaces each pair in turn over the result.
	out := s.Startup
	for i := 0; i < len(pairs); i += 2 {
		out = strings.ReplaceAll(out, pairs[i], pairs[i+1])
	}
	return out
}

func (h *Handler) eggFeatures(ctx context.Context, eggID uint32) (json.RawMessage, error) {
	var egg models.Egg
	if err := h.DB.GetContext(ctx, &egg, "SELECT * FROM eggs WHERE id = ?", eggID); err != nil {
		return nil, err
	}
	feats := egg.Features
	if feats == nil && egg.ConfigFrom != nil {
		var parent models.Egg
		if err := h.DB.GetContext(ctx, &parent, "SELECT * FROM eggs WHERE id = ?", *egg.ConfigFrom); err == nil {
			feats = parent.Features
		}
	}
	if feats == nil {
		return json.RawMessage("null"), nil
	}
	return json.RawMessage(feats), nil
}

// serverItem is the client ServerTransformer, with its default includes
// (allocations, variables) and the requested ones (egg, subusers).
func (h *Handler) serverItem(ctx context.Context, viewer *models.User, s *models.Server, sub *models.Subuser, inc api.Includes) (api.Item, error) {
	sc := &serverCtx{Server: s, Subuser: sub}
	hideIP := privacy.HideIPsFor(ctx, h.Settings, viewer)
	var node models.Node
	if err := h.DB.GetContext(ctx, &node, "SELECT * FROM nodes WHERE id = ?", s.NodeID); err != nil {
		return api.Item{}, err
	}
	vars, err := servers.Variables(ctx, h.DB, s)
	if err != nil {
		return api.Item{}, err
	}
	var allocs []models.Allocation
	if err := h.DB.SelectContext(ctx, &allocs, "SELECT * FROM allocations WHERE server_id = ?", s.ID); err != nil {
		return api.Item{}, err
	}
	var primary *models.Allocation
	var primaryRow models.Allocation
	if err := h.DB.GetContext(ctx, &primaryRow, "SELECT * FROM allocations WHERE id = ?", s.AllocationID); err == nil {
		primary = &primaryRow
	} else if !errors.Is(err, sql.ErrNoRows) {
		return api.Item{}, err
	}
	feats, err := h.eggFeatures(ctx, s.EggID)
	if err != nil {
		return api.Item{}, err
	}
	var transferring int
	if err := h.DB.GetContext(ctx, &transferring, "SELECT COUNT(*) FROM server_transfers WHERE server_id = ? AND successful IS NULL", s.ID); err != nil {
		return api.Item{}, err
	}
	identifier := s.UUIDShort
	if h.Cfg.NewServerIdentifiers {
		identifier = models.Identifier("serv", s.UUID)
	}
	it := api.NewItem("server", clientServerAttrs{
		ServerOwner: viewer.ID == s.OwnerID, Identifier: identifier, DeprecatedUUIDShort: s.UUIDShort,
		ServerIdentifier: models.Identifier("serv", s.UUID), InternalID: s.ID, UUID: s.UUID, Name: s.Name,
		Node: node.Name, IsNodeUnderMaintenance: node.MaintenanceMode, SFTPDetails: sftpDetails{privacy.IP(node.FQDN, hideIP), node.DaemonSFTP},
		Description: s.Description,
		Limits:      clientLimits{s.Memory, s.Swap, s.Disk, s.IO, s.CPU, s.Threads, s.OOMDisabled},
		Invocation:  invocation(s, maskedAllocation(primary, hideIP), vars, !sc.can(viewer, PermStartupRead)), DockerImage: s.Image,
		EggFeatures: feats, FeatureLimits: clientFeatureLimits{s.DatabaseLimit, s.AllocationLimit, s.BackupLimit},
		Status: s.Status, IsSuspended: servers.IsSuspended(s), IsInstalling: !servers.IsInstalled(s),
		IsTransferring: transferring > 0, SkipScripts: s.SkipScripts,
	})

	// allocations (default include)
	list := api.List{Data: []api.Item{}}
	if !sc.can(viewer, PermAllocationRead) {
		if primary != nil {
			p := *primary
			p.Notes = nil
			list.Data = append(list.Data, allocationItem(&p, s, hideIP))
		}
	} else {
		for i := range allocs {
			list.Data = append(list.Data, allocationItem(&allocs[i], s, hideIP))
		}
	}
	it.With("allocations", list)

	// variables (default include)
	if !sc.can(viewer, PermStartupRead) {
		it.With("variables", api.Null{})
	} else {
		vl := api.List{Data: []api.Item{}}
		for i := range vars {
			if vars[i].UserViewable {
				vl.Data = append(vl.Data, variableItem(&vars[i]))
			}
		}
		it.With("variables", vl)
	}

	if inc.Has("egg") {
		var egg models.Egg
		if err := h.DB.GetContext(ctx, &egg, "SELECT * FROM eggs WHERE id = ?", s.EggID); err != nil {
			return it, err
		}
		it.With("egg", api.NewItem("egg", struct {
			UUID string `json:"uuid"`
			Name string `json:"name"`
		}{egg.UUID, egg.Name}))
	}
	if inc.Has("subusers") {
		if !sc.can(viewer, PermUserRead) {
			it.With("subusers", api.Null{})
		} else {
			subs, err := h.subuserItems(ctx, s.ID)
			if err != nil {
				return it, err
			}
			it.With("subusers", subs)
		}
	}
	return it, nil
}

// subuserItems lists a server's subusers with SubuserTransformer.
func (h *Handler) subuserItems(ctx context.Context, serverID uint32) (api.List, error) {
	var subs []models.Subuser
	if err := h.DB.SelectContext(ctx, &subs, "SELECT * FROM subusers WHERE server_id = ?", serverID); err != nil {
		return api.List{}, err
	}
	list := api.List{Data: []api.Item{}}
	for i := range subs {
		it, err := h.subuserItem(ctx, &subs[i])
		if err != nil {
			return list, err
		}
		list.Data = append(list.Data, it)
	}
	return list, nil
}

type subuserAttrs struct {
	userAttrs
	Permissions json.RawMessage `json:"permissions"`
}

func (h *Handler) subuserItem(ctx context.Context, s *models.Subuser) (api.Item, error) {
	var u models.User
	if err := h.DB.GetContext(ctx, &u, "SELECT * FROM users WHERE id = ?", s.UserID); err != nil {
		return api.Item{}, err
	}
	ua := userItem(&u).Attributes.(userAttrs)
	perms := json.RawMessage(s.Permissions)
	if len(perms) == 0 {
		perms = json.RawMessage("[]")
	}
	return api.NewItem("server_subuser", subuserAttrs{ua, perms}), nil
}

// --- Endpoints ---

// listServers is ClientController::index.
func (h *Handler) listServers(w http.ResponseWriter, r *http.Request) error {
	u := user(r)
	lq, err := api.ParseListQuery(r, api.ListOptions{
		Filters: []api.Filter{
			{Name: "uuid", Column: "servers.uuid"},
			{Name: "name", Column: "servers.name"},
			{Name: "description", Column: "servers.description"},
			{Name: "external_id", Column: "servers.external_id"},
			{Name: "*", Kind: api.FilterCallback, Callback: multiFieldServerFilter},
		},
	})
	if err != nil {
		return err
	}
	lq.PerPage = perPageMin(r.URL.Query().Get("per_page"), 50, 100)
	where := lq.Where
	args := lq.Args
	accessible := "SELECT servers.id FROM servers LEFT JOIN subusers ON subusers.server_id = servers.id WHERE servers.owner_id = ? OR subusers.user_id = ?"
	switch r.URL.Query().Get("type") {
	case "admin", "admin-all":
		if !u.RootAdmin {
			where = append(where, "1 = 2")
		} else if r.URL.Query().Get("type") == "admin" {
			where = append(where, "servers.id NOT IN ("+accessible+")")
			args = append(args, u.ID, u.ID)
		}
	case "owner":
		where = append(where, "servers.owner_id = ?")
		args = append(args, u.ID)
	default:
		where = append(where, "servers.id IN ("+accessible+")")
		args = append(args, u.ID, u.ID)
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := h.DB.GetContext(r.Context(), &total, "SELECT COUNT(*) FROM servers"+cond, args...); err != nil {
		return err
	}
	var rows []models.Server
	if err := h.DB.SelectContext(r.Context(), &rows, "SELECT servers.* FROM servers"+cond+lq.LimitSQL(), args...); err != nil {
		return err
	}
	inc := api.ParseIncludes(r.URL.Query().Get("include"))
	list := api.List{Data: []api.Item{}}
	for i := range rows {
		sub, err := h.subuserFor(r.Context(), rows[i].ID, u.ID)
		if err != nil {
			return err
		}
		it, err := h.serverItem(r.Context(), u, &rows[i], sub, inc)
		if err != nil {
			return err
		}
		list.Data = append(list.Data, it)
	}
	list.Meta = api.PaginationWithQuery(r, total, len(rows), lq.Page, lq.PerPage)
	api.WriteJSON(w, http.StatusOK, list)
	return nil
}

func (h *Handler) subuserFor(ctx context.Context, serverID, userID uint32) (*models.Subuser, error) {
	var sub models.Subuser
	err := h.DB.GetContext(ctx, &sub, "SELECT * FROM subusers WHERE server_id = ? AND user_id = ? LIMIT 1", serverID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &sub, err
}

// perPageMin is min($request->query('per_page', def), max).
func perPageMin(raw string, def, max int) int {
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 15
	}
	if n > max {
		return max
	}
	return n
}

var (
	ipv4PortRe = regexp.MustCompile(`^(?:[0-9]{1,3}\.){3}[0-9]{1,3}(\:\d{1,5})?$`)
	portOnlyRe = regexp.MustCompile(`^:\d{1,5}$`)
)

// multiFieldServerFilter is MultiFieldServerFilter (filter[*]).
func multiFieldServerFilter(value string) (string, []any) {
	if ipv4PortRe.MatchString(value) || portOnlyRe.MatchString(value) {
		if strings.HasPrefix(value, ":") {
			return "servers.id IN (SELECT server_id FROM allocations WHERE server_id IS NOT NULL AND port LIKE ?)", []any{value[1:] + "%"}
		}
		ip, port, hasPort := strings.Cut(value, ":")
		if hasPort {
			return "servers.id IN (SELECT server_id FROM allocations WHERE server_id IS NOT NULL AND ip = ? AND port LIKE ?)", []any{ip, port + "%"}
		}
		return "servers.id IN (SELECT server_id FROM allocations WHERE server_id IS NOT NULL AND ip = ?)", []any{ip}
	}
	return "(servers.uuid = ? OR servers.uuid LIKE ? OR servers.uuidShort = ? OR servers.external_id = ? OR LOWER(servers.name) LIKE ?)",
		[]any{value, value + "%", value, value, "%" + value + "%"}
}

// userPermissions is GetUserPermissionsService.
func userPermissions(sc *serverCtx, u *models.User) []string {
	return demo.ServerPermissions(u, ownPermissions(sc, u))
}

func ownPermissions(sc *serverCtx, u *models.User) []string {
	if u.RootAdmin || u.ID == sc.Server.OwnerID {
		p := []string{"*"}
		if u.RootAdmin {
			p = append(p, "admin.websocket.errors", "admin.websocket.install", "admin.websocket.transfer")
		}
		return p
	}
	if sc.Subuser == nil {
		return []string{}
	}
	return subuserPermissions(sc.Subuser)
}

func (h *Handler) viewServer(w http.ResponseWriter, r *http.Request) error {
	sc, u := srv(r), user(r)
	it, err := h.serverItem(r.Context(), u, sc.Server, sc.Subuser, api.ParseIncludes(r.URL.Query().Get("include")))
	if err != nil {
		return err
	}
	perms := userPermissions(sc, u)
	if perms == nil {
		perms = []string{}
	}
	it.Meta = map[string]any{"is_server_owner": u.ID == sc.Server.OwnerID, "user_permissions": perms}
	api.WriteJSON(w, http.StatusOK, it)
	return nil
}

func (h *Handler) websocket(w http.ResponseWriter, r *http.Request) error {
	sc, u := srv(r), user(r)
	if !sc.can(u, PermWebsocketConnect) {
		return api.Forbidden("You do not have permission to connect to this server's websocket.")
	}
	perms := userPermissions(sc, u)
	node := sc.Node
	if sc.Transfer != nil {
		if !slices.Contains(perms, "admin.websocket.transfer") {
			return api.Forbidden("You do not have permission to view server transfer logs.")
		}
		if sc.Transfer.Archived {
			var n models.Node
			if err := h.DB.GetContext(r.Context(), &n, "SELECT * FROM nodes WHERE id = ?", sc.Transfer.NewNode); err != nil {
				return err
			}
			node = &n
		}
	}
	token, err := h.nodeJWT(node, jwtOptions{
		Expires: time.Now().Add(10 * time.Minute), User: u, IdentifiedBy: strconv.FormatUint(uint64(u.ID), 10) + sc.Server.UUID,
		Claims: [][2]any{{"server_uuid", sc.Server.UUID}, {"permissions", demo.WebsocketPermissions(u, perms)}}, Scope: "websocket",
	})
	if err != nil {
		return err
	}
	socket := strings.Replace(strings.Replace(wings.BaseURL(node), "https://", "wss://", 1), "http://", "ws://", 1)
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": struct {
		Token  string `json:"token"`
		Socket string `json:"socket"`
	}{token, socket + "/api/servers/" + sc.Server.UUID + "/ws"}})
	return nil
}

type jwtOptions = wings.JWTOptions

// nodeJWT is NodeJWTService::handle.
func (h *Handler) nodeJWT(n *models.Node, o jwtOptions) (string, error) {
	return wings.NodeJWT(h.Enc, h.Cfg.AppURL, n, o)
}

// statsCache mirrors the 20 second cache of ResourceUtilizationController.
var statsCache sync.Map

type cachedStats struct {
	at   time.Time
	data map[string]any
}

func (h *Handler) resources(w http.ResponseWriter, r *http.Request) error {
	sc := srv(r)
	var data map[string]any
	if c, ok := statsCache.Load(sc.Server.UUID); ok && time.Since(c.(cachedStats).at) < 20*time.Second {
		data = c.(cachedStats).data
	} else {
		d, err := h.Wings.ServerDetails(r.Context(), sc.Node, sc.Server.UUID)
		if err != nil {
			return err
		}
		data = d
		statsCache.Store(sc.Server.UUID, cachedStats{time.Now(), d})
	}
	get := func(path string, def any) any {
		var cur any = data
		for _, p := range strings.Split(path, ".") {
			m, ok := cur.(map[string]any)
			if !ok {
				return def
			}
			if cur, ok = m[p]; !ok {
				return def
			}
		}
		if cur == nil {
			return def
		}
		return cur
	}
	res := orderedmap.New()
	res.Set("memory_bytes", get("utilization.memory_bytes", 0))
	res.Set("cpu_absolute", get("utilization.cpu_absolute", 0))
	res.Set("disk_bytes", get("utilization.disk_bytes", 0))
	res.Set("network_rx_bytes", get("utilization.network.rx_bytes", 0))
	res.Set("network_tx_bytes", get("utilization.network.tx_bytes", 0))
	res.Set("uptime", get("utilization.uptime", 0))
	attrs := orderedmap.New()
	attrs.Set("current_state", get("state", "stopped"))
	attrs.Set("is_suspended", get("is_suspended", false))
	attrs.Set("resources", res)
	api.WriteJSON(w, http.StatusOK, api.NewItem("stats", attrs))
	return nil
}

func (h *Handler) serverActivity(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermActivityRead); err != nil {
		return err
	}
	sc := srv(r)
	extra := ""
	var args []any
	if h.Cfg.HideAdminActivity {
		owners := []any{sc.Server.OwnerID}
		var subIDs []uint32
		if err := h.DB.SelectContext(r.Context(), &subIDs, "SELECT user_id FROM subusers WHERE server_id = ?", sc.Server.ID); err != nil {
			return err
		}
		for _, id := range subIDs {
			owners = append(owners, id)
		}
		extra = " AND NOT EXISTS (SELECT 1 FROM users WHERE activity_logs.actor_type = 'user' AND users.id = activity_logs.actor_id AND users.root_admin = 1 AND users.id NOT IN (" + strings.TrimSuffix(strings.Repeat("?,", len(owners)), ",") + "))"
		args = owners
	}
	return h.activityPage(w, r, models.MorphServer, uint64(sc.Server.ID), extra, args...)
}

func (h *Handler) command(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermControlConsole); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "command", Rules: "required|string|min:1"}}); err != nil {
		return err
	}
	sc := srv(r)
	if err := h.Wings.Commands(r.Context(), sc.Node, sc.Server.UUID, []string{in.String("command")}); err != nil {
		var ae *api.Error
		if errors.As(err, &ae) && wings.StatusOf(err) == http.StatusBadGateway {
			return api.NewError(http.StatusBadGateway, "HttpException", "Server must be online in order to send commands.")
		}
		return err
	}
	h.log(r, serverEvent(r, "server:console.command").Property("command", in.String("command")))
	api.NoContent(w)
	return nil
}

func powerPermission(signal string) string {
	switch strings.TrimSpace(signal) {
	case "start":
		return PermControlStart
	case "stop", "kill":
		return PermControlStop
	case "restart":
		return PermControlRestart
	}
	return "__invalid"
}

func (h *Handler) power(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := authorize(r, powerPermission(in.String("signal"))); err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "signal", Rules: "required|string|in:start,stop,restart,kill"}}); err != nil {
		return err
	}
	sc := srv(r)
	if err := h.Wings.Power(r.Context(), sc.Node, sc.Server.UUID, in.String("signal")); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:power."+strings.ToLower(in.String("signal"))))
	api.NoContent(w)
	return nil
}
