package api

import "testing"

func TestCheckQuota(t *testing.T) {
	cases := []struct {
		name  string
		q     quotaSnapshot
		qty   int
		allow bool
	}{
		{"unlimited group", quotaSnapshot{Quota: quotaUnlimited, QuotaLeft: quotaUnlimited}, 500, true},
		{"within cap", quotaSnapshot{Quota: 100, CodesCreated: 40, QuotaLeft: 60}, 60, true},
		{"over cap", quotaSnapshot{Quota: 100, CodesCreated: 40, QuotaLeft: 60}, 61, false},
		{"already full", quotaSnapshot{Quota: 100, CodesCreated: 100, QuotaLeft: 0}, 1, false},
		{"zero qty always ok", quotaSnapshot{Quota: 0, CodesCreated: 0, QuotaLeft: 0}, 0, true},
		{"user override lower than group", quotaSnapshot{Quota: 10, CodesCreated: 9, QuotaLeft: 1}, 2, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkQuota(tc.q, tc.qty)
			if tc.allow && err != nil {
				t.Fatalf("expected allowed, got %v", err)
			}
			if !tc.allow && err == nil {
				t.Fatal("expected quota error, got nil")
			}
		})
	}
}
