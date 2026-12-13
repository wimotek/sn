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
		{ID: "fmt-2", Prefix: "G1", TotalLength: 10, Status: "active", OwnerOrgID: "grp-1"},
		{ID: "fmt-3", Prefix: "G2", TotalLength: 14, Status: "active", OwnerOrgID: "grp-2"},
		{ID: "fmt-4", Prefix: "OLD", TotalLength: 12, Status: "retired"},
	}}

	cases := []struct {
		group string
		user  string
		want  []string
	}{
		{"", "", []string{"GL"}},
		{"grp-1", "u1", []string{"GL", "G1"}},
		{"grp-2", "u2", []string{"GL", "G2"}},
		{"grp-unknown", "u3", []string{"GL"}},
	}
	for _, tc := range cases {
		got := []string{}
		for _, s := range cfg.AvailableCodeSchemes(tc.group, tc.user) {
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

// Creator isolation is the strictest layer of the visibility model. A scheme
// bound to a specific user (OwnerUserID set) is visible ONLY to its creator,
// to the group's public rows, and to global rows — never to other members of
// the same group. This is what prevents one operator from seeing or re-using
// another operator's private format inside a shared group.
func TestAvailableCodeSchemesCreatorIsolation(t *testing.T) {
	cfg := Config{CodeSchemes: []CodeScheme{
		{ID: "fmt-g", Prefix: "GL", TotalLength: 12, Status: "active"},                                             // global
		{ID: "fmt-pub", Prefix: "GP", TotalLength: 13, Status: "active", OwnerOrgID: "grp-1"},                      // group public
		{ID: "fmt-a", Prefix: "AA", TotalLength: 10, Status: "active", OwnerOrgID: "grp-1", OwnerUserID: "alice"},  // alice's private
		{ID: "fmt-b", Prefix: "BB", TotalLength: 11, Status: "active", OwnerOrgID: "grp-1", OwnerUserID: "bob"},    // bob's private
		{ID: "fmt-x", Prefix: "XX", TotalLength: 12, Status: "active", OwnerOrgID: "grp-2", OwnerUserID: "carol"},  // other group
		{ID: "fmt-d", Prefix: "DD", TotalLength: 9, Status: "disabled", OwnerOrgID: "grp-1", OwnerUserID: "alice"}, // alice disabled
	}}

	cases := []struct {
		name  string
		group string
		user  string
		want  []string
	}{
		{"global only user has no group", "", "nobody", []string{"GL"}},
		{"alice sees global + group public + her private", "grp-1", "alice", []string{"GL", "GP", "AA"}},
		{"bob sees global + group public + his private, NOT alice's", "grp-1", "bob", []string{"GL", "GP", "BB"}},
		{"carol in grp-2 sees only global", "grp-2", "carol", []string{"GL", "XX"}},
		{"a stranger in grp-1 sees only global + group public", "grp-1", "eve", []string{"GL", "GP"}},
	}
	for _, tc := range cases {
		got := []string{}
		for _, s := range cfg.AvailableCodeSchemes(tc.group, tc.user) {
			got = append(got, s.Prefix)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
			}
		}
	}
	// The full registry must stay intact for verification — creator scoping
	// only filters the generation view, it never mutates the store.
	if len(cfg.CodeSchemes) != 6 {
		t.Fatalf("registry mutated: have %d schemes", len(cfg.CodeSchemes))
	}
}

func TestAvailableCodeSchemesPersonalAndSuperAdmin(t *testing.T) {
	cfg := Config{CodeSchemes: []CodeScheme{
		{ID: "fmt-pub", Prefix: "GL", TotalLength: 12, Status: "active"},
		{ID: "fmt-p1", Prefix: "P1", TotalLength: 10, Status: "active", OwnerUserID: "alice"},
		{ID: "fmt-p2", Prefix: "P2", TotalLength: 10, Status: "active", OwnerUserID: "bob"},
		{ID: "fmt-org", Prefix: "AC", TotalLength: 12, Status: "active", OwnerOrgID: "org-acme"},
		{ID: "fmt-off", Prefix: "OF", TotalLength: 12, Status: "disabled", OwnerOrgID: "org-acme"},
	}}

	// Alice (personal account, no org) sees platform public + her own personal scheme only.
	aliceGot := []string{}
	for _, s := range cfg.AvailableCodeSchemesFor("", "alice", false) {
		aliceGot = append(aliceGot, s.Prefix)
	}
	if len(aliceGot) != 2 || aliceGot[0] != "GL" || aliceGot[1] != "P1" {
		t.Fatalf("alice got %v, want [GL P1]", aliceGot)
	}

	// Super admin sees every active scheme, with platform-public listed first.
	superGot := []string{}
	for _, s := range cfg.AvailableCodeSchemesFor("", "root", true) {
		superGot = append(superGot, s.Prefix)
	}
	if len(superGot) != 4 || superGot[0] != "GL" {
		t.Fatalf("super admin got %v, want 4 active schemes starting with GL", superGot)
	}
}

// Restart regression: the old global "one active row" normalizer silently
// retired every group scheme on reboot. Each owner must keep its own active
// row, disabled rows must stay disabled, and a second pass must be a no-op.
func TestNormalizeSchemesOwnerScopedAndRestartStable(t *testing.T) {
	in := []CodeScheme{
		{ID: "fmt-1", Prefix: "GL", TotalLength: 12, Status: "active"},
		{ID: "fmt-2", Prefix: "G1", TotalLength: 10, Status: "active", OwnerOrgID: "grp-1"},
		{ID: "fmt-3", Prefix: "G1D", TotalLength: 11, Status: "disabled", OwnerOrgID: "grp-1"},
		{ID: "fmt-4", Prefix: "G2", TotalLength: 14, Status: "active", OwnerOrgID: "grp-2"},
		{ID: "fmt-5", Prefix: "OLD", TotalLength: 12, Status: "retired"},
		{ID: "fmt-6", Prefix: "BAD", TotalLength: 9, Status: "unknown"},
	}
	first := normalizeSchemes(in)
	want := []string{"active", "active", "disabled", "active", "retired", "retired"}
	if len(first) != len(want) {
		t.Fatalf("normalizeSchemes returned %d entries, want %d", len(first), len(want))
	}
	for i := range want {
		if first[i].Status != want[i] {
			t.Fatalf("entry %s status = %q, want %q", first[i].ID, first[i].Status, want[i])
		}
	}
	// Simulate a service restart by normalizing the already-normalized config.
	second := normalizeSchemes(first)
	if len(second) != len(first) {
		t.Fatalf("restart changed registry size: %d -> %d", len(first), len(second))
	}
	for i := range first {
		if second[i].ID != first[i].ID || second[i].Status != first[i].Status {
			t.Fatalf("restart changed entry %d: %+v -> %+v", i, first[i], second[i])
		}
	}
}

// An admin who deliberately disabled every row must not have that decision
// silently undone by the legacy revival fallback.
func TestNormalizeSchemesRespectsExplicitDisable(t *testing.T) {
	got := normalizeSchemes([]CodeScheme{
		{ID: "fmt-1", Prefix: "AA", TotalLength: 12, Status: "disabled"},
		{ID: "fmt-2", Prefix: "BB", TotalLength: 12, Status: "retired"},
	})
	if got[0].Status != "disabled" || got[1].Status != "retired" {
		t.Fatalf("explicit disable was overridden: %+v", got)
	}
	if _, ok := (Config{CodeSchemes: got}).ActiveCodeScheme(); ok {
		t.Fatal("a fully disabled registry must expose no active scheme")
	}
}

// A legacy config whose rows are all retired (written by the old single-active
// build) must still be able to generate codes after upgrade.
func TestNormalizeSchemesRevivesLegacyRegistry(t *testing.T) {
	got := normalizeSchemes([]CodeScheme{
		{ID: "fmt-1", Prefix: "AA", TotalLength: 12, Status: "retired"},
		{ID: "fmt-2", Prefix: "BB", TotalLength: 14, Status: "retired"},
	})
	if got[0].Status != "retired" || got[1].Status != "active" {
		t.Fatalf("legacy registry was not revived at the newest row: %+v", got)
	}
}

// Upgrade migration: a config.json written by a pre-organization build stores
// the scheme scope under the QUOTA-TIER field "ownerGroupId". On load, a
// non-empty legacy owner is re-scoped into the default organization while
// global schemes stay global — the scheme must not silently disappear.
func TestMigrateLegacySchemeOwners(t *testing.T) {
	raw := []byte(`{"codeSchemes":[
		{"id":"fmt-g","prefix":"GL","totalLength":12,"status":"active"},
		{"id":"fmt-q","prefix":"QQ","totalLength":10,"status":"active","ownerGroupId":"tier-2"}
	]}`)
	schemes := []CodeScheme{
		{ID: "fmt-g", Prefix: "GL", TotalLength: 12, Status: "active"},
		{ID: "fmt-q", Prefix: "QQ", TotalLength: 10, Status: "active"},
	}
	if !migrateLegacySchemeOwners(raw, schemes) {
		t.Fatal("legacy ownerGroupId was not migrated")
	}
	if schemes[0].OwnerOrgID != "" {
		t.Fatalf("global scheme must stay global, got ownerOrgID %q", schemes[0].OwnerOrgID)
	}
	if schemes[1].OwnerOrgID != "default" {
		t.Fatalf("legacy quota-tier owner must land in the default organization, got %q", schemes[1].OwnerOrgID)
	}
	// Idempotent on the already-migrated in-memory slice: a second pass must
	// not report a change (OwnerOrgID is no longer empty).
	if migrateLegacySchemeOwners(raw, schemes) {
		t.Fatal("re-migrating an already-migrated slice must be a no-op")
	}
	// A config that already carries the new ownerOrgId field must not be
	// re-migrated either.
	freshRaw := []byte(`{"codeSchemes":[
		{"id":"fmt-q","prefix":"QQ","totalLength":10,"status":"active","ownerOrgId":"default"}
	]}`)
	if migrateLegacySchemeOwners(freshRaw, []CodeScheme{{ID: "fmt-q", Prefix: "QQ", TotalLength: 10, Status: "active", OwnerOrgID: "default"}}) {
		t.Fatal("a config already using ownerOrgId must not be re-migrated")
	}
}

// The default-org signup toggle is independent from the global kill switch:
// legacy configs (no key) keep the historical open behaviour, while an
// explicit false must survive the load unchanged.
func TestPublicDefaultOrgRegistrationToggleMigration(t *testing.T) {
	dir := t.TempDir()
	legacy := map[string]any{
		"initialized": true,
		"siteName":    "Legacy Install",
		"dbDriver":    "sqlite3",
		"codeHmacKey": "test-key",
		// allowAnyRegistration is present here; the new key is deliberately absent.
		"allowAnyRegistration": true,
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".initialized.lock"), []byte("LOCKED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := NewManager(dir).Get(); !got.AllowPublicDefaultOrgRegistration {
		t.Fatal("legacy config must keep uninvited default-org signup enabled")
	}

	dir2 := t.TempDir()
	closed := map[string]any{
		"initialized":                       true,
		"dbDriver":                          "sqlite3",
		"codeHmacKey":                       "test-key",
		"allowAnyRegistration":              true,
		"allowPublicDefaultOrgRegistration": false,
	}
	raw2, err := json.Marshal(closed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "config.json"), raw2, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, ".initialized.lock"), []byte("LOCKED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := NewManager(dir2).Get(); got.AllowPublicDefaultOrgRegistration {
		t.Fatal("explicit false must not be overwritten by the legacy default")
	}
}
