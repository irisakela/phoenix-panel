package passkeys

import (
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/models"
)

func TestRelyingParty(t *testing.T) {
	h := &Handler{AppURL: "https://panel.example.com:8443"}
	wa, err := h.webauthn()
	if err != nil {
		t.Fatal(err)
	}
	if wa.Config.RPID != "panel.example.com" || wa.Config.RPOrigins[0] != "https://panel.example.com:8443" {
		t.Fatalf("rp = %q %v", wa.Config.RPID, wa.Config.RPOrigins)
	}
	if _, err := (&Handler{AppURL: "not a url"}).webauthn(); err == nil {
		t.Fatal("a panel URL without a host was accepted")
	}
}

func TestDisplayName(t *testing.T) {
	first, dash := "Dana", "-"
	if got := displayName(&models.User{Username: "dana", NameFirst: &first, NameLast: &dash}); got != "Dana" {
		t.Errorf("display name = %q", got)
	}
	if got := displayName(&models.User{Username: "dana"}); got != "dana" {
		t.Errorf("display name = %q", got)
	}
}
