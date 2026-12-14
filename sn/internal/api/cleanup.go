package api

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// handleCleanupPreview computes a safe, read-only preview of unactivated,
// unshipped, zero-scan draft codes eligible for cleanup, alongside current
// archived custody counts. Super-admin only.
func (s *Server) handleCleanupPreview(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may inspect cleanup previews"})
		return
	}
	days := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("olderThanDays")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			days = n
		}
	}
	if days < 0 {
		days = 0
	}
	if days > 3650 {
		days = 3650
	}
	cutoffISO := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)

	preview := CleanupPreview{
		OlderThanDays:   days,
		CutoffISO:       cutoffISO,
		EligibleBatches: []CleanupBatchSummary{},
	}

	cfg := s.cfgMgr.Get()
	for _, sc := range cfg.CodeSchemes {
		if sc.IsArchived() {
			preview.ArchivedSchemes++
		}
	}

	err := s.withStore(func(db *sql.DB) error {
		_ = db.QueryRow(`SELECT COUNT(*) FROM organizations WHERE COALESCE(status,'active') = 'archived'`).Scan(&preview.ArchivedOrgs)
		_ = db.QueryRow(`SELECT COUNT(*) FROM dealers WHERE contract_status = 'archived'`).Scan(&preview.ArchivedDealers)

		var totalCodes int
		if err := db.QueryRow(`SELECT COUNT(*) FROM serial_codes`).Scan(&totalCodes); err != nil {
			return err
		}
		if err := db.QueryRow(`SELECT COUNT(*) FROM serial_codes
			WHERE status = 'unactivated'
			  AND COALESCE(dealer_id,'') = ''
			  AND COALESCE(outbound_date,'') = ''
			  AND scan_count = 0
			  AND created_at <= ?`, cutoffISO).Scan(&preview.EligibleCodes); err != nil {
			return err
		}
		preview.ProtectedCodes = totalCodes - preview.EligibleCodes
		if preview.ProtectedCodes < 0 {
			preview.ProtectedCodes = 0
		}

		rows, err := db.Query(`SELECT sc.batch_id, sc.batch_no,
			COALESCE(MAX(sc.product_name),''), COALESCE(MAX(sc.brand),''),
			COUNT(*) AS eligible_count,
			(SELECT COUNT(*) FROM serial_codes allsc WHERE allsc.batch_id = sc.batch_id) AS total_count,
			MIN(sc.created_at) AS oldest_created
			FROM serial_codes sc
			WHERE sc.status = 'unactivated'
			  AND COALESCE(sc.dealer_id,'') = ''
			  AND COALESCE(sc.outbound_date,'') = ''
			  AND sc.scan_count = 0
			  AND sc.created_at <= ?
			GROUP BY sc.batch_id, sc.batch_no
			ORDER BY oldest_created ASC`, cutoffISO)
		if err != nil {
			return err
		}
		for rows.Next() {
			var b CleanupBatchSummary
			if err := rows.Scan(&b.BatchID, &b.BatchNo, &b.ProductName, &b.Brand, &b.EligibleCount, &b.TotalCount, &b.OldestCreated); err == nil {
				preview.EligibleBatches = append(preview.EligibleBatches, b)
			}
		}
		err = rows.Err()
		_ = rows.Close()
		return err
	})
	if err != nil {
		log.Printf("[sn] cleanup preview failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to compute cleanup preview"})
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

// handleCleanupDraftCodes physically purges ONLY unactivated, unshipped,
// zero-scan draft codes older than olderThanDays (optionally scoped to one
// batchNo). Active, outbound, revoked, or scanned codes are strictly protected
// and never deleted.
func (s *Server) handleCleanupDraftCodes(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may execute draft code cleanup"})
		return
	}
	var req struct {
		OlderThanDays *int   `json:"olderThanDays"`
		BatchNo       string `json:"batchNo"`
		Reason        string `json:"reason"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	days := 30
	if req.OlderThanDays != nil {
		days = *req.OlderThanDays
	}
	if days < 0 {
		days = 0
	}
	if days > 3650 {
		days = 3650
	}
	batchNo := strings.TrimSpace(req.BatchNo)
	reason := strings.TrimSpace(req.Reason)
	if len([]rune(reason)) > 255 {
		reason = string([]rune(reason)[:255])
	}
	cutoffISO := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)

	deletedCodes := 0
	removedBatches := 0
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()

		query := `SELECT code, batch_id FROM serial_codes
			WHERE status = 'unactivated'
			  AND COALESCE(dealer_id,'') = ''
			  AND COALESCE(outbound_date,'') = ''
			  AND scan_count = 0
			  AND created_at <= ?`
		args := []any{cutoffISO}
		if batchNo != "" {
			query += ` AND batch_no = ?`
			args = append(args, batchNo)
		}

		type targetRow struct {
			code, batchID string
		}
		targets := []targetRow{}
		rows, err := tx.QueryContext(r.Context(), query, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var t targetRow
			if rows.Scan(&t.code, &t.batchID) == nil {
				targets = append(targets, t)
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()

		touchedBatches := map[string]bool{}
		for _, t := range targets {
			if _, err := tx.ExecContext(r.Context(), `DELETE FROM epcis_events WHERE code = ?`, t.code); err != nil {
				return err
			}
			if _, err := tx.ExecContext(r.Context(), `DELETE FROM serial_code_aliases WHERE official_code = ?`, t.code); err != nil {
				return err
			}
			res, err := tx.ExecContext(r.Context(),
				`DELETE FROM serial_codes WHERE code = ? AND status = 'unactivated' AND COALESCE(dealer_id,'') = '' AND COALESCE(outbound_date,'') = '' AND scan_count = 0`,
				t.code)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				deletedCodes += int(n)
				if t.batchID != "" {
					touchedBatches[t.batchID] = true
				}
			}
		}

		for bid := range touchedBatches {
			var rem int
			if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM serial_codes WHERE batch_id = ?`, bid).Scan(&rem); err != nil {
				return err
			}
			if rem == 0 {
				if _, err := tx.ExecContext(r.Context(), `DELETE FROM batches WHERE id = ?`, bid); err != nil {
					return err
				}
				removedBatches++
			}
		}
		return tx.Commit()
	})
	if err != nil {
		log.Printf("[sn] draft code cleanup failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to execute draft code cleanup"})
		return
	}

	targetLabel := "all_draft_batches"
	if batchNo != "" {
		targetLabel = batchNo
	}
	detail := fmt.Sprintf("Purged %d unactivated/unshipped/zero-scan draft codes (olderThanDays=%d, removedEmptyBatches=%d)", deletedCodes, days, removedBatches)
	if reason != "" {
		detail += " | reason: " + reason
	}
	s.writeAudit(r, u, "admin.cleanup.draft_codes", targetLabel, "success", detail)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"deletedCodes":   deletedCodes,
		"removedBatches": removedBatches,
		"cutoffIso":      cutoffISO,
	})
}
