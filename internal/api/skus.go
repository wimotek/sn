package api

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// ---------- SKU-level product master data ----------

// SKU statuses mirror the dealer/policy governance model. A suspended or
// retired SKU can no longer be selected for a new batch, but every historical
// batch keeps its own product snapshot and stays fully verifiable.
var mdSkuStatuses = map[string]bool{"active": true, "suspended": true, "retired": true}

type skuCatalogFacets struct {
	Brands       []string       `json:"brands"`
	Categories   []string       `json:"categories"`
	StatusCounts map[string]int `json:"statusCounts"`
}

type skuCatalogResult struct {
	Items      []SKU
	Total      int
	Page       int
	PageSize   int
	TotalPages int
	Facets     skuCatalogFacets
}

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

// loadEnrichedSkus loads all SKUs and aggregates batch/code reference counts in
// O(S + B + C) using grouped queries instead of per-row correlated subqueries.
func loadEnrichedSkus(db *sql.DB) ([]SKU, error) {
	batchRefs := map[string]int{}
	if bRows, err := db.Query(`SELECT sku_id, COUNT(*) FROM batches WHERE sku_id IS NOT NULL AND sku_id != '' GROUP BY sku_id`); err == nil {
		for bRows.Next() {
			var sid string
			var cnt int
			if bRows.Scan(&sid, &cnt) == nil {
				batchRefs[sid] = cnt
			}
		}
		_ = bRows.Close()
	}

	codeRefs := map[string]int{}
	if cRows, err := db.Query(`SELECT b.sku_id, COUNT(*) FROM serial_codes sc JOIN batches b ON sc.batch_id = b.id WHERE b.sku_id IS NOT NULL AND b.sku_id != '' GROUP BY b.sku_id`); err == nil {
		for cRows.Next() {
			var sid string
			var cnt int
			if cRows.Scan(&sid, &cnt) == nil {
				codeRefs[sid] = cnt
			}
		}
		_ = cRows.Close()
	}

	rows, err := db.Query(`SELECT id, sku_code, gtin, product_name, brand, spec, category,
		version, status, note, created_at, created_by FROM skus`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	skus := make([]SKU, 0, 64)
	for rows.Next() {
		var k SKU
		if err := rows.Scan(&k.ID, &k.SkuCode, &k.GTIN, &k.ProductName, &k.Brand, &k.Spec, &k.Category,
			&k.Version, &k.Status, &k.Note, &k.CreatedAt, &k.CreatedBy); err == nil {
			k.BatchRefs = batchRefs[k.ID]
			k.CodeRefs = codeRefs[k.ID]
			skus = append(skus, k)
		}
	}
	return skus, rows.Err()
}

func skuMatchScore(k SKU, qLower string) int {
	if qLower == "" {
		return 0
	}
	code := strings.ToLower(k.SkuCode)
	gtin := strings.ToLower(k.GTIN)
	name := strings.ToLower(k.ProductName)
	brand := strings.ToLower(k.Brand)
	if code == qLower || (gtin != "" && gtin == qLower) {
		return 100
	}
	if strings.HasPrefix(code, qLower) || (gtin != "" && strings.HasPrefix(gtin, qLower)) {
		return 80
	}
	if strings.HasPrefix(name, qLower) {
		return 60
	}
	if strings.Contains(code, qLower) || strings.Contains(name, qLower) {
		return 40
	}
	if strings.Contains(brand, qLower) {
		return 20
	}
	return 10
}

func querySkuCatalogGo(all []SKU, q, status, brand, category, sortBy, sortDir string, page, pageSize int) skuCatalogResult {
	statusCounts := map[string]int{
		"all":       len(all),
		"active":    0,
		"suspended": 0,
		"retired":   0,
	}
	brandSet := map[string]bool{}
	categorySet := map[string]bool{}
	for _, k := range all {
		statusCounts[k.Status]++
		if b := strings.TrimSpace(k.Brand); b != "" {
			brandSet[b] = true
		}
		if c := strings.TrimSpace(k.Category); c != "" {
			categorySet[c] = true
		}
	}

	brands := make([]string, 0, len(brandSet))
	for v := range brandSet {
		brands = append(brands, v)
	}
	sort.Slice(brands, func(i, j int) bool {
		return strings.ToLower(brands[i]) < strings.ToLower(brands[j])
	})

	categories := make([]string, 0, len(categorySet))
	for v := range categorySet {
		categories = append(categories, v)
	}
	sort.Slice(categories, func(i, j int) bool {
		return strings.ToLower(categories[i]) < strings.ToLower(categories[j])
	})

	qTrim := strings.TrimSpace(q)
	qLower := strings.ToLower(qTrim)
	tokens := strings.Fields(qLower)
	statusFilter := strings.ToLower(strings.TrimSpace(status))
	brandFilter := strings.TrimSpace(brand)
	categoryFilter := strings.TrimSpace(category)

	filtered := make([]SKU, 0, len(all))
	for _, k := range all {
		if statusFilter != "" && statusFilter != "all" && k.Status != statusFilter {
			continue
		}
		if brandFilter != "" && !strings.EqualFold(strings.TrimSpace(k.Brand), brandFilter) {
			continue
		}
		if categoryFilter != "" && !strings.EqualFold(strings.TrimSpace(k.Category), categoryFilter) {
			continue
		}
		if len(tokens) > 0 {
			haystack := strings.ToLower(
				k.SkuCode + " " + k.ProductName + " " + k.Brand + " " + k.GTIN + " " + k.Spec + " " + k.Category + " " + k.Note,
			)
			matched := true
			for _, tok := range tokens {
				if !strings.Contains(haystack, tok) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
		}
		filtered = append(filtered, k)
	}

	dir := 1
	if strings.EqualFold(strings.TrimSpace(sortDir), "desc") {
		dir = -1
	} else if strings.TrimSpace(sortDir) == "" && (sortBy == "" || sortBy == "createdAt" || sortBy == "batchRefs" || sortBy == "codeRefs" || sortBy == "version") {
		dir = -1
	}
	sortField := strings.TrimSpace(sortBy)
	if sortField == "" {
		sortField = "createdAt"
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if qLower != "" {
			sa, sb := skuMatchScore(a, qLower), skuMatchScore(b, qLower)
			if sa != sb {
				return sa > sb
			}
		}
		var cmp int
		switch sortField {
		case "skuCode":
			cmp = strings.Compare(strings.ToLower(a.SkuCode), strings.ToLower(b.SkuCode))
			if cmp == 0 {
				cmp = a.Version - b.Version
			}
		case "productName":
			cmp = strings.Compare(strings.ToLower(a.ProductName), strings.ToLower(b.ProductName))
		case "brand":
			cmp = strings.Compare(strings.ToLower(a.Brand), strings.ToLower(b.Brand))
		case "batchRefs":
			cmp = a.BatchRefs - b.BatchRefs
		case "codeRefs":
			cmp = a.CodeRefs - b.CodeRefs
		case "version":
			cmp = a.Version - b.Version
		default:
			cmp = strings.Compare(a.CreatedAt, b.CreatedAt)
		}
		if cmp == 0 {
			cmp = strings.Compare(strings.ToLower(a.SkuCode), strings.ToLower(b.SkuCode))
			if cmp == 0 {
				return a.Version > b.Version
			}
			return cmp < 0
		}
		if dir < 0 {
			return cmp > 0
		}
		return cmp < 0
	})

	if pageSize <= 0 {
		pageSize = 100
	}
	total := len(filtered)
	totalPages := (total + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	items := filtered[start:end]
	if items == nil {
		items = []SKU{}
	}

	return skuCatalogResult{
		Items:      items,
		Total:      total,
		Page:       page,
		PageSize:   pageSize,
		TotalPages: totalPages,
		Facets: skuCatalogFacets{
			Brands:       brands,
			Categories:   categories,
			StatusCounts: statusCounts,
		},
	}
}

func (s *Server) handleListSkus(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))
	if pageSize <= 0 {
		pageSize = 100
	}
	if pageSize > 200 {
		pageSize = 200
	}

	var all []SKU
	err := s.withStore(func(db *sql.DB) error {
		var loadErr error
		all, loadErr = loadEnrichedSkus(db)
		return loadErr
	})
	if err != nil {
		log.Printf("[sn] failed to load skus: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load SKUs"})
		return
	}

	res := querySkuCatalogGo(
		all,
		q.Get("q"),
		q.Get("status"),
		q.Get("brand"),
		q.Get("category"),
		q.Get("sortBy"),
		q.Get("sortDir"),
		page,
		pageSize,
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"skus":       res.Items,
		"total":      res.Total,
		"page":       res.Page,
		"pageSize":   res.PageSize,
		"totalPages": res.TotalPages,
		"facets":     res.Facets,
	})
}

func (s *Server) handleExportSkus(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	q := r.URL.Query()
	var all []SKU
	err := s.withStore(func(db *sql.DB) error {
		var loadErr error
		all, loadErr = loadEnrichedSkus(db)
		return loadErr
	})
	if err != nil {
		log.Printf("[sn] failed to load skus for export: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load SKUs"})
		return
	}

	var items []SKU
	if rawIDs := strings.TrimSpace(q.Get("ids")); rawIDs != "" {
		idSet := map[string]bool{}
		for _, part := range strings.Split(rawIDs, ",") {
			if id := strings.TrimSpace(part); id != "" {
				idSet[id] = true
			}
		}
		for _, k := range all {
			if idSet[k.ID] {
				items = append(items, k)
			}
		}
	} else {
		res := querySkuCatalogGo(
			all,
			q.Get("q"),
			q.Get("status"),
			q.Get("brand"),
			q.Get("category"),
			q.Get("sortBy"),
			q.Get("sortDir"),
			1,
			len(all)+1,
		)
		items = res.Items
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="sn-skus-export.csv"`)
	_, _ = w.Write([]byte("\uFEFF"))
	cw := csv.NewWriter(w)
	defer cw.Flush()
	_ = cw.Write([]string{
		"sku_code", "version", "status", "product_name", "brand", "gtin",
		"spec", "category", "note", "batch_refs", "code_refs", "created_at", "created_by",
	})
	for _, k := range items {
		_ = cw.Write([]string{
			csvSafeCell(k.SkuCode),
			strconv.Itoa(k.Version),
			csvSafeCell(k.Status),
			csvSafeCell(k.ProductName),
			csvSafeCell(k.Brand),
			csvSafeCell(k.GTIN),
			csvSafeCell(k.Spec),
			csvSafeCell(k.Category),
			csvSafeCell(k.Note),
			strconv.Itoa(k.BatchRefs),
			strconv.Itoa(k.CodeRefs),
			csvSafeCell(k.CreatedAt),
			csvSafeCell(k.CreatedBy),
		})
	}
}

type skuImportRow struct {
	RowNum      int
	SkuCode     string
	ProductName string
	Brand       string
	GTIN        string
	Spec        string
	Category    string
	Note        string
}

func mapSkuHeaderField(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF")))
	norm = strings.ReplaceAll(norm, " ", "")
	norm = strings.ReplaceAll(norm, "-", "_")
	switch norm {
	case "sku_code", "sku", "skucode", "sku编码", "编码", "产品编码":
		return "sku_code"
	case "product_name", "productname", "name", "产品名称", "商品名称", "名称":
		return "product_name"
	case "brand", "品牌", "品牌名":
		return "brand"
	case "gtin", "gs1_gtin", "barcode", "条码", "gs1gtin":
		return "gtin"
	case "spec", "specification", "model", "规格", "型号":
		return "spec"
	case "category", "分类", "类目":
		return "category"
	case "note", "notes", "remark", "备注":
		return "note"
	default:
		return ""
	}
}

func parseSkuImportCSV(csvText string, maxRows int) ([]skuImportRow, []string) {
	cleaned := strings.TrimPrefix(strings.TrimSpace(csvText), "\uFEFF")
	if cleaned == "" {
		return nil, []string{"CSV must include a header row and at least one SKU row"}
	}
	firstNL := strings.IndexAny(cleaned, "\r\n")
	headerSample := cleaned
	if firstNL >= 0 {
		headerSample = cleaned[:firstNL]
	}
	delimiter := ','
	if strings.Count(headerSample, "\t") > strings.Count(headerSample, ",") {
		delimiter = '\t'
	}

	reader := csv.NewReader(strings.NewReader(cleaned))
	reader.Comma = delimiter
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true

	header, err := reader.Read()
	if err != nil {
		return nil, []string{"CSV must include a header row and at least one SKU row"}
	}
	colMap := map[string]int{}
	for idx, h := range header {
		if field := mapSkuHeaderField(h); field != "" {
			if _, exists := colMap[field]; !exists {
				colMap[field] = idx
			}
		}
	}
	if _, ok := colMap["sku_code"]; !ok {
		return nil, []string{"Missing required CSV column: sku_code (or SKU编码)"}
	}
	if _, ok := colMap["product_name"]; !ok {
		return nil, []string{"Missing required CSV column: product_name (or 产品名称)"}
	}

	getField := func(rec []string, name string) string {
		idx, ok := colMap[name]
		if !ok || idx < 0 || idx >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[idx])
	}

	rows := []skuImportRow{}
	errs := []string{}
	seenCodes := map[string]int{}
	lineNum := 1

	for {
		rec, rerr := reader.Read()
		if rerr == io.EOF {
			break
		}
		lineNum++
		if rerr != nil {
			errs = append(errs, fmt.Sprintf("Row %d: invalid CSV syntax", lineNum))
			continue
		}
		allEmpty := true
		for _, cell := range rec {
			if strings.TrimSpace(cell) != "" {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			continue
		}
		if len(rows) >= maxRows {
			errs = append(errs, fmt.Sprintf("Import limit exceeded: maximum %d rows per batch", maxRows))
			break
		}

		code := normalizeSkuCode(getField(rec, "sku_code"))
		if !validSkuCode(code) {
			errs = append(errs, fmt.Sprintf("Row %d: invalid SKU code %q (1-64 chars, A-Z 0-9 - _ . only)", lineNum, code))
			continue
		}
		if prevRow, dup := seenCodes[code]; dup {
			errs = append(errs, fmt.Sprintf("Row %d: duplicate SKU code %s in file (first seen on row %d)", lineNum, code, prevRow))
			continue
		}
		name := getField(rec, "product_name")
		if name == "" || len([]rune(name)) > 255 {
			errs = append(errs, fmt.Sprintf("Row %d (%s): product_name is required (max 255 chars)", lineNum, code))
			continue
		}
		rawGTIN := digitsOnly(getField(rec, "gtin"))
		if rawGTIN != "" && (len(rawGTIN) < 8 || len(rawGTIN) > 14) {
			errs = append(errs, fmt.Sprintf("Row %d (%s): GTIN must be 8 to 14 digits (or empty)", lineNum, code))
			continue
		}
		gtin := ""
		if rawGTIN != "" {
			gtin = padLeft(rawGTIN, 14, '0')
		}
		brand := getField(rec, "brand")
		if brand == "" {
			brand = "SN Verified"
		}
		spec := getField(rec, "spec")
		category := getField(rec, "category")
		note := getField(rec, "note")
		if len([]rune(brand)) > 128 || len([]rune(spec)) > 255 || len([]rune(category)) > 128 || len([]rune(note)) > 512 {
			errs = append(errs, fmt.Sprintf("Row %d (%s): brand/spec/category/note exceeds max length", lineNum, code))
			continue
		}

		seenCodes[code] = lineNum
		rows = append(rows, skuImportRow{
			RowNum:      lineNum,
			SkuCode:     code,
			ProductName: name,
			Brand:       brand,
			GTIN:        gtin,
			Spec:        spec,
			Category:    category,
			Note:        note,
		})
	}

	if len(rows) == 0 && len(errs) == 0 {
		errs = append(errs, "CSV must include a header row and at least one SKU row")
	}
	return rows, errs
}

func (s *Server) handleImportSkus(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		CSVText       string `json:"csvText"`
		Mode          string `json:"mode"`
		DuplicateMode string `json:"duplicateMode"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	duplicateMode := strings.TrimSpace(req.Mode)
	if duplicateMode == "" {
		duplicateMode = strings.TrimSpace(req.DuplicateMode)
	}
	if duplicateMode != "new_version" {
		duplicateMode = "skip_existing"
	}

	rows, parseErrors := parseSkuImportCSV(req.CSVText, 10000)
	if len(rows) == 0 {
		msg := "No valid SKU rows found in CSV"
		if len(parseErrors) > 0 {
			msg = parseErrors[0]
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg, "errors": parseErrors})
		return
	}

	now := nowISO()
	created, versioned, skipped := 0, 0, 0
	rowErrors := append([]string{}, parseErrors...)

	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()

		// Preload max version and active version per sku_code once for fast bulk import.
		maxVer := map[string]int{}
		activeByCode := map[string]SKU{}
		existingRows, err := tx.QueryContext(r.Context(), `SELECT id, sku_code, gtin, product_name, brand, version, status FROM skus`)
		if err != nil {
			return err
		}
		for existingRows.Next() {
			var k SKU
			if existingRows.Scan(&k.ID, &k.SkuCode, &k.GTIN, &k.ProductName, &k.Brand, &k.Version, &k.Status) == nil {
				if k.Version > maxVer[k.SkuCode] {
					maxVer[k.SkuCode] = k.Version
				}
				if k.Status == "active" {
					if prev, ok := activeByCode[k.SkuCode]; !ok || k.Version > prev.Version {
						activeByCode[k.SkuCode] = k
					}
				}
			}
		}
		_ = existingRows.Close()

		for idx, row := range rows {
			active, hasActive := activeByCode[row.SkuCode]
			if hasActive {
				if duplicateMode == "skip_existing" {
					skipped++
					continue
				}
				if active.GTIN == row.GTIN && active.ProductName == row.ProductName && active.Brand == row.Brand {
					skipped++
					continue
				}
				if _, err := tx.ExecContext(r.Context(), `UPDATE skus SET status = 'retired', updated_at = ? WHERE id = ?`, now, active.ID); err != nil {
					return err
				}
			}

			nextVer := maxVer[row.SkuCode] + 1
			newSkuID := fmt.Sprintf("sku-%s-%d", randomHex(6), idx+1)
			if _, err := tx.ExecContext(r.Context(),
				`INSERT INTO skus (id, sku_code, gtin, product_name, brand, spec, category, version, status, note, created_at, created_by, updated_at)
				 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				newSkuID, row.SkuCode, row.GTIN, row.ProductName, row.Brand, row.Spec, row.Category,
				nextVer, "active", row.Note, now, u.Username, now); err != nil {
				return err
			}
			maxVer[row.SkuCode] = nextVer
			activeByCode[row.SkuCode] = SKU{
				ID: newSkuID, SkuCode: row.SkuCode, GTIN: row.GTIN,
				ProductName: row.ProductName, Brand: row.Brand, Version: nextVer, Status: "active",
			}
			if hasActive {
				versioned++
			} else {
				created++
			}
		}
		return tx.Commit()
	})
	if err != nil {
		log.Printf("[sn] failed to import skus: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to import SKUs"})
		return
	}

	s.writeAudit(r, u, "skus.import", "skus", "success",
		fmt.Sprintf("Imported SKUs (%s): created=%d, versioned=%d, skipped=%d, errors=%d", duplicateMode, created, versioned, skipped, len(rowErrors)))

	if len(rowErrors) > 50 {
		rowErrors = rowErrors[:50]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"created":   created,
		"versioned": versioned,
		"skipped":   skipped,
		"errors":    rowErrors,
		"totalRows": len(rows),
	})
}

func (s *Server) handleBatchActionSkus(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		IDs    []string `json:"ids"`
		Action string   `json:"action"`
		Force  bool     `json:"force"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Select between 1 and 500 SKUs for batch action"})
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "retire" && action != "reactivate" && action != "delete" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid batch action (retire, reactivate, delete)"})
		return
	}

	now := nowISO()
	updated, skipped := 0, 0
	type batchFail struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	failed := []batchFail{}

	err := s.withStore(func(db *sql.DB) error {
		all, err := loadEnrichedSkus(db)
		if err != nil {
			return err
		}
		byID := make(map[string]SKU, len(all))
		for _, k := range all {
			byID[k.ID] = k
		}

		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()

		seen := map[string]bool{}
		for _, id := range req.IDs {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			k, ok := byID[id]
			if !ok {
				failed = append(failed, batchFail{ID: id, Reason: "not_found"})
				continue
			}
			switch action {
			case "delete":
				if k.BatchRefs > 0 || k.CodeRefs > 0 {
					skipped++
					failed = append(failed, batchFail{ID: id, Reason: "sku_in_use"})
					continue
				}
				if _, err := tx.ExecContext(r.Context(), `DELETE FROM skus WHERE id = ?`, id); err != nil {
					return err
				}
				updated++
			case "retire":
				if k.Status == "retired" {
					skipped++
					continue
				}
				if (k.BatchRefs > 0 || k.CodeRefs > 0) && !req.Force {
					skipped++
					failed = append(failed, batchFail{ID: id, Reason: "sku_in_use"})
					continue
				}
				if _, err := tx.ExecContext(r.Context(), `UPDATE skus SET status = 'retired', updated_at = ? WHERE id = ?`, now, id); err != nil {
					return err
				}
				updated++
			case "reactivate":
				if k.Status == "active" {
					skipped++
					continue
				}
				if _, err := tx.ExecContext(r.Context(), `UPDATE skus SET status = 'active', updated_at = ? WHERE id = ?`, now, id); err != nil {
					return err
				}
				updated++
			}
		}
		return tx.Commit()
	})
	if err != nil {
		log.Printf("[sn] failed batch sku action %s: %v", action, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "batch SKU action failed"})
		return
	}

	s.writeAudit(r, u, "skus.batch_"+action, "skus", "success",
		fmt.Sprintf("Batch %s SKUs: updated=%d, skipped=%d, failed=%d", action, updated, skipped, len(failed)))

	writeJSON(w, http.StatusOK, map[string]any{
		"updated": updated,
		"skipped": skipped,
		"failed":  failed,
	})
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

	gtin := ""
	if rawGTIN != "" && strings.Trim(rawGTIN, "0") != "" {
		gtin = padLeft(rawGTIN, 14, '0')
	}
	now := nowISO()
	sku := SKU{
		ID: newID("sku"), SkuCode: code, GTIN: gtin,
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
