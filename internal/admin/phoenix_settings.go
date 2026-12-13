package admin

import (
	"net/http"
	"strings"

	"github.com/sylphiras/phoenix-panel/internal/alerts"
	"github.com/sylphiras/phoenix-panel/internal/api"
	"github.com/sylphiras/phoenix-panel/internal/domains"
	"github.com/sylphiras/phoenix-panel/internal/drive"
	"github.com/sylphiras/phoenix-panel/internal/malware"
	"github.com/sylphiras/phoenix-panel/internal/mcversions"
	"github.com/sylphiras/phoenix-panel/internal/nodehealth"
	"github.com/sylphiras/phoenix-panel/internal/splits"
	"github.com/sylphiras/phoenix-panel/internal/sso"
	"github.com/sylphiras/phoenix-panel/internal/stats"
	"github.com/sylphiras/phoenix-panel/internal/theme"
)

// Phoenix-only settings (branding and theme, sign-in providers, server
// splitting and node health), stored in phoenix_settings.

// KeyLogoURL is an optional logo shown instead of the default one.
const KeyLogoURL = "phoenix:branding:logo_url"

func boolRule() string { return "sometimes|required|in:true,false" }

// phoenixRules lists every Phoenix setting with its validation rule.
func phoenixRules() api.Rules {
	rules := api.Rules{
		{Field: KeyLogoURL, Rules: "sometimes|nullable|string|max:500"},
		{Field: theme.KeyFaviconURL, Rules: "sometimes|nullable|string|max:500"},
		{Field: theme.KeyDefaultMode, Rules: "sometimes|required|in:" + strings.Join(theme.Modes, ",")},
		{Field: sso.KeyLinkByEmail, Rules: boolRule()},
		{Field: sso.KeyRegister, Rules: boolRule()},
		{Field: splits.KeyEnabled, Rules: boolRule()},
		{Field: splits.KeyMaxSplits, Rules: "sometimes|required|integer|between:0,100"},
		{Field: splits.KeyMinMemory, Rules: "sometimes|required|integer|between:0,10000000"},
		{Field: splits.KeyMinDisk, Rules: "sometimes|required|integer|between:0,100000000"},
		{Field: splits.KeyMinCPU, Rules: "sometimes|required|integer|between:0,100000"},
		{Field: splits.KeyMaxMemory, Rules: "sometimes|required|integer|between:0,10000000"},
		{Field: splits.KeyMaxDisk, Rules: "sometimes|required|integer|between:0,100000000"},
		{Field: splits.KeyMaxCPU, Rules: "sometimes|required|integer|between:0,100000"},
		{Field: nodehealth.KeyEnabled, Rules: boolRule()},
		{Field: nodehealth.KeyPublic, Rules: boolRule()},
		{Field: nodehealth.KeyInterval, Rules: "sometimes|required|integer|between:15,3600"},
		{Field: stats.KeyEnabled, Rules: boolRule()},
		{Field: stats.KeyInterval, Rules: "sometimes|required|integer|between:15,3600"},
		{Field: stats.KeyRetention, Rules: "sometimes|required|integer|between:1,90"},
		{Field: alerts.KeyEnabled, Rules: boolRule()},
		{Field: alerts.KeyServerWebhooks, Rules: boolRule()},
		{Field: alerts.KeyCPU, Rules: "sometimes|required|integer|between:1,100"},
		{Field: alerts.KeyMemory, Rules: "sometimes|required|integer|between:1,100"},
		{Field: alerts.KeyDisk, Rules: "sometimes|required|integer|between:1,100"},
		{Field: alerts.KeyDuration, Rules: "sometimes|required|integer|between:0,1440"},
		{Field: alerts.KeyCooldown, Rules: "sometimes|required|integer|between:1,10080"},
		{Field: alerts.KeyNodeFailures, Rules: "sometimes|required|integer|between:1,100"},
		{Field: mcversions.KeyEnabled, Rules: boolRule()},
		{Field: mcversions.KeyCatalogURL, Rules: "sometimes|nullable|string|max:500"},
		{Field: malware.KeyEnabled, Rules: boolRule()},
		{Field: malware.KeyFailClosed, Rules: boolRule()},
		{Field: malware.KeyScanEdits, Rules: boolRule()},
		{Field: malware.KeyMaxSize, Rules: "sometimes|required|integer|between:0,100000"},
		{Field: malware.KeyClamEnabled, Rules: boolRule()},
		{Field: malware.KeyClamAddress, Rules: "sometimes|nullable|string|max:500"},
		{Field: malware.KeyVTEnabled, Rules: boolRule()},
		{Field: malware.KeyVTKey, Rules: "sometimes|nullable|string|max:500"},
		{Field: malware.KeyVTThreshold, Rules: "sometimes|required|integer|between:1,100"},
		{Field: malware.KeyHTTPEnabled, Rules: boolRule()},
		{Field: malware.KeyHTTPURL, Rules: "sometimes|nullable|string|max:500"},
		{Field: malware.KeyHTTPKey, Rules: "sometimes|nullable|string|max:500"},
		{Field: domains.KeyEnabled, Rules: boolRule()},
		{Field: domains.KeyUserDomains, Rules: boolRule()},
		{Field: domains.KeyMaxPerServer, Rules: "sometimes|required|integer|between:0,100"},
		{Field: domains.KeyMaxPerUser, Rules: "sometimes|required|integer|between:0,100"},
		{Field: domains.KeyPanelAddress, Rules: "sometimes|nullable|string|max:191"},
		{Field: drive.KeyEnabled, Rules: boolRule()},
	}
	for _, k := range theme.ColorKeys {
		rules = append(rules, api.FieldRules{Field: k, Rules: "sometimes|required|string|regex:/^#[0-9a-fA-F]{6}$/"})
	}
	for _, p := range sso.Providers {
		rules = append(rules,
			api.FieldRules{Field: sso.Key(p.ID, "enabled"), Rules: boolRule()},
			api.FieldRules{Field: sso.Key(p.ID, "client_id"), Rules: "sometimes|nullable|string|max:191"},
			api.FieldRules{Field: sso.Key(p.ID, "client_secret"), Rules: "sometimes|nullable|string|max:500"},
			api.FieldRules{Field: sso.Key(p.ID, "callback_url"), Rules: "sometimes|nullable|string|max:500"},
		)
	}
	return rules
}

func phoenixAttributes() map[string]string {
	a := map[string]string{
		KeyLogoURL:               "Logo URL",
		sso.KeyLinkByEmail:       "Link accounts by email",
		sso.KeyRegister:          "Create accounts on first sign-in",
		splits.KeyEnabled:        "Server splitting",
		splits.KeyMaxSplits:      "Splits per server",
		splits.KeyMinMemory:      "Minimum memory",
		splits.KeyMinDisk:        "Minimum disk",
		splits.KeyMinCPU:         "Minimum CPU",
		splits.KeyMaxMemory:      "Maximum memory",
		splits.KeyMaxDisk:        "Maximum disk",
		splits.KeyMaxCPU:         "Maximum CPU",
		nodehealth.KeyEnabled:    "Node health",
		nodehealth.KeyPublic:     "Show node status to users",
		nodehealth.KeyInterval:   "Check interval",
		stats.KeyEnabled:         "Resource graphs",
		stats.KeyInterval:        "Sample interval",
		stats.KeyRetention:       "Keep history for",
		alerts.KeyEnabled:        "Alerts",
		alerts.KeyServerWebhooks: "Server owner webhooks",
		alerts.KeyCPU:            "CPU threshold",
		alerts.KeyMemory:         "Memory threshold",
		alerts.KeyDisk:           "Disk threshold",
		alerts.KeyDuration:       "High usage duration",
		alerts.KeyCooldown:       "Repeat alerts after",
		alerts.KeyNodeFailures:   "Failed checks before a node is offline",
		mcversions.KeyEnabled:    "Version switcher",
		mcversions.KeyCatalogURL: "Version catalog URL",
		malware.KeyEnabled:       "Malware scanning",
		malware.KeyFailClosed:    "Block files that cannot be scanned",
		malware.KeyScanEdits:     "Scan files saved in the editor",
		malware.KeyMaxSize:       "Largest file scanned",
		malware.KeyClamEnabled:   "ClamAV",
		malware.KeyClamAddress:   "ClamAV address",
		malware.KeyVTEnabled:     "VirusTotal",
		malware.KeyVTKey:         "VirusTotal API key",
		malware.KeyVTThreshold:   "VirusTotal detections",
		malware.KeyHTTPEnabled:   "Custom scanner",
		malware.KeyHTTPURL:       "Custom scanner URL",
		malware.KeyHTTPKey:       "Custom scanner token",
		domains.KeyEnabled:       "Domain manager",
		domains.KeyUserDomains:   "Users can connect their own domains",
		domains.KeyMaxPerServer:  "Domains per server",
		domains.KeyMaxPerUser:    "Domains per user",
		domains.KeyPanelAddress:  "Panel address for websites",
		drive.KeyEnabled:         "Mount as drive",
		theme.KeyFaviconURL:      "Favicon URL",
		theme.KeyDefaultMode:     "Default theme",
		theme.KeyAccent:          "Accent color",
		theme.KeyGradientFrom:    "Gradient start",
		theme.KeyGradientTo:      "Gradient end",
		theme.KeyDarkBG:          "Dark background",
		theme.KeyLightBG:         "Light background",
	}
	for _, p := range sso.Providers {
		a[sso.Key(p.ID, "enabled")] = p.Name + " sign-in"
		a[sso.Key(p.ID, "client_id")] = p.Name + " client ID"
		a[sso.Key(p.ID, "client_secret")] = p.Name + " client secret"
		a[sso.Key(p.ID, "callback_url")] = p.Name + " callback URL"
	}
	return a
}

func fieldError(field, detail string) error {
	return api.MergeValidation(nil, []api.ErrorObject{{Code: "ValidationException", Status: "422", Detail: detail,
		Meta: api.ValidationMeta{SourceField: field, Rule: "url"}}})
}

func isSecret(key string) bool {
	return strings.HasSuffix(key, ":client_secret") || key == malware.KeyVTKey || key == malware.KeyHTTPKey
}

func (h *Handler) getPhoenixSettings(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	values := map[string]any{}
	secrets := map[string]bool{}
	for _, rule := range phoenixRules() {
		v := h.Settings.Get(ctx, rule.Field)
		if isSecret(rule.Field) {
			secrets[rule.Field] = v != ""
			continue
		}
		values[rule.Field] = v
	}
	type provider struct {
		ID              string `json:"id"`
		Name            string `json:"name"`
		DefaultCallback string `json:"default_callback"`
	}
	providers := []provider{}
	for _, p := range sso.Providers {
		providers = append(providers, provider{p.ID, p.Name, sso.DefaultCallback(h.Cfg.AppURL, p.ID)})
	}
	data(w, map[string]any{"settings": values, "secrets_set": secrets, "providers": providers})
	return nil
}

func (h *Handler) updatePhoenixSettings(w http.ResponseWriter, r *http.Request) error {
	in, err := h.validate(r, phoenixRules(), phoenixAttributes())
	if err != nil {
		return err
	}
	ctx := r.Context()
	// Check the URLs before anything is saved.
	for k, val := range in {
		s := strings.TrimSpace(settingString(val))
		if strings.HasSuffix(k, ":callback_url") {
			if err := sso.ValidateCallback(s); err != nil {
				return fieldError(k, "The "+phoenixAttributes()[k]+" "+err.Error()+".")
			}
		}
		if k == mcversions.KeyCatalogURL && s != "" && !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
			return fieldError(k, "The Version catalog URL must be a full URL.")
		}
		if k == malware.KeyClamAddress && s != "" {
			if _, _, err := malware.ParseAddress(s); err != nil {
				return fieldError(k, "The ClamAV address must look like tcp://127.0.0.1:3310 or unix:///run/clamav/clamd.ctl.")
			}
		}
		if k == malware.KeyHTTPURL && s != "" && !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
			return fieldError(k, "The Custom scanner URL must be a full URL.")
		}
		if (k == KeyLogoURL || k == theme.KeyFaviconURL) && !theme.ValidURL(s) {
			return fieldError(k, "The "+phoenixAttributes()[k]+" must be a full URL or start with /.")
		}
	}
	for k, val := range in {
		s := strings.TrimSpace(settingString(val))
		if isSecret(k) {
			// An empty secret keeps the stored one; "!e" clears it.
			if s == "" {
				continue
			}
			if s == "!e" {
				s = ""
			} else if s, err = h.Enc.EncryptString(s); err != nil {
				return err
			}
		}
		if err := h.Settings.Set(ctx, k, s); err != nil {
			return err
		}
	}
	api.NoContent(w)
	return nil
}
