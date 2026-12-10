package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A fresh installation MUST NOT invent a code format. Setup only provisions
// the database and the super admin; the first format is created afterwards.
func TestEmptyCodeSchemeRegistryIsPreserved(t *testing.T) {
	if got := normalizeSchemes(nil); len(got) != 0 {
		t.Fatalf("normalizeSchemes(nil) seeded %d entries, want 0", len(got))
	}
	if got := normalizeSchemes([]CodeScheme{}); len(got) != 0 {
		t.Fatalf("normalizeSchemes(empty) seeded %d entries, want 0", len(got))
	}

	cfg := Config{CodeSchemes: []CodeScheme{}}
	if _, ok := cfg.ActiveCodeScheme(); ok {
		t.Fatal("ActiveCodeScheme() reported a format for an empty registry")
	}

	// Entries with invalid status are repaired, but an empty registry stays empty.
	repaired := normalizeSchemes([]CodeScheme{
		{ID: "fmt-1", Prefix: "WX", TotalLength: 12, Status: "unknown"},
	})
	if len(repaired) != 1 {
		t.Fatalf("normalizeSchemes() returned %d entries, want 1", len(repaired))
	}
	if repaired[0].Status != "active" {
		t.Fatalf("lone entry status = %q, want active", repaired[0].Status)
	}

	// Multiple active rows collapse to exactly one.
	deduped := normalizeSchemes([]CodeScheme{
		{ID: "fmt-1", Prefix: "WX", TotalLength: 12, Status: "active"},
		{ID: "fmt-2", Prefix: "AB", TotalLength: 10, Status: "active"},
	})
	if len(deduped) != 2 || deduped[0].Status != "active" || deduped[1].Status != "retired" {
		t.Fatalf("normalizeSchemes() did not enforce a single active row: %+v", deduped)
	}
}

// Loading an on-disk config.json without the codeSchemes field (written by an
// older build) must leave the registry empty, not resurrect a built-in SN row.
func TestLoadLeavesEmptyRegistryEmpty(t *testing.T) {
	dir := t.TempDir()
	old := map[string]any{
		"initialized": true,
		"siteName":    "Old Install",
		"dbDriver":    "sqlite3",
		"codeHmacKey": "test-key",
	}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".initialized.lock"), []byte("LOCKED\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := NewManager(dir)
	cfg := m.Get()
	if len(cfg.CodeSchemes) != 0 {
		t.Fatalf("load() seeded %d code schemes: %+v", len(cfg.CodeSchemes), cfg.CodeSchemes)
	}
	if _, ok := cfg.ActiveCodeScheme(); ok {
		t.Fatal("load() produced an active code scheme for a legacy config.json")
	}
}

// CompleteSetup must not seed a format either; generation stays blocked until
// the administrator creates the first entry from the console.
func TestCompleteSetupKeepsEmptyRegistry(t *testing.T) {
	dir := t.TempDir()
	m := NewManager(dir)
	next := m.Get()
	if err := m.CompleteSetup(next); err != nil {
		t.Fatal(err)
	}
	cfg := m.Get()
	if !cfg.Initialized {
		t.Fatal("CompleteSetup() did not mark config initialized")
	}
	if len(cfg.CodeSchemes) != 0 {
		t.Fatalf("CompleteSetup() seeded %d code schemes: %+v", len(cfg.CodeSchemes), cfg.CodeSchemes)
	}

	// An explicitly configured registry survives setup untouched.
	dir2 := t.TempDir()
	m2 := NewManager(dir2)
	next2 := m2.Get()
	next2.CodeSchemes = []CodeScheme{
		{ID: "fmt-1", Prefix: "WX", TotalLength: 12, Status: "active", CreatedAt: "2026-01-01T00:00:00Z"},
	}
	if err := m2.CompleteSetup(next2); err != nil {
		t.Fatal(err)
	}
	active, ok := m2.Get().ActiveCodeScheme()
	if !ok || active.Prefix != "WX" || active.TotalLength != 12 {
		t.Fatalf("configured registry lost after setup: %+v, ok=%v", active, ok)
	}
}

// Multiple active schemes may coexist across owners. A caller sees only the
// global scheme plus the one owned by their group; retired and other groups'
// entries are excluded from generation but stay in the full registry for
// verification.
func TestAvailableCodeSchemesOwnerScoping(t *testing.T) {
	cfg := Config{CodeSchemes: []CodeScheme{
		{ID: "fmt-1", Prefix: "GL", TotalLength: 12, Status: "active"},
		{ID: "fmt-2", Prefix: "G1", TotalLength: 10, Status: "active", OwnerGroupID: "grp-1"},
		{ID: "fmt-3", Prefix: "G2", TotalLength: 14, Status: "active", OwnerGroupID: "grp-2"},
		{ID: "fmt-4", Prefix: "OLD", TotalLength: 12, Status: "retired"},
	}}

	cases := []struct {
		group string
		want  []string
	}{
		{"", []string{"GL"}},
		{"grp-1", []string{"GL", "G1"}},
		{"grp-2", []string{"GL", "G2"}},
		{"grp-unknown", []string{"GL"}},
	}
	for _, tc := range cases {
		got := []string{}
		for _, s := range cfg.AvailableCodeSchemes(tc.group) {
			got = append(got, s.Prefix)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("group %q: got %v, want %v", tc.group, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("group %q: got %v, want %v", tc.group, got, tc.want)
			}
		}
	}
	if len(cfg.CodeSchemes) != 4 {
		t.Fatal("full registry must keep retired and all groups' schemes for verification")
	}
}
