package api

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"log"
	"net/http"
	"strings"
)

// rowQueryer is satisfied by both *sql.DB and *sql.Tx so reference resolution
// can run either standalone or inside an already-open transaction.
type rowQueryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

// fulfillmentTarget is a resolved outbound destination. Dealer and warranty
// policy are resolved once per request so fulfilling a 500-code batch issues
// two reference queries instead of a thousand.
type fulfillmentTarget struct {
	DealerID      string `json:"dealerId"`
	DealerName    string `json:"dealerName"`
	Region        string `json:"authorizedRegion"`
	PolicyID      string `json:"policyId"`
	PolicyName    string `json:"policyName"`
	PolicyVersion int    `json:"policyVersion"`
	Months        int    `json:"warrantyMonths"`
	Outbound      string `json:"outboundDate"`
	Status        string `json:"warrantyStatus"`
	// StartRule is internal: the console only needs the computed window.
	StartRule string `json:"-"`
}

// resolveFulfillmentTarget validates the dealer (must be under active contract)
// and the warranty policy (must not be retired). fallbackPolicyID is the batch
// binding used when the caller did not pick a policy explicitly.
func (s *Server) resolveFulfillmentTarget(q rowQueryer, u *AuthedRequest, dealerID, policyID, fallbackPolicyID, outboundDate, status string) (fulfillmentTarget, error) {
	target := fulfillmentTarget{
		DealerID: dealerID, PolicyID: policyID,
		Outbound: strings.TrimSpace(outboundDate), Status: status,
	}
	if target.Outbound == "" {
		target.Outbound = nowISO()[:10]
	}
	var contract, dealerOrgID string
	if err := q.QueryRow(`SELECT name, authorized_region, contract_status, COALESCE(org_id,'') FROM dealers WHERE id = ?`, dealerID).
		Scan(&target.DealerName, &target.Region, &contract, &dealerOrgID); err != nil {
		return target, errDealerNotFound
	}
	if u != nil && !s.canSeeDealer(u, dealerOrgID, contract) {
		return target, errDealerForbidden
	}
	if contract != "active" {
		return target, errDealerInactive
	}

	resolved := strings.TrimSpace(policyID)
	if resolved == "" {
		resolved = strings.TrimSpace(fallbackPolicyID)
	}
	if resolved == "" {
		resolved = "wrp-12m-v1" // historical default of the P1 migration
	}
	var policyStatus string
	if err := q.QueryRow(`SELECT name, version, months, start_rule, status FROM warranty_policies WHERE id = ?`, resolved).
		Scan(&target.PolicyName, &target.PolicyVersion, &target.Months, &target.StartRule, &policyStatus); err != nil {
		return target, errPolicyNotFound
	}
	if policyStatus != "active" {
		return target, errPolicyInactive
	}
	target.PolicyID = resolved
	return target, nil
}

// window derives the warranty period for one code. An explicit start wins, then
// the policy's "activation" start rule, then the outbound date.
func (t fulfillmentTarget) window(requestedStart, activatedAt string) (string, string) {
	start := strings.TrimSpace(requestedStart)
	if start == "" && t.StartRule == "activation" && len(activatedAt) >= 10 {
		start = activatedAt[:10]
	}
	if start == "" {
		start = t.Outbound
	}
	end := ""
	if t.Months > 0 {
		end = addMonthsISO(start, t.Months)
	}
	return start, end
}

// applyFulfillmentTx writes the code snapshot, binds the batch to the policy on
// first outbound, and appends the EPCIS shipping event. Callers own the
// transaction so a batch is either fully shipped or not shipped at all.
func applyFulfillmentTx(ctx context.Context, tx *sql.Tx, code, gtin, batchNo string, t fulfillmentTarget, start, end, actor string) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE serial_codes SET outbound_date=?, dealer_id=?, dealer_name=?, authorized_region=?, warranty_start=?, warranty_end=?, warranty_status=?, warranty_months=?, policy_id=? WHERE code=?`,
		t.Outbound, t.DealerID, t.DealerName, nullIfEmpty(t.Region),
		nullIfEmpty(start), nullIfEmpty(end), t.Status, t.Months, t.PolicyID, code); err != nil {
		return err
	}
	// First binding wins: the retire-impact check counts batches through this
	// column, so an already bound batch keeps its original policy version.
	if _, err := tx.ExecContext(ctx,
		`UPDATE batches SET policy_id=? WHERE id=(SELECT batch_id FROM serial_codes WHERE code=?) AND COALESCE(policy_id,'')=''`,
		t.PolicyID, code); err != nil {
		return err
	}
	location := t.DealerName
	if location == "" {
		location = t.Region
	}
	if location == "" {
		location = "Distribution Center"
	}
	note := fmt.Sprintf("Outbound to %s (%s); warranty %s v%d %d months",
		t.DealerName, t.Region, t.PolicyID, t.PolicyVersion, t.Months)
	_, err := tx.ExecContext(ctx,
		`INSERT INTO epcis_events (id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, note) VALUES (?,?,?,?,?,'shipping','in_transit',?,?,?,?,?)`,
		newID("epc"), "ObjectEvent", code, gtin, batchNo,
		"urn:epc:id:sgln:0697123.outbound.1", location, actor, nowISO(), note)
	return err
}

// writeFulfillmentError maps resolution sentinels onto the console contract.
func writeFulfillmentError(w http.ResponseWriter, err error, code string) {
	switch err {
	case errNotFound:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Code not found"})
	case errDealerNotFound:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dealerId does not match an active dealer"})
	case errDealerForbidden:
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "dealer belongs to another organization"})
	case errDealerInactive:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dealer is not under active contract"})
	case errPolicyNotFound:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "policyId does not match a warranty policy"})
	case errPolicyInactive:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "warranty policy is not active"})
	default:
		log.Printf("[sn] failed to resolve fulfillment references for %s: %v", code, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load fulfillment references"})
	}
}

// ---------- Batch outbound ----------

// Outbound batch caps are driver-specific. SQLite has a single writer: one
// huge transaction blocks every other write (including verification scans)
// until it commits, so it needs a low cap. MySQL uses row-level locks and can
// stream a large batch; the higher value there is only a safety net against a
// malformed CSV shipping millions of codes, not a lock constraint. Applying
// the SQLite cap to MySQL would reject legitimate 10k-code shipments.
const (
	sqliteOutboundBatchLimit = 5000
	mysqlOutboundBatchLimit  = 50000
)

// outboundBatchLimit resolves the cap for the currently configured driver.
// A nil store (before setup) falls back to the conservative SQLite value.
func (s *Server) outboundBatchLimit() (int, string) {
	s.mu.RLock()
	store := s.store
	s.mu.RUnlock()
	if store != nil && store.Driver != "sqlite3" {
		return mysqlOutboundBatchLimit, "mysql"
	}
	return sqliteOutboundBatchLimit, "sqlite3"
}

type batchOutboundRequest struct {
	BatchNo        string   `json:"batchNo"`
	Codes          []string `json:"codes"`
	DealerID       string   `json:"dealerId"`
	PolicyID       string   `json:"policyId"`
	OutboundDate   string   `json:"outboundDate"`
	WarrantyStatus string   `json:"warrantyStatus"`
}

// handleBatchFulfillment ships a whole production batch in one transaction:
// one dealer, one policy, one outbound date. Revoked codes are skipped — they
// were recalled on purpose and must not gain a fresh shipping event.
func (s *Server) handleBatchFulfillment(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req batchOutboundRequest
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	batchNo := strings.TrimSpace(req.BatchNo)
	dealerID := strings.TrimSpace(req.DealerID)
	if dealerID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dealerId is required"})
		return
	}
	if batchNo == "" && len(req.Codes) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "batchNo or codes is required"})
		return
	}
	status := strings.TrimSpace(req.WarrantyStatus)
	if status == "" {
		status = "active"
	}
	if status != "pending" && status != "active" && status != "expired" && status != "void" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid warranty status"})
		return
	}

	type codeRow struct{ code, gtin, batchNo, activatedAt string }
	pending := []codeRow{}
	skipped := 0
	var target fulfillmentTarget
	err := s.withStore(func(db *sql.DB) error {
		if batchNo != "" {
			rows, err := db.Query(`SELECT code, gtin, batch_no, COALESCE(activated_at,'') FROM serial_codes WHERE batch_no = ? ORDER BY code`, batchNo)
			if err != nil {
				return err
			}
			for rows.Next() {
				var row codeRow
				if err := rows.Scan(&row.code, &row.gtin, &row.batchNo, &row.activatedAt); err != nil {
					_ = rows.Close()
					return err
				}
				pending = append(pending, row)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()
		} else {
			for _, raw := range req.Codes {
				code := strings.TrimSpace(raw)
				if code == "" {
					continue
				}
				var row codeRow
				err := db.QueryRow(`SELECT code, gtin, batch_no, COALESCE(activated_at,'') FROM serial_codes WHERE code = ?`, code).
					Scan(&row.code, &row.gtin, &row.batchNo, &row.activatedAt)
				if err == sql.ErrNoRows {
					skipped++
					continue
				}
				if err != nil {
					return err
				}
				pending = append(pending, row)
			}
		}
		if len(pending) == 0 {
			return errNotFound
		}
		var fallback string
		if pending[0].batchNo != "" {
			_ = db.QueryRow(`SELECT COALESCE(policy_id,'') FROM batches WHERE batch_no = ?`, pending[0].batchNo).Scan(&fallback)
		}
		resolved, err := s.resolveFulfillmentTarget(db, u, dealerID, req.PolicyID, fallback, req.OutboundDate, status)
		if err != nil {
			return err
		}
		target = resolved
		return nil
	})
	if err != nil {
		if err == errNotFound {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "No codes found for this batch"})
			return
		}
		writeFulfillmentError(w, err, batchNo)
		return
	}
	batchLimit, driverName := s.outboundBatchLimit()
	if len(pending) > batchLimit {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  fmt.Sprintf("This batch has %d codes; split the outbound into chunks of %d (%s batch cap)", len(pending), batchLimit, driverName),
			"limit":  batchLimit,
			"driver": driverName,
		})
		return
	}

	updated := 0
	skippedRevoked := 0
	var firstStart, lastEnd string
	err = s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Statuses can change between the read above and this transaction, so
		// revoked codes are filtered here again rather than trusted.
		revoked := map[string]bool{}
		if rows, qerr := tx.Query(`SELECT code FROM serial_codes WHERE status = 'revoked'`); qerr == nil {
			for rows.Next() {
				var code string
				if rows.Scan(&code) == nil {
					revoked[code] = true
				}
			}
			_ = rows.Close()
		}
		for _, row := range pending {
			if revoked[row.code] {
				skippedRevoked++
				continue
			}
			start, end := target.window("", row.activatedAt)
			if err := applyFulfillmentTx(r.Context(), tx, row.code, row.gtin, row.batchNo, target, start, end, u.Username); err != nil {
				return err
			}
			if firstStart == "" {
				firstStart = start
			}
			lastEnd = end
			updated++
		}
		return tx.Commit()
	})
	if err != nil {
		log.Printf("[sn] failed to record batch fulfillment for %s: %v", batchNo, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to record batch fulfillment"})
		return
	}

	detail := fmt.Sprintf("Batch %s -> %s (%s), %d codes, warranty %s v%d",
		batchNo, target.DealerName, target.Outbound, updated, target.PolicyID, target.PolicyVersion)
	s.writeAudit(r, u, "codes.batch_fulfillment", batchNo, "success", detail)
	writeJSON(w, http.StatusOK, map[string]any{
		"batchNo": batchNo, "updated": updated, "skipped": skipped + skippedRevoked,
		"skippedRevoked": skippedRevoked,
		"dealerId":       target.DealerID, "dealerName": target.DealerName,
		"authorizedRegion": target.Region, "policyId": target.PolicyID,
		"policyName": target.PolicyName, "policyVersion": target.PolicyVersion,
		"warrantyMonths": target.Months, "warrantyStatus": target.Status,
		"warrantyStart": firstStart, "warrantyEnd": lastEnd,
		"outboundDate": target.Outbound,
	})
}

// ---------- Outbound CSV import ----------

type outboundRow struct {
	LineNo       int
	BatchNo      string
	Code         string
	DealerID     string
	PolicyID     string
	OutboundDate string
}

// parseOutboundCSV reads the outbound sheet. Either batch_no or code must be
// present per row; an empty code means "ship every code of that batch".
func parseOutboundCSV(text string) ([]outboundRow, []string) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(text, "\uFEFF"), "\r\n", "\n"), "\n")
	clean := []string{}
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			clean = append(clean, trimmed)
		}
	}
	if len(clean) < 2 {
		return nil, []string{"CSV must include a header row and at least one data row"}
	}
	headerReader := csv.NewReader(strings.NewReader(clean[0]))
	headerLine, err := headerReader.Read()
	if err != nil {
		return nil, []string{"Invalid CSV header"}
	}
	headers := map[string]int{}
	for i, h := range headerLine {
		headers[strings.ToLower(strings.TrimSpace(h))] = i
	}
	if _, ok := headers["dealer_id"]; !ok {
		return nil, []string{"Missing required CSV column: dealer_id"}
	}
	if _, hasBatch := headers["batch_no"]; !hasBatch {
		if _, hasCode := headers["code"]; !hasCode {
			return nil, []string{"Missing required CSV column: batch_no or code"}
		}
	}
	get := func(cols []string, key string) string {
		if idx, ok := headers[key]; ok && idx < len(cols) {
			return strings.TrimSpace(cols[idx])
		}
		return ""
	}

	dataReader := csv.NewReader(strings.NewReader(strings.Join(clean[1:], "\n")))
	dataReader.FieldsPerRecord = -1
	records, err := dataReader.ReadAll()
	if err != nil {
		return nil, []string{"Invalid CSV data: " + err.Error()}
	}
	rows := []outboundRow{}
	errors := []string{}
	for i, cols := range records {
		lineNo := i + 2
		row := outboundRow{
			LineNo: lineNo, BatchNo: get(cols, "batch_no"), Code: get(cols, "code"),
			DealerID: get(cols, "dealer_id"), PolicyID: get(cols, "policy_id"),
			OutboundDate: get(cols, "outbound_date"),
		}
		if row.DealerID == "" {
			errors = append(errors, fmt.Sprintf("Row %d: dealer_id is required", lineNo))
			continue
		}
		if row.BatchNo == "" && row.Code == "" {
			errors = append(errors, fmt.Sprintf("Row %d: batch_no or code is required", lineNo))
			continue
		}
		if row.OutboundDate != "" && len(row.OutboundDate) != 10 {
			errors = append(errors, fmt.Sprintf("Row %d: outbound_date must be YYYY-MM-DD", lineNo))
			continue
		}
		rows = append(rows, row)
	}
	return rows, errors
}

// handleImportOutbound applies a batch outbound sheet. Rows are independent:
// a bad dealer on row 4 does not roll back row 3, and every failure is reported
// with its line number so the operator can fix the file instead of guessing.
func (s *Server) handleImportOutbound(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		CSVText    string `json:"csvText"`
		XLSXBase64 string `json:"xlsxBase64"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	sheet, err := decodeInboundSpreadsheet(req.CSVText, req.XLSXBase64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rows, rowErrors := parseOutboundCSV(sheet)
	if len(rows) == 0 {
		message := "No valid rows in spreadsheet"
		if len(rowErrors) > 0 {
			message = rowErrors[0]
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": message, "errors": rowErrors})
		return
	}

	status := "active"
	batchLimit, driverName := s.outboundBatchLimit()
	updated := 0
	failed := 0
	errorsOut := append([]string{}, rowErrors...)
	for _, row := range rows {
		rowUpdated, rowErr := s.fulfillOutboundRow(r, u, row, status, batchLimit, driverName)
		if rowErr != nil {
			failed++
			errorsOut = append(errorsOut, fmt.Sprintf("Row %d: %s", row.LineNo, rowErr.Error()))
			continue
		}
		updated += rowUpdated
	}
	s.writeAudit(r, u, "codes.import_outbound", fmt.Sprintf("%d rows", len(rows)), "success",
		fmt.Sprintf("Outbound import: %d rows, %d codes updated, %d rows failed", len(rows), updated, failed))
	code := http.StatusOK
	if updated == 0 && failed > 0 {
		code = http.StatusBadRequest
	}
	writeJSON(w, code, map[string]any{
		"rows": len(rows), "updatedCodes": updated, "failedRows": failed, "errors": errorsOut,
	})
}

// fulfillOutboundRow ships one CSV row (a single code or a whole batch).
func (s *Server) fulfillOutboundRow(r *http.Request, u *AuthedRequest, row outboundRow, status string, batchLimit int, driverName string) (int, error) {
	updated := 0
	var failure error
	err := s.withStore(func(db *sql.DB) error {
		type codeRow struct{ code, gtin, batchNo, activatedAt string }
		pending := []codeRow{}
		if row.Code != "" {
			var one codeRow
			err := db.QueryRow(`SELECT code, gtin, batch_no, COALESCE(activated_at,'') FROM serial_codes WHERE code = ?`, row.Code).
				Scan(&one.code, &one.gtin, &one.batchNo, &one.activatedAt)
			if err == sql.ErrNoRows {
				failure = fmt.Errorf("code %s not found", row.Code)
				return nil
			}
			if err != nil {
				return err
			}
			pending = append(pending, one)
		} else {
			codes, err := db.Query(`SELECT code, gtin, batch_no, COALESCE(activated_at,'') FROM serial_codes WHERE batch_no = ? AND status <> 'revoked'`, row.BatchNo)
			if err != nil {
				return err
			}
			for codes.Next() {
				var one codeRow
				if err := codes.Scan(&one.code, &one.gtin, &one.batchNo, &one.activatedAt); err != nil {
					_ = codes.Close()
					return err
				}
				pending = append(pending, one)
			}
			_ = codes.Close()
		}
		if len(pending) == 0 {
			failure = fmt.Errorf("batch %s has no shippable codes", row.BatchNo)
			return nil
		}
		if len(pending) > batchLimit {
			failure = fmt.Errorf("batch %s has %d codes; split it into chunks of %d (%s batch cap)", row.BatchNo, len(pending), batchLimit, driverName)
			return nil
		}
		fallback := ""
		if pending[0].batchNo != "" {
			_ = db.QueryRow(`SELECT COALESCE(policy_id,'') FROM batches WHERE batch_no = ?`, pending[0].batchNo).Scan(&fallback)
		}
		target, err := s.resolveFulfillmentTarget(db, u, row.DealerID, row.PolicyID, fallback, row.OutboundDate, status)
		if err != nil {
			failure = err
			return nil
		}

		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, one := range pending {
			start, end := target.window("", one.activatedAt)
			if err := applyFulfillmentTx(r.Context(), tx, one.code, one.gtin, one.batchNo, target, start, end, u.Username); err != nil {
				return err
			}
			updated++
		}
		return tx.Commit()
	})
	if err != nil {
		return updated, err
	}
	if failure != nil {
		return 0, failure
	}
	return updated, nil
}
