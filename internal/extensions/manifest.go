// Package extensions loads Phoenix extensions: folders with an
// extension.yml manifest and a web/ directory of files for the browser.
//
// The model follows Blueprint (blueprint.zip) for Pterodactyl, adapted to
// Phoenix: instead of patching the panel's source and rebuilding it, an
// extension ships an ES module that the frontend imports at runtime. The
// module registers React components for named slots in the panel's pages,
// extra pages, and an admin page, and gets Phoenix's own UI kit to build
// them with. Settings declared in the manifest are stored in the settings
// table and edited on the admin Extensions page.
package extensions

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ManifestFile is the name of the manifest at the root of an extension.
const ManifestFile = "extension.yml"

// WebDir is the folder of an extension that is served to browsers at
// /extensions/{identifier}/.
const WebDir = "web"

var identifierRe = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

var settingKeyRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,63}$`)

// Manifest is extension.yml.
type Manifest struct {
	Info     Info      `yaml:"info" json:"info"`
	Web      Web       `yaml:"web" json:"web"`
	Settings []Setting `yaml:"settings" json:"settings"`
	// Permissions lists what the extension needs beyond running in the
	// panel's pages. An admin approves them before the extension runs.
	Permissions Permissions `yaml:"permissions" json:"permissions"`
}

// Permissions are the extra rights an extension asks for.
type Permissions struct {
	// Network lists the origins (https://host[:port] or wss://host[:port])
	// the extension's script may connect to. The panel's
	// Content-Security-Policy blocks every other outside origin.
	Network []string `yaml:"network" json:"network"`
}

// Info describes the extension, like Blueprint's conf.yml "info" block.
type Info struct {
	Name        string `yaml:"name" json:"name"`
	Identifier  string `yaml:"identifier" json:"identifier"`
	Description string `yaml:"description" json:"description"`
	Version     string `yaml:"version" json:"version"`
	// Target is the Phoenix version the extension was written for. It is
	// shown to admins; it is not enforced.
	Target  string `yaml:"target" json:"target"`
	Author  string `yaml:"author" json:"author"`
	Website string `yaml:"website" json:"website"`
	// Icon is a file in web/.
	Icon string `yaml:"icon" json:"icon"`
}

// Web names the browser files of the extension, relative to web/.
type Web struct {
	// Script is an ES module whose default export registers the
	// extension (see web/src/extensions/sdk.ts).
	Script string `yaml:"script" json:"script"`
	// CSS is a stylesheet loaded on every page.
	CSS string `yaml:"css" json:"css"`
}

// Setting is one admin-editable value. Values are strings, numbers or
// booleans depending on Type.
type Setting struct {
	Key         string   `yaml:"key" json:"key"`
	Label       string   `yaml:"label" json:"label"`
	Description string   `yaml:"description" json:"description,omitempty"`
	Type        string   `yaml:"type" json:"type"`
	Default     any      `yaml:"default" json:"default"`
	Options     []string `yaml:"options" json:"options,omitempty"`
	// Public settings are sent to every visitor with the extension list,
	// so the extension's script can read them. Others are admin-only.
	Public bool `yaml:"public" json:"public"`
}

// Setting types.
const (
	TypeString  = "string"
	TypeText    = "text"
	TypeNumber  = "number"
	TypeBoolean = "boolean"
	TypeSelect  = "select"
)

// ParseManifest reads and validates extension.yml.
func ParseManifest(b []byte) (*Manifest, error) {
	var m Manifest
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s is not valid YAML: %w", ManifestFile, err)
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func (m *Manifest) validate() error {
	i := &m.Info
	i.Name = strings.TrimSpace(i.Name)
	if i.Name == "" {
		return fmt.Errorf("info.name is required")
	}
	if !identifierRe.MatchString(i.Identifier) {
		return fmt.Errorf("info.identifier %q must be 2-64 characters of a-z, 0-9 and _, starting with a letter", i.Identifier)
	}
	if strings.TrimSpace(i.Version) == "" {
		return fmt.Errorf("info.version is required")
	}
	for name, p := range map[string]*string{"web.script": &m.Web.Script, "web.css": &m.Web.CSS, "info.icon": &i.Icon} {
		if *p == "" {
			continue
		}
		clean, ok := webPath(*p)
		if !ok {
			return fmt.Errorf("%s %q must be a path inside %s/", name, *p, WebDir)
		}
		*p = clean
	}
	if m.Web.Script != "" && !strings.HasSuffix(m.Web.Script, ".js") && !strings.HasSuffix(m.Web.Script, ".mjs") {
		return fmt.Errorf("web.script must be a .js or .mjs file")
	}
	origins := make([]string, 0, len(m.Permissions.Network))
	for _, raw := range m.Permissions.Network {
		o, err := NormalizeOrigin(raw)
		if err != nil {
			return fmt.Errorf("permissions.network: %w", err)
		}
		if !slices.Contains(origins, o) {
			origins = append(origins, o)
		}
	}
	sort.Strings(origins)
	m.Permissions.Network = origins
	seen := map[string]bool{}
	for n := range m.Settings {
		s := &m.Settings[n]
		if !settingKeyRe.MatchString(s.Key) {
			return fmt.Errorf("settings[%d].key %q is not a valid key", n, s.Key)
		}
		if seen[s.Key] {
			return fmt.Errorf("settings key %q is declared twice", s.Key)
		}
		seen[s.Key] = true
		if s.Label == "" {
			s.Label = s.Key
		}
		if s.Type == "" {
			s.Type = TypeString
		}
		switch s.Type {
		case TypeString, TypeText, TypeNumber, TypeBoolean:
		case TypeSelect:
			if len(s.Options) == 0 {
				return fmt.Errorf("setting %q is a select without options", s.Key)
			}
		default:
			return fmt.Errorf("setting %q has unknown type %q", s.Key, s.Type)
		}
		if s.Default != nil {
			v, err := s.Coerce(s.Default)
			if err != nil {
				return fmt.Errorf("default of setting %q: %w", s.Key, err)
			}
			s.Default = v
		} else {
			s.Default = s.zero()
		}
	}
	return nil
}

func (s *Setting) zero() any {
	switch s.Type {
	case TypeNumber:
		return float64(0)
	case TypeBoolean:
		return false
	case TypeSelect:
		return s.Options[0]
	}
	return ""
}

// Coerce checks v against the setting's type and returns it normalised.
func (s *Setting) Coerce(v any) (any, error) {
	if v == nil && (s.Type == TypeString || s.Type == TypeText) {
		return "", nil
	}
	switch s.Type {
	case TypeNumber:
		switch n := v.(type) {
		case json.Number:
			f, err := n.Float64()
			if err != nil {
				return nil, fmt.Errorf("must be a number")
			}
			return f, nil
		case float64:
			return n, nil
		case int:
			return float64(n), nil
		case int64:
			return float64(n), nil
		}
		return nil, fmt.Errorf("must be a number")
	case TypeBoolean:
		if b, ok := v.(bool); ok {
			return b, nil
		}
		return nil, fmt.Errorf("must be true or false")
	}
	str, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("must be a string")
	}
	if len(str) > 65535 {
		return nil, fmt.Errorf("must be at most 65535 characters")
	}
	if s.Type == TypeSelect {
		for _, o := range s.Options {
			if o == str {
				return str, nil
			}
		}
		return nil, fmt.Errorf("must be one of %s", strings.Join(s.Options, ", "))
	}
	return str, nil
}

// webPath cleans a path relative to web/ and rejects ones that leave it.
func webPath(p string) (string, bool) {
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, WebDir+"/")
	clean := path.Clean("/" + p)[1:]
	if clean == "" || clean == "." || strings.HasPrefix(clean, "..") || clean != p {
		return "", false
	}
	return clean, true
}

// NormalizeOrigin checks that raw is an https or wss origin and returns it
// as scheme://host[:port], lower case.
func NormalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "wss") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Host, "*;' ") {
		return "", fmt.Errorf("%q must be an https:// or wss:// origin such as https://api.example.com", raw)
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}
