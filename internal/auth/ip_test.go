package auth

import (
	"net"
	"net/http/httptest"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/models"
)

// Every form the client API accepts for allowed IPs must also be matched
// when the key is used, or such a key could never be used at all.
func TestAllowedIPForms(t *testing.T) {
	for _, tc := range []struct {
		allowed, ip string
		ok          bool
	}{
		{`["203.0.113.7"]`, "203.0.113.7", true},
		{`["203.0.113.7"]`, "203.0.113.8", false},
		{`["203.0.113.0/24"]`, "203.0.113.200", true},
		{`["203.0.113.0/24"]`, "203.0.114.1", false},
		{`["203.0.113.10-203.0.113.20"]`, "203.0.113.15", true},
		{`["203.0.113.10-203.0.113.20"]`, "203.0.113.21", false},
		{`["203.0.113.*"]`, "203.0.113.99", true},
		{`["203.0.113.*"]`, "203.0.112.99", false},
		{`["203.0.*.*"]`, "203.0.42.1", true},
		{`["3405803783"]`, "203.0.113.7", true},
		{`["2001:db8::/32"]`, "2001:db8::1", true},
		{`["2001:db8::/32"]`, "203.0.113.7", false},
		{`["not an ip"]`, "203.0.113.7", false},
		{`["10.0.0.1", "203.0.113.0/24"]`, "203.0.113.7", true},
		{`[]`, "198.51.100.1", true},
	} {
		allowed := tc.allowed
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = net.JoinHostPort(tc.ip, "1234")
		err := checkIP(r, &models.APIKey{AllowedIPs: &allowed})
		if (err == nil) != tc.ok {
			t.Errorf("allowed %s, ip %s: got %v, want allowed=%v", tc.allowed, tc.ip, err, tc.ok)
		}
	}
}
