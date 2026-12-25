package netconf

import (
	"strings"
	"testing"

	"lighty-go/internal/model"
)

func TestModuleCapability(t *testing.T) {
	m := &model.Module{
		Name:       "example-system",
		Revision:   "2026-12-25",
		Namespace:  "urn:example:yang:example-system",
		Features:   []string{"qos", "aaa"},
		Deviations: []string{"example-deviations"},
	}
	got := ModuleCapability(m)
	want := "urn:example:yang:example-system?module=example-system&revision=2026-12-25&features=aaa,qos&deviations=example-deviations"
	if got != want {
		t.Fatalf("ModuleCapability = %q, want %q", got, want)
	}
	// Module without revision/features/deviations.
	m2 := &model.Module{Name: "bare", Namespace: "urn:bare"}
	if got, want := ModuleCapability(m2), "urn:bare?module=bare"; got != want {
		t.Fatalf("ModuleCapability(bare) = %q, want %q", got, want)
	}
	if ModuleCapability(nil) != "" {
		t.Fatal("ModuleCapability(nil) != empty")
	}
}

func TestCapabilitiesOrderAndConsistency(t *testing.T) {
	schema := &model.Schema{Modules: []*model.Module{
		{Name: "z-mod", Revision: "2020-01-01", Namespace: "urn:z"},
		{Name: "example-system", Revision: "2026-12-25", Namespace: "urn:example:yang:example-system", Features: []string{"qos"}},
		{Name: "a-mod", Namespace: "urn:a"},
	}}
	got := Capabilities(schema)
	base := BaseCapabilities()
	if len(got) != len(base)+3 {
		t.Fatalf("capability count = %d, want %d: %v", len(got), len(base)+3, got)
	}
	for i := range base {
		if got[i] != base[i] {
			t.Fatalf("base capability %d = %q, want %q", i, got[i], base[i])
		}
	}
	// Modules must be sorted by module name after the fixed base list.
	mods := got[len(base):]
	if !strings.Contains(mods[0], "?module=a-mod") ||
		!strings.Contains(mods[1], "?module=example-system&revision=2026-12-25&features=qos") ||
		!strings.Contains(mods[2], "?module=z-mod&revision=2020-01-01") {
		t.Fatalf("module capability order = %v", mods)
	}
	// Every module capability must exactly match ModuleCapability of its module.
	for _, m := range schema.Modules {
		found := false
		for _, c := range got {
			if c == ModuleCapability(m) {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing capability for %s in %v", m.Name, got)
		}
	}
	// Nil schema still returns the base capabilities.
	if got := Capabilities(nil); len(got) != len(base) {
		t.Fatalf("Capabilities(nil) = %v", got)
	}
}
