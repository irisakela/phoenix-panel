package client

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/domains"
)

// The domain manager is a Phoenix feature: these routes are new and change
// no Pterodactyl response. Linking a domain is part of the server's
// network, so subusers need the allocation permissions.

func (h *Handler) domainScope(r *http.Request) (domains.Access, error) {
	sc, u := srv(r), user(r)
	if !sc.can(u, "allocation.read") {
		return domains.Access{}, api.Forbidden("This action is unauthorized.")
	}
	return domains.Access{ServerID: sc.Server.ID, UserID: u.ID, Write: sc.can(u, "allocation.update"), Admin: u.RootAdmin}, nil
}

func (h *Handler) domainRoutes(r chi.Router) {
	if h.Domains == nil {
		return
	}
	r.Route("/domains", func(r chi.Router) {
		h.Domains.ServerRoutes(r, h.domainScope, func(r *http.Request, event, name string) {
			h.log(r, serverEvent(r, "server:domain."+event).Property("name", name))
		})
	})
}

// accountDomainRoutes are the user's own domains: /account/domains.
func (h *Handler) accountDomainRoutes(r chi.Router) {
	if h.Domains == nil {
		return
	}
	r.Route("/account/domains", func(r chi.Router) {
		h.Domains.AccountRoutes(r, func(r *http.Request) uint32 { return user(r).ID })
	})
}
