package api

import (
	"net/http/httptest"
	"testing"
)

// The date range is shared by the console list and the CSV export; pin the
// parsing rules so a half-typed date never silently narrows an audit export.
func TestMasterChangeFilterDateRange(t *testing.T) {
	cases := []struct {
		name     string
		query    string
		wantFrom string
		wantTo   string
	}{
		{"valid range", "?from=2026-12-01&to=2026-12-08", "2026-12-01", "2026-12-08"},
		{"open ended", "?from=2026-12-01", "2026-12-01", ""},
		{"same day", "?from=2026-12-08&to=2026-12-08", "2026-12-08", "2026-12-08"},
		{"reversed is swapped", "?from=2026-12-08&to=2026-12-01", "2026-12-01", "2026-12-08"},
		{"malformed dropped", "?from=2026-1-2&to=not-a-date", "", ""},
		{"impossible day dropped", "?from=2026-02-30", "", ""},
		{"empty", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/reference/changes"+tc.query, nil)
			f := masterChangeFilterFromQuery(r)
			if f.From != tc.wantFrom || f.To != tc.wantTo {
				t.Fatalf("range = (%q, %q), want (%q, %q)", f.From, f.To, tc.wantFrom, tc.wantTo)
			}
		})
	}
}
