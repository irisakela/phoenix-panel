package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/eggs"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/orderedmap"
)

// ---- Nests (Nests/NestController) ----

var nestRules = api.Rules{
	{Field: "name", Rules: `required|string|min:1|max:191|regex:/^[\w\- ]+$/`},
	{Field: "description", Rules: "string|nullable"},
}

func (h *Handler) storeNest(w http.ResponseWriter, r *http.Request) error {
	in, err := h.validate(r, nestRules, nil)
	if err != nil {
		return err
	}
	now := time.Now()
	res, err := h.DB.ExecContext(r.Context(), "INSERT INTO nests (uuid, author, name, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
		uuid.NewString(), h.Cfg.ServiceAuthor, in.String("name"), in.StringPtr("description"), now, now)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	api.WriteJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"id": id}})
	return nil
}

func (h *Handler) updateNest(w http.ResponseWriter, r *http.Request) error {
	n, err := bind[models.Nest](r, h.DB, "nest", "SELECT * FROM nests WHERE id = ?")
	if err != nil {
		return err
	}
	in, err := h.validate(r, nestRules, nil)
	if err != nil {
		return err
	}
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE nests SET name = ?, description = ?, updated_at = ? WHERE id = ?",
		in.String("name"), in.StringPtr("description"), time.Now(), n.ID); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// deleteNest is NestDeletionService.
func (h *Handler) deleteNest(w http.ResponseWriter, r *http.Request) error {
	n, err := bind[models.Nest](r, h.DB, "nest", "SELECT * FROM nests WHERE id = ?")
	if err != nil {
		return err
	}
	var count int
	if err := h.DB.GetContext(r.Context(), &count, "SELECT COUNT(*) FROM servers WHERE nest_id = ?", n.ID); err != nil {
		return err
	}
	if count > 0 {
		return api.Display("HasActiveServersException", "A Nest with active servers attached to it cannot be deleted from the Panel.")
	}
	tx, err := h.DB.BeginTxx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	// The eggs and their variables cascade in Pterodactyl's schema; delete
	// them explicitly in case the foreign keys are missing.
	for _, q := range []string{
		"DELETE FROM egg_variables WHERE egg_id IN (SELECT id FROM eggs WHERE nest_id = ?)",
		"DELETE FROM egg_mount WHERE egg_id IN (SELECT id FROM eggs WHERE nest_id = ?)",
		"DELETE FROM eggs WHERE nest_id = ?",
		"DELETE FROM nests WHERE id = ?",
	} {
		if _, err := tx.ExecContext(r.Context(), q, n.ID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// ---- Eggs (Nests/EggController, EggScriptController, EggVariableController, EggShareController) ----

const dockerImageRegex = `/^[\w#\.\/\- ]*\|?~?[\w\.\/\-:@ ]*$/im`

// eggRules are EggFormRequest::rules.
func eggRules(in api.Input, create bool) api.Rules {
	configFrom := "sometimes|bail|nullable|numeric"
	if v, ok := in["config_from"]; ok && v != nil && fmt.Sprint(v) != "0" {
		configFrom += "|exists:eggs,id"
	}
	rules := api.Rules{
		{Field: "name", Rules: "required|string|max:191"},
		{Field: "description", Rules: "nullable|string"},
		{Field: "docker_images", Rules: "required|string|regex:" + dockerImageRegex},
		{Field: "force_outgoing_ip", Rules: "sometimes|boolean"},
		{Field: "file_denylist", Rules: "array"},
		{Field: "features", Rules: "sometimes|array"},
		{Field: "startup", Rules: "required|string"},
		{Field: "config_from", Rules: configFrom},
		{Field: "config_stop", Rules: "required_without:config_from|nullable|string|max:191"},
		{Field: "config_startup", Rules: "required_without:config_from|nullable|json"},
		{Field: "config_logs", Rules: "required_without:config_from|nullable|json"},
		{Field: "config_files", Rules: "required_without:config_from|nullable|json"},
	}
	if create {
		rules = append(rules, api.FieldRules{Field: "nest_id", Rules: "required|numeric|exists:nests,id"})
	}
	return rules
}

// normalizeDockerImages is EggController::normalizeDockerImages: one
// "Display Name|image" (or just "image") per line.
func normalizeDockerImages(s string) *orderedmap.Map {
	images := orderedmap.New()
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		name, image, _ := strings.Cut(line, "|")
		if image == "" {
			image = name
		}
		images.Set(name, image)
	}
	return images
}

func jsonOrNil(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// checkConfigFrom is the NoParentConfigurationFoundException check of
// EggCreationService and EggUpdateService.
func (h *Handler) checkConfigFrom(ctx context.Context, nestID uint32, configFrom *int64) error {
	if configFrom == nil {
		return nil
	}
	var n int
	if err := h.DB.GetContext(ctx, &n, "SELECT COUNT(*) FROM eggs WHERE nest_id = ? AND id = ?", nestID, *configFrom); err != nil {
		return err
	}
	if n != 1 {
		return api.Display("NoParentConfigurationFoundException", `The "Copy Settings From" directive for this Egg must be a child option for the selected Nest.`)
	}
	return nil
}

// eggValues turns validated egg form input into column values.
func eggValues(in api.Input) (map[string]any, error) {
	vals := map[string]any{
		"name":          in.String("name"),
		"description":   in.StringPtr("description"),
		"docker_images": nil,
		"startup":       in.String("startup"),
	}
	if b, err := json.Marshal(normalizeDockerImages(in.String("docker_images"))); err == nil {
		vals["docker_images"] = string(b)
	}
	for _, k := range []string{"config_stop", "config_startup", "config_logs", "config_files"} {
		if in.Has(k) {
			vals[k] = in.StringPtr(k)
		}
	}
	if in.Has("config_from") {
		vals["config_from"] = in.IntPtr("config_from")
	}
	if in.Has("force_outgoing_ip") {
		vals["force_outgoing_ip"] = boolInput(in, "force_outgoing_ip")
	}
	for _, k := range []string{"features", "file_denylist"} {
		if in.Has(k) {
			v, err := jsonOrNil(in[k])
			if err != nil {
				return nil, err
			}
			vals[k] = v
		}
	}
	return vals, nil
}

func insertSQL(table string, vals map[string]any) (string, []any) {
	cols := make([]string, 0, len(vals))
	for k := range vals {
		cols = append(cols, k)
	}
	slices.Sort(cols)
	args := make([]any, len(cols))
	for i, c := range cols {
		args[i] = vals[c]
		cols[i] = "`" + c + "`"
	}
	return "INSERT INTO " + table + " (" + strings.Join(cols, ", ") + ") VALUES (" + placeholders(len(cols)) + ")", args
}

func updateSQL(table string, vals map[string]any, id uint32) (string, []any) {
	cols := make([]string, 0, len(vals))
	for k := range vals {
		cols = append(cols, k)
	}
	slices.Sort(cols)
	args := make([]any, 0, len(cols)+1)
	sets := make([]string, len(cols))
	for i, c := range cols {
		sets[i] = "`" + c + "` = ?"
		args = append(args, vals[c])
	}
	return "UPDATE " + table + " SET " + strings.Join(sets, ", ") + " WHERE id = ?", append(args, id)
}

func (h *Handler) storeEgg(w http.ResponseWriter, r *http.Request) error {
	raw, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	rules := eggRules(raw, true)
	if err := h.validator().Validate(r.Context(), raw, rules); err != nil {
		return err
	}
	in := api.Validated(raw, rules)
	nestID := uint32(in.Int("nest_id"))
	var configFrom *int64
	if in.Has("config_from") {
		configFrom = in.IntPtr("config_from")
	}
	if err := h.checkConfigFrom(r.Context(), nestID, configFrom); err != nil {
		return err
	}
	vals, err := eggValues(in)
	if err != nil {
		return err
	}
	now := time.Now()
	vals["uuid"], vals["nest_id"], vals["author"] = uuid.NewString(), nestID, h.Cfg.ServiceAuthor
	vals["created_at"], vals["updated_at"] = now, now
	q, args := insertSQL("eggs", vals)
	res, err := h.DB.ExecContext(r.Context(), q, args...)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	api.WriteJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"id": id}})
	return nil
}

func (h *Handler) updateEgg(w http.ResponseWriter, r *http.Request) error {
	egg, err := bind[models.Egg](r, h.DB, "egg", "SELECT * FROM eggs WHERE id = ?")
	if err != nil {
		return err
	}
	raw, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	rules := eggRules(raw, false)
	if err := h.validator().Validate(r.Context(), raw, rules); err != nil {
		return err
	}
	in := api.Validated(raw, rules)
	if in.Has("config_from") {
		if err := h.checkConfigFrom(r.Context(), egg.NestID, in.IntPtr("config_from")); err != nil {
			return err
		}
	}
	vals, err := eggValues(in)
	if err != nil {
		return err
	}
	// EggUpdateService ignores the deny list (upstream TODO); Phoenix lets
	// the admin page edit it.
	vals["updated_at"] = time.Now()
	q, args := updateSQL("eggs", vals, egg.ID)
	if _, err := h.DB.ExecContext(r.Context(), q, args...); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// deleteEgg is EggDeletionService.
func (h *Handler) deleteEgg(w http.ResponseWriter, r *http.Request) error {
	egg, err := bind[models.Egg](r, h.DB, "egg", "SELECT * FROM eggs WHERE id = ?")
	if err != nil {
		return err
	}
	ctx := r.Context()
	var n int
	if err := h.DB.GetContext(ctx, &n, "SELECT COUNT(*) FROM servers WHERE egg_id = ?", egg.ID); err != nil {
		return err
	}
	if n > 0 {
		return api.Display("HasActiveServersException", "An Egg with active servers attached to it cannot be deleted from the Panel.")
	}
	if err := h.DB.GetContext(ctx, &n, "SELECT COUNT(*) FROM eggs WHERE config_from = ?", egg.ID); err != nil {
		return err
	}
	if n > 0 {
		return api.Display("HasChildrenException", "This Egg is a parent to one or more other Eggs. Please delete those Eggs before deleting this Egg.")
	}
	tx, err := h.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, q := range []string{"DELETE FROM egg_variables WHERE egg_id = ?", "DELETE FROM egg_mount WHERE egg_id = ?",
		"UPDATE eggs SET copy_script_from = NULL WHERE copy_script_from = ?", "DELETE FROM eggs WHERE id = ?"} {
		if _, err := tx.ExecContext(ctx, q, egg.ID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// viewEgg returns everything the egg pages edit.
func (h *Handler) viewEgg(w http.ResponseWriter, r *http.Request) error {
	egg, err := bind[models.Egg](r, h.DB, "egg", "SELECT * FROM eggs WHERE id = ?")
	if err != nil {
		return err
	}
	ctx := r.Context()
	vars := []models.EggVariable{}
	if err := h.DB.SelectContext(ctx, &vars, "SELECT * FROM egg_variables WHERE egg_id = ? ORDER BY id", egg.ID); err != nil {
		return err
	}
	var servers int
	if err := h.DB.GetContext(ctx, &servers, "SELECT COUNT(*) FROM servers WHERE egg_id = ?", egg.ID); err != nil {
		return err
	}
	type sibling struct {
		ID             uint32  `db:"id" json:"id"`
		Name           string  `db:"name" json:"name"`
		CopyScriptFrom *uint32 `db:"copy_script_from" json:"copy_script_from"`
	}
	siblings := []sibling{}
	if err := h.DB.SelectContext(ctx, &siblings, "SELECT id, name, copy_script_from FROM eggs WHERE nest_id = ? AND id != ? ORDER BY id", egg.NestID, egg.ID); err != nil {
		return err
	}
	var nest models.Nest
	if err := h.DB.GetContext(ctx, &nest, "SELECT * FROM nests WHERE id = ?", egg.NestID); err != nil {
		return err
	}
	// Images as the admin form shows them (EggController::view).
	images := []string{}
	if dec, err := orderedmap.DecodeObjects(egg.DockerImages); err == nil {
		om, _ := dec.(*orderedmap.Map)
		if om == nil {
			om = orderedmap.New()
		}
		for _, k := range om.Keys() {
			v, _ := om.Get(k)
			if s := fmt.Sprint(v); s == k {
				images = append(images, k)
			} else {
				images = append(images, k+"|"+s)
			}
		}
	}
	data(w, map[string]any{
		"egg": egg, "nest": nest, "variables": vars, "servers_count": servers, "siblings": siblings,
		"docker_images": strings.Join(images, "\n"),
	})
	return nil
}

// updateEggScripts is EggScriptController::update (InstallScriptService).
func (h *Handler) updateEggScripts(w http.ResponseWriter, r *http.Request) error {
	egg, err := bind[models.Egg](r, h.DB, "egg", "SELECT * FROM eggs WHERE id = ?")
	if err != nil {
		return err
	}
	rules := api.Rules{
		{Field: "script_install", Rules: "sometimes|nullable|string"},
		{Field: "script_is_privileged", Rules: "sometimes|required|boolean"},
		{Field: "script_entry", Rules: "sometimes|required|string"},
		{Field: "script_container", Rules: "sometimes|required|string"},
		{Field: "copy_script_from", Rules: "sometimes|nullable|numeric"},
	}
	in, err := h.validate(r, rules, nil)
	if err != nil {
		return err
	}
	copyFrom := in.IntPtr("copy_script_from")
	if copyFrom != nil {
		var n int
		if err := h.DB.GetContext(r.Context(), &n, "SELECT COUNT(*) FROM eggs WHERE copy_script_from IS NULL AND id = ? AND nest_id = ?", *copyFrom, egg.NestID); err != nil {
			return err
		}
		if n == 0 {
			return api.Display("InvalidCopyFromException", "The Egg selected for copying a script from either does not exist, or is copying a script itself.")
		}
	}
	privileged := true
	if in.Has("script_is_privileged") {
		privileged = boolInput(in, "script_is_privileged")
	}
	// Like the upstream service, fields that are left out are written as null.
	_, err = h.DB.ExecContext(r.Context(), "UPDATE eggs SET script_install = ?, script_is_privileged = ?, script_entry = ?, script_container = ?, copy_script_from = ?, updated_at = ? WHERE id = ?",
		in.StringPtr("script_install"), privileged, in.String("script_entry"), in.String("script_container"), copyFrom, time.Now(), egg.ID)
	if err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// ---- Variables (EggVariableController) ----

const reservedEnvNames = "SERVER_MEMORY,SERVER_IP,SERVER_PORT,ENV,HOME,USER,STARTUP,SERVER_UUID,UUID"

var variableRules = api.Rules{
	{Field: "name", Rules: "required|string|min:1|max:191"},
	{Field: "description", Rules: "sometimes|nullable|string"},
	{Field: "env_variable", Rules: `required|regex:/^[\w]{1,191}$/|not_in:` + reservedEnvNames},
	{Field: "options", Rules: "sometimes|required|array"},
	{Field: "rules", Rules: "bail|required|string"},
	{Field: "default_value", Rules: "present"},
}

// laravelRules are the rule names Laravel's validator knows, for
// ValidatesValidationRules.
var laravelRules = map[string]bool{}

func init() {
	for _, r := range strings.Fields(`accepted accepted_if active_url after after_or_equal alpha alpha_dash alpha_num array ascii bail
		before before_or_equal between boolean confirmed contains current_password date date_equals date_format decimal declined
		declined_if different digits digits_between dimensions distinct doesnt_start_with doesnt_end_with email ends_with enum
		exclude exclude_if exclude_unless exclude_with exclude_without exists extensions file filled gt gte hex_color image in
		in_array integer ip ipv4 ipv6 json list lowercase lt lte mac_address max max_digits mimetypes mimes min min_digits
		missing missing_if missing_unless missing_with missing_with_all multiple_of not_in not_regex nullable numeric password
		present present_if present_unless present_with present_with_all prohibited prohibited_if prohibited_unless prohibits
		regex required required_if required_if_accepted required_unless required_with required_with_all required_without
		required_without_all required_array_keys same size sometimes starts_with string timezone unique uppercase url ulid uuid`) {
		laravelRules[r] = true
	}
}

// laravelRuleName turns "max:20" or "notIn" into "max" / "not_in".
var camelRe = regexp.MustCompile(`([a-z])([A-Z])`)

func checkRules(rules string) error {
	parts := strings.Split(rules, "|")
	if strings.Contains(rules, ";;") {
		parts = strings.Split(rules, ";;")
	}
	for _, p := range parts {
		name, _, _ := strings.Cut(strings.TrimSpace(p), ":")
		if name == "" {
			continue
		}
		norm := strings.ToLower(camelRe.ReplaceAllString(name, "${1}_${2}"))
		if !laravelRules[norm] {
			return api.Display("BadValidationRuleException", fmt.Sprintf(`The validation rule "%s" is not a valid rule for this application.`, name))
		}
	}
	return nil
}

func variableValues(in api.Input) map[string]any {
	opts, _ := in["options"].([]any)
	has := func(s string) bool {
		for _, o := range opts {
			if o == s {
				return true
			}
		}
		return false
	}
	desc := in.String("description")
	return map[string]any{
		"name": in.String("name"), "description": desc, "env_variable": in.String("env_variable"),
		"default_value": in.String("default_value"), "user_viewable": has("user_viewable"),
		"user_editable": has("user_editable"), "rules": in.String("rules"),
	}
}

func reservedName(env string) bool {
	return slices.Contains(strings.Split(reservedEnvNames, ","), strings.ToUpper(env))
}

// storeVariable is VariableCreationService.
func (h *Handler) storeVariable(w http.ResponseWriter, r *http.Request) error {
	egg, err := bind[models.Egg](r, h.DB, "egg", "SELECT * FROM eggs WHERE id = ?")
	if err != nil {
		return err
	}
	in, err := h.validate(r, variableRules, nil)
	if err != nil {
		return err
	}
	if reservedName(in.String("env_variable")) {
		return api.Display("ReservedVariableNameException", fmt.Sprintf("Cannot use the protected name %s for this environment variable.", in.String("env_variable")))
	}
	if err := checkRules(in.String("rules")); err != nil {
		return err
	}
	vals := variableValues(in)
	now := time.Now()
	vals["egg_id"], vals["created_at"], vals["updated_at"] = egg.ID, now, now
	q, args := insertSQL("egg_variables", vals)
	res, err := h.DB.ExecContext(r.Context(), q, args...)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	api.WriteJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"id": id}})
	return nil
}

func (h *Handler) bindVariable(r *http.Request) (*models.EggVariable, error) {
	egg, err := param(r, "egg")
	if err != nil {
		return nil, err
	}
	v, err := bind[models.EggVariable](r, h.DB, "variable", "SELECT * FROM egg_variables WHERE id = ?")
	if err != nil {
		return nil, err
	}
	if v.EggID != egg {
		return nil, api.ErrNotFound
	}
	return v, nil
}

// updateVariable is VariableUpdateService.
func (h *Handler) updateVariable(w http.ResponseWriter, r *http.Request) error {
	v, err := h.bindVariable(r)
	if err != nil {
		return err
	}
	in, err := h.validate(r, variableRules, nil)
	if err != nil {
		return err
	}
	env := in.String("env_variable")
	if reservedName(env) {
		return api.Display("ReservedVariableNameException", fmt.Sprintf("The environment variable %s is protected and cannot be assigned to a variable.", env))
	}
	var n int
	if err := h.DB.GetContext(r.Context(), &n, "SELECT COUNT(*) FROM egg_variables WHERE env_variable = ? AND egg_id = ? AND id != ?", env, v.EggID, v.ID); err != nil {
		return err
	}
	if n > 0 {
		return api.Display("DisplayException", fmt.Sprintf("The environment variable %s must be unique to this Egg.", env))
	}
	if err := checkRules(in.String("rules")); err != nil {
		return err
	}
	vals := variableValues(in)
	vals["updated_at"] = time.Now()
	q, args := updateSQL("egg_variables", vals, v.ID)
	if _, err := h.DB.ExecContext(r.Context(), q, args...); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

func (h *Handler) deleteVariable(w http.ResponseWriter, r *http.Request) error {
	v, err := h.bindVariable(r)
	if err != nil {
		return err
	}
	tx, err := h.DB.BeginTxx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.ExecContext(r.Context(), "DELETE FROM server_variables WHERE variable_id = ?", v.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(r.Context(), "DELETE FROM egg_variables WHERE id = ?", v.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// ---- Import and export (EggShareController) ----

// exportEgg is EggExporterService: a PTDL_v2 file.
func (h *Handler) exportEgg(w http.ResponseWriter, r *http.Request) error {
	egg, err := bind[models.Egg](r, h.DB, "egg", "SELECT * FROM eggs WHERE id = ?")
	if err != nil {
		return err
	}
	ctx := r.Context()
	cfg, script := egg, egg
	if egg.ConfigFrom != nil {
		var p models.Egg
		if err := h.DB.GetContext(ctx, &p, "SELECT * FROM eggs WHERE id = ?", *egg.ConfigFrom); err == nil {
			cfg = &p
		}
	}
	if egg.CopyScriptFrom != nil {
		var p models.Egg
		if err := h.DB.GetContext(ctx, &p, "SELECT * FROM eggs WHERE id = ?", *egg.CopyScriptFrom); err == nil {
			script = &p
		}
	}
	// inherit_* values fall back to the parent only when the egg's own is null.
	inherit := func(own, parent *string) *string {
		if own != nil || egg.ConfigFrom == nil {
			return own
		}
		return parent
	}
	scriptInstall := egg.ScriptInstall
	scriptEntry, scriptContainer := egg.ScriptEntry, egg.ScriptContainer
	if egg.ScriptInstall == nil && egg.CopyScriptFrom != nil {
		scriptInstall, scriptEntry, scriptContainer = script.ScriptInstall, script.ScriptEntry, script.ScriptContainer
	}
	denylist := cfg.FileDenylist
	if egg.ConfigFrom == nil {
		denylist = egg.FileDenylist
	}

	vars := []models.EggVariable{}
	if err := h.DB.SelectContext(ctx, &vars, "SELECT * FROM egg_variables WHERE egg_id = ? ORDER BY id", egg.ID); err != nil {
		return err
	}
	varList := make([]*orderedmap.Map, 0, len(vars))
	for _, v := range vars {
		m := orderedmap.New()
		m.Set("name", v.Name)
		m.Set("description", v.Description)
		m.Set("env_variable", v.EnvVariable)
		m.Set("default_value", v.DefaultValue)
		m.Set("user_viewable", v.UserViewable)
		m.Set("user_editable", v.UserEditable)
		m.Set("rules", v.Rules)
		m.Set("field_type", "text")
		varList = append(varList, m)
	}

	meta := orderedmap.New()
	meta.Set("version", "PTDL_v2")
	meta.Set("update_url", egg.UpdateURL)
	config := orderedmap.New()
	config.Set("files", inherit(egg.ConfigFiles, cfg.ConfigFiles))
	config.Set("startup", inherit(egg.ConfigStartup, cfg.ConfigStartup))
	config.Set("logs", inherit(egg.ConfigLogs, cfg.ConfigLogs))
	config.Set("stop", inherit(egg.ConfigStop, cfg.ConfigStop))
	installation := orderedmap.New()
	installation.Set("script", scriptInstall)
	installation.Set("container", scriptContainer)
	installation.Set("entrypoint", scriptEntry)
	scripts := orderedmap.New()
	scripts.Set("installation", installation)

	out := orderedmap.New()
	out.Set("_comment", "DO NOT EDIT: FILE GENERATED AUTOMATICALLY BY PTERODACTYL PANEL - PTERODACTYL.IO")
	out.Set("meta", meta)
	out.Set("exported_at", api.AtomValue(time.Now()))
	out.Set("name", egg.Name)
	out.Set("author", egg.Author)
	out.Set("description", egg.Description)
	out.Set("features", rawOrNull(egg.Features))
	out.Set("docker_images", rawOrNull(egg.DockerImages))
	out.Set("file_denylist", denylistJSON(denylist))
	out.Set("startup", egg.Startup)
	out.Set("config", config)
	out.Set("scripts", scripts)
	out.Set("variables", varList)

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	name := "egg-" + strings.ToLower(strings.Trim(nonSlug.ReplaceAllString(egg.Name, "-"), "-")) + ".json"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = w.Write(bytes.TrimRight(buf.Bytes(), "\n"))
	return nil
}

var nonSlug = regexp.MustCompile(`[^A-Za-z0-9]+`)

func rawOrNull(j models.JSON) json.RawMessage {
	if len(j) == 0 {
		return json.RawMessage("null")
	}
	return json.RawMessage(j)
}

// denylistJSON drops empty entries, like the exporter's filter().
func denylistJSON(j models.JSON) any {
	var list []any
	if len(j) == 0 || json.Unmarshal(j, &list) != nil {
		return []any{}
	}
	out := []any{}
	for _, v := range list {
		if s, ok := v.(string); ok && s == "" || v == nil {
			continue
		}
		out = append(out, v)
	}
	return out
}

// parseEgg is EggParserService::handle and convertToV2.
func parseEgg(in api.Input) (map[string]any, error) {
	switch v := in["egg"].(type) {
	case string:
		return eggs.Parse([]byte(v))
	case map[string]any:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return eggs.Parse(b)
	}
	return nil, api.NewError(http.StatusUnprocessableEntity, "ValidationException", "The import file field is required.")
}

// importEgg is EggImporterService.
func (h *Handler) importEgg(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	rules := api.Rules{{Field: "import_to_nest", Rules: "bail|required|integer|exists:nests,id"}}
	if err := h.validator().Validate(r.Context(), in, rules); err != nil {
		return err
	}
	parsed, err := parseEgg(in)
	if err != nil {
		return err
	}
	tx, err := h.DB.BeginTxx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	id, err := eggs.Import(r.Context(), tx, uint32(in.Int("import_to_nest")), parsed)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"id": id}})
	return nil
}

// updateEggFromImport is EggUpdateImporterService.
func (h *Handler) updateEggFromImport(w http.ResponseWriter, r *http.Request) error {
	egg, err := bind[models.Egg](r, h.DB, "egg", "SELECT * FROM eggs WHERE id = ?")
	if err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	parsed, err := parseEgg(in)
	if err != nil {
		return err
	}
	tx, err := h.DB.BeginTxx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := eggs.Update(r.Context(), tx, egg.ID, parsed); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

// ---- Egg catalog (eggs.pterodactyl.io) ----

// listCatalog lists the eggs on eggs.pterodactyl.io; ?refresh=1 reads them
// again instead of using the cached list.
func (h *Handler) listCatalog(w http.ResponseWriter, r *http.Request) error {
	refresh := r.URL.Query().Get("refresh") == "1"
	cat, err := h.catalog().List(r.Context(), refresh)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": cat})
	return nil
}

// importFromCatalog downloads an egg from the catalog and imports it into
// a nest, like an uploaded file.
func (h *Handler) importFromCatalog(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	rules := api.Rules{
		{Field: "id", Rules: "required|string|max:512"},
		{Field: "import_to_nest", Rules: "bail|required|integer|exists:nests,id"},
	}
	if err := h.validator().Validate(r.Context(), in, rules); err != nil {
		return err
	}
	raw, _, err := h.catalog().Fetch(r.Context(), in.String("id"))
	if err != nil {
		return err
	}
	parsed, err := eggs.Parse(raw)
	if err != nil {
		return err
	}
	tx, err := h.DB.BeginTxx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	id, err := eggs.Import(r.Context(), tx, uint32(in.Int("import_to_nest")), parsed)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"id": id}})
	return nil
}

// updateEggFromCatalog replaces an egg with a catalog egg, like "Update
// from file".
func (h *Handler) updateEggFromCatalog(w http.ResponseWriter, r *http.Request) error {
	egg, err := bind[models.Egg](r, h.DB, "egg", "SELECT * FROM eggs WHERE id = ?")
	if err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "id", Rules: "required|string|max:512"}}); err != nil {
		return err
	}
	raw, _, err := h.catalog().Fetch(r.Context(), in.String("id"))
	if err != nil {
		return err
	}
	parsed, err := eggs.Parse(raw)
	if err != nil {
		return err
	}
	tx, err := h.DB.BeginTxx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := eggs.Update(r.Context(), tx, egg.ID, parsed); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}
