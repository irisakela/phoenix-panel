package client

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/sylphiras/phoenix-panel/internal/api"
)

// Limits on a saved dashboard layout. They are far above what a person
// arranges by hand and keep one user's row small.
const (
	layoutMaxBytes   = 256 << 10
	layoutMaxFolders = 100
	layoutMaxServers = 5000
	layoutMaxName    = 64
	layoutMaxID      = 64
)

// DashboardFolder is a named group of servers on the dashboard.
type DashboardFolder struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Collapsed bool     `json:"collapsed"`
	Servers   []string `json:"servers"`
}

// DashboardLayout is how a user arranges their server list (Phoenix).
// Servers are referenced by UUID. Pinned servers are listed first, then the
// folders, then the remaining servers in Order; servers the layout does not
// mention keep the panel's default order after those.
type DashboardLayout struct {
	Pinned  []string          `json:"pinned"`
	Folders []DashboardFolder `json:"folders"`
	Order   []string          `json:"order"`
}

// normalizeLayout checks a layout from the client and cleans it: names are
// trimmed, duplicate and empty entries dropped, and each server ends up in
// at most one folder.
func normalizeLayout(in DashboardLayout) (DashboardLayout, error) {
	out := DashboardLayout{Pinned: []string{}, Folders: []DashboardFolder{}, Order: []string{}}
	if len(in.Folders) > layoutMaxFolders {
		return out, api.Display("DisplayException", "A dashboard can have at most 100 folders.")
	}
	total := len(in.Pinned) + len(in.Order)
	for _, f := range in.Folders {
		total += len(f.Servers)
	}
	if total > layoutMaxServers {
		return out, api.Display("DisplayException", "The dashboard layout lists too many servers.")
	}
	validID := func(s string) bool {
		return s != "" && len(s) <= layoutMaxID && !strings.ContainsFunc(s, func(r rune) bool {
			return !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
		})
	}
	uniq := func(list []string, seen map[string]bool) []string {
		res := []string{}
		for _, s := range list {
			if validID(s) && !seen[s] {
				seen[s] = true
				res = append(res, s)
			}
		}
		return res
	}
	out.Pinned = uniq(in.Pinned, map[string]bool{})
	inFolder := map[string]bool{}
	folderIDs := map[string]bool{}
	for _, f := range in.Folders {
		if !validID(f.ID) || folderIDs[f.ID] {
			continue
		}
		name := strings.TrimSpace(f.Name)
		if name == "" {
			return out, api.Display("DisplayException", "Every folder needs a name.")
		}
		if utf8.RuneCountInString(name) > layoutMaxName {
			return out, api.Display("DisplayException", "Folder names can be at most 64 characters long.")
		}
		folderIDs[f.ID] = true
		out.Folders = append(out.Folders, DashboardFolder{ID: f.ID, Name: name, Collapsed: f.Collapsed, Servers: uniq(f.Servers, inFolder)})
	}
	out.Order = uniq(in.Order, map[string]bool{})
	return out, nil
}

// dashboardLayout is GET /api/client/account/dashboard-layout.
func (h *Handler) dashboardLayout(w http.ResponseWriter, r *http.Request) error {
	var raw string
	err := h.DB.GetContext(r.Context(), &raw, "SELECT layout FROM phoenix_dashboard_layouts WHERE user_id = ?", user(r).ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var l DashboardLayout
	if raw != "" {
		// A row that no longer parses is treated as an empty layout.
		_ = json.Unmarshal([]byte(raw), &l)
	}
	l, _ = normalizeLayout(l)
	api.WriteJSON(w, http.StatusOK, api.NewItem("dashboard_layout", l))
	return nil
}

// updateDashboardLayout is PUT /api/client/account/dashboard-layout.
func (h *Handler) updateDashboardLayout(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, layoutMaxBytes))
	if err != nil {
		return api.BadRequest("The dashboard layout is too large.")
	}
	var in DashboardLayout
	if err := json.Unmarshal(body, &in); err != nil {
		return api.BadRequest("The dashboard layout is not valid JSON.")
	}
	l, err := normalizeLayout(in)
	if err != nil {
		return err
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if _, err := h.DB.ExecContext(r.Context(),
		"INSERT INTO phoenix_dashboard_layouts (user_id, layout, updated_at) VALUES (?, ?, UTC_TIMESTAMP()) ON DUPLICATE KEY UPDATE layout = VALUES(layout), updated_at = VALUES(updated_at)",
		user(r).ID, string(b)); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, api.NewItem("dashboard_layout", l))
	return nil
}
