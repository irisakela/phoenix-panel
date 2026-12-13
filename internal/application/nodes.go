package application

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/crypto/hash"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/nodes"
)

var nodeAttributes = map[string]string{
	"daemon_base": "Daemon Base Path",
	"upload_size": "File Upload Size Limit",
	"location_id": "Location",
	"public":      "Node Visibility",
}

// nodeRules is StoreNodeRequest::rules (Node::$validationRules, snake-cased).
func nodeRules() api.Rules {
	return api.Rules{
		{Field: "name", Rules: `required|regex:/^([\w .-]{1,100})$/`},
		{Field: "description", Rules: "string|nullable"},
		{Field: "location_id", Rules: "required|exists:locations,id"},
		{Field: "public", Rules: "boolean"},
		{Field: "fqdn", Rules: "required|string"},
		{Field: "scheme", Rules: "required"},
		{Field: "behind_proxy", Rules: "boolean"},
		{Field: "memory", Rules: "required|numeric|min:1"},
		{Field: "memory_overallocate", Rules: "required|numeric|min:-1"},
		{Field: "disk", Rules: "required|numeric|min:1"},
		{Field: "disk_overallocate", Rules: "required|numeric|min:-1"},
		{Field: "daemon_base", Rules: `sometimes|required|regex:/^([\/][\d\w.\-\/]+)$/`},
		{Field: "daemon_sftp", Rules: "required|numeric|between:1,65535"},
		{Field: "daemon_listen", Rules: "required|numeric|between:1,65535"},
		{Field: "maintenance_mode", Rules: "boolean"},
		{Field: "upload_size", Rules: "int|min:1"},
	}
}

func (h *Handler) listNodes(w http.ResponseWriter, r *http.Request) error {
	if err := auth.Authorize(r, auth.ResourceNodes, auth.Read); err != nil {
		return err
	}
	lq, err := api.ParseListQuery(r, api.ListOptions{
		Filters:        []api.Filter{{Name: "uuid"}, {Name: "name"}, {Name: "fqdn"}, {Name: "daemon_token_id"}},
		Sorts:          []api.Sort{{Name: "id"}, {Name: "uuid"}, {Name: "memory"}, {Name: "disk"}},
		DefaultPerPage: 50, Table: "nodes",
	})
	if err != nil {
		return err
	}
	t, inc := h.tc(r), includes(r)
	return paginate(w, r, h.DB, "nodes", lq, func(n *models.Node) (api.Item, error) { return t.node(n, inc) })
}

func (h *Handler) viewNode(w http.ResponseWriter, r *http.Request) error {
	n, err := bind[models.Node](r, h.DB, "node", "SELECT * FROM nodes WHERE id = ?")
	if err != nil {
		return err
	}
	if err := auth.Authorize(r, auth.ResourceNodes, auth.Read); err != nil {
		return err
	}
	it, err := h.tc(r).node(n, includes(r))
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, it)
	return nil
}

func (h *Handler) nodeConfiguration(w http.ResponseWriter, r *http.Request) error {
	n, err := bind[models.Node](r, h.DB, "node", "SELECT * FROM nodes WHERE id = ?")
	if err != nil {
		return err
	}
	if err := auth.Authorize(r, auth.ResourceNodes, auth.Write); err != nil {
		return err
	}
	cfg, err := nodes.Configuration(r.Context(), h.DB, h.Enc, h.Cfg.PanelURL(r), n)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, cfg)
	return nil
}

// nodeColumns maps validated keys to columns (StoreNodeRequest::validated).
var nodeColumns = []struct{ key, col string }{
	{"name", "name"}, {"description", "description"}, {"location_id", "location_id"}, {"public", "public"},
	{"fqdn", "fqdn"}, {"scheme", "scheme"}, {"behind_proxy", "behind_proxy"}, {"memory", "memory"},
	{"memory_overallocate", "memory_overallocate"}, {"disk", "disk"}, {"disk_overallocate", "disk_overallocate"},
	{"daemon_base", "daemonBase"}, {"daemon_sftp", "daemonSFTP"}, {"daemon_listen", "daemonListen"},
	{"maintenance_mode", "maintenance_mode"}, {"upload_size", "upload_size"},
}

func nodeValue(data api.Input, key string) any {
	switch key {
	case "public", "behind_proxy", "maintenance_mode":
		return data.Bool(key)
	case "location_id", "memory", "memory_overallocate", "disk", "disk_overallocate", "daemon_sftp", "daemon_listen", "upload_size":
		return data.Int(key)
	case "description":
		return data.StringPtr(key)
	}
	return data.String(key)
}

func (h *Handler) storeNode(w http.ResponseWriter, r *http.Request) error {
	if err := auth.Authorize(r, auth.ResourceNodes, auth.Write); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	rules := nodeRules()
	v := h.validator()
	v.Attributes = nodeAttributes
	if err := v.Validate(r.Context(), in, rules); err != nil {
		return err
	}
	data := api.Validated(in, rules)
	if !data.Has("daemon_base") || data["daemon_base"] == nil {
		data["daemon_base"] = "/var/lib/pterodactyl/volumes"
	}

	token, err := h.Enc.EncryptString(hash.RandomString(64))
	if err != nil {
		return err
	}
	cols := []string{"uuid", "daemon_token_id", "daemon_token", "created_at", "updated_at"}
	now := time.Now()
	args := []any{uuid.NewString(), hash.RandomString(16), token, now, now}
	// Model defaults for columns not given.
	defaults := map[string]any{"public": true, "behind_proxy": false, "maintenance_mode": false, "upload_size": 100, "daemon_sftp": 2022, "daemon_listen": 8080}
	for _, c := range nodeColumns {
		if data.Has(c.key) {
			cols, args = append(cols, "`"+c.col+"`"), append(args, nodeValue(data, c.key))
		} else if d, ok := defaults[c.key]; ok {
			cols, args = append(cols, "`"+c.col+"`"), append(args, d)
		}
	}
	res, err := h.DB.ExecContext(r.Context(), "INSERT INTO nodes ("+strings.Join(cols, ", ")+") VALUES ("+strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ")+")", args...)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	var n models.Node
	if err := h.DB.GetContext(r.Context(), &n, "SELECT * FROM nodes WHERE id = ?", id); err != nil {
		return err
	}
	it, err := h.tc(r).node(&n, includes(r))
	if err != nil {
		return err
	}
	return created(w, r, it, fmt.Sprintf("/nodes/%d", n.ID))
}

func (h *Handler) updateNode(w http.ResponseWriter, r *http.Request) error {
	n, err := bind[models.Node](r, h.DB, "node", "SELECT * FROM nodes WHERE id = ?")
	if err != nil {
		return err
	}
	if err := auth.Authorize(r, auth.ResourceNodes, auth.Write); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	rules := nodeRules()
	v := h.validator()
	v.Attributes = nodeAttributes
	if err := v.Validate(r.Context(), in, rules); err != nil {
		return err
	}
	data := api.Validated(in, rules)
	if !data.Has("daemon_base") || data["daemon_base"] == nil {
		data["daemon_base"] = "/var/lib/pterodactyl/volumes"
	}
	sets, args := []string{}, []any{}
	for _, c := range nodeColumns {
		if data.Has(c.key) {
			sets, args = append(sets, "`"+c.col+"` = ?"), append(args, nodeValue(data, c.key))
		}
	}
	// Only a literal JSON true resets the secret ($request->input('reset_secret') === true).
	if b, ok := in["reset_secret"].(bool); ok && b {
		token, err := h.Enc.EncryptString(hash.RandomString(64))
		if err != nil {
			return err
		}
		sets, args = append(sets, "daemon_token = ?", "daemon_token_id = ?"), append(args, token, hash.RandomString(16))
	}
	sets, args = append(sets, "updated_at = ?"), append(args, time.Now(), n.ID)
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE nodes SET "+join(sets)+" WHERE id = ?", args...); err != nil {
		return err
	}
	var updated models.Node
	if err := h.DB.GetContext(r.Context(), &updated, "SELECT * FROM nodes WHERE id = ?", n.ID); err != nil {
		return err
	}
	// Push the new configuration to Wings, using the old connection details
	// except for the FQDN (NodeUpdateService).
	target := *n
	target.FQDN = updated.FQDN
	if err := h.pushNodeConfig(r, &target, &updated); err != nil {
		h.Log.Warn("updating wings configuration failed", "node", n.ID, "error", err)
		return api.Display("ConfigurationNotPersistedException", "The daemon configuration has been updated, however there was an error encountered while attempting to automatically update the configuration file on the Daemon. You will need to manually update the configuration file (config.yml) for the daemon to apply these changes.")
	}
	tc := h.tc(r)
	it, err := tc.node(&updated, includes(r))
	if err != nil {
		return err
	}
	if it, err = tc.withLoadedMounts(it, updated.ID); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, it)
	return nil
}

// pushNodeConfig sends the node's new configuration to Wings. Its remote:
// follows the request, so an https admin never pushes an http remote:.
func (h *Handler) pushNodeConfig(r *http.Request, conn, n *models.Node) error {
	ctx := r.Context()
	cfg, err := nodes.Configuration(ctx, h.DB, h.Enc, h.Cfg.PanelURL(r), n)
	if err != nil {
		return err
	}
	return h.Wings.UpdateConfiguration(ctx, conn, cfg)
}

func (h *Handler) deleteNode(w http.ResponseWriter, r *http.Request) error {
	n, err := bind[models.Node](r, h.DB, "node", "SELECT * FROM nodes WHERE id = ?")
	if err != nil {
		return err
	}
	if err := auth.Authorize(r, auth.ResourceNodes, auth.Write); err != nil {
		return err
	}
	var count int
	if err := h.DB.GetContext(r.Context(), &count, "SELECT COUNT(id) FROM servers WHERE node_id = ?", n.ID); err != nil {
		return err
	}
	if count > 0 {
		return api.Display("HasActiveServersException", "A node must have no servers linked to it in order to be deleted.")
	}
	if _, err := h.DB.ExecContext(r.Context(), "DELETE FROM nodes WHERE id = ?", n.ID); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}

func (h *Handler) deployableNodes(w http.ResponseWriter, r *http.Request) error {
	if err := auth.Authorize(r, auth.ResourceNodes, auth.Read); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	// Query-string arrays: location_ids[]=1&location_ids[]=2
	if ids, ok := r.URL.Query()["location_ids[]"]; ok {
		arr := make([]any, len(ids))
		for i, v := range ids {
			arr[i] = v
		}
		in["location_ids"] = arr
	}
	rules := api.Rules{
		{Field: "page", Rules: "integer"},
		{Field: "memory", Rules: "required|integer|min:0"},
		{Field: "disk", Rules: "required|integer|min:0"},
		{Field: "location_ids", Rules: "array"},
		{Field: "location_ids.*", Rules: "integer"},
	}
	if err := h.validator().Validate(r.Context(), in, rules); err != nil {
		return err
	}
	var locs []int64
	if arr, ok := in["location_ids"].([]any); ok {
		for i := range arr {
			locs = append(locs, api.Input{"v": arr[i]}.Int("v"))
		}
	}
	q := r.URL.Query()
	var page *int
	if p := q.Get("page"); p != "" {
		pp, _ := api.ParsePagination(q, 50)
		page = &pp
	}
	_, perPage := api.ParsePagination(q, 50)
	found, total, err := nodes.FindViable(r.Context(), h.DB, locs, in.Int("memory"), in.Int("disk"), page, perPage)
	if err != nil {
		return err
	}
	t, inc := h.tc(r), includes(r)
	list := api.List{}
	for i := range found {
		var sums [2]string
		if err := h.DB.QueryRowContext(r.Context(), "SELECT CAST(IFNULL(SUM(memory), 0) AS CHAR), CAST(IFNULL(SUM(disk), 0) AS CHAR) FROM servers WHERE node_id = ?", found[i].ID).Scan(&sums[0], &sums[1]); err != nil {
			return err
		}
		it, err := t.nodeWithSums(&found[i], inc, &sums)
		if err != nil {
			return err
		}
		list.Data = append(list.Data, it)
	}
	if page != nil {
		list.Meta = api.Pagination(r, total, len(found), *page, perPage)
	}
	api.WriteJSON(w, http.StatusOK, list)
	return nil
}
