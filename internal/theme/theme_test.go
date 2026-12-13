package theme

import (
	"context"
	"strings"
	"testing"
)

type fake map[string]string

func (f fake) Get(_ context.Context, k string) string {
	if v, ok := f[k]; ok {
		return v
	}
	return Defaults[k]
}

func TestLoadDefaults(t *testing.T) {
	th := Load(context.Background(), fake{})
	if th.Accent != "#f97316" || th.DefaultMode != "dark" || th.FaviconURL != "" {
		t.Fatalf("unexpected defaults: %+v", th)
	}
}

func TestLoadFallsBackOnBadValues(t *testing.T) {
	th := Load(context.Background(), fake{
		KeyAccent:      "red",
		KeyGradientTo:  "",
		KeyDarkBG:      "#0A0B0C",
		KeyDefaultMode: "neon",
		KeyFaviconURL:  "javascript:alert(1)",
	})
	if th.Accent != Defaults[KeyAccent] || th.GradientTo != Defaults[KeyGradientTo] {
		t.Errorf("invalid colors not replaced: %+v", th)
	}
	if th.DarkBG != "#0a0b0c" {
		t.Errorf("DarkBG = %q, want lower-cased value", th.DarkBG)
	}
	if th.DefaultMode != "dark" || th.FaviconURL != "" {
		t.Errorf("invalid mode or favicon kept: %+v", th)
	}
}

func TestHeadEscapes(t *testing.T) {
	th := Load(context.Background(), fake{KeyFaviconURL: `/fav.png"><script>`, KeyDefaultMode: "light"})
	h := th.Head()
	if strings.Contains(h, "<script>") {
		t.Fatalf("favicon not escaped: %s", h)
	}
	for _, want := range []string{`content="light"`, "--accent:#f97316", `rel="icon"`} {
		if !strings.Contains(h, want) {
			t.Errorf("Head() missing %q: %s", want, h)
		}
	}
}

func TestValidURL(t *testing.T) {
	for s, want := range map[string]bool{"": true, "/x.png": true, "https://a/b.png": true, "//evil/x": false, "data:image/png;base64,x": false} {
		if ValidURL(s) != want {
			t.Errorf("ValidURL(%q) = %v", s, !want)
		}
	}
}
