package alerts

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
)

// Scope decides which webhooks a request manages: nil for the panel-wide
// ones, or a server ID. It returns an error to refuse the request.
type Scope func(r *http.Request) (*uint32, error)

// View is a webhook as the API shows it. The URL is shown shortened,
// because Discord webhook URLs carry a secret token.
type View struct {
	ID              uint32     `json:"id"`
	Name            string     `json:"name"`
	URLHint         string     `json:"url_hint"`
	Format          string     `json:"format"`
	Events          []string   `json:"events"`
	CPUThreshold    *int64     `json:"cpu_threshold"`
	MemoryThreshold *int64     `json:"memory_threshold"`
	DiskThreshold   *int64     `json:"disk_threshold"`
	Enabled         bool       `json:"enabled"`
	LastSentAt      *time.Time `json:"last_sent_at"`
	LastStatus      *int64     `json:"last_status"`
	LastError       *string    `json:"last_error"`
	CreatedAt       *time.Time `json:"created_at"`
	// Secret signs JSON webhooks' requests (X-Phoenix-Signature).
	Secret string `json:"secret,omitempty"`
}

// LogEntry is a sent alert.
type LogEntry struct {
	ID        uint64    `db:"id" json:"id"`
	Event     string    `db:"event" json:"event"`
	Title     string    `db:"title" json:"title"`
	Message   string    `db:"message" json:"message"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

func (s *Service) view(h *Webhook) View {
	hint := ""
	if raw, err := s.Enc.DecryptString(h.URL); err == nil {
		hint = URLHint(raw)
	}
	events := []string{}
	for _, e := range strings.Split(h.Events, ",") {
		if e = strings.TrimSpace(e); e != "" {
			events = append(events, e)
		}
	}
	return View{ID: h.ID, Name: h.Name, URLHint: hint, Format: h.Format, Events: events, CPUThreshold: h.CPUThreshold,
		MemoryThreshold: h.MemoryThreshold, DiskThreshold: h.DiskThreshold, Enabled: h.Enabled, LastSentAt: h.LastSentAt,
		LastStatus: h.LastStatus, LastError: h.LastError, CreatedAt: h.CreatedAt, Secret: s.secretFor(h)}
}

func (s *Service) secretFor(h *Webhook) string {
	if h.Format != FormatJSON {
		return ""
	}
	return s.Secret(h)
}

// URLHint shortens a webhook URL to its host and the start of its path.
func URLHint(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	p := u.Path
	if len(p) > 24 {
		p = p[:24] + "…"
	}
	return u.Scheme + "://" + u.Host + p
}

// Routes registers the webhook endpoints: GET /, POST /, PATCH /{webhook},
// DELETE /{webhook} and POST /{webhook}/test. The caller authenticates the
// request; scope decides which webhooks it sees.
func (s *Service) Routes(r chi.Router, scope Scope) {
	w := func(f func(http.ResponseWriter, *http.Request, *uint32) error) http.HandlerFunc {
		return api.Wrap(s.Log, func(w http.ResponseWriter, r *http.Request) error {
			id, err := scope(r)
			if err != nil {
				return err
			}
			return f(w, r, id)
		})
	}
	r.Get("/", w(s.list))
	r.Post("/", w(s.store))
	r.Patch("/{webhook}", w(s.update))
	r.Delete("/{webhook}", w(s.destroy))
	r.Post("/{webhook}/test", w(s.test))
}

func scopeSQL(serverID *uint32) (string, []any) {
	if serverID == nil {
		return "server_id IS NULL", nil
	}
	return "server_id = ?", []any{*serverID}
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, serverID *uint32) error {
	ctx := r.Context()
	where, args := scopeSQL(serverID)
	var hooks []Webhook
	if err := s.DB.SelectContext(ctx, &hooks, "SELECT * FROM phoenix_alert_webhooks WHERE "+where+" ORDER BY id", args...); err != nil {
		return err
	}
	views := make([]View, 0, len(hooks))
	for i := range hooks {
		views = append(views, s.view(&hooks[i]))
	}
	recent := []LogEntry{}
	q := "SELECT id, event, title, message, created_at FROM phoenix_alert_log"
	if serverID != nil {
		q += " WHERE server_id = ?"
	}
	if err := s.DB.SelectContext(ctx, &recent, q+" ORDER BY id DESC LIMIT 20", args...); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"webhooks": views, "recent": recent, "defaults": ReadDefaults(ctx, s.Settings), "events": Events,
		"max_webhooks": maxFor(serverID),
	}})
	return nil
}

func maxFor(serverID *uint32) int {
	if serverID == nil {
		return 50
	}
	return MaxServerWebhooks
}

func fieldError(field, detail string) error {
	return api.MergeValidation(nil, []api.ErrorObject{{Code: "ValidationException", Status: "422", Detail: detail,
		Meta: api.ValidationMeta{SourceField: field, Rule: "invalid"}}})
}

type input struct {
	name, url, format, events string
	cpu, memory, disk         *int64
	enabled                   bool
}

func (s *Service) read(r *http.Request, serverID *uint32, creating bool) (*input, api.Input, error) {
	in, err := api.ReadInput(r)
	if err != nil {
		return nil, nil, err
	}
	req := "required"
	if !creating {
		req = "sometimes|required"
	}
	rules := api.Rules{
		{Field: "name", Rules: req + "|string|min:1|max:191"},
		{Field: "url", Rules: "sometimes|nullable|string|max:500"},
		{Field: "format", Rules: req + "|string|in:discord,json"},
		{Field: "events", Rules: req + "|array|min:1"},
		{Field: "cpu_threshold", Rules: "sometimes|nullable|integer|between:1,100"},
		{Field: "memory_threshold", Rules: "sometimes|nullable|integer|between:1,100"},
		{Field: "disk_threshold", Rules: "sometimes|nullable|integer|between:1,100"},
		{Field: "enabled", Rules: "sometimes|boolean"},
	}
	if err := (&api.Validator{DB: s.DB}).Validate(r.Context(), in, rules); err != nil {
		return nil, nil, err
	}
	out := &input{name: strings.TrimSpace(in.String("name")), url: strings.TrimSpace(in.String("url")), format: in.String("format"),
		cpu: in.IntPtr("cpu_threshold"), memory: in.IntPtr("memory_threshold"), disk: in.IntPtr("disk_threshold"), enabled: true}
	if in.Has("enabled") {
		out.enabled = in.Bool("enabled")
	}
	if creating && out.url == "" {
		return nil, nil, fieldError("url", "The URL field is required.")
	}
	if out.url != "" {
		if err := ValidateURL(out.url, serverID != nil); err != nil {
			return nil, nil, fieldError("url", "The URL "+err.Error()+".")
		}
	}
	if in.Has("events") {
		raw, _ := in.Get("events")
		list, _ := raw.([]any)
		var events []string
		for _, e := range list {
			v, _ := e.(string)
			if !slices.Contains(Events, v) {
				return nil, nil, fieldError("events", "The events must be one of "+strings.Join(Events, ", ")+".")
			}
			if !slices.Contains(events, v) {
				events = append(events, v)
			}
		}
		out.events = strings.Join(events, ",")
	}
	return out, in, nil
}

func (s *Service) store(w http.ResponseWriter, r *http.Request, serverID *uint32) error {
	ctx := r.Context()
	in, _, err := s.read(r, serverID, true)
	if err != nil {
		return err
	}
	where, args := scopeSQL(serverID)
	var count int
	if err := s.DB.GetContext(ctx, &count, "SELECT COUNT(*) FROM phoenix_alert_webhooks WHERE "+where, args...); err != nil {
		return err
	}
	if count >= maxFor(serverID) {
		return api.Display("DisplayException", "This server already has the most webhooks it can have ("+strconv.Itoa(maxFor(serverID))+").")
	}
	enc, err := s.Enc.EncryptString(in.url)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO phoenix_alert_webhooks (server_id, name, url, format, events, cpu_threshold, memory_threshold, disk_threshold, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, serverID, in.name, enc, in.format, in.events, in.cpu, in.memory, in.disk, in.enabled, now, now)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	h, err := s.find(ctx, serverID, strconv.FormatInt(id, 10))
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": s.view(h)})
	return nil
}

func (s *Service) find(ctx context.Context, serverID *uint32, param string) (*Webhook, error) {
	id, err := strconv.ParseUint(param, 10, 32)
	if err != nil {
		return nil, api.ErrNotFound
	}
	where, args := scopeSQL(serverID)
	var h Webhook
	if err := s.DB.GetContext(ctx, &h, "SELECT * FROM phoenix_alert_webhooks WHERE id = ? AND "+where, append([]any{id}, args...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, api.ErrNotFound
		}
		return nil, err
	}
	return &h, nil
}

func (s *Service) update(w http.ResponseWriter, r *http.Request, serverID *uint32) error {
	ctx := r.Context()
	h, err := s.find(ctx, serverID, chi.URLParam(r, "webhook"))
	if err != nil {
		return err
	}
	in, raw, err := s.read(r, serverID, false)
	if err != nil {
		return err
	}
	if raw.Has("name") {
		h.Name = in.name
	}
	if raw.Has("format") {
		h.Format = in.format
	}
	if raw.Has("events") {
		h.Events = in.events
	}
	if raw.Has("cpu_threshold") {
		h.CPUThreshold = in.cpu
	}
	if raw.Has("memory_threshold") {
		h.MemoryThreshold = in.memory
	}
	if raw.Has("disk_threshold") {
		h.DiskThreshold = in.disk
	}
	if raw.Has("enabled") {
		h.Enabled = in.enabled
	}
	// An empty URL keeps the stored one.
	if in.url != "" {
		if h.URL, err = s.Enc.EncryptString(in.url); err != nil {
			return err
		}
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE phoenix_alert_webhooks SET name = ?, url = ?, format = ?, events = ?, cpu_threshold = ?,
		memory_threshold = ?, disk_threshold = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		h.Name, h.URL, h.Format, h.Events, h.CPUThreshold, h.MemoryThreshold, h.DiskThreshold, h.Enabled, s.now().UTC(), h.ID); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": s.view(h)})
	return nil
}

func (s *Service) destroy(w http.ResponseWriter, r *http.Request, serverID *uint32) error {
	h, err := s.find(r.Context(), serverID, chi.URLParam(r, "webhook"))
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(r.Context(), "DELETE FROM phoenix_alert_webhooks WHERE id = ?", h.ID); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// test sends a test alert and returns the outcome.
func (s *Service) test(w http.ResponseWriter, r *http.Request, serverID *uint32) error {
	ctx := r.Context()
	h, err := s.find(ctx, serverID, chi.URLParam(r, "webhook"))
	if err != nil {
		return err
	}
	a := Alert{Kind: KindTest, Level: LevelInfo, Title: "Test alert from " + s.appName(ctx),
		Message: "This webhook is set up. Phoenix will send alerts for: " + describeEvents(h.Events) + ".", Time: s.now().UTC()}
	if serverID != nil {
		var srv serverRow
		if err := s.DB.GetContext(ctx, &srv, "SELECT "+serverCols+" FROM servers WHERE id = ?", *serverID); err == nil {
			a.Server, a.URL = srv.ref(), s.serverURL(srv.Identifier)
		}
	}
	res := s.Send(ctx, h, a)
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": res})
	return nil
}

func describeEvents(events string) string {
	names := map[string]string{EventCrash: "server crashes", EventUsage: "high CPU, memory or disk use", EventNode: "nodes going offline",
		EventPower: "starts and stops", EventBackup: "backups", EventAccess: "subuser changes", EventChanges: "reinstalls and setting changes"}
	var out []string
	for _, e := range strings.Split(events, ",") {
		if n, ok := names[strings.TrimSpace(e)]; ok {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return "nothing yet"
	}
	return strings.Join(out, ", ")
}
