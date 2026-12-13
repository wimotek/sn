package api

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// ---------- SKU-level product master data ----------

// SKU statuses mirror the dealer/policy governance model. A suspended or
// retired SKU can no longer be selected for a new batch, but every historical
// batch keeps its own product snapshot and stays fully verifiable.
var mdSkuStatuses = map[string]bool{"active": true, "suspended": true, "retired": true}

func normalizeSkuCode(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

// validSkuCode keeps the identifier safe to embed in CSV cells, GS1 links and
// log lines: uppercase alphanumerics plus - _ . only.
func validSkuCode(code string) bool {
	if code == "" || len(code) > 64 {
		return false
	}
	for _, c := range code {
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

// skuRefCounts returns the blast radius of retiring a SKU version. Codes are
// counted through their batch, because serial_codes carries the batch id rather
// than a redundant sku_id column.
func skuRefCounts(db *sql.DB, id string) (int, int) {
	var batches, codes int
	_ = db.QueryRow(`SELECT COUNT(*) FROM batches WHERE sku_id = ?`, id).Scan(&batches)
	_ = db.QueryRow(`SELECT COUNT(*) FROM serial_codes sc JOIN batches b ON sc.batch_id = b.id WHERE b.sku_id = ?`, id).Scan(&codes)
	return batches, codes
}

func (s *Server) handleListSkus(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	skus := []SKU{}
	err := s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT k.id, k.sku_code, k.gtin, k.product_name, k.brand, k.spec, k.category,
			k.version, k.status, k.note, k.created_at, k.created_by,
			(SELECT COUNT(*) FROM batches b WHERE b.sku_id = k.id),
			(SELECT COUNT(*) FROM serial_codes sc JOIN batches b2 ON sc.batch_id = b2.id WHERE b2.sku_id = k.id)
			FROM skus k ORDER BY k.sku_code, k.version`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k SKU
			if err := rows.Scan(&k.ID, &k.SkuCode, &k.GTIN, &k.ProductName, &k.Brand, &k.Spec, &k.Category,
				&k.Version, &k.Status, &k.Note, &k.CreatedAt, &k.CreatedBy, &k.BatchRefs, &k.CodeRefs); err == nil {
				skus = append(skus, k)
			}
		}
		return rows.Err()
	})
	if err != nil {
		log.Printf("[sn] failed to load skus: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load SKUs"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skus": skus})
}

// handleCreateSku appends a new version of a sku_code. Key identity fields are
// never edited in place: when they change, the previously active version is
// auto-retired (a normal catalog upgrade, not a blocked retirement) so exactly
// one active version is offered in the batch form at any time.
func (s *Server) handleCreateSku(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		SkuCode     string `json:"skuCode"`
		GTIN        string `json:"gtin"`
		ProductName string `json:"productName"`
		Brand       string `json:"brand"`
		Spec        string `json:"spec"`
		Category    string `json:"category"`
		Note        string `json:"note"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	code := normalizeSkuCode(req.SkuCode)
	if !validSkuCode(code) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "SKU code is required (1-64 chars, A-Z 0-9 - _ . only)"})
		return
	}
	rawGTIN := digitsOnly(req.GTIN)
	// GTIN is optional: products without a GS1-registered code (house brand,
	// handmade, not yet in the GS1 system) fall back to the internal-identity
	// channel — verification and the QR link then use the platform's own
	// /p/{sku}/{serial} resolver instead of a GS1 Digital Link.
	if rawGTIN != "" && (len(rawGTIN) < 8 || len(rawGTIN) > 14) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "GTIN must be 8 to 14 digits (or empty for internal-identity products)"})
		return
	}
	name := strings.TrimSpace(req.ProductName)
	if name == "" || len([]rune(name)) > 255 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Product name is required (max 255 characters)"})
		return
	}
	brand := strings.TrimSpace(req.Brand)
	if brand == "" {
		brand = "SN Verified"
	}
	if len([]rune(brand)) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Brand is too long (max 128 characters)"})
		return
	}
	spec, category, note := strings.TrimSpace(req.Spec), strings.TrimSpace(req.Category), strings.TrimSpace(req.Note)
	if len([]rune(spec)) > 255 || len([]rune(category)) > 128 || len([]rune(note)) > 512 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Spec / category / note exceeds its maximum length"})
		return
	}

	now := nowISO()
	sku := SKU{
		ID: newID("sku"), SkuCode: code, GTIN: padLeft(rawGTIN, 14, '0'),
		ProductName: name, Brand: brand, Spec: spec, Category: category, Note: note,
		Version: 1, Status: "active", CreatedAt: now, CreatedBy: u.Username,
	}
	unchanged := false
	var superseded SKU
	supersededExists := false
	err := s.withStore(func(db *sql.DB) error {
		var maxVersion int
		if err := db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM skus WHERE sku_code = ?`, code).Scan(&maxVersion); err != nil {
			return err
		}
		sku.Version = maxVersion + 1

		var existing SKU
		e := db.QueryRow(`SELECT id, sku_code, gtin, product_name, brand, version, status FROM skus
			WHERE sku_code = ? AND status = 'active' ORDER BY version DESC LIMIT 1`, code).
			Scan(&existing.ID, &existing.SkuCode, &existing.GTIN, &existing.ProductName, &existing.Brand, &existing.Version, &existing.Status)
		if e == nil {
			// Nothing material changed: refuse a pointless new version.
			if existing.GTIN == sku.GTIN && existing.ProductName == sku.ProductName && existing.Brand == sku.Brand {
				unchanged = true
				return nil
			}
			if _, err := db.ExecContext(r.Context(),
				`UPDATE skus SET status = 'retired', updated_at = ? WHERE id = ?`, now, existing.ID); err != nil {
				return err
			}
			superseded, supersededExists = existing, true
		} else if e != sql.ErrNoRows {
			return e
		}

		_, err := db.ExecContext(r.Context(),
			`INSERT INTO skus (id, sku_code, gtin, product_name, brand, spec, category, version, status, note, created_at, created_by, updated_at)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			sku.ID, sku.SkuCode, sku.GTIN, sku.ProductName, sku.Brand, sku.Spec, sku.Category,
			sku.Version, sku.Status, sku.Note, sku.CreatedAt, sku.CreatedBy, now)
		return err
	})
	if err != nil {
		log.Printf("[sn] failed to create sku: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create SKU"})
		return
	}
	if unchanged {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "An active version with the same GTIN, product name and brand already exists; edit spec/category/note via PATCH instead",
			"code":  "sku_unchanged",
		})
		return
	}

	s.writeAudit(r, u, "skus.create", sku.ID, "success",
		fmt.Sprintf("%s v%d / %s / GTIN %s", sku.SkuCode, sku.Version, sku.ProductName, sku.GTIN))
	s.recordMasterChange(r, u, masterChange(masterEntitySku, sku.ID, sku.SkuCode, sku.Version, "create",
		FieldChange{Field: "skuCode", To: sku.SkuCode},
		FieldChange{Field: "gtin", To: sku.GTIN},
		FieldChange{Field: "productName", To: sku.ProductName},
		FieldChange{Field: "brand", To: sku.Brand},
		FieldChange{Field: "version", To: strconv.Itoa(sku.Version)},
		FieldChange{Field: "status", To: sku.Status},
	))
	if supersededExists {
		s.recordMasterChange(r, u, masterChange(masterEntitySku, superseded.ID, superseded.SkuCode, superseded.Version, "retire",
			FieldChange{Field: "status", From: "active", To: "retired"},
		).withNote(fmt.Sprintf("superseded by %s v%d", sku.SkuCode, sku.Version)))
	}
	writeJSON(w, http.StatusCreated, map[string]any{"sku": sku})
}

// handleUpdateSku edits only the free-text descriptors and the lifecycle
// status. Retiring a SKU that still owns batches or codes is blocked unless
// force=true, mirroring the warranty-policy retirement guard.
func (s *Server) handleUpdateSku(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		Status      *string `json:"status"`
		Spec        *string `json:"spec"`
		Category    *string `json:"category"`
		Note        *string `json:"note"`
		Force       *bool   `json:"force"`
		SkuCode     *string `json:"skuCode"`
		GTIN        *string `json:"gtin"`
		ProductName *string `json:"productName"`
		Brand       *string `json:"brand"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if req.SkuCode != nil || req.GTIN != nil || req.ProductName != nil || req.Brand != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "skuCode, gtin, productName and brand are immutable; create a new SKU version instead",
			"code":  "sku_key_immutable",
		})
		return
	}
	targetStatus := ""
	if req.Status != nil {
		targetStatus = strings.ToLower(strings.TrimSpace(*req.Status))
		if !mdSkuStatuses[targetStatus] {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid SKU status"})
			return
		}
	}
	spec := ""
	if req.Spec != nil {
		spec = strings.TrimSpace(*req.Spec)
		if len([]rune(spec)) > 255 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Spec is too long (max 255 characters)"})
			return
		}
	}
	category := ""
	if req.Category != nil {
		category = strings.TrimSpace(*req.Category)
		if len([]rune(category)) > 128 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Category is too long (max 128 characters)"})
			return
		}
	}
	note := ""
	if req.Note != nil {
		note = strings.TrimSpace(*req.Note)
		if len([]rune(note)) > 512 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Note is too long (max 512 characters)"})
			return
		}
	}
	if req.Status == nil && req.Spec == nil && req.Category == nil && req.Note == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "No fields to update"})
		return
	}

	force := req.Force != nil && *req.Force
	var sku SKU
	var statusBefore, oldSpec, oldCategory, oldNote string
	var impact struct{ batchRefs, codeRefs int }
	samples := []string{}
	notFound, blocked := false, false
	now := nowISO()
	err := s.withStore(func(db *sql.DB) error {
		e := db.QueryRow(`SELECT id, sku_code, gtin, product_name, brand, spec, category, version, status, note, created_at, created_by
			FROM skus WHERE id = ?`, id).
			Scan(&sku.ID, &sku.SkuCode, &sku.GTIN, &sku.ProductName, &sku.Brand, &sku.Spec, &sku.Category,
				&sku.Version, &sku.Status, &sku.Note, &sku.CreatedAt, &sku.CreatedBy)
		if e == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if e != nil {
			return e
		}
		statusBefore, oldSpec, oldCategory, oldNote = sku.Status, sku.Spec, sku.Category, sku.Note

		newSpec, newCategory, newNote := sku.Spec, sku.Category, sku.Note
		if req.Spec != nil {
			newSpec = spec
		}
		if req.Category != nil {
			newCategory = category
		}
		if req.Note != nil {
			newNote = note
		}
		newStatus := sku.Status
		if req.Status != nil {
			newStatus = targetStatus
			if newStatus == "retired" && sku.Status != "retired" {
				impact.batchRefs, impact.codeRefs = skuRefCounts(db, id)
				if (impact.batchRefs > 0 || impact.codeRefs > 0) && !force {
					if rows, qerr := db.Query(`SELECT batch_no FROM batches WHERE sku_id = ? ORDER BY created_at DESC LIMIT 5`, id); qerr == nil {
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
		}

		_, err := db.ExecContext(r.Context(),
			`UPDATE skus SET spec = ?, category = ?, note = ?, status = ?, updated_at = ? WHERE id = ?`,
			newSpec, newCategory, newNote, newStatus, now, id)
		if err != nil {
			return err
		}
		sku.Spec, sku.Category, sku.Note, sku.Status = newSpec, newCategory, newNote, newStatus
		return nil
	})
	if err != nil {
		log.Printf("[sn] failed to update sku %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update SKU"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "SKU not found"})
		return
	}
	if blocked {
		noteText := fmt.Sprintf("Retire blocked: %d batches / %d codes still reference %s v%d",
			impact.batchRefs, impact.codeRefs, sku.SkuCode, sku.Version)
		s.writeAudit(r, u, "skus.update", id, "blocked", noteText)
		s.recordMasterChange(r, u, masterChange(masterEntitySku, id, sku.SkuCode, sku.Version, "retire_blocked",
			FieldChange{Field: "status", From: statusBefore, To: "retired"},
		).withNote(noteText))
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":         "SKU is still referenced by batches or codes; rebind them to a new version before retiring",
			"code":          "sku_in_use",
			"batchRefs":     impact.batchRefs,
			"codeRefs":      impact.codeRefs,
			"sampleBatches": samples,
		})
		return
	}

	sku.BatchRefs, sku.CodeRefs = 0, 0
	_ = s.withStore(func(db *sql.DB) error {
		sku.BatchRefs, sku.CodeRefs = skuRefCounts(db, id)
		return nil
	})
	action := "update"
	if req.Status != nil && statusBefore != sku.Status {
		switch sku.Status {
		case "retired":
			action = "retire"
		case "suspended":
			action = "suspend"
		default:
			action = "reactivate"
		}
	}
	change := masterChange(masterEntitySku, id, sku.SkuCode, sku.Version, action,
		FieldChange{Field: "spec", From: oldSpec, To: sku.Spec},
		FieldChange{Field: "category", From: oldCategory, To: sku.Category},
		FieldChange{Field: "note", From: oldNote, To: sku.Note},
		FieldChange{Field: "status", From: statusBefore, To: sku.Status},
	)
	if force && (impact.batchRefs > 0 || impact.codeRefs > 0) {
		change = change.withNote(fmt.Sprintf("forced while %d batches / %d codes still referenced", impact.batchRefs, impact.codeRefs))
	}
	s.writeAudit(r, u, "skus.update", id, "success",
		fmt.Sprintf("%s v%d -> %s", sku.SkuCode, sku.Version, sku.Status))
	s.recordMasterChange(r, u, change)
	writeJSON(w, http.StatusOK, map[string]any{"sku": sku})
}

// handleDeleteSku removes an unused SKU version. Any SKU referenced by at
// least one batch or serial code cannot be deleted (retire it instead).
func (s *Server) handleDeleteSku(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var sku SKU
	notFound := false
	var batchRefs, codeRefs int
	err := s.withStore(func(db *sql.DB) error {
		e := db.QueryRow(`SELECT id, sku_code, gtin, product_name, brand, version, status FROM skus WHERE id = ?`, id).
			Scan(&sku.ID, &sku.SkuCode, &sku.GTIN, &sku.ProductName, &sku.Brand, &sku.Version, &sku.Status)
		if e == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if e != nil {
			return e
		}
		batchRefs, codeRefs = skuRefCounts(db, id)
		if batchRefs > 0 || codeRefs > 0 {
			return nil
		}
		_, e = db.ExecContext(r.Context(), `DELETE FROM skus WHERE id = ?`, id)
		return e
	})
	if err != nil {
		log.Printf("[sn] failed to delete sku %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete SKU"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "SKU not found"})
		return
	}
	if batchRefs > 0 || codeRefs > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "SKU is referenced by batches or codes and cannot be deleted; retire it instead",
			"code":      "sku_in_use",
			"batchRefs": batchRefs,
			"codeRefs":  codeRefs,
		})
		return
	}
	s.writeAudit(r, u, "skus.delete", id, "success", fmt.Sprintf("Deleted unused SKU %s v%d (%s)", sku.SkuCode, sku.Version, sku.ProductName))
	s.recordMasterChange(r, u, masterChange(masterEntitySku, id, sku.SkuCode, sku.Version, "delete",
		FieldChange{Field: "skuCode", From: sku.SkuCode},
		FieldChange{Field: "productName", From: sku.ProductName},
		FieldChange{Field: "status", From: sku.Status},
	))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
