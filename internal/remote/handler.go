// Package remote implements Pterodactyl's Wings API (/api/remote): the
// endpoints Wings calls on the panel, authenticated with a node's daemon
// token.
package remote

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/activity"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/backups"
	"github.com/sylphiras/phoenix-panel/internal/config"
	"github.com/sylphiras/phoenix-panel/internal/crypto/laravel"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/notify"
	"github.com/sylphiras/phoenix-panel/internal/orderedmap"
	"github.com/sylphiras/phoenix-panel/internal/servers"
	"github.com/sylphiras/phoenix-panel/internal/wings"
)

// Handler serves /api/remote.
type Handler struct {
	DB       *sqlx.DB
	Enc      *laravel.Encrypter
	Log      *slog.Logger
	Cfg      *config.Config
	Activity *activity.Logger
	Wings    *wings.Client
	Backups  *backups.Service
	Notify   *notify.Notifier

	sftpAttempts *api.Attempts
}

type ctxKey struct{}

func node(r *http.Request) *models.Node { return r.Context().Value(ctxKey{}).(*models.Node) }

func (h *Handler) w(f api.HandlerFunc) http.HandlerFunc { return api.Wrap(h.Log, f) }

// Routes registers routes/api-remote.php.
func (h *Handler) Routes(r chi.Router) {
	h.sftpAttempts = &api.Attempts{Name: "sftp-login", Max: 5, Decay: time.Minute}
	r.Group(func(r chi.Router) {
		r.Use(h.authenticate)
		r.Post("/sftp/auth", h.w(h.sftpAuth))
		r.Get("/servers", h.w(h.listServers))
		r.Post("/servers/reset", h.w(h.resetState))
		r.Post("/activity", h.w(h.processActivity))
		r.Get("/servers/{uuid}", h.w(h.serverDetails))
		r.Get("/servers/{uuid}/install", h.w(h.installDetails))
		r.Post("/servers/{uuid}/install", h.w(h.installStatus))
		r.Post("/servers/{uuid}/transfer/failure", h.w(h.transferFailure))
		r.Post("/servers/{uuid}/transfer/success", h.w(h.transferSuccess))
		r.Get("/backups/{backup}", h.w(h.backupUpload))
		r.Post("/backups/{backup}", h.w(h.backupStatus))
		r.Post("/backups/{backup}/restore", h.w(h.backupRestore))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		rctx := chi.RouteContext(req.Context())
		var allowed []string
		for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			if r.Match(chi.NewRouteContext(), m, rctx.RoutePath) {
				allowed = append(allowed, m)
			}
		}
		if len(allowed) > 0 && allowed[0] == http.MethodGet {
			allowed = append([]string{http.MethodGet, http.MethodHead}, allowed[1:]...)
			if len(allowed) > 2 && allowed[2] == http.MethodHead {
				allowed = append(allowed[:2], allowed[3:]...)
			}
		}
		api.WriteError(w, req, nil, api.NewError(http.StatusMethodNotAllowed, "MethodNotAllowedHttpException",
			fmt.Sprintf("The %s method is not supported for route %s. Supported methods: %s.", req.Method, strings.TrimPrefix(req.URL.Path, "/"), strings.Join(allowed, ", "))))
	})
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		api.WriteError(w, req, nil, api.RouteNotFound(req.URL.Path))
	})
}

// bearerToken is Request::bearerToken.
func bearerToken(r *http.Request) (string, bool) {
	header := r.Header.Get("Authorization")
	pos := strings.LastIndex(strings.ToLower(header), "bearer ")
	if pos < 0 {
		return "", false
	}
	header = header[pos+7:]
	if i := strings.Index(header, ","); i >= 0 {
		header = header[:i]
	}
	return header, true
}

// authenticate is DaemonAuthenticate.
func (h *Handler) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer, ok := bearerToken(r)
		if !ok {
			e := api.NewError(http.StatusUnauthorized, "HttpException", "Access to this endpoint must include an Authorization header.")
			e.Headers = map[string]string{"WWW-Authenticate": "Bearer"}
			api.WriteError(w, r, nil, e)
			return
		}
		parts := strings.Split(bearer, ".")
		if len(parts) != 2 || phpEmpty(parts[0]) || phpEmpty(parts[1]) {
			api.WriteError(w, r, nil, api.BadRequest("The Authorization header provided was not in a valid format."))
			return
		}
		var n models.Node
		err := h.DB.GetContext(r.Context(), &n, "SELECT * FROM nodes WHERE daemon_token_id = ? LIMIT 1", parts[0])
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			api.WriteError(w, r, h.Log, err)
			return
		}
		if err == nil {
			token, derr := h.Enc.DecryptString(n.DaemonToken)
			if derr != nil {
				api.WriteError(w, r, h.Log, derr)
				return
			}
			if subtle.ConstantTimeCompare([]byte(token), []byte(parts[1])) == 1 {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, &n)))
				return
			}
		}
		api.WriteError(w, r, nil, api.Forbidden("You are not authorized to access this resource."))
	})
}

func phpEmpty(s string) bool { return s == "" || s == "0" }

var (
	errRecordNotFound = api.NewError(http.StatusNotFound, "RecordNotFoundException", "")
	errNodeForbidden  = api.NewError(http.StatusForbidden, "HttpForbiddenException", "Requesting node does not have permission to access this server.")
)

// serverByUUID is ServerRepository::getByUuid.
func (h *Handler) serverByUUID(ctx context.Context, uuid string) (*models.Server, error) {
	var s models.Server
	err := h.DB.GetContext(ctx, &s, "SELECT * FROM servers WHERE (uuidShort = ? OR uuid = ?) LIMIT 1", uuid, uuid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errRecordNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// transfer is Server::transfer: the latest unfinished transfer.
func (h *Handler) transfer(ctx context.Context, serverID uint32) (*models.ServerTransfer, error) {
	var tr models.ServerTransfer
	err := h.DB.GetContext(ctx, &tr, "SELECT * FROM server_transfers WHERE server_id = ? AND successful IS NULL ORDER BY id DESC LIMIT 1", serverID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &tr, nil
}

func (h *Handler) validator() *api.Validator { return &api.Validator{DB: h.DB} }

// --- Servers ---

func (h *Handler) serverDetails(w http.ResponseWriter, r *http.Request) error {
	n := node(r)
	s, err := h.serverByUUID(r.Context(), chi.URLParam(r, "uuid"))
	if err != nil {
		return err
	}
	tr, err := h.transfer(r.Context(), s.ID)
	if err != nil {
		return err
	}
	valid := n.ID == s.NodeID
	if tr != nil {
		valid = n.ID == tr.OldNode || n.ID == tr.NewNode
	}
	if !valid {
		return errNodeForbidden
	}
	out, err := serverConfiguration(r.Context(), h.DB, s, false)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, out)
	return nil
}

// phpIntval is (int) on a request value.
func phpIntval(v any) int64 {
	switch t := v.(type) {
	case bool:
		if t {
			return 1
		}
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return floatToInt(f)
	case string:
		m := leadingNumberRe.FindString(strings.TrimLeft(t, " \t\n\r\v\f"))
		if m == "" {
			return 0
		}
		if i, err := strconv.ParseInt(m, 10, 64); err == nil {
			return i
		}
		f, _ := strconv.ParseFloat(m, 64)
		return floatToInt(f)
	case []any:
		if len(t) > 0 {
			return 1
		}
	case map[string]any:
		if len(t) > 0 {
			return 1
		}
	}
	return 0
}

var leadingNumberRe = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?`)

func floatToInt(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f >= math.MaxInt64 || f <= math.MinInt64 {
		return 0
	}
	return int64(f)
}

// pageParam is Paginator::resolveCurrentPage.
func pageParam(in api.Input) int64 {
	s, ok := in["page"].(string)
	if !ok {
		if n, isNum := in["page"].(json.Number); isNum {
			s = n.String()
		} else {
			return 1
		}
	}
	p, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || p < 1 {
		return 1
	}
	return p
}

// listServers is ServerDetailsController::list: a Laravel resource
// collection with length-aware pagination.
func (h *Handler) listServers(w http.ResponseWriter, r *http.Request) error {
	n := node(r)
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	perPage := int64(50)
	if v, ok := in["per_page"]; ok {
		perPage = phpIntval(v)
	}
	if perPage == 0 {
		perPage = 15
	}
	page := pageParam(in)

	var total int64
	if err := h.DB.GetContext(r.Context(), &total, "SELECT COUNT(*) FROM servers WHERE node_id = ?", n.ID); err != nil {
		return err
	}
	var list []models.Server
	if total > 0 {
		q := "SELECT * FROM servers WHERE node_id = ?"
		args := []any{n.ID}
		if perPage >= 0 {
			q += " LIMIT ? OFFSET ?"
			off := (page - 1) * perPage
			if off < 0 {
				off = 0
			}
			args = append(args, perPage, off)
		} else if page > 1 {
			// A negative limit is ignored, but the offset still applies.
			q += " LIMIT 18446744073709551615 OFFSET 0"
		}
		if err := h.DB.SelectContext(r.Context(), &list, q, args...); err != nil {
			return err
		}
	}
	data := make([]any, 0, len(list))
	for i := range list {
		c, err := serverConfiguration(r.Context(), h.DB, &list[i], true)
		if err != nil {
			return err
		}
		data = append(data, c)
	}
	out := orderedmap.New()
	out.Set("data", data)
	links, meta := laravelPagination(api.RequestURL(r), total, int64(len(data)), page, perPage)
	out.Set("links", links)
	out.Set("meta", meta)
	api.WriteJSON(w, http.StatusOK, out)
	return nil
}

// laravelPagination builds the "links" and "meta" blocks of a paginated
// Laravel API resource (PaginatedResourceResponse).
func laravelPagination(path string, total, count, page, perPage int64) (*orderedmap.Map, *orderedmap.Map) {
	lastPage := int64(1)
	if perPage != 0 {
		if lp := int64(math.Ceil(float64(total) / float64(perPage))); lp > 1 {
			lastPage = lp
		}
	}
	url := func(p int64) string {
		if p <= 0 {
			p = 1
		}
		return path + "?page=" + strconv.FormatInt(p, 10)
	}
	var prev, next any
	if page > 1 {
		prev = url(page - 1)
	}
	hasMore := page < lastPage
	if hasMore {
		next = url(page + 1)
	}
	var from, to any
	if count > 0 {
		f := (page-1)*perPage + 1
		from, to = f, f+count-1
	}

	pageLinks := []any{}
	link := func(u any, label string, p any, active bool) *orderedmap.Map {
		m := orderedmap.New()
		m.Set("url", u)
		m.Set("label", label)
		if p != "omit" {
			m.Set("page", p)
		}
		m.Set("active", active)
		return m
	}
	var prevPage, nextPage any
	if page > 1 {
		prevPage = page - 1
	}
	if hasMore {
		nextPage = page + 1
	}
	pageLinks = append(pageLinks, link(prev, "&laquo; Previous", prevPage, false))
	for _, el := range urlWindow(page, lastPage) {
		if el == 0 {
			pageLinks = append(pageLinks, link(nil, "...", "omit", false))
			continue
		}
		pageLinks = append(pageLinks, link(url(el), strconv.FormatInt(el, 10), el, page == el))
	}
	pageLinks = append(pageLinks, link(next, "Next &raquo;", nextPage, false))

	links := orderedmap.New()
	links.Set("first", url(1))
	links.Set("last", url(lastPage))
	links.Set("prev", prev)
	links.Set("next", next)

	meta := orderedmap.New()
	meta.Set("current_page", page)
	meta.Set("from", from)
	meta.Set("last_page", lastPage)
	meta.Set("links", pageLinks)
	meta.Set("path", path)
	meta.Set("per_page", perPage)
	meta.Set("to", to)
	meta.Set("total", total)
	return links, meta
}

// urlWindow is Laravel's UrlWindow with onEachSide = 3; 0 stands for "...".
func urlWindow(current, last int64) []int64 {
	const onEachSide = 3
	rng := func(a, b int64) []int64 {
		var out []int64
		for i := a; i <= b; i++ {
			out = append(out, i)
		}
		return out
	}
	if last < onEachSide*2+8 {
		return rng(1, last)
	}
	window := int64(onEachSide + 4)
	var out []int64
	switch {
	case current <= window:
		out = append(rng(1, window+onEachSide), 0)
		out = append(out, rng(last-1, last)...)
	case current > last-window:
		out = append(rng(1, 2), 0)
		out = append(out, rng(last-(window+(onEachSide-1)), last)...)
	default:
		out = append(rng(1, 2), 0)
		out = append(out, rng(current-onEachSide, current+onEachSide)...)
		out = append(out, 0)
		out = append(out, rng(last-1, last)...)
	}
	return out
}

// resetState is ServerDetailsController::resetState.
func (h *Handler) resetState(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	n := node(r)
	var list []models.Server
	if err := h.DB.SelectContext(ctx, &list, "SELECT * FROM servers WHERE node_id = ? AND status = ?", n.ID, models.ServerStatusRestoringBackup); err != nil {
		return err
	}
	var entries []*activity.Entry
	for _, s := range list {
		// The latest "restore-started" event of the server, then its backup subject.
		var logID uint64
		err := h.DB.GetContext(ctx, &logID, `SELECT activity_logs.id FROM activity_logs
			INNER JOIN activity_log_subjects ON activity_log_subjects.activity_log_id = activity_logs.id
			WHERE activity_log_subjects.subject_type = ? AND activity_log_subjects.subject_id = ?
			AND activity_logs.event = 'server:backup.restore-started'
			ORDER BY activity_logs.timestamp DESC LIMIT 1`, models.MorphServer, s.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var backupID uint64
		err = h.DB.GetContext(ctx, &backupID, "SELECT subject_id FROM activity_log_subjects WHERE activity_log_id = ? AND subject_type = ? LIMIT 1", logID, models.MorphBackup)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var b models.Backup
		// The subject relation includes soft-deleted backups.
		if err := h.DB.GetContext(ctx, &b, "SELECT * FROM backups WHERE id = ?", backupID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("restore subject backup %d is missing", backupID)
			}
			return err
		}
		entries = append(entries, activity.FromRequest(r, "server:backup.restore-failed").
			Subject(models.MorphServer, uint64(s.ID)).Subject(models.MorphBackup, b.ID).Property("name", b.Name))
	}
	for _, e := range entries {
		if err := h.Activity.Log(ctx, e); err != nil {
			return err
		}
	}
	if _, err := h.DB.ExecContext(ctx, "UPDATE servers SET status = NULL, updated_at = ? WHERE node_id = ? AND status IN (?, ?)",
		time.Now().UTC(), n.ID, models.ServerStatusInstalling, models.ServerStatusRestoringBackup); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// --- Installation ---

func (h *Handler) installDetails(w http.ResponseWriter, r *http.Request) error {
	s, err := h.serverByUUID(r.Context(), chi.URLParam(r, "uuid"))
	if err != nil {
		return err
	}
	var egg models.Egg
	if err := h.DB.GetContext(r.Context(), &egg, "SELECT * FROM eggs WHERE id = ?", s.EggID); err != nil {
		return err
	}
	if s.NodeID != node(r).ID {
		return errNodeForbidden
	}
	re, err := servers.ResolveEgg(r.Context(), h.DB, &egg)
	if err != nil {
		return err
	}
	out := orderedmap.New()
	out.Set("container_image", re.ScriptContainer)
	out.Set("entrypoint", re.ScriptEntry)
	out.Set("script", re.ScriptInstall)
	api.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (h *Handler) installStatus(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(ctx, in, api.Rules{
		{Field: "successful", Rules: "present|boolean"},
		{Field: "reinstall", Rules: "sometimes|boolean"},
	}); err != nil {
		return err
	}
	s, err := h.serverByUUID(ctx, chi.URLParam(r, "uuid"))
	if err != nil {
		return err
	}
	if s.NodeID != node(r).ID {
		return errNodeForbidden
	}
	var status *string
	if !inputBoolean(in["successful"]) {
		st := models.ServerStatusInstallFailed
		if inputBoolean(in["reinstall"]) {
			st = models.ServerStatusReinstallFail
		}
		status = &st
	}
	if s.Status != nil && *s.Status == models.ServerStatusSuspended {
		st := models.ServerStatusSuspended
		status = &st
	}
	now := time.Now().UTC()
	if _, err := h.DB.ExecContext(ctx, "UPDATE servers SET status = ?, installed_at = ?, updated_at = ? WHERE id = ?", status, now, now, s.ID); err != nil {
		return err
	}
	initial := s.InstalledAt == nil
	if (initial && h.Cfg.SendInstallNotification) || (!initial && h.Cfg.SendReinstallNotification) {
		if h.Notify != nil {
			var owner models.User
			if err := h.DB.GetContext(ctx, &owner, "SELECT * FROM users WHERE id = ?", s.OwnerID); err == nil {
				h.Notify.ServerInstalled(&owner, s.Name)
			}
		}
	}
	api.NoContent(w)
	return nil
}

// inputBoolean is Request::boolean().
func inputBoolean(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case json.Number:
		f, err := t.Float64()
		return err == nil && f == 1
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "on", "yes":
			return true
		}
	}
	return false
}

// --- Transfers ---

func (h *Handler) transferFor(r *http.Request) (*models.Server, *models.ServerTransfer, error) {
	s, err := h.serverByUUID(r.Context(), chi.URLParam(r, "uuid"))
	if err != nil {
		return nil, nil, err
	}
	tr, err := h.transfer(r.Context(), s.ID)
	if err != nil {
		return nil, nil, err
	}
	if tr == nil {
		return nil, nil, api.Conflict("Server is not being transferred.")
	}
	return s, tr, nil
}

func allocationIDs(primary uint32, extra models.JSON) []any {
	ids := []any{primary}
	var more []any
	if len(extra) > 0 {
		dec := json.NewDecoder(strings.NewReader(string(extra)))
		dec.UseNumber()
		_ = dec.Decode(&more)
	}
	return append(ids, more...)
}

func inQuery(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func (h *Handler) transferFailure(w http.ResponseWriter, r *http.Request) error {
	_, tr, err := h.transferFor(r)
	if err != nil {
		return err
	}
	n := node(r)
	if n.ID != tr.NewNode && n.ID != tr.OldNode {
		return errNodeForbidden
	}
	tx, err := h.DB.BeginTxx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	now := time.Now().UTC()
	if _, err := tx.ExecContext(r.Context(), "UPDATE server_transfers SET successful = 0, updated_at = ? WHERE id = ?", now, tr.ID); err != nil {
		return err
	}
	ids := allocationIDs(tr.NewAllocation, tr.NewAdditionalAllocations)
	if _, err := tx.ExecContext(r.Context(), "UPDATE allocations SET server_id = NULL, updated_at = ? WHERE id IN ("+inQuery(len(ids))+")", append([]any{now}, ids...)...); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

func (h *Handler) transferSuccess(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	s, tr, err := h.transferFor(r)
	if err != nil {
		return err
	}
	if node(r).ID != tr.NewNode {
		return errNodeForbidden
	}
	tx, err := h.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	now := time.Now().UTC()
	ids := allocationIDs(tr.OldAllocation, tr.OldAdditionalAllocations)
	if _, err := tx.ExecContext(ctx, "UPDATE allocations SET server_id = NULL, updated_at = ? WHERE id IN ("+inQuery(len(ids))+")", append([]any{now}, ids...)...); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE servers SET allocation_id = ?, node_id = ?, updated_at = ? WHERE id = ?", tr.NewAllocation, tr.NewNode, now, s.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE server_transfers SET successful = 1, updated_at = ? WHERE id = ?", now, tr.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	var old models.Node
	if err := h.DB.GetContext(ctx, &old, "SELECT * FROM nodes WHERE id = ?", tr.OldNode); err != nil {
		return err
	}
	if h.Wings != nil {
		if err := h.Wings.DeleteServer(ctx, &old, s.UUID); err != nil {
			// Only connection errors are caught upstream.
			var ae *api.Error
			if !errors.As(err, &ae) || ae.Code != "DaemonConnectionException" {
				return err
			}
			h.Log.Warn("could not delete transferred server from its old node", "transfer_id", tr.ID, "error", err)
		}
	}
	api.NoContent(w)
	return nil
}
