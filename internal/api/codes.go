package api

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	sncrypto "github.com/wimotek/sn/internal/crypto"
)

// ---------- Master data: dealers & warranty policies ----------

var (
	// errBadRequest is an internal sentinel used to surface validation errors
	// from inside a withStore closure as HTTP 400 instead of 500.
	errBadRequest = errors.New("bad request")

	mdChannelTypes     = map[string]bool{"distributor": true, "retailer": true, "service_center": true, "other": true}
	mdDealerStatuses   = map[string]bool{"active": true, "suspended": true, "terminated": true}
	mdPolicyStatuses   = map[string]bool{"active": true, "retired": true}
	mdPolicyStartRules = map[string]bool{"outbound": true, "activation": true, "invoice": true}
)

func (s *Server) handleListDealers(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	dealers := []Dealer{}
	err := s.withStore(func(db *sql.DB) error {
		// The correlated subquery keeps the console honest: operators see how
		// many codes a channel already carries before they suspend it.
		rows, err := db.Query(`SELECT d.id, d.name, d.authorized_region, d.channel_type, d.contract_status, d.created_at,
			(SELECT COUNT(*) FROM serial_codes sc WHERE sc.dealer_id = d.id)
			FROM dealers d ORDER BY d.name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d Dealer
			if err := rows.Scan(&d.ID, &d.Name, &d.AuthorizedRegion, &d.ChannelType, &d.ContractStatus, &d.CreatedAt, &d.CodeCount); err == nil {
				dealers = append(dealers, d)
			}
		}
		return rows.Err()
	})
	if err != nil {
		log.Printf("[sn] failed to load dealers: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load dealers"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dealers": dealers})
}

func (s *Server) handleCreateDealer(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Name             string `json:"name"`
		AuthorizedRegion string `json:"authorizedRegion"`
		ChannelType      string `json:"channelType"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dealer name is required (max 128 characters)"})
		return
	}
	region := strings.TrimSpace(req.AuthorizedRegion)
	if len([]rune(region)) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Authorized region is too long (max 128 characters)"})
		return
	}
	channel := strings.ToLower(strings.TrimSpace(req.ChannelType))
	if channel == "" {
		channel = "distributor"
	}
	if !mdChannelTypes[channel] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid channel type"})
		return
	}

	dealer := Dealer{
		ID: newID("dlr"), Name: name, AuthorizedRegion: region,
		ChannelType: channel, ContractStatus: "active", CreatedAt: nowISO(),
	}
	duplicate := false
	err := s.withStore(func(db *sql.DB) error {
		var existing string
		err := db.QueryRow(`SELECT id FROM dealers WHERE LOWER(name) = LOWER(?)`, name).Scan(&existing)
		if err == nil {
			duplicate = true
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		_, err = db.ExecContext(r.Context(),
			`INSERT INTO dealers (id, name, authorized_region, channel_type, contract_status, created_at) VALUES (?,?,?,?,?,?)`,
			dealer.ID, dealer.Name, dealer.AuthorizedRegion, dealer.ChannelType, dealer.ContractStatus, dealer.CreatedAt)
		return err
	})
	if err != nil {
		log.Printf("[sn] failed to create dealer: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create dealer"})
		return
	}
	if duplicate {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "A dealer with this name already exists"})
		return
	}
	s.writeAudit(r, u, "dealers.create", dealer.ID, "success", dealer.Name+" / "+dealer.AuthorizedRegion)
	writeJSON(w, http.StatusCreated, map[string]any{"dealer": dealer})
}

// handleUpdateDealer edits a channel master record. Empty fields keep the
// stored value so the console can flip only the contract status when it
// suspends a dealer. Codes that already reference the dealer keep their
// snapshot; only new fulfillment is blocked.
func (s *Server) handleUpdateDealer(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		Name             string `json:"name"`
		AuthorizedRegion string `json:"authorizedRegion"`
		ChannelType      string `json:"channelType"`
		ContractStatus   string `json:"contractStatus"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	var dealer Dealer
	dealer.ID = id
	notFound := false
	err := s.withStore(func(db *sql.DB) error {
		err := db.QueryRow(`SELECT name, authorized_region, channel_type, contract_status, created_at FROM dealers WHERE id = ?`, id).
			Scan(&dealer.Name, &dealer.AuthorizedRegion, &dealer.ChannelType, &dealer.ContractStatus, &dealer.CreatedAt)
		if err == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if err != nil {
			return err
		}
		if v := strings.TrimSpace(req.Name); v != "" {
			if len([]rune(v)) > 128 {
				return errBadRequest
			}
			dealer.Name = v
		}
		if v := strings.TrimSpace(req.AuthorizedRegion); v != "" {
			if len([]rune(v)) > 128 {
				return errBadRequest
			}
			dealer.AuthorizedRegion = v
		}
		if v := strings.ToLower(strings.TrimSpace(req.ChannelType)); v != "" {
			if !mdChannelTypes[v] {
				return errBadRequest
			}
			dealer.ChannelType = v
		}
		if v := strings.ToLower(strings.TrimSpace(req.ContractStatus)); v != "" {
			if !mdDealerStatuses[v] {
				return errBadRequest
			}
			dealer.ContractStatus = v
		}
		_, err = db.ExecContext(r.Context(),
			`UPDATE dealers SET name=?, authorized_region=?, channel_type=?, contract_status=? WHERE id=?`,
			dealer.Name, dealer.AuthorizedRegion, dealer.ChannelType, dealer.ContractStatus, id)
		return err
	})
	if err != nil {
		if err == errBadRequest {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid dealer fields"})
			return
		}
		log.Printf("[sn] failed to update dealer %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update dealer"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Dealer not found"})
		return
	}
	_ = s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT (SELECT COUNT(*) FROM serial_codes sc WHERE sc.dealer_id = d.id) FROM dealers d WHERE d.id = ?`, id).Scan(&dealer.CodeCount)
	})
	s.writeAudit(r, u, "dealers.update", id, "success", dealer.Name+" -> "+dealer.ContractStatus)
	writeJSON(w, http.StatusOK, map[string]any{"dealer": dealer})
}

func (s *Server) handleListPolicies(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	policies := []WarrantyPolicy{}
	err := s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT p.id, p.name, p.version, p.months, p.start_rule, p.terms, p.status, p.effective_from, p.created_at,
			(SELECT COUNT(*) FROM serial_codes sc WHERE sc.policy_id = p.id),
			(SELECT COUNT(*) FROM batches b WHERE b.policy_id = p.id)
			FROM warranty_policies p ORDER BY p.name, p.version`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p WarrantyPolicy
			if err := rows.Scan(&p.ID, &p.Name, &p.Version, &p.Months, &p.StartRule, &p.Terms, &p.Status, &p.EffectiveFrom, &p.CreatedAt, &p.CodeCount, &p.BatchRefs); err == nil {
				policies = append(policies, p)
			}
		}
		return rows.Err()
	})
	if err != nil {
		log.Printf("[sn] failed to load warranty policies: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load warranty policies"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policies": policies})
}

// handleCreatePolicy always appends a new version for an existing policy
// name. Terms and month counts are never edited in place, so a code that
// bound v1 keeps v1 forever.
func (s *Server) handleCreatePolicy(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Name          string `json:"name"`
		Months        int    `json:"months"`
		StartRule     string `json:"startRule"`
		Terms         string `json:"terms"`
		EffectiveFrom string `json:"effectiveFrom"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Policy name is required (max 128 characters)"})
		return
	}
	if req.Months < 1 || req.Months > 600 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Warranty months must be between 1 and 600"})
		return
	}
	startRule := strings.ToLower(strings.TrimSpace(req.StartRule))
	if startRule == "" {
		startRule = "outbound"
	}
	if !mdPolicyStartRules[startRule] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid warranty start rule"})
		return
	}
	terms := strings.TrimSpace(req.Terms)
	if len([]rune(terms)) > 512 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Terms are too long (max 512 characters)"})
		return
	}
	effectiveFrom := strings.TrimSpace(req.EffectiveFrom)
	if effectiveFrom == "" {
		effectiveFrom = nowISO()[:10]
	}
	if len(effectiveFrom) != 10 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Effective date must be YYYY-MM-DD"})
		return
	}

	policy := WarrantyPolicy{
		ID: newID("wrp"), Name: name, Months: req.Months, StartRule: startRule,
		Terms: terms, Status: "active", EffectiveFrom: effectiveFrom, CreatedAt: nowISO(),
	}
	err := s.withStore(func(db *sql.DB) error {
		var maxVersion int
		if err := db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM warranty_policies WHERE LOWER(name) = LOWER(?)`, name).Scan(&maxVersion); err != nil {
			return err
		}
		policy.Version = maxVersion + 1
		_, err := db.ExecContext(r.Context(),
			`INSERT INTO warranty_policies (id, name, version, months, start_rule, terms, status, effective_from, created_at) VALUES (?,?,?,?,?,?,?,?,?)`,
			policy.ID, policy.Name, policy.Version, policy.Months, policy.StartRule, policy.Terms, policy.Status, policy.EffectiveFrom, policy.CreatedAt)
		return err
	})
	if err != nil {
		log.Printf("[sn] failed to create warranty policy: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create warranty policy"})
		return
	}
	s.writeAudit(r, u, "warranty_policies.create", policy.ID, "success",
		fmt.Sprintf("%s v%d (%d months)", policy.Name, policy.Version, policy.Months))
	writeJSON(w, http.StatusCreated, map[string]any{"policy": policy})
}

// handleUpdatePolicy only allows status changes. Editing months or terms in
// place would silently rewrite the contract of every code already bound to
// this version, so those edits require creating a new version instead.
func (s *Server) handleUpdatePolicy(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		Status *string `json:"status"`
		Months *int    `json:"months"`
		Terms  *string `json:"terms"`
		Force  *bool   `json:"force"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if req.Months != nil || req.Terms != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Months and terms are immutable; create a new policy version instead"})
		return
	}
	if req.Status == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Status is required"})
		return
	}
	status := strings.ToLower(strings.TrimSpace(*req.Status))
	if !mdPolicyStatuses[status] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid policy status"})
		return
	}

	var policy WarrantyPolicy
	var impact struct{ batchRefs, codeRefs int }
	samples := []string{}
	notFound, blocked := false, false
	force := req.Force != nil && *req.Force
	err := s.withStore(func(db *sql.DB) error {
		err := db.QueryRow(`SELECT id, name, version, months, start_rule, terms, status, effective_from, created_at FROM warranty_policies WHERE id = ?`, id).
			Scan(&policy.ID, &policy.Name, &policy.Version, &policy.Months, &policy.StartRule, &policy.Terms, &policy.Status, &policy.EffectiveFrom, &policy.CreatedAt)
		if err == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if err != nil {
			return err
		}

		// Retiring a policy that still owns live batches silently breaks every
		// future outbound fulfilment (handleCodeFulfillment rejects retired
		// policies). Surface the blast radius instead of letting an operator
		// discover it after the fact. force=true is an explicit override.
		if status == "retired" && policy.Status != "retired" {
			_ = db.QueryRow(`SELECT COUNT(*) FROM batches WHERE policy_id = ?`, id).Scan(&impact.batchRefs)
			_ = db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE policy_id = ?`, id).Scan(&impact.codeRefs)
			if (impact.batchRefs > 0 || impact.codeRefs > 0) && !force {
				if rows, qerr := db.Query(`SELECT batch_no FROM batches WHERE policy_id = ? ORDER BY created_at DESC LIMIT 5`, id); qerr == nil {
					for rows.Next() {
						var b string
						if rows.Scan(&b) == nil {
							samples = append(samples, b)
						}
					}
					_ = rows.Close()
				}
				blocked = true
				return nil
			}
		}

		policy.Status = status
		_, err = db.ExecContext(r.Context(), `UPDATE warranty_policies SET status=? WHERE id=?`, status, id)
		return err
	})
	if err != nil {
		log.Printf("[sn] failed to update policy %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update warranty policy"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Warranty policy not found"})
		return
	}
	if blocked {
		s.writeAudit(r, u, "warranty_policies.update", id, "blocked",
			fmt.Sprintf("Retire blocked: %d batches / %d codes still reference %s v%d", impact.batchRefs, impact.codeRefs, policy.Name, policy.Version))
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":         "Policy is still referenced by batches or codes; rebind them to a new version before retiring",
			"code":          "policy_in_use",
			"batchRefs":     impact.batchRefs,
			"codeRefs":      impact.codeRefs,
			"sampleBatches": samples,
		})
		return
	}
	_ = s.withStore(func(db *sql.DB) error {
		_ = db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE policy_id = ?`, id).Scan(&policy.CodeCount)
		_ = db.QueryRow(`SELECT COUNT(*) FROM batches WHERE policy_id = ?`, id).Scan(&policy.BatchRefs)
		return nil
	})
	auditDetail := fmt.Sprintf("%s v%d -> %s", policy.Name, policy.Version, policy.Status)
	if force && (impact.batchRefs > 0 || impact.codeRefs > 0) {
		auditDetail += fmt.Sprintf(" (forced, %d batches / %d codes still referenced)", impact.batchRefs, impact.codeRefs)
	}
	s.writeAudit(r, u, "warranty_policies.update", id, "success", auditDetail)
	writeJSON(w, http.StatusOK, map[string]any{"policy": policy})
}

// ---------- List codes ----------

func (s *Server) handleListCodes(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "all"
	}
	batchNo := r.URL.Query().Get("batchNo")
	if batchNo == "" {
		batchNo = "all"
	}
	riskOnly := r.URL.Query().Get("riskOnly") == "true"
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	batches := []ProductBatch{}
	codes := []SerialCodeRecord{}
	err := s.withStore(func(db *sql.DB) error {
		// Use subqueries (not nested QueryRow on the same single SQLite connection)
		// to avoid deadlocking while the outer rows cursor is open.
		rows, err := db.Query(`SELECT b.id, b.gtin, b.sku, b.product_name, b.brand, b.batch_no, b.origin, b.mfg_date, b.exp_date, b.warranty_months, b.created_at,
			(SELECT COUNT(*) FROM serial_codes sc WHERE sc.batch_id=b.id),
			(SELECT COUNT(*) FROM serial_codes sc WHERE sc.batch_id=b.id AND sc.status='active')
			FROM batches b ORDER BY b.created_at DESC`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var b ProductBatch
			if err := rows.Scan(&b.ID, &b.GTIN, &b.SKU, &b.ProductName, &b.Brand, &b.BatchNo, &b.Origin, &b.MfgDate, &b.ExpDate, &b.WarrantyMonths, &b.CreatedAt, &b.TotalCodes, &b.ActivatedCount); err == nil {
				batches = append(batches, b)
			}
		}
		rows.Close()
		warrantyByBatch := make(map[string]int, len(batches))
		for _, b := range batches {
			warrantyByBatch[b.ID] = b.WarrantyMonths
		}

		crows, err := db.Query(`SELECT code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count,
			COALESCE(first_scan_at,''), COALESCE(first_scan_region,''), COALESCE(last_scan_at,''), COALESCE(last_scan_region,''),
			distinct_regions_json, distinct_devices_json, risk_flagged, created_at,
			COALESCE(activated_at,''), COALESCE(revoked_at,''), COALESCE(revoke_reason,''), COALESCE(parent_box_code,''),
			COALESCE(outbound_date,''), COALESCE(dealer_id,''), COALESCE(dealer_name,''), COALESCE(authorized_region,''),
			COALESCE(warranty_start,''), COALESCE(warranty_end,''), COALESCE(warranty_status,'pending'), COALESCE(warranty_months,0), COALESCE(policy_id,'')
			FROM serial_codes ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer crows.Close()
		for crows.Next() {
			var rec SerialCodeRecord
			var firstAt, firstRegion, lastAt, lastRegion, activatedAt, revokedAt, revokeReason, parentBox, regionsJSON, devicesJSON string
			var outboundDate, dealerID, dealerName, authorizedRegion, warrantyStart, warrantyEnd, policyID string
			var riskFlag int
			if err := crows.Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status,
				&rec.ScanCount, &firstAt, &firstRegion, &lastAt, &lastRegion, &regionsJSON, &devicesJSON, &riskFlag, &rec.CreatedAt,
				&activatedAt, &revokedAt, &revokeReason, &parentBox,
				&outboundDate, &dealerID, &dealerName, &authorizedRegion, &warrantyStart, &warrantyEnd, &rec.WarrantyStatus, &rec.WarrantyMonths, &policyID); err == nil {
				rec.PolicyID = nullIfEmpty(policyID)
				rec.FirstScanAt = nullIfEmpty(firstAt)
				rec.FirstScanRegion = nullIfEmpty(firstRegion)
				rec.LastScanAt = nullIfEmpty(lastAt)
				rec.LastScanRegion = nullIfEmpty(lastRegion)
				rec.ActivatedAt = nullIfEmpty(activatedAt)
				rec.RevokedAt = nullIfEmpty(revokedAt)
				rec.RevokeReason = nullIfEmpty(revokeReason)
				rec.ParentBoxCode = nullIfEmpty(parentBox)
				rec.OutboundDate = nullIfEmpty(outboundDate)
				rec.DealerID = nullIfEmpty(dealerID)
				rec.DealerName = nullIfEmpty(dealerName)
				rec.AuthorizedRegion = nullIfEmpty(authorizedRegion)
				rec.WarrantyStart = nullIfEmpty(warrantyStart)
				rec.WarrantyEnd = nullIfEmpty(warrantyEnd)
				rec.DistinctRegions = parseJSONArray(regionsJSON)
				rec.DistinctDevices = parseJSONArray(devicesJSON)
				rec.RiskFlagged = riskFlag != 0
				if rec.WarrantyMonths == 0 {
					rec.WarrantyMonths = warrantyByBatch[rec.BatchID]
				}
				if status != "all" && rec.Status != status {
					continue
				}
				if batchNo != "all" && rec.BatchNo != batchNo {
					continue
				}
				if riskOnly && !rec.RiskFlagged {
					continue
				}
				if q != "" {
					hay := strings.ToLower(rec.Code + " " + rec.ProductName + " " + rec.BatchNo + " " + rec.GTIN + " " + rec.Brand)
					if !strings.Contains(hay, q) {
						continue
					}
				}
				codes = append(codes, rec)
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("[sn] failed to load codes: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load codes"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"batches": batches, "codes": codes, "total": len(codes)})
}

// ---------- Generate codes ----------

func (s *Server) handleGenerateCodes(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		ProductName    string `json:"productName"`
		Brand          string `json:"brand"`
		GTIN           string `json:"gtin"`
		SKU            string `json:"sku"`
		BatchNo        string `json:"batchNo"`
		Origin         string `json:"origin"`
		MfgDate        string `json:"mfgDate"`
		ExpDate        string `json:"expDate"`
		WarrantyMonths int    `json:"warrantyMonths"`
		Quantity       int    `json:"quantity"`
		AutoActivate   bool   `json:"autoActivate"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	cleanGTIN := digitsOnly(req.GTIN)
	if strings.TrimSpace(req.ProductName) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Product name is required"})
		return
	}
	if len(cleanGTIN) < 8 || len(cleanGTIN) > 14 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "GTIN must be 8 to 14 digits"})
		return
	}
	if strings.TrimSpace(req.BatchNo) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Batch number is required"})
		return
	}
	if req.Quantity < 1 || req.Quantity > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Quantity must be between 1 and 500 per generation request"})
		return
	}
	if req.WarrantyMonths < 0 || req.WarrantyMonths > 600 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Warranty months must be between 0 and 600"})
		return
	}

	paddedGTIN := padLeft(cleanGTIN, 14, '0')
	batchID := newID("batch")
	batchNo := strings.TrimSpace(req.BatchNo)
	now := nowISO()
	brand := strings.TrimSpace(req.Brand)
	if brand == "" {
		brand = "SN Verified"
	}
	origin := strings.TrimSpace(req.Origin)
	if origin == "" {
		origin = "CN"
	}
	sku := strings.TrimSpace(req.SKU)
	if sku == "" {
		sku = "SKU-" + batchNo
	}
	mfg := req.MfgDate
	if mfg == "" {
		mfg = now[:10]
	}
	exp := req.ExpDate
	if exp == "" {
		exp = "2030-12-31"
	}

	cfg := s.cfgMgr.Get()
	scheme, hasScheme := activeScheme(cfg)
	if !hasScheme {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":   "code_scheme_not_configured",
			"message": "No code format is registered. Create one in Settings before generating codes.",
		})
		return
	}
	created := []SerialCodeRecord{}
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for i := 0; i < req.Quantity; i++ {
			code, serial, err := sncrypto.GenerateSingleCode(cfg.CodeHMACKey, batchNo, scheme)
			if err != nil {
				return err
			}
			status := "unactivated"
			var activatedAt *string
			if req.AutoActivate {
				status = "active"
				activatedAt = &now
			}
			parentBox := fmt.Sprintf("BOX-%s-%02d", batchNo, i/10+1)
			rec := SerialCodeRecord{
				Code: code, Serial: serial, GTIN: paddedGTIN, BatchID: batchID, BatchNo: batchNo,
				ProductName: strings.TrimSpace(req.ProductName), Brand: brand, Status: status,
				ScanCount: 0, DistinctRegions: []string{}, DistinctDevices: []string{}, RiskFlagged: false,
				CreatedAt: now, ActivatedAt: activatedAt, ParentBoxCode: &parentBox,
				WarrantyMonths: req.WarrantyMonths, WarrantyStatus: "pending",
			}
			_, err = tx.ExecContext(r.Context(),
				`INSERT INTO serial_codes (code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count, distinct_regions_json, distinct_devices_json, risk_flagged, created_at, activated_at, parent_box_code, warranty_status, warranty_months) VALUES (?,?,?,?,?,?,?,?,0,'[]','[]',0,?,?,?,'pending',?)`,
				code, serial, paddedGTIN, batchID, batchNo, strings.TrimSpace(req.ProductName), brand, status, now, activatedAt, parentBox, req.WarrantyMonths)
			if err != nil {
				return err
			}
			bizStep, disposition, note := "commissioning", "active", "Cryptographic code commissioned (awaiting activation)"
			if req.AutoActivate {
				bizStep, disposition, note = "shipping", "sellable_accessible", "Generated and activated for distribution"
			}
			_, _ = tx.ExecContext(r.Context(),
				`INSERT INTO epcis_events (id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, note) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
				newID("epc"), "ObjectEvent", code, paddedGTIN, batchNo, bizStep, disposition, "urn:epc:id:sgln:0697123.00001.0", origin, u.Username, now, note)
			created = append(created, rec)
		}
		_, err = tx.ExecContext(r.Context(),
			`INSERT INTO batches (id, gtin, sku, product_name, brand, batch_no, origin, mfg_date, exp_date, warranty_months, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			batchID, paddedGTIN, sku, strings.TrimSpace(req.ProductName), brand, batchNo, origin, mfg, exp, req.WarrantyMonths, now)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate codes: " + err.Error()})
		return
	}
	s.writeAudit(r, u, "codes.generate", batchNo, "success", fmt.Sprintf("Generated %d cryptographic codes (%t)", len(created), req.AutoActivate))
	writeJSON(w, http.StatusCreated, map[string]any{"count": len(created), "batchNo": batchNo, "codes": created})
}

// ---------- Batch status (activate / revoke) ----------

func (s *Server) handleBatchStatus(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Codes  []string `json:"codes"`
		Action string   `json:"action"`
		Reason string   `json:"reason"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if len(req.Codes) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Select at least one code"})
		return
	}
	if req.Action != "activate" && req.Action != "revoke" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Action must be activate or revoke"})
		return
	}
	now := nowISO()
	updated := 0
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, code := range req.Codes {
			var gtin, batchNo string
			if err := tx.QueryRowContext(r.Context(), `SELECT gtin, batch_no FROM serial_codes WHERE code=?`, code).Scan(&gtin, &batchNo); err != nil {
				continue
			}
			if req.Action == "activate" {
				_, _ = tx.ExecContext(r.Context(), `UPDATE serial_codes SET status='active', activated_at=?, revoked_at=NULL, revoke_reason=NULL WHERE code=?`, now, code)
			} else {
				reason := strings.TrimSpace(req.Reason)
				if reason == "" {
					reason = "Administratively revoked"
				}
				_, _ = tx.ExecContext(r.Context(), `UPDATE serial_codes SET status='revoked', revoked_at=?, revoke_reason=? WHERE code=?`, now, reason, code)
			}
			bizStep, disposition, note := "shipping", "sellable_accessible", "Batch activated"
			if req.Action == "revoke" {
				bizStep, disposition = "decommissioning", "recalled"
				note = strings.TrimSpace(req.Reason)
			}
			_, _ = tx.ExecContext(r.Context(),
				`INSERT INTO epcis_events (id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, note) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
				newID("epc"), "ObjectEvent", code, gtin, batchNo, bizStep, disposition, "urn:epc:id:sgln:0697123.admin.0", "SN Control Console", u.Username, now, note)
			updated++
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update codes"})
		return
	}
	s.writeAudit(r, u, "codes."+req.Action, fmt.Sprintf("%d codes", updated), "success", fmt.Sprintf("%s %d serial codes", strings.Title(req.Action), updated))
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated, "action": req.Action})
}

// ---------- Fulfillment (outbound / dealer / warranty) ----------

func (s *Server) handleCodeFulfillment(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	code := r.PathValue("code")
	var req struct {
		OutboundDate   string `json:"outboundDate"`
		DealerID       string `json:"dealerId"`
		PolicyID       string `json:"policyId"`
		WarrantyStart  string `json:"warrantyStart"`
		WarrantyStatus string `json:"warrantyStatus"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	dealerID := strings.TrimSpace(req.DealerID)
	if dealerID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dealerId is required"})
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

	outbound := strings.TrimSpace(req.OutboundDate)
	if outbound == "" {
		outbound = nowISO()[:10]
	}

	// Resolve dealer and policy from master tables inside one store callback.
	// Free-text dealerName / authorizedRegion / warrantyMonths are no longer
	// accepted from the client: they are derived from the referenced records.
	var gtin, batchNo, dealerName, authorizedRegion string
	var policyID, policyName string
	var months, policyVersion int
	var startRule string
	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT gtin, batch_no FROM serial_codes WHERE code=?`, code).Scan(&gtin, &batchNo); err != nil {
			return errNotFound
		}
		var contract string
		if err := db.QueryRow(`SELECT name, authorized_region, contract_status FROM dealers WHERE id=?`, dealerID).
			Scan(&dealerName, &authorizedRegion, &contract); err != nil {
			return errDealerNotFound
		}
		if contract != "active" {
			return errDealerInactive
		}

		resolvedPolicy := strings.TrimSpace(req.PolicyID)
		if resolvedPolicy == "" {
			// Fall back to the batch policy, then the legacy default.
			_ = db.QueryRow(`SELECT policy_id FROM batches WHERE id=(SELECT batch_id FROM serial_codes WHERE code=?)`, code).Scan(&resolvedPolicy)
		}
		if resolvedPolicy == "" {
			resolvedPolicy = "wrp-12m-v1"
		}
		var policyStatus string
		if err := db.QueryRow(`SELECT name, version, months, start_rule, status FROM warranty_policies WHERE id=?`, resolvedPolicy).
			Scan(&policyName, &policyVersion, &months, &startRule, &policyStatus); err != nil {
			return errPolicyNotFound
		}
		if policyStatus != "active" {
			return errPolicyInactive
		}
		policyID = resolvedPolicy
		return nil
	})
	switch err {
	case errNotFound:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Code not found"})
		return
	case errDealerNotFound:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dealerId does not match an active dealer"})
		return
	case errDealerInactive:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dealer is not under active contract"})
		return
	case errPolicyNotFound:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "policyId does not match a warranty policy"})
		return
	case errPolicyInactive:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "warranty policy is not active"})
		return
	case nil:
	default:
		log.Printf("[sn] failed to resolve fulfillment references for %s: %v", code, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load fulfillment references"})
		return
	}

	warrantyStart := strings.TrimSpace(req.WarrantyStart)
	if warrantyStart == "" {
		if startRule == "activation" {
			var activated string
			_ = s.withStore(func(db *sql.DB) error {
				return db.QueryRow(`SELECT COALESCE(activated_at,'') FROM serial_codes WHERE code=?`, code).Scan(&activated)
			})
			if activated != "" && len(activated) >= 10 {
				warrantyStart = activated[:10]
			}
		}
		if warrantyStart == "" {
			warrantyStart = outbound
		}
	}
	warrantyEnd := ""
	if months > 0 {
		warrantyEnd = addMonthsISO(warrantyStart, months)
	}

	now := nowISO()
	location := dealerName
	if location == "" {
		location = authorizedRegion
	}
	if location == "" {
		location = "Distribution Center"
	}
	note := fmt.Sprintf("Outbound to %s (%s); warranty %s v%d %d months", dealerName, authorizedRegion, policyID, policyVersion, months)
	err = s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		_, err = tx.ExecContext(r.Context(),
			`UPDATE serial_codes SET outbound_date=?, dealer_id=?, dealer_name=?, authorized_region=?, warranty_start=?, warranty_end=?, warranty_status=?, warranty_months=?, policy_id=? WHERE code=?`,
			outbound, dealerID, dealerName, nullIfEmpty(authorizedRegion),
			nullIfEmpty(warrantyStart), nullIfEmpty(warrantyEnd), status, months, policyID, code)
		if err != nil {
			return err
		}
		// Record the policy version at batch level (first binding wins) so the
		// retire-impact check can report how many batches would be affected.
		_, _ = tx.ExecContext(r.Context(),
			`UPDATE batches SET policy_id=? WHERE id=(SELECT batch_id FROM serial_codes WHERE code=?) AND COALESCE(policy_id,'')=''`,
			policyID, code)
		_, err = tx.ExecContext(r.Context(),
			`INSERT INTO epcis_events (id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, note) VALUES (?,?,?,?,?,'shipping','in_transit',?,?,?,?,?)`,
			newID("epc"), "ObjectEvent", code, gtin, batchNo, "urn:epc:id:sgln:0697123.outbound.1", location, u.Username, now, note)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		log.Printf("[sn] failed to record fulfillment for %s: %v", code, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to record fulfillment"})
		return
	}
	s.writeAudit(r, u, "codes.fulfillment", code, "success", fmt.Sprintf("Outbound %s via %s, warranty %s v%d", outbound, dealerID, policyID, policyVersion))
	writeJSON(w, http.StatusOK, map[string]any{
		"code": code, "outboundDate": outbound, "dealerId": dealerID, "dealerName": dealerName,
		"authorizedRegion": authorizedRegion, "warrantyStart": warrantyStart, "warrantyEnd": warrantyEnd,
		"warrantyStatus": status, "warrantyMonths": months, "policyId": policyID,
		"policyName": policyName, "policyVersion": policyVersion,
	})
}

var (
	errNotFound       = fmt.Errorf("not found")
	errDealerNotFound = fmt.Errorf("dealer not found")
	errDealerInactive = fmt.Errorf("dealer inactive")
	errPolicyNotFound = fmt.Errorf("policy not found")
	errPolicyInactive = fmt.Errorf("policy inactive")
)

func addMonthsISO(date string, months int) string {
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ""
	}
	return parsed.AddDate(0, months, 0).Format("2006-01-02")
}

// ---------- Code detail ----------

func (s *Server) handleCodeDetail(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	code := r.PathValue("code")
	var rec SerialCodeRecord
	err := s.withStore(func(db *sql.DB) error {
		var firstAt, firstRegion, lastAt, lastRegion, activatedAt, revokedAt, revokeReason, parentBox, regionsJSON, devicesJSON string
		var outboundDate, dealerID, dealerName, authorizedRegion, warrantyStart, warrantyEnd, policyID string
		var riskFlag int
		err := db.QueryRow(`SELECT code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count,
			COALESCE(first_scan_at,''), COALESCE(first_scan_region,''), COALESCE(last_scan_at,''), COALESCE(last_scan_region,''),
			distinct_regions_json, distinct_devices_json, risk_flagged, created_at,
			COALESCE(activated_at,''), COALESCE(revoked_at,''), COALESCE(revoke_reason,''), COALESCE(parent_box_code,''),
			COALESCE(outbound_date,''), COALESCE(dealer_id,''), COALESCE(dealer_name,''), COALESCE(authorized_region,''),
			COALESCE(warranty_start,''), COALESCE(warranty_end,''), COALESCE(warranty_status,'pending'), COALESCE(warranty_months,0), COALESCE(policy_id,'')
			FROM serial_codes WHERE code=?`, code).
			Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status, &rec.ScanCount,
				&firstAt, &firstRegion, &lastAt, &lastRegion, &regionsJSON, &devicesJSON, &riskFlag, &rec.CreatedAt,
				&activatedAt, &revokedAt, &revokeReason, &parentBox,
				&outboundDate, &dealerID, &dealerName, &authorizedRegion, &warrantyStart, &warrantyEnd, &rec.WarrantyStatus, &rec.WarrantyMonths, &policyID)
		if err != nil {
			return err
		}
		rec.PolicyID = nullIfEmpty(policyID)
		rec.FirstScanAt, rec.FirstScanRegion = nullIfEmpty(firstAt), nullIfEmpty(firstRegion)
		rec.LastScanAt, rec.LastScanRegion = nullIfEmpty(lastAt), nullIfEmpty(lastRegion)
		rec.ActivatedAt, rec.RevokedAt = nullIfEmpty(activatedAt), nullIfEmpty(revokedAt)
		rec.RevokeReason, rec.ParentBoxCode = nullIfEmpty(revokeReason), nullIfEmpty(parentBox)
		rec.OutboundDate, rec.DealerID = nullIfEmpty(outboundDate), nullIfEmpty(dealerID)
		rec.DealerName, rec.AuthorizedRegion = nullIfEmpty(dealerName), nullIfEmpty(authorizedRegion)
		rec.WarrantyStart, rec.WarrantyEnd = nullIfEmpty(warrantyStart), nullIfEmpty(warrantyEnd)
		rec.DistinctRegions = parseJSONArray(regionsJSON)
		rec.DistinctDevices = parseJSONArray(devicesJSON)
		rec.RiskFlagged = riskFlag != 0
		if rec.WarrantyMonths == 0 {
			_ = db.QueryRow(`SELECT warranty_months FROM batches WHERE id=?`, rec.BatchID).Scan(&rec.WarrantyMonths)
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Code not found"})
		return
	}
	cfg := s.cfgMgr.Get()
	gs1Link := cfg.IssuerURL + "/01/" + rec.GTIN + "/21/" + rec.Serial

	events := []EpcisEvent{}
	scans := []ScanLogRecord{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, COALESCE(note,'') FROM epcis_events WHERE code=? ORDER BY event_time DESC`, code)
		if err == nil {
			for rows.Next() {
				var e EpcisEvent
				if err := rows.Scan(&e.ID, &e.EventType, &e.Code, &e.GTIN, &e.BatchNo, &e.BizStep, &e.Disposition, &e.ReadPoint, &e.BizLocation, &e.Actor, &e.EventTime, &e.Note); err == nil {
					events = append(events, e)
				}
			}
			rows.Close()
		}
		rows2, err := db.Query(`SELECT id, code, outcome, ip, country, region, city, device_hash, user_agent, latency_ms, scanned_at FROM scan_logs WHERE code=? ORDER BY scanned_at DESC LIMIT 30`, code)
		if err == nil {
			for rows2.Next() {
				var sl ScanLogRecord
				if err := rows2.Scan(&sl.ID, &sl.Code, &sl.Outcome, &sl.IP, &sl.Country, &sl.Region, &sl.City, &sl.DeviceHash, &sl.UserAgent, &sl.LatencyMs, &sl.ScannedAt); err == nil {
					scans = append(scans, sl)
				}
			}
			rows2.Close()
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"record": rec, "gs1DigitalLink": gs1Link, "qrDataUrl": "",
		"epcisEvents": events, "scanLogs": scans,
	})
}

// ---------- Append EPCIS event ----------

func (s *Server) handleAppendEpcis(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	code := r.PathValue("code")
	var gtin, batchNo string
	err := s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT gtin, batch_no FROM serial_codes WHERE code=?`, code).Scan(&gtin, &batchNo)
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Code not found"})
		return
	}
	var req struct {
		EventType   string `json:"eventType"`
		BizStep     string `json:"bizStep"`
		Disposition string `json:"disposition"`
		BizLocation string `json:"bizLocation"`
		Note        string `json:"note"`
	}
	_ = decodeJSON(r, &req)
	eventType := req.EventType
	if eventType != "AggregationEvent" && eventType != "TransactionEvent" {
		eventType = "ObjectEvent"
	}
	bizStep := req.BizStep
	if bizStep == "" {
		bizStep = "inspecting"
	}
	disposition := req.Disposition
	if disposition == "" {
		disposition = "active"
	}
	location := strings.TrimSpace(req.BizLocation)
	if location == "" {
		location = "Regional Distribution Hub"
	}
	ev := EpcisEvent{
		ID: newID("epc"), EventType: eventType, Code: code, GTIN: gtin, BatchNo: batchNo,
		BizStep: bizStep, Disposition: disposition, ReadPoint: "urn:epc:id:sgln:0697123.node.1",
		BizLocation: location, Actor: u.Username, EventTime: nowISO(), Note: strings.TrimSpace(req.Note),
	}
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(),
			`INSERT INTO epcis_events (id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, note) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			ev.ID, ev.EventType, ev.Code, ev.GTIN, ev.BatchNo, ev.BizStep, ev.Disposition, ev.ReadPoint, ev.BizLocation, ev.Actor, ev.EventTime, ev.Note)
		return err
	})
	s.writeAudit(r, u, "epcis.append", code, "success", fmt.Sprintf("Recorded EPCIS %s at %s", ev.BizStep, ev.BizLocation))
	writeJSON(w, http.StatusCreated, map[string]any{"event": ev})
}

// ---------- Export ----------

func (s *Server) handleExportCodes(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Format        string   `json:"format"`
		SelectedCodes []string `json:"selectedCodes"`
		Status        string   `json:"status"`
		BatchNo       string   `json:"batchNo"`
		RiskOnly      bool     `json:"riskOnly"`
		Query         string   `json:"query"`
	}
	_ = decodeJSON(r, &req)
	if req.Format == "" {
		req.Format = "csv"
	}

	selected := map[string]bool{}
	for _, c := range req.SelectedCodes {
		selected[c] = true
	}
	q := strings.ToLower(strings.TrimSpace(req.Query))

	rows := []SerialCodeRecord{}
	_ = s.withStore(func(db *sql.DB) error {
		rrows, err := db.Query(`SELECT code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count,
			COALESCE(first_scan_at,''), COALESCE(first_scan_region,''), distinct_regions_json, distinct_devices_json,
			risk_flagged, created_at, COALESCE(outbound_date,''), COALESCE(dealer_id,''), COALESCE(dealer_name,''),
			COALESCE(authorized_region,''), COALESCE(warranty_start,''), COALESCE(warranty_end,''), COALESCE(warranty_status,'pending'), COALESCE(warranty_months,0), COALESCE(policy_id,'')
			FROM serial_codes`)
		if err != nil {
			return err
		}
		defer rrows.Close()
		for rrows.Next() {
			var rec SerialCodeRecord
			var firstAt, firstRegion, regionsJSON, devicesJSON string
			var outboundDate, dealerID, dealerName, authorizedRegion, warrantyStart, warrantyEnd, policyID string
			var riskFlag int
			if err := rrows.Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status, &rec.ScanCount,
				&firstAt, &firstRegion, &regionsJSON, &devicesJSON, &riskFlag, &rec.CreatedAt,
				&outboundDate, &dealerID, &dealerName, &authorizedRegion, &warrantyStart, &warrantyEnd, &rec.WarrantyStatus, &rec.WarrantyMonths, &policyID); err == nil {
				rec.FirstScanAt, rec.FirstScanRegion = nullIfEmpty(firstAt), nullIfEmpty(firstRegion)
				rec.PolicyID = nullIfEmpty(policyID)
				rec.OutboundDate, rec.DealerID = nullIfEmpty(outboundDate), nullIfEmpty(dealerID)
				rec.DealerName, rec.AuthorizedRegion = nullIfEmpty(dealerName), nullIfEmpty(authorizedRegion)
				rec.WarrantyStart, rec.WarrantyEnd = nullIfEmpty(warrantyStart), nullIfEmpty(warrantyEnd)
				rec.DistinctRegions = parseJSONArray(regionsJSON)
				rec.DistinctDevices = parseJSONArray(devicesJSON)
				rec.RiskFlagged = riskFlag != 0
				if len(selected) > 0 && !selected[rec.Code] {
					continue
				}
				if req.Status != "" && req.Status != "all" && rec.Status != req.Status {
					continue
				}
				if req.BatchNo != "" && req.BatchNo != "all" && rec.BatchNo != req.BatchNo {
					continue
				}
				if req.RiskOnly && !rec.RiskFlagged {
					continue
				}
				if q != "" {
					hay := strings.ToLower(rec.Code + " " + rec.ProductName + " " + rec.BatchNo + " " + rec.GTIN + " " + rec.Brand)
					if !strings.Contains(hay, q) {
						continue
					}
				}
				rows = append(rows, rec)
			}
		}
		return nil
	})
	s.writeAudit(r, u, "codes.export", fmt.Sprintf("%d records (%s)", len(rows), req.Format), "success", fmt.Sprintf("Exported %d filtered serial records", len(rows)))

	if req.Format == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="sn-codes-export.json"`)
		_ = json.NewEncoder(w).Encode(rows)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="sn-codes-export.csv"`)
	_, _ = w.Write([]byte("\uFEFF"))
	cw := csv.NewWriter(w)
	defer cw.Flush()
	_ = cw.Write([]string{"code", "gtin", "batch_no", "product_name", "brand", "status", "scan_count", "first_scan_at", "first_scan_region", "distinct_regions", "distinct_devices", "risk_flagged", "created_at", "outbound_date", "dealer_id", "dealer_name", "authorized_region", "warranty_start", "warranty_end", "warranty_months", "warranty_status", "policy_id"})
	for _, c := range rows {
		firstAt := ""
		if c.FirstScanAt != nil {
			firstAt = *c.FirstScanAt
		}
		firstRegion := ""
		if c.FirstScanRegion != nil {
			firstRegion = *c.FirstScanRegion
		}
		outbound := ""
		if c.OutboundDate != nil {
			outbound = *c.OutboundDate
		}
		dealerID := ""
		if c.DealerID != nil {
			dealerID = *c.DealerID
		}
		dealerName := ""
		if c.DealerName != nil {
			dealerName = *c.DealerName
		}
		region := ""
		if c.AuthorizedRegion != nil {
			region = *c.AuthorizedRegion
		}
		wStart := ""
		if c.WarrantyStart != nil {
			wStart = *c.WarrantyStart
		}
		wEnd := ""
		if c.WarrantyEnd != nil {
			wEnd = *c.WarrantyEnd
		}
		policyID := ""
		if c.PolicyID != nil {
			policyID = *c.PolicyID
		}
		_ = cw.Write([]string{c.Code, c.GTIN, c.BatchNo, c.ProductName, c.Brand, c.Status,
			strconv.Itoa(c.ScanCount), firstAt, firstRegion, strings.Join(c.DistinctRegions, "|"),
			strconv.Itoa(len(c.DistinctDevices)), strconv.FormatBool(c.RiskFlagged), c.CreatedAt,
			outbound, dealerID, dealerName, region, wStart, wEnd, strconv.Itoa(c.WarrantyMonths), c.WarrantyStatus, policyID})
	}
}

// ---------- Import templates ----------

var importTemplates = map[string]struct{ Filename, Content string }{
	"batches": {
		"sn_batch_import_template.csv",
		"gtin,sku,product_name,brand,batch_no,origin,mfg_date,exp_date,warranty_months,quantity,auto_activate\n" +
			"06971234567892,SN-PRO-01,Alpine Reserve Single Malt 750ml,Kestrel Spirits,B202612-01,Hangzhou CN,2026-11-20,2031-11-20,36,50,true\n" +
			"06971234567908,SN-MED-02,Precision Glucose Sensor Pack,NovaMed Bio,B202612-02,Suzhou CN,2026-11-28,2028-11-28,12,30,false",
	},
	"codes_activate": {
		"sn_code_status_template.csv",
		"code,action,parent_box_code,reason\n" +
			"SN-XXXX-XXXX-XXXX-CC,activate,BOX-202612-001,Warehouse outbound scan\n" +
			"SN-YYYY-YYYY-YYYY-DD,revoke,,Damaged packaging recall",
	},
	"code_aliases": {
		"sn_legacy_alias_template.csv",
		"alias_code,official_code\n" +
			"LEGACY-000001,SN-XXXX-XXXX-XXXX-CC\n" +
			"LEGACY-000002,SN-YYYY-YYYY-YYYY-DD",
	},
	"epcis_events": {
		"sn_epcis_events_template.csv",
		"code,event_type,biz_step,disposition,read_point,biz_location,note\n" +
			"SN-XXXX-XXXX-XXXX-CC,ObjectEvent,shipping,in_transit,urn:epc:id:sgln:0697123.00001.0,Shanghai Logistics Hub,Dispatched to regional distributor",
	},
}

func (s *Server) handleImportTemplate(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	tpl, ok := importTemplates[r.PathValue("type")]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Template not found"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+tpl.Filename+"\"")
	_, _ = w.Write([]byte("\uFEFF"))
	_, _ = w.Write([]byte(tpl.Content))
}

// ---------- Import batches ----------

type importRow struct {
	GTIN, SKU, ProductName, Brand, BatchNo, Origin, MfgDate, ExpDate string
	WarrantyMonths                                                   int
	Quantity                                                         int
	AutoActivate                                                     bool
}

func (s *Server) handleImportBatches(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		CSVText string `json:"csvText"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	rows, parseErrors := parseBatchCSV(req.CSVText)
	if len(rows) == 0 {
		msg := "No valid rows in CSV"
		if len(parseErrors) > 0 {
			msg = parseErrors[0]
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg, "errors": parseErrors})
		return
	}
	cfg := s.cfgMgr.Get()
	scheme, hasScheme := activeScheme(cfg)
	if !hasScheme {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":   "code_scheme_not_configured",
			"message": "No code format is registered. Create one in Settings before importing batches.",
		})
		return
	}
	now := nowISO()
	totalGenerated := 0
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, row := range rows {
			batchID := newID("batch-imp")
			for i := 0; i < row.Quantity; i++ {
				code, serial, err := sncrypto.GenerateSingleCode(cfg.CodeHMACKey, row.BatchNo, scheme)
				if err != nil {
					return err
				}
				status := "unactivated"
				var activatedAt *string
				if row.AutoActivate {
					status = "active"
					activatedAt = &now
				}
				_, err = tx.ExecContext(r.Context(),
					`INSERT INTO serial_codes (code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count, distinct_regions_json, distinct_devices_json, risk_flagged, created_at, activated_at, warranty_status, warranty_months) VALUES (?,?,?,?,?,?,?,?,0,'[]','[]',0,?,?,'pending',?)`,
					code, serial, row.GTIN, batchID, row.BatchNo, row.ProductName, row.Brand, status, now, activatedAt, row.WarrantyMonths)
				if err != nil {
					return err
				}
				totalGenerated++
			}
			_, err = tx.ExecContext(r.Context(),
				`INSERT INTO batches (id, gtin, sku, product_name, brand, batch_no, origin, mfg_date, exp_date, warranty_months, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
				batchID, row.GTIN, row.SKU, row.ProductName, row.Brand, row.BatchNo, row.Origin, row.MfgDate, row.ExpDate, row.WarrantyMonths, now)
			if err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to import batches: " + err.Error()})
		return
	}
	s.writeAudit(r, u, "codes.import", fmt.Sprintf("%d batches", len(rows)), "success", fmt.Sprintf("Imported %d batches (%d codes generated)", len(rows), totalGenerated))
	writeJSON(w, http.StatusCreated, map[string]any{"importedBatches": len(rows), "generatedCodes": totalGenerated, "errors": parseErrors})
}

func parseBatchCSV(text string) ([]importRow, []string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	clean := []string{}
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" {
			clean = append(clean, t)
		}
	}
	errors := []string{}
	if len(clean) < 2 {
		return nil, []string{"CSV must include a header row and at least one data row"}
	}
	r := csv.NewReader(strings.NewReader(clean[0]))
	headerRow, err := r.Read()
	if err != nil {
		return nil, []string{"Invalid CSV header"}
	}
	headers := map[string]int{}
	for i, h := range headerRow {
		headers[strings.ToLower(strings.TrimSpace(h))] = i
	}
	for _, req := range []string{"gtin", "product_name", "batch_no", "quantity"} {
		if _, ok := headers[req]; !ok {
			return nil, []string{"Missing required CSV column: " + req}
		}
	}
	get := func(cols []string, key string) string {
		if idx, ok := headers[key]; ok && idx < len(cols) {
			return strings.TrimSpace(cols[idx])
		}
		return ""
	}
	rows := []importRow{}
	rr := csv.NewReader(strings.NewReader(strings.Join(clean[1:], "\n")))
	all, err := rr.ReadAll()
	if err != nil {
		return nil, []string{"Invalid CSV data: " + err.Error()}
	}
	for i, cols := range all {
		gtin := digitsOnly(get(cols, "gtin"))
		qty, _ := strconv.Atoi(get(cols, "quantity"))
		lineNo := i + 2
		if len(gtin) < 8 || len(gtin) > 14 {
			errors = append(errors, fmt.Sprintf("Row %d: Invalid GTIN", lineNo))
			continue
		}
		productName := get(cols, "product_name")
		batchNo := get(cols, "batch_no")
		if productName == "" || batchNo == "" {
			errors = append(errors, fmt.Sprintf("Row %d: Missing product_name or batch_no", lineNo))
			continue
		}
		if qty < 1 || qty > 1000 {
			errors = append(errors, fmt.Sprintf("Row %d: Quantity must be between 1 and 1000", lineNo))
			continue
		}
		if qty > 500 {
			qty = 500
		}
		auto, _ := strconv.ParseBool(strings.ToLower(get(cols, "auto_activate")))
		mfg := get(cols, "mfg_date")
		if mfg == "" {
			mfg = time.Now().UTC().Format("2006-01-02")
		}
		exp := get(cols, "exp_date")
		if exp == "" {
			exp = "2030-12-31"
		}
		warrantyMonths, _ := strconv.Atoi(get(cols, "warranty_months"))
		if warrantyMonths < 0 || warrantyMonths > 600 {
			warrantyMonths = 0
		}
		rows = append(rows, importRow{
			GTIN: padLeft(gtin, 14, '0'), SKU: get(cols, "sku"), ProductName: productName,
			Brand: get(cols, "brand"), BatchNo: batchNo, Origin: get(cols, "origin"),
			MfgDate: mfg, ExpDate: exp, WarrantyMonths: warrantyMonths, Quantity: qty, AutoActivate: auto,
		})
	}
	return rows, errors
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func padLeft(s string, n int, pad rune) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat(string(pad), n-len(s)) + s
}
