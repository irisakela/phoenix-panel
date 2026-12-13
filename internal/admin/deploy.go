package admin

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/crypto/hash"
	"github.com/sylphiras/phoenix-panel/internal/models"
)

// deployToken is NodeAutoDeployController: it reuses (or creates) an
// application key of the signed-in admin with read and write access to
// nodes, and returns the `wings configure` command that uses it.
func (h *Handler) deployToken(w http.ResponseWriter, r *http.Request) error {
	n, err := bind[models.Node](r, h.DB, "node", "SELECT * FROM nodes WHERE id = ?")
	if err != nil {
		return err
	}
	ctx := r.Context()
	u := auth.FromContext(ctx).User
	var key models.APIKey
	err = h.DB.GetContext(ctx, &key, "SELECT * FROM api_keys WHERE user_id = ? AND key_type = ? AND r_nodes = 3 ORDER BY id LIMIT 1", u.ID, models.APIKeyTypeApplication)
	if errors.Is(err, sql.ErrNoRows) {
		identifier := "ptla_" + hash.RandomString(16-len("ptla_"))
		enc, err := h.Enc.EncryptString(hash.RandomString(32))
		if err != nil {
			return err
		}
		now := time.Now()
		if _, err := h.DB.ExecContext(ctx, `INSERT INTO api_keys (user_id, key_type, identifier, token, memo, allowed_ips, r_nodes, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'Automatically generated node deployment key.', '[]', 3, ?, ?)`, u.ID, models.APIKeyTypeApplication, identifier, enc, now, now); err != nil {
			return err
		}
		err = h.DB.GetContext(ctx, &key, "SELECT * FROM api_keys WHERE identifier = ?", identifier)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	plain, err := h.Enc.DecryptString(key.Token)
	if err != nil {
		return err
	}
	token := *key.Identifier + plain
	cmd := fmt.Sprintf("cd /etc/pterodactyl && sudo wings configure --panel-url %s --token %s --node %d", h.Cfg.PanelURL(r), token, n.ID)
	if os.Getenv("APP_DEBUG") == "true" {
		cmd += " --allow-insecure"
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"node": n.ID, "token": token, "command": cmd})
	return nil
}
