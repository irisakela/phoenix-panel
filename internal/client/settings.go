package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/orderedmap"
	"github.com/sylphiras/phoenix-panel/internal/servers"
)

func (h *Handler) serverService() *servers.Service {
	return &servers.Service{DB: h.DB, Wings: h.Wings, Databases: h.databases(), Log: h.Log}
}

// eggImages returns the egg's docker_images (raw, for output) and their
// values (array_values).
func (h *Handler) eggImages(r *http.Request, eggID uint32) (json.RawMessage, []string, error) {
	var raw models.JSON
	if err := h.DB.GetContext(r.Context(), &raw, "SELECT docker_images FROM eggs WHERE id = ?", eggID); err != nil {
		return nil, nil, err
	}
	var values []string
	if len(raw) > 0 {
		decoded, err := orderedmap.Decode(raw)
		if err != nil {
			return nil, nil, err
		}
		add := func(v any) {
			if s, ok := v.(string); ok {
				values = append(values, s)
			} else {
				values = append(values, fmt.Sprint(v))
			}
		}
		switch d := decoded.(type) {
		case *orderedmap.Map:
			for _, k := range d.Keys() {
				v, _ := d.Get(k)
				add(v)
			}
		case []any:
			for _, v := range d {
				add(v)
			}
		}
	}
	return json.RawMessage(raw), values, nil
}

// primaryAllocation loads the server's primary allocation for showing the
// startup command, without its IP address when the user may not see it.
func (h *Handler) primaryAllocation(r *http.Request, s *models.Server) *models.Allocation {
	var a models.Allocation
	if err := h.DB.GetContext(r.Context(), &a, "SELECT * FROM allocations WHERE id = ?", s.AllocationID); err != nil {
		return nil
	}
	return maskedAllocation(&a, h.hideIPs(r))
}

func (h *Handler) startup(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermStartupRead); err != nil {
		return err
	}
	s := srv(r).Server
	vars, err := servers.Variables(r.Context(), h.DB, s)
	if err != nil {
		return err
	}
	images, _, err := h.eggImages(r, s.EggID)
	if err != nil {
		return err
	}
	list := api.List{}
	for i := range vars {
		if vars[i].UserViewable {
			list.Data = append(list.Data, variableItem(&vars[i]))
		}
	}
	meta := orderedmap.New()
	meta.Set("startup_command", invocation(s, h.primaryAllocation(r, s), vars, false))
	meta.Set("docker_images", images)
	meta.Set("raw_startup_command", s.Startup)
	api.WriteJSON(w, http.StatusOK, listWithMeta{list, meta})
	return nil
}

// listWithMeta is a collection with ordered meta.
type listWithMeta struct {
	List api.List
	Meta *orderedmap.Map
}

func (l listWithMeta) MarshalJSON() ([]byte, error) {
	data := l.List.Data
	if data == nil {
		data = []api.Item{}
	}
	return json.Marshal(struct {
		Object string          `json:"object"`
		Data   []api.Item      `json:"data"`
		Meta   *orderedmap.Map `json:"meta"`
	}{"list", data, l.Meta})
}

func (h *Handler) updateStartupVariable(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermStartupUpdate); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "key", Rules: "required|string"}, {Field: "value", Rules: "present"}}); err != nil {
		return err
	}
	s := srv(r).Server
	vars, err := servers.Variables(r.Context(), h.DB, s)
	if err != nil {
		return err
	}
	var v *servers.Variable
	for i := range vars {
		if vars[i].EnvVariable == in.String("key") {
			v = &vars[i]
			break
		}
	}
	if v == nil || !v.UserViewable {
		return api.NewError(http.StatusBadRequest, "BadRequestHttpException", "The environment variable you are trying to edit does not exist.")
	}
	if !v.UserEditable {
		return api.NewError(http.StatusBadRequest, "BadRequestHttpException", "The environment variable you are trying to edit is read-only.")
	}
	rules := ""
	if v.Rules != nil {
		rules = *v.Rules
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "value", Rules: rules}}); err != nil {
		return err
	}
	var value *string
	if raw, ok := in["value"]; ok && raw != nil {
		sv := in.String("value")
		value = &sv
	}
	stored := ""
	if value != nil {
		stored = *value
	}
	res, err := h.DB.ExecContext(r.Context(), "UPDATE server_variables SET variable_value = ?, updated_at = NOW() WHERE server_id = ? AND variable_id = ?", stored, s.ID, v.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		if err := h.DB.GetContext(r.Context(), &exists, "SELECT COUNT(*) FROM server_variables WHERE server_id = ? AND variable_id = ?", s.ID, v.ID); err != nil {
			return err
		}
		if exists == 0 {
			if _, err := h.DB.ExecContext(r.Context(), "INSERT INTO server_variables (server_id, variable_id, variable_value, created_at, updated_at) VALUES (?, ?, ?, NOW(), NOW())", s.ID, v.ID, stored); err != nil {
				return err
			}
		}
	}
	original := v.ServerValue
	vars, err = servers.Variables(r.Context(), h.DB, s)
	if err != nil {
		return err
	}
	if (original == nil) != (value == nil) || (original != nil && *original != *value) {
		h.log(r, serverEvent(r, "server:startup.edit").Subject(models.MorphEggVariable, uint64(v.ID)).
			Property("variable", v.EnvVariable).Property("old", original).Property("new", stored))
	}
	// The response's server_value is the input as given, not the stored value.
	out := *v
	out.ServerValue = value
	it := variableItem(&out)
	m := orderedmap.New()
	m.Set("startup_command", invocation(s, h.primaryAllocation(r, s), vars, false))
	m.Set("raw_startup_command", s.Startup)
	api.WriteJSON(w, http.StatusOK, itemWithMeta{it, m})
	return nil
}

// itemWithMeta is an item with ordered meta.
type itemWithMeta struct {
	Item api.Item
	Meta *orderedmap.Map
}

func (i itemWithMeta) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(i.Item)
	if err != nil {
		return nil, err
	}
	m, err := json.Marshal(i.Meta)
	if err != nil {
		return nil, err
	}
	return append(append(append(b[:len(b)-1], []byte(`,"meta":`)...), m...), '}'), nil
}

func (h *Handler) renameServer(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermSettingsRename); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{
		{Field: "name", Rules: "required|string|min:1|max:191"},
		{Field: "description", Rules: "string|nullable"},
	}); err != nil {
		return err
	}
	s := srv(r).Server
	name := in.String("name")
	description := s.Description
	if _, ok := in["description"]; ok {
		description = in.String("description")
	}
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE servers SET name = ?, description = ?, updated_at = NOW() WHERE id = ?", name, description, s.ID); err != nil {
		return err
	}
	if s.Name != name {
		h.log(r, serverEvent(r, "server:settings.rename").Property("old", s.Name).Property("new", name))
	}
	if s.Description != description {
		h.log(r, serverEvent(r, "server:settings.description").Property("old", s.Description).Property("new", description))
	}
	api.NoContent(w)
	return nil
}

func (h *Handler) reinstallServer(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermSettingsReinstall); err != nil {
		return err
	}
	if err := h.serverService().Reinstall(r.Context(), srv(r).Server); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:reinstall"))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte("[]"))
	return nil
}

func (h *Handler) setDockerImage(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermStartupDockerImg); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	s := srv(r).Server
	_, images, err := h.eggImages(r, s.EggID)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "docker_image", Rules: `required|string|max:191|regex:/^[\w#\.\/\- ]*\|?~?[\w\.\/\-:@ ]*$/`, Extra: []api.Rule{inRule(images)}}}); err != nil {
		return err
	}
	if !slices.Contains(images, s.Image) {
		return api.NewError(http.StatusBadRequest, "BadRequestHttpException", "This server's Docker image has been manually set by an administrator and cannot be updated.")
	}
	image := in.String("docker_image")
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE servers SET image = ?, updated_at = NOW() WHERE id = ?", image, s.ID); err != nil {
		return err
	}
	if s.Image != image {
		h.log(r, serverEvent(r, "server:startup.image").Property("old", s.Image).Property("new", image))
	}
	api.NoContent(w)
	return nil
}

// inRule is Rule::in with values that may contain commas or pipes.
func inRule(values []string) api.Rule {
	return api.FuncRule{RuleName: "in", Fn: func(_ context.Context, _ string, value any) (string, error) {
		s, ok := value.(string)
		if ok && slices.Contains(values, s) {
			return "", nil
		}
		return "The selected :attribute is invalid.", nil
	}}
}
