package modrinth

import "strings"

// Kind is a sort of content a server type can install.
type Kind struct {
	ID string `json:"id"`
	// ProjectType is Modrinth's project type: plugins are "mod" projects
	// for plugin loaders.
	ProjectType string `json:"-"`
	// Loaders are the Modrinth loaders that run on the server type, the
	// first one being its own.
	Loaders []string `json:"-"`
	// Dir is where files go, relative to the server root; modpacks
	// install into the server root.
	Dir string `json:"dir"`
}

// Kind ids.
const (
	KindMod     = "mod"
	KindPlugin  = "plugin"
	KindModpack = "modpack"
)

// serverLoaders maps the version switcher's server types to Modrinth
// loaders. Paper runs Spigot and Bukkit plugins; Purpur runs Paper's too.
var serverLoaders = map[string]struct {
	kind    string
	loaders []string
}{
	"PAPER":    {KindPlugin, []string{"paper", "spigot", "bukkit"}},
	"PURPUR":   {KindPlugin, []string{"purpur", "paper", "spigot", "bukkit"}},
	"FABRIC":   {KindMod, []string{"fabric"}},
	"FORGE":    {KindMod, []string{"forge"}},
	"NEOFORGE": {KindMod, []string{"neoforge"}},
}

// KindsFor lists what a server type can install: plugins, or mods and
// modpacks. Vanilla and unknown types get none.
func KindsFor(serverType string) []Kind {
	s, ok := serverLoaders[strings.ToUpper(serverType)]
	if !ok {
		return []Kind{}
	}
	if s.kind == KindPlugin {
		return []Kind{{ID: KindPlugin, ProjectType: "mod", Loaders: s.loaders, Dir: "plugins"}}
	}
	return []Kind{
		{ID: KindMod, ProjectType: "mod", Loaders: s.loaders, Dir: "mods"},
		{ID: KindModpack, ProjectType: "modpack", Loaders: s.loaders, Dir: ""},
	}
}

// KindFor returns one kind of a server type.
func KindFor(serverType, kind string) (Kind, bool) {
	for _, k := range KindsFor(serverType) {
		if k.ID == kind {
			return k, true
		}
	}
	return Kind{}, false
}

// ServerTypes lists the server types with something to install.
func ServerTypes() []string {
	return []string{"PAPER", "PURPUR", "FABRIC", "FORGE", "NEOFORGE"}
}

// Environments that do not run on a dedicated server. Modrinth's
// "client_only_server_optional" is a client mod that also works when a
// server has it, so it counts as optional on servers, like the old
// server_side "optional".
var clientOnlyEnv = map[string]bool{
	"client_only":       true,
	"singleplayer_only": true,
}

// RunsOnServer reports whether a project or version may run on a server,
// from Modrinth's newer environment values when there are any, otherwise
// from the older server_side field. Unknown support is allowed: Modrinth
// marks many server plugins that way.
func RunsOnServer(serverSide string, environments []string) bool {
	known := false
	for _, e := range environments {
		if e == "" || e == "unknown" {
			continue
		}
		known = true
		if !clientOnlyEnv[e] {
			return true
		}
	}
	if known {
		return false
	}
	return serverSide != "unsupported"
}

// versionRunsOnServer checks a version, falling back to its project.
func versionRunsOnServer(v *Version, p *Project) bool {
	if v.Environment != "" && v.Environment != "unknown" {
		return !clientOnlyEnv[v.Environment]
	}
	return RunsOnServer(p.ServerSide, p.Environment)
}

// Side is a modpack file's support on the client or server.
const (
	SideRequired    = "required"
	SideOptional    = "optional"
	SideUnsupported = "unsupported"
)
