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
