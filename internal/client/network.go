package client

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/nodes"
)

func allocationString(a *models.Allocation) string { return fmt.Sprintf("%s:%d", a.IP, a.Port) }

// freshAllocationItem is the client AllocationTransformer, which reads
// is_default from a freshly loaded server.
func (h *Handler) freshAllocationItem(r *http.Request, a *models.Allocation) (api.Item, error) {
	ctx := r.Context()
	var s models.Server
	if a.ServerID != nil {
		if err := h.DB.GetContext(ctx, &s, "SELECT * FROM servers WHERE id = ?", *a.ServerID); err != nil {
			return api.Item{}, err
		}
	}
	return allocationItem(a, &s, h.hideIPs(r)), nil
}

func (h *Handler) listAllocations(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermAllocationRead); err != nil {
		return err
	}
	sc := srv(r)
	var allocs []models.Allocation
	if err := h.DB.SelectContext(r.Context(), &allocs, "SELECT * FROM allocations WHERE server_id = ?", sc.Server.ID); err != nil {
		return err
	}
	list := api.List{}
	for i := range allocs {
		list.Data = append(list.Data, allocationItem(&allocs[i], sc.Server, h.hideIPs(r)))
	}
	api.WriteJSON(w, http.StatusOK, list)
	return nil
}

func (h *Handler) updateAllocation(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermAllocationUpdate); err != nil {
		return err
	}
	in, err := api.ReadInput(r)
	if err != nil {
		return err
	}
	if err := h.validator().Validate(r.Context(), in, api.Rules{{Field: "notes", Rules: "nullable|string|max:256|present"}}); err != nil {
		return err
	}
	a := srv(r).Allocation
	original := a.Notes
	var notes *string
	if v, ok := in["notes"].(string); ok {
		notes = &v
	}
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE allocations SET notes = ?, updated_at = NOW() WHERE id = ?", notes, a.ID); err != nil {
		return err
	}
	a.Notes = notes
	if (original == nil) != (notes == nil) || (original != nil && *original != *notes) {
		h.log(r, serverEvent(r, "server:allocation.notes").Subject(models.MorphAllocation, uint64(a.ID)).
			Property("allocation", allocationString(a)).Property("old", original).Property("new", notes))
	}
	it, err := h.freshAllocationItem(r, a)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, it)
	return nil
}

func (h *Handler) setPrimaryAllocation(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermAllocationUpdate); err != nil {
		return err
	}
	sc := srv(r)
	a := sc.Allocation
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE servers SET allocation_id = ?, updated_at = NOW() WHERE id = ?", a.ID, sc.Server.ID); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:allocation.primary").Subject(models.MorphAllocation, uint64(a.ID)).Property("allocation", allocationString(a)))
	it, err := h.freshAllocationItem(r, a)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, it)
	return nil
}

func (h *Handler) storeAllocation(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermAllocationCreate); err != nil {
		return err
	}
	sc := srv(r)
	ctx := r.Context()
	var count int
	if err := h.DB.GetContext(ctx, &count, "SELECT COUNT(*) FROM allocations WHERE server_id = ?", sc.Server.ID); err != nil {
		return err
	}
	// A null limit compares as false in PHP, so it always counts as reached.
	if sc.Server.AllocationLimit == nil || count >= int(*sc.Server.AllocationLimit) {
		return api.Display("DisplayException", "Cannot assign additional allocations to this server: limit has been reached.")
	}
	a, err := h.assignAllocation(ctx, sc.Server)
	if err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:allocation.create").Subject(models.MorphAllocation, uint64(a.ID)).Property("allocation", allocationString(a)))
	it, err := h.freshAllocationItem(r, a)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, it)
	return nil
}

// assignAllocation is FindAssignableAllocationService.
func (h *Handler) assignAllocation(ctx context.Context, s *models.Server) (*models.Allocation, error) {
	if !h.Cfg.ClientAllocationsEnabled {
		return nil, api.Display("AutoAllocationNotEnabledException", "Server auto-allocation is not enabled for this instance.")
	}
	var primary models.Allocation
	if err := h.DB.GetContext(ctx, &primary, "SELECT * FROM allocations WHERE id = ?", s.AllocationID); err != nil {
		return nil, err
	}
	var a models.Allocation
	err := h.DB.GetContext(ctx, &a, "SELECT * FROM allocations WHERE node_id = ? AND ip = ? AND server_id IS NULL ORDER BY RAND() LIMIT 1", s.NodeID, primary.IP)
	if errors.Is(err, sql.ErrNoRows) {
		noSpace := api.Display("NoAutoAllocationSpaceAvailableException", "Cannot assign additional allocation: no more space available on node.")
		start, _ := strconv.Atoi(h.Cfg.ClientAllocationsRangeStart)
		end, _ := strconv.Atoi(h.Cfg.ClientAllocationsRangeEnd)
		if start == 0 || end == 0 {
			return nil, noSpace
		}
		var used []int
		if err := h.DB.SelectContext(ctx, &used, "SELECT port FROM allocations WHERE node_id = ? AND ip = ? AND port BETWEEN ? AND ?", s.NodeID, primary.IP, start, end); err != nil {
			return nil, err
		}
		taken := map[int]bool{}
		for _, p := range used {
			taken[p] = true
		}
		var free []int
		step := 1
		if end < start {
			step = -1
		}
		for p := start; ; p += step {
			if !taken[p] {
				free = append(free, p)
			}
			if p == end {
				break
			}
		}
		if len(free) == 0 {
			return nil, noSpace
		}
		port := free[rand.IntN(len(free))]
		if err := nodes.AssignAllocations(ctx, h.DB, s.NodeID, primary.IP, []string{strconv.Itoa(port)}, nil); err != nil {
			return nil, err
		}
		err = h.DB.GetContext(ctx, &a, "SELECT * FROM allocations WHERE node_id = ? AND ip = ? AND port = ? LIMIT 1", s.NodeID, primary.IP, port)
	}
	if err != nil {
		return nil, err
	}
	if _, err := h.DB.ExecContext(ctx, "UPDATE allocations SET server_id = ?, updated_at = NOW() WHERE id = ?", s.ID, a.ID); err != nil {
		return nil, err
	}
	if err := h.DB.GetContext(ctx, &a, "SELECT * FROM allocations WHERE id = ?", a.ID); err != nil {
		return nil, err
	}
	return &a, nil
}

func (h *Handler) deleteAllocation(w http.ResponseWriter, r *http.Request) error {
	if err := authorize(r, PermAllocationDelete); err != nil {
		return err
	}
	sc := srv(r)
	a := sc.Allocation
	if sc.Server.AllocationLimit == nil || *sc.Server.AllocationLimit == 0 {
		return api.Display("DisplayException", "You cannot delete allocations for this server: no allocation limit is set.")
	}
	if a.ID == sc.Server.AllocationID {
		return api.Display("DisplayException", "You cannot delete the primary allocation for this server.")
	}
	if _, err := h.DB.ExecContext(r.Context(), "UPDATE allocations SET notes = NULL, server_id = NULL, updated_at = NOW() WHERE id = ?", a.ID); err != nil {
		return err
	}
	h.log(r, serverEvent(r, "server:allocation.delete").Subject(models.MorphAllocation, uint64(a.ID)).Property("allocation", allocationString(a)))
	api.NoContent(w)
	return nil
}
