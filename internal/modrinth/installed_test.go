package modrinth

import (
	"context"
	"strings"
	"testing"
)

func installedFixture(t *testing.T) *fixture {
	f := setup(t)
	f.files = []string{"lithium-old.jar", "fabric-api.jar", "custom.jar", "notes.txt"}
	f.contents = map[string]string{"lithium-old.jar": "lith-old", "fabric-api.jar": "fapi", "custom.jar": "made by hand", "notes.txt": "x"}
	return f
}

func TestInstalledListsUpdates(t *testing.T) {
	f := installedFixture(t)
	ctx := context.Background()
	list, err := f.svc.Installed(ctx, f.server, f.node, "FABRIC", KindMod, "1.21.1")
	if err != nil {
		t.Fatal(err)
	}
	if list.Dir != "mods" || len(list.Files) != 3 {
		t.Fatalf("list %+v", list)
	}
	// Sorted by title: custom.jar (no project), Fabric API, Lithium.
	custom, fapi, lith := list.Files[0], list.Files[1], list.Files[2]
	if custom.File != "custom.jar" || custom.Project != nil || custom.Update != nil {
		t.Errorf("unknown jar %+v", custom)
	}
	if fapi.Project == nil || fapi.Project.Title != "Fabric API" || fapi.Version.VersionNumber != "0.100" || fapi.Update != nil {
		t.Errorf("fabric api %+v", fapi)
	}
	if lith.Project == nil || lith.Version.VersionNumber != "0.11" || lith.Update == nil || lith.Update.VersionNumber != "0.12" || lith.Update.File != "lithium.jar" {
		t.Errorf("lithium %+v / %+v", lith, lith.Update)
	}
	if len(f.fake.updateTypes) != 1 || f.fake.updateTypes[0] != "release" {
		t.Errorf("an update check of a release asked for %v", f.fake.updateTypes)
	}

	// Hashes are remembered while the files stay the same.
	reads := len(f.Calls())
	if _, err := f.svc.Installed(ctx, f.server, f.node, "FABRIC", KindMod, "1.21.1"); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls()) != reads {
		t.Errorf("unchanged files were read again: %v", f.Calls()[reads:])
	}

	// Plugin folders only exist on plugin servers.
	if _, err := f.svc.Installed(ctx, f.server, f.node, "FABRIC", KindModpack, ""); err == nil {
		t.Error("modpacks have an installed list")
	}
}

func TestUpdateReplacesOldFile(t *testing.T) {
	f := installedFixture(t)
	ctx := context.Background()
	if _, _, err := f.svc.Update(ctx, f.server, f.node, UpdateRequest{ServerType: "FABRIC", Kind: KindMod, GameVersion: "1.21.1", Files: []string{"fabric-api.jar"}}); err == nil || !strings.Contains(err.Error(), "has no update") {
		t.Fatalf("an up-to-date mod was updated: %v", err)
	}
	inst, plan, err := f.svc.Update(ctx, f.server, f.node, UpdateRequest{ServerType: "FABRIC", Kind: KindMod, GameVersion: "1.21.1", UserID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Kind != KindUpdate || inst.ProjectTitle != "Lithium" || inst.VersionName != "0.12" || inst.FilesTotal != 1 {
		t.Fatalf("install %+v", inst)
	}
	// Fabric API is installed already (as fabric-api.jar), so only
	// Lithium is downloaded.
	if len(plan.Updates) != 1 || plan.Updates[0].From != "0.11" || len(plan.Files) != 1 || plan.Files[0].Path != "mods/lithium.jar" {
		t.Fatalf("plan %+v", plan)
	}
	f.svc.Wait()
	done, _ := f.svc.Get(ctx, 1, inst.ID)
	if done.Status != StatusDone {
		t.Fatalf("update %+v", done)
	}
	var writes []string
	for _, c := range f.Calls() {
		if !strings.HasPrefix(c, "READ ") {
			writes = append(writes, c)
		}
	}
	if len(writes) != 2 || !strings.Contains(writes[0], `"file_name":"lithium.jar"`) || writes[1] != `POST /files/delete {"files":["lithium-old.jar"],"root":"/mods"}` {
		t.Fatalf("wings calls %v", writes)
	}
}

func TestRemoveOnlyFolderJars(t *testing.T) {
	f := installedFixture(t)
	ctx := context.Background()
	for _, bad := range [][]string{{"../server.properties"}, {"missing.jar"}, {"notes.txt"}, {}} {
		if err := f.svc.Remove(ctx, f.server, f.node, "FABRIC", KindMod, bad); err == nil {
			t.Errorf("removed %v", bad)
		}
	}
	if err := f.svc.Remove(ctx, f.server, f.node, "FABRIC", KindMod, []string{"custom.jar"}); err != nil {
		t.Fatal(err)
	}
	if calls := f.Calls(); len(calls) != 1 || calls[0] != `POST /files/delete {"files":["custom.jar"],"root":"/mods"}` {
		t.Fatalf("wings calls %v", calls)
	}
}
