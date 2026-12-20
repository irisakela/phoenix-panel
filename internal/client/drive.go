package client

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/drive"
	"github.com/sylphiras/phoenix-panel/internal/privacy"
)

// Mount as drive (Phoenix): the server's WebDAV address and the user's app
// passwords for it. These routes are new and change no Pterodactyl
// response. Mounting gives the same access as SFTP, so it needs the
// file.sftp permission; each WebDAV request then checks the file
// permissions of what it does.

func (h *Handler) driveRoutes(r chi.Router) {
	if h.Drive == nil {
		return
	}
	r.Route("/drive", func(r chi.Router) {
		r.Get("/", h.w(h.driveInfo))
		r.With(resourceLimit("drive-password", 10, time.Minute)).Post("/passwords", h.w(h.storeDrivePassword))
		r.Delete("/passwords/{password}", h.w(h.deleteDrivePassword))
	})
}

func (h *Handler) driveAccess(r *http.Request) error {
	if !h.Drive.Enabled(r.Context()) {
		return api.NewError(http.StatusNotFound, "NotFoundHttpException", "Mounting servers as a drive is turned off on this panel.")
	}
	return authorize(r, drive.PermMount)
}

type drivePassword struct {
	ID         uint32  `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  *string `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	LastUsedIP *string `json:"last_used_ip"`
	// Password is only set in the response that creates it.
	Password string `json:"password,omitempty"`
}

func (h *Handler) drivePasswordJSON(p *drive.Password, hideIP bool) drivePassword {
	format := func(t *time.Time) *string {
		if t == nil {
			return nil
		}
		s := t.In(h.location()).Format(time.RFC3339)
		return &s
	}
	return drivePassword{ID: p.ID, Name: p.Name, CreatedAt: format(p.CreatedAt), LastUsedAt: format(p.LastUsedAt), LastUsedIP: privacy.IPPtr(p.LastUsedIP, hideIP)}
}

func (h *Handler) driveInfo(w http.ResponseWriter, r *http.Request) error {
	if err := h.driveAccess(r); err != nil {
		return err
	}
	sc, u := srv(r), user(r)
	list, err := h.Drive.Passwords(r.Context(), u.ID, sc.Server.ID)
	if err != nil {
		return err
	}
	out := make([]drivePassword, 0, len(list))
	for i := range list {
		out = append(out, h.drivePasswordJSON(&list[i], h.hideIPs(r)))
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{
		"object": "drive",
		"attributes": map[string]any{
			"address":       h.Drive.Address(sc.Server),
			"username":      u.Username,
			"https":         strings.HasPrefix(h.Drive.Address(sc.Server), "https://"),
			"passwords":     out,
			"max_passwords": drive.MaxPasswords,
		},
	})
	return nil
}

func (h *Handler) storeDrivePassword(w http.ResponseWriter, r *http.Request) error {
	if err := h.driveAccess(r); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "name", Rules: "required|string|max:100"}}); err != nil {
		return err
	}
	sc, u := srv(r), user(r)
	name := strings.TrimSpace(in.String("name"))
	p, token, err := h.Drive.CreatePassword(r.Context(), u.ID, sc.Server.ID, name)
	if err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:drive.password-create").Property("name", name))
	out := h.drivePasswordJSON(p, h.hideIPs(r))
	out.Password = token
	api.WriteJSON(w, http.StatusOK, map[string]any{"object": "drive_password", "attributes": out})
	return nil
}

func (h *Handler) deleteDrivePassword(w http.ResponseWriter, r *http.Request) error {
	if err := h.driveAccess(r); err != nil {
		return err
	}
	id, err := strconv.ParseUint(chi.URLParam(r, "password"), 10, 32)
	if err != nil {
		return api.ErrNotFound
	}
	sc, u := srv(r), user(r)
	p, err := h.Drive.DeletePassword(r.Context(), u.ID, sc.Server.ID, uint32(id))
	if err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:drive.password-delete").Property("name", p.Name))
	api.NoContent(w)
	return nil
}
