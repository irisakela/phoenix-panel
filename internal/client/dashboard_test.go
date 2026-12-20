package client

import (
	"strings"
	"testing"
)

func TestNormalizeLayout(t *testing.T) {
	in := DashboardLayout{
		Pinned: []string{"a", "a", "", "b"},
		Folders: []DashboardFolder{
			{ID: "f1", Name: "  Survival  ", Servers: []string{"c", "d", "c"}},
			{ID: "f1", Name: "Duplicate id", Servers: []string{"e"}},
			{ID: "f2", Name: "Modded", Servers: []string{"d", "e", "bad id!"}},
		},
		Order: []string{"x", "y", "x"},
	}
	out, err := normalizeLayout(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(out.Pinned, ",") != "a,b" {
		t.Errorf("pinned = %v", out.Pinned)
	}
	if len(out.Folders) != 2 || out.Folders[0].Name != "Survival" {
		t.Fatalf("folders = %+v", out.Folders)
	}
	// d is already in f1, so f2 keeps only e.
	if strings.Join(out.Folders[0].Servers, ",") != "c,d" || strings.Join(out.Folders[1].Servers, ",") != "e" {
		t.Errorf("folder servers = %v / %v", out.Folders[0].Servers, out.Folders[1].Servers)
	}
	if strings.Join(out.Order, ",") != "x,y" {
		t.Errorf("order = %v", out.Order)
	}
}

func TestNormalizeLayoutRejects(t *testing.T) {
	if _, err := normalizeLayout(DashboardLayout{Folders: []DashboardFolder{{ID: "f", Name: "  "}}}); err == nil {
		t.Error("empty folder name accepted")
	}
	if _, err := normalizeLayout(DashboardLayout{Folders: []DashboardFolder{{ID: "f", Name: strings.Repeat("x", 65)}}}); err == nil {
		t.Error("long folder name accepted")
	}
	many := make([]DashboardFolder, 101)
	for i := range many {
		many[i] = DashboardFolder{ID: "f", Name: "n"}
	}
	if _, err := normalizeLayout(DashboardLayout{Folders: many}); err == nil {
		t.Error("101 folders accepted")
	}
	// An empty layout comes back with empty lists, never null.
	out, err := normalizeLayout(DashboardLayout{})
	if err != nil || out.Pinned == nil || out.Folders == nil || out.Order == nil {
		t.Errorf("empty layout = %+v, %v", out, err)
	}
}
