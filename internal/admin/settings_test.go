package admin

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/theme"
)

func TestSettingStringNumbers(t *testing.T) {
	for in, want := range map[any]string{json.Number("512"): "512", 3.5: "3.5", true: "true", nil: "", "x": "x"} {
		if got := settingString(in); got != want {
			t.Errorf("settingString(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestThemeRules(t *testing.T) {
	check := func(in map[string]any) error {
		v := &api.Validator{}
		return v.Validate(context.Background(), api.Input(in), phoenixRules())
	}
	if err := check(map[string]any{theme.KeyAccent: "#22C55E", theme.KeyDefaultMode: "system"}); err != nil {
		t.Errorf("valid theme rejected: %v", err)
	}
	for _, bad := range []map[string]any{
		{theme.KeyAccent: "green"},
		{theme.KeyAccent: "#12345"},
		{theme.KeyLightBG: ""},
		{theme.KeyDefaultMode: "neon"},
	} {
		if err := check(bad); err == nil {
			t.Errorf("invalid theme accepted: %v", bad)
		}
	}
}
