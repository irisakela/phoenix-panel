package privacy

import (
	"context"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/models"
	"github.com/sylphiras/phoenix-panel/internal/testdb"
)

func TestIsIP(t *testing.T) {
	for s, want := range map[string]bool{
		"1.2.3.4": true, "0.0.0.0": true, "::1": true, "[2001:db8::1]": true, "fe80::1%eth0": true,
		"node1.example.com": false, "": false, "play.example.com": false, "1.2.3": false,
	} {
		if got := IsIP(s); got != want {
			t.Errorf("IsIP(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestIP(t *testing.T) {
	if got := IP("10.0.0.5", true); got != Hidden {
		t.Errorf("IP hid nothing: %q", got)
	}
	if got := IP("node.example.com", true); got != "node.example.com" {
		t.Errorf("host name was hidden: %q", got)
	}
	if got := IP("10.0.0.5", false); got != "10.0.0.5" {
		t.Errorf("IP hid without hide: %q", got)
	}
	alias := "203.0.113.9"
	if got := IPPtr(&alias, true); got == nil || *got != Hidden || alias != "203.0.113.9" {
		t.Errorf("IPPtr = %v (alias now %q)", got, alias)
	}
	if IPPtr(nil, true) != nil {
		t.Error("IPPtr(nil) is not nil")
	}
}

func TestText(t *testing.T) {
	cases := map[string]string{
		"1.2.3.4:25565":                         "[hidden]:25565",
		"from 192.168.0.10 and 2001:db8::5 too": "from [hidden] and [hidden] too",
		"[2001:db8::1]:2022":                    "[hidden]:2022",
		"version 1.20.4 on node.example.com":    "version 1.20.4 on node.example.com",
		"at 12:30:45":                           "at 12:30:45",
	}
	for in, want := range cases {
		if got := Text(in, true); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Text("1.2.3.4", false); got != "1.2.3.4" {
		t.Errorf("Text without hide changed the text: %q", got)
	}
}

type fakeSettings map[string]bool

func (f fakeSettings) Bool(_ context.Context, k string) bool { return f[k] }

func TestHideIPsFor(t *testing.T) {
	ctx := context.Background()
	on := fakeSettings{KeyHideIPs: true}
	if !HideIPsFor(ctx, on, &models.User{}) {
		t.Error("users see IPs with the setting on")
	}
	if HideIPsFor(ctx, on, &models.User{RootAdmin: true}) {
		t.Error("admins lose IPs in the API")
	}
	if HideIPsFor(ctx, fakeSettings{}, &models.User{}) {
		t.Error("IPs hidden with the setting off")
	}
}

func TestPrefs(t *testing.T) {
	db := testdb.Open(t, "privacy")
	ctx := context.Background()
	db.MustExec(`INSERT INTO users (uuid, username, email, password, language, root_admin, use_totp, gravatar, created_at, updated_at)
		VALUES (UUID(), 'u', 'u@example.com', 'x', 'en', 0, 0, 1, NOW(), NOW())`)
	var id uint32
	if err := db.Get(&id, "SELECT id FROM users WHERE username = 'u'"); err != nil {
		t.Fatal(err)
	}
	if p, err := Load(ctx, db, id); err != nil || p.HideSensitive {
		t.Fatalf("default prefs = %+v, %v", p, err)
	}
	for _, v := range []bool{true, false, true} {
		if err := Save(ctx, db, id, Prefs{HideSensitive: v}); err != nil {
			t.Fatal(err)
		}
		if p, err := Load(ctx, db, id); err != nil || p.HideSensitive != v {
			t.Fatalf("after saving %v: %+v, %v", v, p, err)
		}
	}
}
