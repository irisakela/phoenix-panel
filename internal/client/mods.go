package client

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/modrinth"
)

// The Modrinth mod browser is a Phoenix feature: these routes are new and
// change no Pterodactyl response.

func (h *Handler) modRoutes(r chi.Router) {
	r.Get("/", h.w(h.modInfo))
	r.Get("/search", h.w(h.searchMods))
	r.Get("/game-versions", h.w(h.modGameVersions))
	r.Get("/projects/{project}/versions", h.w(h.modVersions))
	r.With(resourceLimit("mod-plan", 30, time.Minute)).Post("/plan", h.w(h.planMod))
	r.With(resourceLimit("mod-install", 5, 5*time.Minute)).Post("/", h.w(h.installMod))
	r.Get("/installs/{install}", h.w(h.viewModInstall))
	r.With(resourceLimit("mod-installed", 30, time.Minute)).Get("/installed", h.w(h.installedMods))
	r.With(resourceLimit("mod-update", 10, 5*time.Minute)).Post("/update", h.w(h.updateMods))
	r.With(resourceLimit("mod-remove", 30, time.Minute)).Post("/remove", h.w(h.removeMods))
}

func (h *Handler) modsEnabled(r *http.Request) error {
	if err := authorize(r, PermFileRead); err != nil {
		return err
	}
	if h.Mods == nil || !h.Mods.Enabled(r.Context()) {
		return api.Forbidden("The mod browser is turned off on this panel.")
	}
	return nil
}

// canInstallMod is what an install touches: new files, and for modpacks
// changed (and with clean, deleted) ones.
func canInstallMod(r *http.Request, kind string, clean bool) bool {
	sc, u := srv(r), user(r)
	ok := sc.can(u, PermFileCreate)
	if kind == modrinth.KindModpack {
		ok = ok && sc.can(u, PermFileUpdate)
		if clean {
			ok = ok && sc.can(u, PermFileDelete)
		}
	}
	return ok
}

func (h *Handler) modInfo(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	ctx := r.Context()
	sc, u := srv(r), user(r)
	s := sc.Server
	// The server type and game version the version switcher last set.
	var serverType, gameVersion *string
	if h.Versions != nil {
		cur, err := h.Versions.Current(ctx, s.ID)
		if err != nil {
			return err
		}
		if cur != nil {
			serverType, gameVersion = &cur.Loader, &cur.Version
		}
	}
	history, err := h.Mods.History(ctx, s.ID, 10)
	if err != nil {
		return err
	}
	var running *modrinth.Install
	if len(history) > 0 && history[0].Running() {
		running = &history[0]
	}
	types := map[string][]modrinth.Kind{}
	for _, t := range modrinth.ServerTypes() {
		types[t] = modrinth.KindsFor(t)
	}
	used := 0
	if h.Backups != nil {
		if used, err = h.Backups.NonFailedCount(ctx, s.ID); err != nil {
			return err
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"server_type":        serverType,
		"game_version":       gameVersion,
		"types":              types,
		"running":            running,
		"history":            history,
		"can_install":        canInstallMod(r, modrinth.KindMod, false),
		"can_install_packs":  canInstallMod(r, modrinth.KindModpack, false),
		"can_update":         canUpdateMods(r),
		"can_remove":         sc.can(u, PermFileDelete),
		"can_clean_mods":     sc.can(u, PermFileDelete),
		"can_backup":         sc.can(u, PermBackupCreate),
		"backups":            map[string]any{"limit": s.BackupLimit, "used": used},
		"version_switcher":   h.Versions != nil && h.Versions.Enabled(ctx),
		"can_switch_version": canSwitchVersion(r),
	}})
	return nil
}

func kindParam(serverType, kind string) (modrinth.Kind, error) {
	k, ok := modrinth.KindFor(serverType, kind)
	if !ok {
		return k, api.Display("DisplayException", "This server type cannot install that.")
	}
	return k, nil
}

// gameVersionParam accepts Minecraft version ids like 1.21.4 or 24w14a.
func gameVersionParam(v string) (string, error) {
	v = strings.TrimSpace(v)
	if len(v) > 32 || strings.ContainsAny(v, "\"\\[],:") {
		return "", api.Display("DisplayException", "That Minecraft version is not valid.")
	}
	return v, nil
}

func (h *Handler) searchMods(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	q := r.URL.Query()
	kind, err := kindParam(q.Get("server_type"), q.Get("kind"))
	if err != nil {
		return err
	}
	gv, err := gameVersionParam(q.Get("game_version"))
	if err != nil {
		return err
	}
	page, _ := strconv.Atoi(q.Get("page"))
	page = min(max(page, 1), 50)
	const perPage = 20
	query := q.Get("query")
	if len(query) > 100 {
		query = query[:100]
	}
	res, err := h.Mods.Client.Search(r.Context(), modrinth.SearchQuery{
		Query: query, Kind: kind, GameVersion: gv, Index: q.Get("sort"), Offset: (page - 1) * perPage, Limit: perPage,
	})
	if err != nil {
		return err
	}
	pages := (res.TotalHits + perPage - 1) / perPage
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": res.Hits, "meta": map[string]any{
		"page": page, "pages": min(pages, 50), "total": res.TotalHits, "hidden": res.Hidden,
	}})
	return nil
}

func (h *Handler) modGameVersions(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	list, err := h.Mods.Client.GameVersions(r.Context())
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": list})
	return nil
}

func (h *Handler) modVersions(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	q := r.URL.Query()
	kind, err := kindParam(q.Get("server_type"), q.Get("kind"))
	if err != nil {
		return err
	}
	gv, err := gameVersionParam(q.Get("game_version"))
	if err != nil {
		return err
	}
	list, err := h.Mods.Client.Versions(r.Context(), chi.URLParam(r, "project"), kind.Loaders, gv)
	if err != nil {
		return err
	}
	type version struct {
		ID            string   `json:"id"`
		Name          string   `json:"name"`
		VersionNumber string   `json:"version_number"`
		VersionType   string   `json:"version_type"`
		GameVersions  []string `json:"game_versions"`
		Loaders       []string `json:"loaders"`
		Published     string   `json:"date_published"`
	}
	out := make([]version, 0, min(len(list), 50))
	for i, v := range list {
		if i == 50 {
			break
		}
		out = append(out, version{v.ID, v.Name, v.VersionNumber, v.VersionType, v.GameVersions, v.Loaders, v.DatePublished})
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": out})
	return nil
}

var modRules = api.Rules{
	{Field: "server_type", Rules: "required|string|max:32"},
	{Field: "kind", Rules: "required|string|in:mod,plugin,modpack"},
	{Field: "project", Rules: "required|string|max:100"},
	{Field: "version_id", Rules: "nullable|string|max:64"},
	{Field: "game_version", Rules: "nullable|string|max:32"},
}

func (h *Handler) modPlanRequest(r *http.Request, in api.Input) (modrinth.PlanRequest, error) {
	gv, err := gameVersionParam(in.String("game_version"))
	if err != nil {
		return modrinth.PlanRequest{}, err
	}
	return modrinth.PlanRequest{
		ServerType: strings.ToUpper(in.String("server_type")), Kind: in.String("kind"),
		ProjectID: in.String("project"), VersionID: in.String("version_id"), GameVersion: gv,
	}, nil
}

func (h *Handler) planMod(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, modRules); err != nil {
		return err
	}
	req, err := h.modPlanRequest(r, in)
	if err != nil {
		return err
	}
	sc := srv(r)
	plan, err := h.Mods.Plan(r.Context(), sc.Server, sc.Node, req)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": plan})
	return nil
}

func (h *Handler) installMod(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	sc := srv(r)
	if err := stateConflict(sc); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	rules := append(api.Rules{
		{Field: "accept_warning", Rules: "required|boolean"},
		{Field: "backup", Rules: "sometimes|boolean"},
		{Field: "clean_mods", Rules: "sometimes|boolean"},
	}, modRules...)
	if err := h.validator().Validate(r.Context(), in, rules); err != nil {
		return err
	}
	// The browser shows a warning about third-party files before every
	// install; an install that did not confirm it is refused.
	if !in.Bool("accept_warning") {
		return api.Display("DisplayException", "Please read and accept the warning before installing.")
	}
	req, err := h.modPlanRequest(r, in)
	if err != nil {
		return err
	}
	backup, clean := in.Bool("backup"), in.Bool("clean_mods")
	u := user(r)
	if !canInstallMod(r, req.Kind, clean) || (backup && !sc.can(u, PermBackupCreate)) {
		return api.ErrUnauthorized
	}
	if h.Versions != nil {
		if hist, err := h.Versions.History(r.Context(), sc.Server.ID, 1); err == nil && len(hist) > 0 && hist[0].Running() {
			return api.Conflict("Wait for the version switch to finish before installing.")
		}
	}
	inst, plan, err := h.Mods.Start(r.Context(), sc.Server, sc.Node, modrinth.Request{PlanRequest: req, Backup: backup, CleanMods: clean, UserID: u.ID})
	if err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:mods.install").Property("kind", plan.Kind).Property("project", plan.Project.Title).
		Property("version", plan.Version.VersionNumber).Property("files", len(plan.Files)).Property("skipped", len(plan.Skipped)))
	api.WriteJSON(w, http.StatusAccepted, map[string]any{"data": map[string]any{"install": inst, "plan": plan}})
	return nil
}

func (h *Handler) viewModInstall(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	id, err := strconv.ParseUint(chi.URLParam(r, "install"), 10, 64)
	if err != nil {
		return api.ErrNotFound
	}
	inst, err := h.Mods.Get(r.Context(), srv(r).Server.ID, id)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": inst})
	return nil
}

// canUpdateMods: an update writes new files and deletes the old ones.
func canUpdateMods(r *http.Request) bool {
	sc, u := srv(r), user(r)
	return sc.can(u, PermFileCreate) && sc.can(u, PermFileUpdate) && sc.can(u, PermFileDelete)
}

func (h *Handler) installedMods(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	q := r.URL.Query()
	gv, err := gameVersionParam(q.Get("game_version"))
	if err != nil {
		return err
	}
	sc := srv(r)
	list, err := h.Mods.Installed(r.Context(), sc.Server, sc.Node, strings.ToUpper(q.Get("server_type")), q.Get("kind"), gv)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": list})
	return nil
}

var modFolderRules = api.Rules{
	{Field: "server_type", Rules: "required|string|max:32"},
	{Field: "kind", Rules: "required|string|in:mod,plugin"},
	{Field: "files", Rules: "sometimes|array|max:400"},
	{Field: "files.*", Rules: "string|max:200"},
}

func (h *Handler) updateMods(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	sc := srv(r)
	if err := stateConflict(sc); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	rules := append(api.Rules{
		{Field: "game_version", Rules: "nullable|string|max:32"},
		{Field: "backup", Rules: "sometimes|boolean"},
	}, modFolderRules...)
	if err := h.validator().Validate(r.Context(), in, rules); err != nil {
		return err
	}
	gv, err := gameVersionParam(in.String("game_version"))
	if err != nil {
		return err
	}
	backup, u := in.Bool("backup"), user(r)
	if !canUpdateMods(r) || (backup && !sc.can(u, PermBackupCreate)) {
		return api.ErrUnauthorized
	}
	if h.Versions != nil {
		if hist, err := h.Versions.History(r.Context(), sc.Server.ID, 1); err == nil && len(hist) > 0 && hist[0].Running() {
			return api.Conflict("Wait for the version switch to finish before updating.")
		}
	}
	inst, plan, err := h.Mods.Update(r.Context(), sc.Server, sc.Node, modrinth.UpdateRequest{
		ServerType: strings.ToUpper(in.String("server_type")), Kind: in.String("kind"), GameVersion: gv,
		Files: stringsInput(in, "files"), Backup: backup, UserID: u.ID,
	})
	if err != nil {
		return err
	}
	names := make([]string, 0, len(plan.Updates))
	for _, up := range plan.Updates {
		names = append(names, up.Title+" "+up.To)
	}
	h.log(r, serverEvent(r, "server:mods.update").Property("count", len(plan.Updates)).Property("projects", strings.Join(names, ", ")))
	api.WriteJSON(w, http.StatusAccepted, map[string]any{"data": map[string]any{"install": inst, "plan": plan}})
	return nil
}

func (h *Handler) removeMods(w http.ResponseWriter, r *http.Request) error {
	if err := h.modsEnabled(r); err != nil {
		return err
	}
	if err := authorize(r, PermFileDelete); err != nil {
		return err
	}
	sc := srv(r)
	if err := stateConflict(sc); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, modFolderRules); err != nil {
		return err
	}
	files := stringsInput(in, "files")
	if err := h.Mods.Remove(r.Context(), sc.Server, sc.Node, strings.ToUpper(in.String("server_type")), in.String("kind"), files); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:mods.remove").Property("count", len(files)).Property("files", strings.Join(files, ", ")))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// stringsInput reads a validated array of strings.
func stringsInput(in api.Input, key string) []string {
	list, _ := in[key].([]any)
	out := make([]string, 0, len(list))
	for _, v := range list {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
