package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/auth"
	"github.com/sylphiras/phoenix-panel/internal/models"
)

func fullKey() *models.APIKey {
	return &models.APIKey{KeyType: models.APIKeyTypeApplication, RServers: 3, RNodes: 3, RAllocations: 3, RUsers: 3,
		RLocations: 3, RNests: 3, REggs: 3, RDatabaseHosts: 3, RServerDatabases: 3}
}

func TestAdminEndpointsNeedFullApplicationKey(t *testing.T) {
	admin := &models.User{ID: 1, RootAdmin: true}
	limited := fullKey()
	limited.RServers = 1 // read-only on servers
	none := &models.APIKey{KeyType: models.APIKeyTypeApplication}
	for _, tc := range []struct {
		name string
		p    *auth.Principal
		want int
	}{
		{"admin session", &auth.Principal{User: admin}, http.StatusNoContent},
		{"full application key", &auth.Principal{User: admin, Key: fullKey()}, http.StatusNoContent},
		{"application key without permissions", &auth.Principal{User: admin, Key: none}, http.StatusForbidden},
		{"limited application key", &auth.Principal{User: admin, Key: limited}, http.StatusForbidden},
		{"client key of an admin", &auth.Principal{User: admin, Key: &models.APIKey{KeyType: models.APIKeyTypeAccount}}, http.StatusForbidden},
		{"non-admin session", &auth.Principal{User: &models.User{ID: 2}}, http.StatusForbidden},
	} {
		h := RequireSessionOrApplicationKey(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
		req := httptest.NewRequest(http.MethodPost, "/api/phoenix/admin/api-keys", nil)
		req = req.WithContext(auth.WithPrincipal(req.Context(), tc.p))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}
