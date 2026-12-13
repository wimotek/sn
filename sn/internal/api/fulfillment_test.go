package api

import (
	"testing"

	"github.com/wimotek/sn/internal/db"
)

// The 5000-code cap exists only because SQLite has a single writer. Applying
// it to MySQL would reject legitimate large shipments, so pin the split here.
func TestOutboundBatchLimitIsDriverSpecific(t *testing.T) {
	cases := []struct {
		name       string
		store      *db.Store
		wantLimit  int
		wantDriver string
	}{
		{"sqlite", &db.Store{Driver: "sqlite3"}, sqliteOutboundBatchLimit, "sqlite3"},
		{"mysql", &db.Store{Driver: "mysql"}, mysqlOutboundBatchLimit, "mysql"},
		{"before setup", nil, sqliteOutboundBatchLimit, "sqlite3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{store: tc.store}
			got, driver := s.outboundBatchLimit()
			if got != tc.wantLimit || driver != tc.wantDriver {
				t.Fatalf("outboundBatchLimit() = (%d, %q), want (%d, %q)", got, driver, tc.wantLimit, tc.wantDriver)
			}
		})
	}
	if mysqlOutboundBatchLimit <= sqliteOutboundBatchLimit {
		t.Fatalf("mysql cap %d must be looser than sqlite cap %d", mysqlOutboundBatchLimit, sqliteOutboundBatchLimit)
	}
}

func TestCsvSafeCell(t *testing.T) {
	cases := map[string]string{
		"=SUM(A1:A9)": "'=SUM(A1:A9)",
		"+123":        "'+123",
		"-malicious":  "'-malicious",
		"@import":     "'@import",
		"plain text":  "plain text",
		"":            "",
	}
	for in, want := range cases {
		if got := csvSafeCell(in); got != want {
			t.Errorf("csvSafeCell(%q) = %q, want %q", in, got, want)
		}
	}
}
