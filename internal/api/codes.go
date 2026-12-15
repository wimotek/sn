package api

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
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

	mdChannelTypes     = map[string]bool{"headquarters": true, "distributor": true, "retailer": true, "service_center": true, "other": true}
	mdDealerStatuses   = map[string]bool{"active": true, "suspended": true, "terminated": true}
	mdPolicyStatuses   = map[string]bool{"active": true, "retired": true}
	mdPolicyStartRules = map[string]bool{"outbound": true, "activation": true, "invoice": true}
)

// normalizeOptionalGTIN treats empty strings and legacy all-zero placeholders
// ("00000000000000") as absent so internal-identity products never render bogus GTINs.
func normalizeOptionalGTIN(gtin string) string {
	clean := strings.TrimSpace(gtin)
	if clean == "" || strings.Trim(clean, "0") == "" {
		return ""
	}
	return clean
}

// buildProductLink returns the product QR link for a code. With a valid GTIN the
// canonical GS1 Digital Link (/01/{gtin}/21/{serial}) is used; products
// without a GS1-registered GTIN fall back to the platform's own resolver
// (/p/{skuCode}/{serial} or /?verify={serial}) so mobile scanning works end-to-end.
func buildProductLink(issuer, gtin, skuCode, serial string) string {
	base := strings.TrimRight(strings.TrimSpace(issuer), "/")
	cleanGtin := normalizeOptionalGTIN(gtin)
	if cleanGtin != "" {
		return base + "/01/" + cleanGtin + "/21/" + url.PathEscape(serial)
	}
	cleanSku := strings.TrimSpace(skuCode)
	if cleanSku != "" {
		return base + "/p/" + url.PathEscape(cleanSku) + "/" + url.PathEscape(serial)
	}
	return base + "/?verify=" + url.QueryEscape(serial)
}

func (s *Server) handleListDealers(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	dealers := []Dealer{}
	err := s.withStore(func(db *sql.DB) error {
		// Use LEFT JOIN instead of calling s.orgName / s.canManageDealer inside
		// rows.Next(): SQLite runs with SetMaxOpenConns(1), so issuing a nested
		// QueryRow while rows is still open permanently deadlocks the connection.
		rows, err := db.Query(`SELECT d.id, d.name, d.authorized_region, d.channel_type, d.contract_status,
			COALESCE(d.org_id,''), COALESCE(o.name,''),
			COALESCE(d.archived_from_org_id,''), COALESCE(NULLIF(d.archived_from_org_name,''), ao.name, ''),
			COALESCE(d.archived_at,''), d.created_at,
			(SELECT COUNT(*) FROM serial_codes sc WHERE sc.dealer_id = d.id)
			FROM dealers d
			LEFT JOIN organizations o ON o.id = d.org_id
			LEFT JOIN organizations ao ON ao.id = d.archived_from_org_id
			ORDER BY d.name`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d Dealer
			if err := rows.Scan(
				&d.ID, &d.Name, &d.AuthorizedRegion, &d.ChannelType, &d.ContractStatus,
				&d.OrgID, &d.OrgName, &d.ArchivedFromOrgID, &d.ArchivedFromOrgName, &d.ArchivedAt,
				&d.CreatedAt, &d.CodeCount,
			); err == nil {
				if !s.canSeeDealer(u, d.OrgID, d.ContractStatus) {
					continue
				}
				dealers = append(dealers, d)
			}
		}
		err = rows.Err()
		_ = rows.Close()
		return err
	})
	if err != nil {
		log.Printf("[sn] failed to load dealers: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load dealers"})
		return
	}
	// Compute CanManage strictly AFTER rows are closed so SQLite never deadlocks.
	for i := range dealers {
		dealers[i].CanManage = s.canManageDealer(u, dealers[i].OrgID, dealers[i].ContractStatus)
	}
	writeJSON(w, http.StatusOK, map[string]any{"dealers": dealers})
}

func (s *Server) handleCreateDealer(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Name             string `json:"name"`
		AuthorizedRegion string `json:"authorizedRegion"`
		ChannelType      string `json:"channelType"`
		OrgID            string `json:"orgId"`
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

	orgID := ""
	if u.isPlatformSuper() {
		orgID = strings.TrimSpace(req.OrgID)
		if orgID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please select an active organization for this dealer (shared platform dealers are not permitted)"})
			return
		}
		if !s.activeOrgExists(orgID) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Target organization does not exist or is archived"})
			return
		}
	} else {
		if u.OrgID == "" || !s.activeOrgExists(u.OrgID) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Create or join an active organization before managing dealers"})
			return
		}
		orgID = u.OrgID
	}

	dealer := Dealer{
		ID: newID("dlr"), Name: name, AuthorizedRegion: region,
		ChannelType: channel, ContractStatus: "active", OrgID: orgID,
		OrgName: s.orgName(orgID), CreatedAt: nowISO(), CanManage: true,
	}
	duplicate := false
	err := s.withStore(func(db *sql.DB) error {
		var existing string
		err := db.QueryRow(`SELECT id FROM dealers WHERE COALESCE(org_id,'') = ? AND contract_status <> 'archived' AND LOWER(name) = LOWER(?)`, orgID, name).Scan(&existing)
		if err == nil {
			duplicate = true
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		_, err = db.ExecContext(r.Context(),
			`INSERT INTO dealers (id, name, authorized_region, channel_type, contract_status, org_id, archived_from_org_id, archived_from_org_name, archived_at, created_at) VALUES (?,?,?,?,?,?,'','','',?)`,
			dealer.ID, dealer.Name, dealer.AuthorizedRegion, dealer.ChannelType, dealer.ContractStatus, dealer.OrgID, dealer.CreatedAt)
		return err
	})
	if err != nil {
		log.Printf("[sn] failed to create dealer: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create dealer"})
		return
	}
	if duplicate {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "A dealer with this name already exists in this organization"})
		return
	}
	s.writeAudit(r, u, "dealers.create", dealer.ID, "success", dealer.Name+" / "+dealer.AuthorizedRegion)
	s.recordMasterChange(r, u, masterChange(masterEntityDealer, dealer.ID, dealer.Name, 0, "create",
		FieldChange{Field: "name", To: dealer.Name},
		FieldChange{Field: "authorizedRegion", To: dealer.AuthorizedRegion},
		FieldChange{Field: "channelType", To: dealer.ChannelType},
		FieldChange{Field: "contractStatus", To: dealer.ContractStatus},
	))
	writeJSON(w, http.StatusCreated, map[string]any{"dealer": dealer})
}

// handleUpdateDealer edits a channel master record. Empty fields keep the
// stored value so the console can flip only the contract status when it
// suspends a dealer. Codes that already reference the dealer keep their
// snapshot; only new fulfillment is blocked.
func (s *Server) handleUpdateDealer(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		Name             string  `json:"name"`
		AuthorizedRegion *string `json:"authorizedRegion"`
		ChannelType      string  `json:"channelType"`
		ContractStatus   string  `json:"contractStatus"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	var dealer Dealer
	dealer.ID = id
	var before Dealer
	notFound := false
	forbidden := false
	archivedBlocked := false
	err := s.withStore(func(db *sql.DB) error {
		err := db.QueryRow(`SELECT name, authorized_region, channel_type, contract_status, COALESCE(org_id,''), created_at FROM dealers WHERE id = ?`, id).
			Scan(&dealer.Name, &dealer.AuthorizedRegion, &dealer.ChannelType, &dealer.ContractStatus, &dealer.OrgID, &dealer.CreatedAt)
		if err == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if err != nil {
			return err
		}
		if !s.canManageDealer(u, dealer.OrgID, dealer.ContractStatus) {
			forbidden = true
			return nil
		}
		if dealer.ContractStatus == "archived" {
			archivedBlocked = true
			return nil
		}
		before = dealer // snapshot for the change log
		if v := strings.TrimSpace(req.Name); v != "" {
			if len([]rune(v)) > 128 {
				return errBadRequest
			}
			dealer.Name = v
		}
		if req.AuthorizedRegion != nil {
			v := strings.TrimSpace(*req.AuthorizedRegion)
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
	if forbidden {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "You can only manage dealers belonging to your own organization"})
		return
	}
	if archivedBlocked {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Archived dealers must be reassigned to an active organization before editing or reactivating"})
		return
	}
	dealer.OrgName = s.orgName(dealer.OrgID)
	dealer.CanManage = true
	_ = s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT (SELECT COUNT(*) FROM serial_codes sc WHERE sc.dealer_id = d.id) FROM dealers d WHERE d.id = ?`, id).Scan(&dealer.CodeCount)
	})
	s.writeAudit(r, u, "dealers.update", id, "success", dealer.Name+" -> "+dealer.ContractStatus)
	// Status transitions get their own action verbs so the change log reads as
	// "suspended" rather than a generic "update" with a field diff.
	dealerAction := "update"
	if before.ContractStatus != dealer.ContractStatus {
		if dealer.ContractStatus == "active" {
			dealerAction = "reactivate"
		} else {
			dealerAction = "suspend"
		}
	}
	s.recordMasterChange(r, u, masterChange(masterEntityDealer, id, dealer.Name, 0, dealerAction,
		FieldChange{Field: "name", From: before.Name, To: dealer.Name},
		FieldChange{Field: "authorizedRegion", From: before.AuthorizedRegion, To: dealer.AuthorizedRegion},
		FieldChange{Field: "channelType", From: before.ChannelType, To: dealer.ChannelType},
		FieldChange{Field: "contractStatus", From: before.ContractStatus, To: dealer.ContractStatus},
	))
	writeJSON(w, http.StatusOK, map[string]any{"dealer": dealer})
}

// handleReassignDealer lets a super admin reassign an archived (or custody)
// dealer to another active organization and reactivate it.
func (s *Server) handleReassignDealer(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may reassign archived dealers"})
		return
	}
	id := r.PathValue("id")
	var req struct {
		OrgID          string `json:"orgId"`
		ContractStatus string `json:"contractStatus"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	targetOrgID := strings.TrimSpace(req.OrgID)
	if targetOrgID == "" || !s.activeOrgExists(targetOrgID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please select an active target organization"})
		return
	}
	nextStatus := strings.ToLower(strings.TrimSpace(req.ContractStatus))
	if nextStatus == "" {
		nextStatus = "active"
	}
	if nextStatus != "active" && nextStatus != "suspended" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "contractStatus must be active or suspended"})
		return
	}

	var dealer Dealer
	dealer.ID = id
	var before Dealer
	notFound, duplicate := false, false
	err := s.withStore(func(db *sql.DB) error {
		err := db.QueryRow(`SELECT name, authorized_region, channel_type, contract_status, COALESCE(org_id,''), COALESCE(archived_from_org_id,''), COALESCE(archived_from_org_name,''), created_at FROM dealers WHERE id = ?`, id).
			Scan(&dealer.Name, &dealer.AuthorizedRegion, &dealer.ChannelType, &dealer.ContractStatus, &dealer.OrgID, &dealer.ArchivedFromOrgID, &dealer.ArchivedFromOrgName, &dealer.CreatedAt)
		if err == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if err != nil {
			return err
		}
		var dupID string
		err = db.QueryRow(`SELECT id FROM dealers WHERE COALESCE(org_id,'') = ? AND contract_status <> 'archived' AND LOWER(name) = LOWER(?) AND id <> ?`, targetOrgID, dealer.Name, id).Scan(&dupID)
		if err == nil {
			duplicate = true
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		before = dealer
		dealer.OrgID = targetOrgID
		dealer.ContractStatus = nextStatus
		dealer.ArchivedFromOrgID = ""
		dealer.ArchivedFromOrgName = ""
		dealer.ArchivedAt = ""
		_, err = db.ExecContext(r.Context(),
			`UPDATE dealers SET org_id=?, contract_status=?, archived_from_org_id='', archived_from_org_name='', archived_at='' WHERE id=?`,
			dealer.OrgID, dealer.ContractStatus, id)
		return err
	})
	if err != nil {
		log.Printf("[sn] failed to reassign dealer %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to reassign dealer"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Dealer not found"})
		return
	}
	if duplicate {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Target organization already has a dealer with the same name"})
		return
	}
	dealer.OrgName = s.orgName(dealer.OrgID)
	dealer.CanManage = true
	_ = s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE dealer_id = ?`, id).Scan(&dealer.CodeCount)
	})
	s.writeAudit(r, u, "dealers.reassign", id, "success", fmt.Sprintf("Reassigned dealer %s -> org %s (%s)", dealer.Name, dealer.OrgName, dealer.ContractStatus))
	s.recordMasterChange(r, u, masterChange(masterEntityDealer, id, dealer.Name, 0, "reactivate",
		FieldChange{Field: "orgId", From: before.OrgID, To: dealer.OrgID},
		FieldChange{Field: "contractStatus", From: before.ContractStatus, To: dealer.ContractStatus},
	))
	writeJSON(w, http.StatusOK, map[string]any{"dealer": dealer})
}

// handleDeleteDealer removes an unused dealer record. Any dealer referenced by
// at least one serial code cannot be deleted (suspend or terminate instead).
func (s *Server) handleDeleteDealer(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var dealer Dealer
	dealer.ID = id
	notFound, forbidden := false, false
	codeCount := 0
	err := s.withStore(func(db *sql.DB) error {
		e := db.QueryRow(`SELECT name, authorized_region, channel_type, contract_status, COALESCE(org_id,'') FROM dealers WHERE id = ?`, id).
			Scan(&dealer.Name, &dealer.AuthorizedRegion, &dealer.ChannelType, &dealer.ContractStatus, &dealer.OrgID)
		if e == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if e != nil {
			return e
		}
		if !s.canManageDealer(u, dealer.OrgID, dealer.ContractStatus) {
			forbidden = true
			return nil
		}
		if e := db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE dealer_id = ?`, id).Scan(&codeCount); e != nil {
			return e
		}
		if codeCount > 0 {
			return nil
		}
		_, e = db.ExecContext(r.Context(), `DELETE FROM dealers WHERE id = ?`, id)
		return e
	})
	if err != nil {
		log.Printf("[sn] failed to delete dealer %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete dealer"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Dealer not found"})
		return
	}
	if forbidden {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "You can only manage dealers belonging to your own organization"})
		return
	}
	if codeCount > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "Dealer is referenced by serial codes and cannot be deleted; suspend it instead",
			"code":      "dealer_in_use",
			"codeCount": codeCount,
		})
		return
	}
	s.writeAudit(r, u, "dealers.delete", id, "success", "Deleted unused dealer "+dealer.Name)
	s.recordMasterChange(r, u, masterChange(masterEntityDealer, id, dealer.Name, 0, "delete",
		FieldChange{Field: "name", From: dealer.Name},
		FieldChange{Field: "channelType", From: dealer.ChannelType},
		FieldChange{Field: "contractStatus", From: dealer.ContractStatus},
	))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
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
	s.recordMasterChange(r, u, masterChange(masterEntityPolicy, policy.ID, policy.Name, policy.Version, "create",
		FieldChange{Field: "months", To: strconv.Itoa(policy.Months)},
		FieldChange{Field: "startRule", To: policy.StartRule},
		FieldChange{Field: "effectiveFrom", To: policy.EffectiveFrom},
		FieldChange{Field: "status", To: policy.Status},
	))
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
	var statusBefore string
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
		statusBefore = policy.Status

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
		note := fmt.Sprintf("Retire blocked: %d batches / %d codes still reference %s v%d", impact.batchRefs, impact.codeRefs, policy.Name, policy.Version)
		s.writeAudit(r, u, "warranty_policies.update", id, "blocked", note)
		s.recordMasterChange(r, u, masterChange(masterEntityPolicy, id, policy.Name, policy.Version, "retire_blocked",
			FieldChange{Field: "status", From: statusBefore, To: "retired"},
		).withNote(note))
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
	policyAction := "reactivate"
	if policy.Status == "retired" {
		policyAction = "retire"
	}
	policyChange := masterChange(masterEntityPolicy, id, policy.Name, policy.Version, policyAction,
		FieldChange{Field: "status", From: statusBefore, To: policy.Status},
	)
	if force {
		policyChange = policyChange.withNote(fmt.Sprintf("forced while %d batches / %d codes still referenced", impact.batchRefs, impact.codeRefs))
	}
	s.recordMasterChange(r, u, policyChange)
	writeJSON(w, http.StatusOK, map[string]any{"policy": policy})
}

// handleDeletePolicy removes an unused warranty policy version. Versions with
// any referencing batch or serial code cannot be deleted (retire instead).
func (s *Server) handleDeletePolicy(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var policy WarrantyPolicy
	notFound := false
	var batchRefs, codeRefs int
	err := s.withStore(func(db *sql.DB) error {
		e := db.QueryRow(`SELECT id, name, version, months, start_rule, status FROM warranty_policies WHERE id = ?`, id).
			Scan(&policy.ID, &policy.Name, &policy.Version, &policy.Months, &policy.StartRule, &policy.Status)
		if e == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if e != nil {
			return e
		}
		_ = db.QueryRow(`SELECT COUNT(*) FROM batches WHERE policy_id = ?`, id).Scan(&batchRefs)
		_ = db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE policy_id = ?`, id).Scan(&codeRefs)
		if batchRefs > 0 || codeRefs > 0 {
			return nil
		}
		_, e = db.ExecContext(r.Context(), `DELETE FROM warranty_policies WHERE id = ?`, id)
		return e
	})
	if err != nil {
		log.Printf("[sn] failed to delete policy %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete warranty policy"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Warranty policy not found"})
		return
	}
	if batchRefs > 0 || codeRefs > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "Warranty policy is referenced by batches or codes and cannot be deleted; retire it instead",
			"code":      "policy_in_use",
			"batchRefs": batchRefs,
			"codeRefs":  codeRefs,
		})
		return
	}
	s.writeAudit(r, u, "warranty_policies.delete", id, "success", fmt.Sprintf("Deleted unused policy %s v%d", policy.Name, policy.Version))
	s.recordMasterChange(r, u, masterChange(masterEntityPolicy, id, policy.Name, policy.Version, "delete",
		FieldChange{Field: "months", From: strconv.Itoa(policy.Months)},
		FieldChange{Field: "status", From: policy.Status},
	))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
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

		crows, err := db.Query(`SELECT code, serial, gtin, COALESCE(sku_code,''), batch_id, batch_no, product_name, brand, status, scan_count,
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
			if err := crows.Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.SkuCode, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status,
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
		SkuID          string `json:"skuId"`
		ProductName    string `json:"productName"`
		Brand          string `json:"brand"`
		GTIN           string `json:"gtin"`
		SKU            string `json:"sku"`
		BatchNo        string `json:"batchNo"`
		Origin         string `json:"origin"`
		MfgDate        string  `json:"mfgDate"`
		ExpDate        *string `json:"expDate"`
		WarrantyMonths int     `json:"warrantyMonths"`
		Quantity       int    `json:"quantity"`
		AutoActivate   bool   `json:"autoActivate"`
		SchemeID       string `json:"schemeId"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	// Product identity comes exclusively from the SKU master row. The legacy
	// productName / brand / gtin / sku fields are accepted but ignored so no
	// batch can be created without a registered, active SKU version.
	if strings.TrimSpace(req.SkuID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "skuId is required; create a SKU in Master Data first", "code": "sku_id_required"})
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

	var sku SKU
	skuErr := s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT id, sku_code, gtin, product_name, brand, version, status FROM skus WHERE id = ?`, req.SkuID).
			Scan(&sku.ID, &sku.SkuCode, &sku.GTIN, &sku.ProductName, &sku.Brand, &sku.Version, &sku.Status)
	})
	if skuErr == sql.ErrNoRows {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "SKU not found", "code": "sku_not_found"})
		return
	}
	if skuErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load SKU"})
		return
	}
	if sku.Status != "active" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "SKU is not active; select an active SKU version", "code": "sku_not_active"})
		return
	}

	paddedGTIN := sku.GTIN
	productName := sku.ProductName
	brand := sku.Brand
	skuCode := sku.SkuCode
	batchID := newID("batch")
	batchNo := strings.TrimSpace(req.BatchNo)
	now := nowISO()
	origin := strings.TrimSpace(req.Origin)
	if origin == "" {
		origin = "CN"
	}
	mfg := req.MfgDate
	if mfg == "" {
		mfg = now[:10]
	}
	exp := "2030-12-31"
	if req.ExpDate != nil {
		exp = strings.TrimSpace(*req.ExpDate)
	}

	cfg := s.cfgMgr.Get()
	available := cfg.AvailableCodeSchemesFor(u.OrgID, u.UserID, u.isPlatformSuper())
	if len(available) == 0 {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":   "code_scheme_not_configured",
			"message": "No code format is available to your account. Ask an administrator to create one in Code Schemes.",
		})
		return
	}
	// Select the requested scheme, but only from those available to this caller
	// (global + own group). Never honour an id from another group or a retired one.
	scheme := available[0]
	if strings.TrimSpace(req.SchemeID) != "" {
		found := false
		for _, candidate := range available {
			if candidate.ID == req.SchemeID {
				scheme = candidate
				found = true
				break
			}
		}
		if !found {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error":   "code_scheme_not_available",
				"message": "The selected code format is not available to your account.",
			})
			return
		}
	}
	created := []SerialCodeRecord{}
	var quotaErr error
	var quotaState quotaSnapshot
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Quota check is inside the transaction so concurrent generations cannot
		// both pass the check and overdraw the lifetime allowance.
		q, err := quotaInTx(tx, r.Context(), u.UserID, u.Role)
		if err != nil {
			return err
		}
		quotaState = q
		if err := checkQuota(q, req.Quantity); err != nil {
			quotaErr = fmt.Errorf("%w: %v", errQuotaExceeded, err)
			return quotaErr
		}
		cryptoScheme := sncrypto.Scheme{Prefix: scheme.Prefix, TotalLength: scheme.TotalLength}
		for i := 0; i < req.Quantity; i++ {
			code, serial, err := sncrypto.GenerateSingleCode(cfg.CodeHMACKey, batchNo, cryptoScheme)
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
				Code: code, Serial: serial, GTIN: paddedGTIN, SkuCode: skuCode, BatchID: batchID, BatchNo: batchNo,
				ProductName: productName, Brand: brand, Status: status,
				ScanCount: 0, DistinctRegions: []string{}, DistinctDevices: []string{}, RiskFlagged: false,
				CreatedAt: now, ActivatedAt: activatedAt, ParentBoxCode: &parentBox,
				WarrantyMonths: req.WarrantyMonths, WarrantyStatus: "pending",
			}
			_, err = tx.ExecContext(r.Context(),
				`INSERT INTO serial_codes (code, serial, gtin, sku_code, batch_id, batch_no, product_name, brand, status, scan_count, distinct_regions_json, distinct_devices_json, risk_flagged, created_at, activated_at, parent_box_code, warranty_status, warranty_months, created_by, scheme_id) VALUES (?,?,?,?,?,?,?,?,?,0,'[]','[]',0,?,?,?,'pending',?,?,?)`,
				code, serial, paddedGTIN, skuCode, batchID, batchNo, productName, brand, status, now, activatedAt, parentBox, req.WarrantyMonths, u.Username, scheme.ID)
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
			`INSERT INTO batches (id, gtin, sku, sku_id, product_name, brand, batch_no, origin, mfg_date, exp_date, warranty_months, created_at, created_by) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			batchID, paddedGTIN, skuCode, sku.ID, productName, brand, batchNo, origin, mfg, exp, req.WarrantyMonths, now, u.Username)
		if err != nil {
			return err
		}
		// Increment the caller's lifetime counter in the same transaction.
		if _, err := tx.ExecContext(r.Context(), `UPDATE users SET codes_created = codes_created + ? WHERE id = ?`, req.Quantity, u.UserID); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		if errors.Is(err, errQuotaExceeded) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "code_quota_exceeded", "message": quotaErr.Error(),
				"quota": quotaState.Quota, "quotaLeft": quotaState.QuotaLeft, "codesCreated": quotaState.CodesCreated,
			})
			return
		}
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

	// Resolve dealer and policy from master tables inside one store callback.
	// Free-text dealerName / authorizedRegion / warrantyMonths are no longer
	// accepted from the client: they are derived from the referenced records.
	var target fulfillmentTarget
	var gtin, batchNo, activatedAt string
	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT gtin, batch_no, COALESCE(activated_at,'') FROM serial_codes WHERE code=?`, code).
			Scan(&gtin, &batchNo, &activatedAt); err != nil {
			return errNotFound
		}
		var fallbackPolicy string
		_ = db.QueryRow(`SELECT COALESCE(policy_id,'') FROM batches WHERE id=(SELECT batch_id FROM serial_codes WHERE code=?)`, code).
			Scan(&fallbackPolicy)
		resolved, err := s.resolveFulfillmentTarget(db, u, dealerID, req.PolicyID, fallbackPolicy, req.OutboundDate, status)
		if err != nil {
			return err
		}
		target = resolved
		return nil
	})
	if err != nil {
		writeFulfillmentError(w, err, code)
		return
	}

	warrantyStart, warrantyEnd := target.window(req.WarrantyStart, activatedAt)
	err = s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := applyFulfillmentTx(r.Context(), tx, code, gtin, batchNo, target, warrantyStart, warrantyEnd, u.Username); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		log.Printf("[sn] failed to record fulfillment for %s: %v", code, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to record fulfillment"})
		return
	}
	s.writeAudit(r, u, "codes.fulfillment", code, "success",
		fmt.Sprintf("Outbound %s via %s, warranty %s v%d", target.Outbound, target.DealerID, target.PolicyID, target.PolicyVersion))
	writeJSON(w, http.StatusOK, map[string]any{
		"code": code, "outboundDate": target.Outbound, "dealerId": target.DealerID, "dealerName": target.DealerName,
		"authorizedRegion": target.Region, "warrantyStart": warrantyStart, "warrantyEnd": warrantyEnd,
		"warrantyStatus": target.Status, "warrantyMonths": target.Months, "policyId": target.PolicyID,
		"policyName": target.PolicyName, "policyVersion": target.PolicyVersion,
	})
}

var (
	errNotFound       = fmt.Errorf("not found")
	errDealerNotFound = fmt.Errorf("dealer not found")
	errDealerInactive = fmt.Errorf("dealer inactive")
	errDealerForbidden = fmt.Errorf("dealer belongs to another organization")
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
		err := db.QueryRow(`SELECT code, serial, gtin, COALESCE(sku_code,''), batch_id, batch_no, product_name, brand, status, scan_count,
			COALESCE(first_scan_at,''), COALESCE(first_scan_region,''), COALESCE(last_scan_at,''), COALESCE(last_scan_region,''),
			distinct_regions_json, distinct_devices_json, risk_flagged, created_at,
			COALESCE(activated_at,''), COALESCE(revoked_at,''), COALESCE(revoke_reason,''), COALESCE(parent_box_code,''),
			COALESCE(outbound_date,''), COALESCE(dealer_id,''), COALESCE(dealer_name,''), COALESCE(authorized_region,''),
			COALESCE(warranty_start,''), COALESCE(warranty_end,''), COALESCE(warranty_status,'pending'), COALESCE(warranty_months,0), COALESCE(policy_id,'')
			FROM serial_codes WHERE code=?`, code).
			Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.SkuCode, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status, &rec.ScanCount,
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
	gs1Link := buildProductLink(cfg.IssuerURL, rec.GTIN, rec.SkuCode, rec.Serial)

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

// POST /api/codes/batch-epcis — append one EPCIS traceability event to multiple selected codes or an entire batch.
func (s *Server) handleBatchEpcis(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Codes       []string `json:"codes"`
		BatchNo     string   `json:"batchNo"`
		EventType   string   `json:"eventType"`
		BizStep     string   `json:"bizStep"`
		Disposition string   `json:"disposition"`
		ReadPoint   string   `json:"readPoint"`
		BizLocation string   `json:"bizLocation"`
		Note        string   `json:"note"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	eventType := req.EventType
	if eventType != "AggregationEvent" && eventType != "TransactionEvent" {
		eventType = "ObjectEvent"
	}
	bizStep := strings.TrimSpace(req.BizStep)
	if bizStep == "" {
		bizStep = "shipping"
	}
	disposition := strings.TrimSpace(req.Disposition)
	if disposition == "" {
		disposition = "in_transit"
	}
	readPoint := strings.TrimSpace(req.ReadPoint)
	if readPoint == "" {
		readPoint = "urn:epc:id:sgln:0697123.node.1"
	}
	location := strings.TrimSpace(req.BizLocation)
	if location == "" {
		location = "Regional Distribution Hub"
	}
	note := strings.TrimSpace(req.Note)
	batchNo := strings.TrimSpace(req.BatchNo)

	type targetRow struct{ code, gtin, batchNo string }
	targets := []targetRow{}
	err := s.withStore(func(db *sql.DB) error {
		if len(req.Codes) > 0 {
			for _, raw := range req.Codes {
				c := strings.TrimSpace(raw)
				if c == "" {
					continue
				}
				var gtin, bn string
				if err := db.QueryRow(`SELECT COALESCE(gtin,''), batch_no FROM serial_codes WHERE code = ?`, c).Scan(&gtin, &bn); err == nil {
					targets = append(targets, targetRow{code: c, gtin: normalizeOptionalGTIN(gtin), batchNo: bn})
				}
			}
			return nil
		}
		if batchNo != "" {
			rows, err := db.Query(`SELECT code, COALESCE(gtin,''), batch_no FROM serial_codes WHERE batch_no = ?`, batchNo)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var t targetRow
				if err := rows.Scan(&t.code, &t.gtin, &t.batchNo); err == nil {
					t.gtin = normalizeOptionalGTIN(t.gtin)
					targets = append(targets, t)
				}
			}
			return rows.Err()
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to query target codes"})
		return
	}
	if len(targets) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Select at least one code or specify a valid batchNo"})
		return
	}

	now := nowISO()
	err = s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, t := range targets {
			if _, err := tx.ExecContext(r.Context(),
				`INSERT INTO epcis_events (id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, note) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
				newID("epc"), eventType, t.code, t.gtin, t.batchNo, bizStep, disposition, readPoint, location, u.Username, now, note); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to append batch EPCIS events"})
		return
	}
	targetDesc := fmt.Sprintf("%d codes", len(targets))
	if batchNo != "" {
		targetDesc = fmt.Sprintf("batch:%s (%d)", batchNo, len(targets))
	}
	s.writeAudit(r, u, "epcis.batch_append", targetDesc, "success",
		fmt.Sprintf("Batch appended EPCIS %s/%s at %s for %d codes", bizStep, disposition, location, len(targets)))
	writeJSON(w, http.StatusCreated, map[string]any{"appended": len(targets)})
}

// POST /api/import/epcis — bulk CSV import of OpenEPCIS 2.0 events (by code or batch_no).
func (s *Server) handleImportEpcis(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		CSVText string `json:"csvText"`
	}
	if decodeJSON(r, &req) != nil || strings.TrimSpace(req.CSVText) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "csvText is required"})
		return
	}
	cleanCSV := strings.TrimPrefix(strings.ReplaceAll(req.CSVText, "\r\n", "\n"), "\uFEFF")
	reader := csv.NewReader(strings.NewReader(cleanCSV))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid CSV: " + err.Error()})
		return
	}
	if len(records) < 2 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "CSV must include a header row and at least one data row"})
		return
	}
	headerIdx := map[string]int{}
	for idx, h := range records[0] {
		headerIdx[strings.ToLower(strings.TrimSpace(h))] = idx
	}
	_, hasCode := headerIdx["code"]
	_, hasBatch := headerIdx["batch_no"]
	if !hasCode && !hasBatch {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Missing required CSV column: code or batch_no"})
		return
	}
	cell := func(row []string, key string) string {
		if i, ok := headerIdx[key]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}

	now := nowISO()
	appended := 0
	skipped := []string{}
	err = s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for i, row := range records[1:] {
			line := i + 2
			code := cell(row, "code")
			batchNo := cell(row, "batch_no")
			if code == "" && batchNo == "" {
				skipped = append(skipped, fmt.Sprintf("Row %d: code or batch_no is required", line))
				continue
			}
			eventType := cell(row, "event_type")
			if eventType != "AggregationEvent" && eventType != "TransactionEvent" {
				eventType = "ObjectEvent"
			}
			bizStep := cell(row, "biz_step")
			if bizStep == "" {
				bizStep = "shipping"
			}
			disposition := cell(row, "disposition")
			if disposition == "" {
				disposition = "in_transit"
			}
			readPoint := cell(row, "read_point")
			if readPoint == "" {
				readPoint = "urn:epc:id:sgln:0697123.node.1"
			}
			bizLocation := cell(row, "biz_location")
			if bizLocation == "" {
				bizLocation = "Regional Distribution Hub"
			}
			note := cell(row, "note")

			type targetRow struct{ code, gtin, batchNo string }
			targets := []targetRow{}
			if code != "" {
				var gtin, bn string
				if err := tx.QueryRowContext(r.Context(), `SELECT COALESCE(gtin,''), batch_no FROM serial_codes WHERE code = ?`, code).Scan(&gtin, &bn); err != nil {
					skipped = append(skipped, fmt.Sprintf("Row %d: code %q not found", line, code))
					continue
				}
				targets = append(targets, targetRow{code: code, gtin: normalizeOptionalGTIN(gtin), batchNo: bn})
			} else {
				rows, err := tx.QueryContext(r.Context(), `SELECT code, COALESCE(gtin,''), batch_no FROM serial_codes WHERE batch_no = ?`, batchNo)
				if err != nil {
					return err
				}
				for rows.Next() {
					var t targetRow
					if err := rows.Scan(&t.code, &t.gtin, &t.batchNo); err == nil {
						t.gtin = normalizeOptionalGTIN(t.gtin)
						targets = append(targets, t)
					}
				}
				_ = rows.Close()
				if len(targets) == 0 {
					skipped = append(skipped, fmt.Sprintf("Row %d: batch %q not found", line, batchNo))
					continue
				}
			}
			for _, t := range targets {
				if _, err := tx.ExecContext(r.Context(),
					`INSERT INTO epcis_events (id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, note) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
					newID("epc"), eventType, t.code, t.gtin, t.batchNo, bizStep, disposition, readPoint, bizLocation, u.Username, now, note); err != nil {
					return err
				}
				appended++
			}
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to import EPCIS events: " + err.Error()})
		return
	}
	if appended > 0 {
		s.writeAudit(r, u, "epcis.import", fmt.Sprintf("%d events", appended), "success",
			fmt.Sprintf("Imported %d EPCIS events via CSV (%d skipped)", appended, len(skipped)))
	}
	writeJSON(w, http.StatusCreated, map[string]any{"appended": appended, "skipped": skipped})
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
		rrows, err := db.Query(`SELECT code, serial, gtin, COALESCE(sku_code,''), batch_id, batch_no, product_name, brand, status, scan_count,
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
			if err := rrows.Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.SkuCode, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status, &rec.ScanCount,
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
	cfg := s.cfgMgr.Get()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="sn-codes-export.csv"`)
	_, _ = w.Write([]byte("\uFEFF"))
	cw := csv.NewWriter(w)
	defer cw.Flush()
	_ = cw.Write([]string{"code", "verify_url", "gtin", "batch_no", "product_name", "brand", "status", "scan_count", "first_scan_at", "first_scan_region", "distinct_regions", "distinct_devices", "risk_flagged", "created_at", "outbound_date", "dealer_id", "dealer_name", "authorized_region", "warranty_start", "warranty_end", "warranty_months", "warranty_status", "policy_id"})
	for _, c := range rows {
		cleanGtin := normalizeOptionalGTIN(c.GTIN)
		verifyURL := buildProductLink(cfg.IssuerURL, cleanGtin, c.SkuCode, c.Code)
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
		_ = cw.Write([]string{c.Code, verifyURL, cleanGtin, c.BatchNo, c.ProductName, c.Brand, c.Status,
			strconv.Itoa(c.ScanCount), firstAt, firstRegion, strings.Join(c.DistinctRegions, "|"),
			strconv.Itoa(len(c.DistinctDevices)), strconv.FormatBool(c.RiskFlagged), c.CreatedAt,
			outbound, dealerID, dealerName, region, wStart, wEnd, strconv.Itoa(c.WarrantyMonths), c.WarrantyStatus, policyID})
	}
}

// ---------- Import templates ----------

var importTemplates = map[string]struct{ Filename, Content string }{
	"batches": {
		"sn_batch_import_template.csv",
		"sku_id,gtin,sku,product_name,brand,batch_no,origin,mfg_date,exp_date,warranty_months,quantity,auto_activate\n" +
			"<SKU_ID>,,,,B202612-01,Hangzhou CN,2026-11-20,2031-11-20,36,50,true\n" +
			",06971234567908,SN-MED-02,Precision Glucose Sensor Pack,NovaMed Bio,B202612-02,Suzhou CN,2026-11-28,2028-11-28,12,30,false",
	},
	"codes_activate": {
		"sn_code_status_template.csv",
		"code,action,parent_box_code,reason\n" +
			"SN-XXXX-XXXX-XXXX-CC,activate,BOX-202612-001,Warehouse outbound scan\n" +
			"SN-YYYY-YYYY-YYYY-DD,revoke,,Damaged packaging recall",
	},
	// Outbound sheet: one row ships a whole batch (leave code empty) or a single
	// code. dealer_id and policy_id reference master data, never free text.
	"codes_outbound": {
		"sn_outbound_template.csv",
		"batch_no,code,dealer_id,policy_id,outbound_date\n" +
			"B202612-01,,dlr-1a2b3c,wrp-12m-v1,2026-12-08\n" +
			"B202612-02,SN-XXXX-XXXX-XXXX-CC,dlr-1a2b3c,wrp-12m-v1,2026-12-08",
	},
	"code_aliases": {
		"sn_legacy_alias_template.csv",
		"alias_code,official_code\n" +
			"LEGACY-000001,SN-XXXX-XXXX-XXXX-CC\n" +
			"LEGACY-000002,SN-YYYY-YYYY-YYYY-DD",
	},
	"epcis_events": {
		"sn_epcis_events_template.csv",
		"code,batch_no,event_type,biz_step,disposition,read_point,biz_location,note\n" +
			"SN-XXXX-XXXX-XXXX-CC,,ObjectEvent,shipping,in_transit,urn:epc:id:sgln:0697123.00001.0,Shanghai Logistics Hub,Dispatched to regional distributor\n" +
			",B202612-01,ObjectEvent,receiving,sellable_accessible,urn:epc:id:sgln:0697123.00002.0,East China Warehouse,Batch received at warehouse",
	},
	"skus": {
		"sn_sku_import_template.csv",
		"sku_code,product_name,brand,gtin,spec,category,note\n" +
			"SN-IOT-001,Industrial Gateway Pro,Wimotek,06971234567908,4G / IP67 / Aluminum,Industrial IoT,Factory standard version\n" +
			"SN-CRAFT-002,Reserve Tea Gift Box,Kestrel Tea,,250g Ceramic Tin,Beverage,No GTIN internal identity",
	},
}

func (s *Server) handleImportTemplate(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	// The outbound sheet also ships as a real Excel workbook: operators fill
	// it in Excel/WPS and can upload the saved file directly.
	if r.PathValue("type") == "codes_outbound_xlsx" {
		data, err := buildOutboundXlsxTemplate()
		if err != nil {
			log.Printf("[sn] failed to build xlsx template: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to build xlsx template"})
			return
		}
		w.Header().Set("Content-Type", xlsxMime)
		w.Header().Set("Content-Disposition", `attachment; filename="sn_outbound_template.xlsx"`)
		_, _ = w.Write(data)
		return
	}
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
	SkuID                                                            string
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
	availableSchemes := cfg.AvailableCodeSchemesFor(u.OrgID, u.UserID, u.isPlatformSuper())
	if len(availableSchemes) == 0 {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":   "code_scheme_not_configured",
			"message": "No code format is available to your account. Ask an administrator to create one in Code Schemes.",
		})
		return
	}
	scheme := sncrypto.Scheme{Prefix: availableSchemes[0].Prefix, TotalLength: availableSchemes[0].TotalLength}
	now := nowISO()
	totalGenerated := 0
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, row := range rows {
			resolved, errMsg := resolveImportSku(tx, row, u.Username, now)
			if errMsg != "" {
				parseErrors = append(parseErrors, errMsg)
				continue
			}
			row = resolved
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
					`INSERT INTO serial_codes (code, serial, gtin, sku_code, batch_id, batch_no, product_name, brand, status, scan_count, distinct_regions_json, distinct_devices_json, risk_flagged, created_at, activated_at, warranty_status, warranty_months, scheme_id) VALUES (?,?,?,?,?,?,?,?,?,0,'[]','[]',0,?,?,'pending',?,?)`,
					code, serial, row.GTIN, row.SKU, batchID, row.BatchNo, row.ProductName, row.Brand, status, now, activatedAt, row.WarrantyMonths, availableSchemes[0].ID)
				if err != nil {
					return err
				}
				totalGenerated++
			}
			_, err = tx.ExecContext(r.Context(),
				`INSERT INTO batches (id, gtin, sku, sku_id, product_name, brand, batch_no, origin, mfg_date, exp_date, warranty_months, created_at, created_by) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				batchID, row.GTIN, row.SKU, row.SkuID, row.ProductName, row.Brand, row.BatchNo, row.Origin, row.MfgDate, row.ExpDate, row.WarrantyMonths, now, u.Username)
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

// resolveImportSku binds an import row to one active SKU version. A supplied
// sku_id must exist; otherwise the legacy sku code is matched, and a fresh
// version-1 SKU is created from the row's product snapshot. The row's product
// fields are then overwritten with the SKU's authoritative values so every
// imported batch and its codes share one master identity.
func resolveImportSku(tx *sql.Tx, row importRow, actor, now string) (importRow, string) {
	var sku SKU
	byID := strings.TrimSpace(row.SkuID)
	byCode := normalizeSkuCode(row.SKU)
	var err error
	if byID != "" {
		err = tx.QueryRow(`SELECT id, sku_code, gtin, product_name, brand, status FROM skus WHERE id = ?`, byID).
			Scan(&sku.ID, &sku.SkuCode, &sku.GTIN, &sku.ProductName, &sku.Brand, &sku.Status)
		if err == sql.ErrNoRows {
			return row, fmt.Sprintf("Batch %s: sku_id %s not found", row.BatchNo, byID)
		}
	} else if byCode != "" {
		err = tx.QueryRow(`SELECT id, sku_code, gtin, product_name, brand, status FROM skus WHERE sku_code = ? ORDER BY version DESC LIMIT 1`, byCode).
			Scan(&sku.ID, &sku.SkuCode, &sku.GTIN, &sku.ProductName, &sku.Brand, &sku.Status)
		if err == sql.ErrNoRows {
			rawGTIN := digitsOnly(row.GTIN)
			switch {
			case rawGTIN == "":
				// Internal-identity product: no GS1 code, keep it empty.
			case len(rawGTIN) >= 8 && len(rawGTIN) <= 14:
				rawGTIN = padLeft(rawGTIN, 14, '0')
			default:
				return row, fmt.Sprintf("Batch %s: GTIN must be 8 to 14 digits (or empty for internal-identity products)", row.BatchNo)
			}
			name := row.ProductName
			if name == "" {
				name = byCode
			}
			brand := row.Brand
			if brand == "" {
				brand = "SN Verified"
			}
			sku = SKU{
				ID: newID("sku"), SkuCode: byCode, GTIN: rawGTIN, ProductName: name, Brand: brand,
				Version: 1, Status: "active", CreatedAt: now, CreatedBy: actor,
			}
			_, err = tx.Exec(`INSERT INTO skus (id, sku_code, gtin, product_name, brand, spec, category, version, status, note, created_at, created_by, updated_at)
				VALUES (?,?,?,?,?,'','',1,'active','Auto-created from CSV batch import',?,?,?)`,
				sku.ID, sku.SkuCode, sku.GTIN, sku.ProductName, sku.Brand, now, actor, now)
		}
	} else {
		return row, fmt.Sprintf("Batch %s: sku_id or sku column is required", row.BatchNo)
	}
	if err != nil {
		return row, fmt.Sprintf("Batch %s: failed to resolve SKU: %v", row.BatchNo, err)
	}
	if sku.Status != "active" {
		return row, fmt.Sprintf("Batch %s: SKU %s is %s (an active version is required)", row.BatchNo, sku.SkuCode, sku.Status)
	}
	row.SkuID, row.SKU = sku.ID, sku.SkuCode
	row.GTIN, row.ProductName, row.Brand = sku.GTIN, sku.ProductName, sku.Brand
	return row, ""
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
	for _, req := range []string{"batch_no", "quantity"} {
		if _, ok := headers[req]; !ok {
			return nil, []string{"Missing required CSV column: " + req}
		}
	}
	// Every row must resolve to one SKU master row: either by id (preferred)
	// or by the legacy sku code, which is matched or auto-created on import.
	if _, hasID := headers["sku_id"]; !hasID {
		if _, hasCode := headers["sku"]; !hasCode {
			return nil, []string{"Missing required CSV column: sku_id (or legacy sku)"}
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
		skuID := get(cols, "sku_id")
		skuCode := get(cols, "sku")
		qty, _ := strconv.Atoi(get(cols, "quantity"))
		lineNo := i + 2
		if len(gtin) < 8 || len(gtin) > 14 {
			// GTIN is optional when a SKU supplies it during resolution.
			if skuID == "" && skuCode == "" {
				errors = append(errors, fmt.Sprintf("Row %d: Invalid GTIN and no sku_id / sku", lineNo))
				continue
			}
			gtin = ""
		}
		productName := get(cols, "product_name")
		batchNo := get(cols, "batch_no")
		if batchNo == "" {
			errors = append(errors, fmt.Sprintf("Row %d: Missing batch_no", lineNo))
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
			SkuID: skuID, GTIN: padLeft(gtin, 14, '0'), SKU: skuCode, ProductName: productName,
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
