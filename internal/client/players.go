package client

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/players"
)

// The Minecraft player manager is a Phoenix feature: these routes are new
// and change no Pterodactyl response.

// Player manager permissions. control.console grants all of them, since a
// subuser with the console can type these commands anyway.
const (
	PermPlayerRead      = "player.read"
	PermPlayerKick      = "player.kick"
	PermPlayerBan       = "player.ban"
	PermPlayerWhitelist = "player.whitelist"
	PermPlayerOp        = "player.op"
)

func (h *Handler) playerRoutes(r chi.Router) {
	r.Get("/", h.w(h.listPlayers))
	r.With(resourceLimit("player", 30, time.Minute)).Post("/", h.w(h.playerAction))
}

func canPlayers(r *http.Request, permission string) bool {
	sc, u := srv(r), user(r)
	return sc.can(u, permission) || sc.can(u, PermControlConsole)
}

func actionPermission(a players.Action) string {
	switch a {
	case players.Kick:
		return PermPlayerKick
	case players.BanPlayer, players.Pardon:
		return PermPlayerBan
	case players.WhitelistAdd, players.WhitelistRemove, players.WhitelistOn, players.WhitelistOff:
		return PermPlayerWhitelist
	case players.Op, players.Deop:
		return PermPlayerOp
	}
	return ""
}

func (h *Handler) playersService() *players.Service {
	h.playersOnce.Do(func() {
		if h.Players == nil {
			h.Players = &players.Service{Wings: h.Wings}
		}
	})
	return h.Players
}

func (h *Handler) listPlayers(w http.ResponseWriter, r *http.Request) error {
	if !canPlayers(r, PermPlayerRead) {
		return api.ErrUnauthorized
	}
	sc := srv(r)
	if err := stateConflict(sc); err != nil {
		return err
	}
	ctx := r.Context()
	svc := h.playersService()
	details, err := h.Wings.ServerDetails(ctx, sc.Node, sc.Server.UUID)
	if err != nil {
		return err
	}
	state, _ := details["state"].(string)
	var online *players.Online
	if state == "running" {
		o, err := svc.Online(ctx, sc.Node, sc.Server.UUID)
		if err != nil {
			return err
		}
		online = &o
	}
	lists := svc.Lists(ctx, sc.Node, sc.Server.UUID)
	api.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"state":             state,
		"online":            online,
		"whitelist_enabled": lists.WhitelistEnabled,
		"whitelist":         lists.Whitelist,
		"operators":         lists.Operators,
		"banned":            lists.Banned,
		"can": map[string]bool{
			"kick":      canPlayers(r, PermPlayerKick),
			"ban":       canPlayers(r, PermPlayerBan),
			"whitelist": canPlayers(r, PermPlayerWhitelist),
			"op":        canPlayers(r, PermPlayerOp),
		},
	}})
	return nil
}

func (h *Handler) playerAction(w http.ResponseWriter, r *http.Request) error {
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	names := make([]string, len(players.Actions))
	for i, a := range players.Actions {
		names[i] = string(a)
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "action", Rules: "required|string|in:" + strings.Join(names, ",")}}); err != nil {
		return err
	}
	action := players.Action(in.String("action"))
	if !canPlayers(r, actionPermission(action)) {
		return api.ErrUnauthorized
	}
	sc := srv(r)
	if err := stateConflict(sc); err != nil {
		return err
	}
	rules := api.Rules{{Field: "reason", Rules: "nullable|string|max:200"}}
	if action.NeedsPlayer() {
		rules = append(rules, api.FieldRules{Field: "player", Rules: `required|string|regex:/^[.*]?[A-Za-z0-9_]{1,24}$/`})
	}
	v := h.validator()
	v.Messages = map[string]string{"player.regex": "That is not a valid Minecraft player name."}
	if err := v.Validate(r.Context(), in, rules); err != nil {
		return err
	}
	player := ""
	if action.NeedsPlayer() {
		player = in.String("player")
	}
	reason := ""
	if action == players.Kick || action == players.BanPlayer {
		reason = players.CleanReason(in.String("reason"))
	}
	if err := h.playersService().Run(r.Context(), sc.Node, sc.Server.UUID, action, player, reason); err != nil {
		return err
	}
	e := serverEvent(r, "server:player."+string(action))
	if player != "" {
		e = e.Property("player", player)
	}
	if reason != "" {
		e = e.Property("reason", reason)
	}
	h.log(r, e)
	api.NoContent(w)
	return nil
}
