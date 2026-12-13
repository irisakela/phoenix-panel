package admin

import (
	"net/http"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/settings"
)

// KeySetupDone is set when an admin finished or skipped the first-run
// setup wizard.
const KeySetupDone = "phoenix:setup:done"

func init() {
	settings.RegisterDefaults(map[string]string{KeySetupDone: "false"})
}

// SetupState is what the first-run wizard needs to know.
type SetupState struct {
	Done      bool   `json:"done"`
	Name      string `json:"name"`
	Locations int    `json:"locations"`
	Nodes     int    `json:"nodes"`
	MailHost  string `json:"mail_host"`
	MailFrom  string `json:"mail_from"`
	MailOK    bool   `json:"mail_configured"`
}

func (h *Handler) setupState(r *http.Request) (SetupState, error) {
	ctx := r.Context()
	s := SetupState{
		Done:     h.Settings.Bool(ctx, KeySetupDone),
		Name:     h.Settings.Get(ctx, "app:name"),
		MailHost: h.Settings.Get(ctx, "mail:mailers:smtp:host"),
		MailFrom: h.Settings.Get(ctx, "mail:from:address"),
	}
	if err := h.DB.GetContext(ctx, &s.Locations, "SELECT COUNT(*) FROM locations"); err != nil {
		return s, err
	}
	if err := h.DB.GetContext(ctx, &s.Nodes, "SELECT COUNT(*) FROM nodes"); err != nil {
		return s, err
	}
	switch s.MailHost {
	case "", "smtp.example.com", "localhost", "127.0.0.1":
	default:
		s.MailOK = true
	}
	return s, nil
}

func (h *Handler) getSetup(w http.ResponseWriter, r *http.Request) error {
	s, err := h.setupState(r)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": s})
	return nil
}

func (h *Handler) finishSetup(w http.ResponseWriter, r *http.Request) error {
	if err := h.Settings.Set(r.Context(), KeySetupDone, "true"); err != nil {
		return err
	}
	api.NoContent(w)
	return nil
}
