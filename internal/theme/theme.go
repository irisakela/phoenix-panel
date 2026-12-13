// Package theme holds the panel's look: the accent and gradient colors, the
// dark and light background colors, the default light/dark mode and the
// favicon. Admins edit it in the theme editor; values live in
// phoenix_settings.
package theme

import (
	"context"
	"html"
	"regexp"
	"strings"

	"github.com/sylphiras/phoenix-panel/internal/settings"
)

// Setting keys.
const (
	KeyAccent       = "phoenix:theme:accent"
	KeyGradientFrom = "phoenix:theme:gradient_from"
	KeyGradientTo   = "phoenix:theme:gradient_to"
	KeyDarkBG       = "phoenix:theme:dark_bg"
	KeyLightBG      = "phoenix:theme:light_bg"
	KeyDefaultMode  = "phoenix:theme:default_mode"
	KeyFaviconURL   = "phoenix:branding:favicon_url"
)

// Defaults: the original Phoenix ember look.
var Defaults = map[string]string{
	KeyAccent:       "#f97316",
	KeyGradientFrom: "#f43f5e",
	KeyGradientTo:   "#facc15",
	KeyDarkBG:       "#0b0b10",
	KeyLightBG:      "#f5f5f7",
	KeyDefaultMode:  "dark",
}

// ColorKeys are the settings that hold a #rrggbb color.
var ColorKeys = []string{KeyAccent, KeyGradientFrom, KeyGradientTo, KeyDarkBG, KeyLightBG}

// Modes users can pick from; "system" follows the device.
var Modes = []string{"dark", "light", "system"}

func init() { settings.RegisterDefaults(Defaults) }

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ValidColor reports whether s is a #rrggbb color.
func ValidColor(s string) bool { return hexColor.MatchString(s) }

// ValidMode reports whether s is a known mode.
func ValidMode(s string) bool {
	for _, m := range Modes {
		if s == m {
			return true
		}
	}
	return false
}

// ValidURL reports whether s is empty, an http(s) URL or a path on the panel.
func ValidURL(s string) bool {
	return s == "" || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") ||
		(strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//"))
}

// Theme is the panel's current look, with defaults filled in.
type Theme struct {
	Accent       string `json:"accent"`
	GradientFrom string `json:"gradient_from"`
	GradientTo   string `json:"gradient_to"`
	DarkBG       string `json:"dark_bg"`
	LightBG      string `json:"light_bg"`
	DefaultMode  string `json:"default_mode"`
	FaviconURL   string `json:"favicon_url"`
}

// Getter reads a setting.
type Getter interface {
	Get(ctx context.Context, key string) string
}

// Load reads the theme. Missing or invalid values fall back to the defaults.
func Load(ctx context.Context, s Getter) Theme {
	color := func(k string) string {
		if v := strings.TrimSpace(s.Get(ctx, k)); ValidColor(v) {
			return strings.ToLower(v)
		}
		return Defaults[k]
	}
	t := Theme{
		Accent:       color(KeyAccent),
		GradientFrom: color(KeyGradientFrom),
		GradientTo:   color(KeyGradientTo),
		DarkBG:       color(KeyDarkBG),
		LightBG:      color(KeyLightBG),
		DefaultMode:  s.Get(ctx, KeyDefaultMode),
	}
	if !ValidMode(t.DefaultMode) {
		t.DefaultMode = Defaults[KeyDefaultMode]
	}
	if f := strings.TrimSpace(s.Get(ctx, KeyFaviconURL)); ValidURL(f) {
		t.FaviconURL = f
	}
	return t
}

// Head returns the tags added to the page's <head> so the first paint
// already uses the panel's colors, mode and favicon (index.html's inline
// script reads the meta tag before React starts).
func (t Theme) Head() string {
	var b strings.Builder
	b.WriteString(`<meta name="phoenix-default-theme" content="` + html.EscapeString(t.DefaultMode) + `">`)
	// Colors are validated as #rrggbb, so they are safe inside <style>.
	b.WriteString(`<style id="phoenix-theme">:root{--accent:` + t.Accent + `;--grad-from:` + t.GradientFrom +
		`;--grad-to:` + t.GradientTo + `;--bg-dark:` + t.DarkBG + `;--bg-light:` + t.LightBG + `}</style>`)
	if t.FaviconURL != "" {
		b.WriteString(`<link rel="icon" href="` + html.EscapeString(t.FaviconURL) + `">`)
	}
	return b.String()
}
