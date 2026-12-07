package api

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	sncrypto "github.com/wimotek/sn/internal/crypto"
)

// ---------- List codes ----------

func (s *Server) handleListCodes(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	status := r.URL.Query().Get("status")
	if status == "" { status = "all" }
	batchNo := r.URL.Query().Get("batchNo")
	if batchNo == "" { batchNo = "all" }
	riskOnly := r.URL.Query().Get("riskOnly") == "true"
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	batches := []ProductBatch{}
	codes := []SerialCodeRecord{}
	err := s.withStore(func(db *sql.DB) error {
		// Use subqueries (not nested QueryRow on the same single SQLite connection)
		// to avoid deadlocking while the outer rows cursor is open.
		rows, err := db.Query(`SELECT b.id, b.gtin, b.sku, b.product_name, b.brand, b.batch_no, b.origin, b.mfg_date, b.exp_date, b.created_at,
			(SELECT COUNT(*) FROM serial_codes sc WHERE sc.batch_id=b.id),
			(SELECT COUNT(*) FROM serial_codes sc WHERE sc.batch_id=b.id AND sc.status='active')
			FROM batches b ORDER BY b.created_at DESC`)
		if err != nil { return err }
		for rows.Next() {
			var b ProductBatch
			if err := rows.Scan(&b.ID, &b.GTIN, &b.SKU, &b.ProductName, &b.Brand, &b.BatchNo, &b.Origin, &b.MfgDate, &b.ExpDate, &b.CreatedAt, &b.TotalCodes, &b.ActivatedCount); err == nil {
				batches = append(batches, b)
			}
		}
		rows.Close()

		crows, err := db.Query(`SELECT code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count,
			COALESCE(first_scan_at,''), COALESCE(first_scan_region,''), COALESCE(last_scan_at,''), COALESCE(last_scan_region,''),
			distinct_regions_json, distinct_devices_json, risk_flagged, created_at,
			COALESCE(activated_at,''), COALESCE(revoked_at,''), COALESCE(revoke_reason,''), COALESCE(parent_box_code,'')
			FROM serial_codes ORDER BY created_at DESC`)
		if err != nil { return err }
		defer crows.Close()
		for crows.Next() {
			var rec SerialCodeRecord
			var firstAt, firstRegion, lastAt, lastRegion, activatedAt, revokedAt, revokeReason, parentBox, regionsJSON, devicesJSON string
			var riskFlag int
			if err := crows.Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status,
				&rec.ScanCount, &firstAt, &firstRegion, &lastAt, &lastRegion, &regionsJSON, &devicesJSON, &riskFlag, &rec.CreatedAt,
				&activatedAt, &revokedAt, &revokeReason, &parentBox); err == nil {
				rec.FirstScanAt = nullIfEmpty(firstAt)
				rec.FirstScanRegion = nullIfEmpty(firstRegion)
				rec.LastScanAt = nullIfEmpty(lastAt)
				rec.LastScanRegion = nullIfEmpty(lastRegion)
				rec.ActivatedAt = nullIfEmpty(activatedAt)
				rec.RevokedAt = nullIfEmpty(revokedAt)
				rec.RevokeReason = nullIfEmpty(revokeReason)
				rec.ParentBoxCode = nullIfEmpty(parentBox)
				rec.DistinctRegions = parseJSONArray(regionsJSON)
				rec.DistinctDevices = parseJSONArray(devicesJSON)
				rec.RiskFlagged = riskFlag != 0
				if status != "all" && rec.Status != status { continue }
				if batchNo != "all" && rec.BatchNo != batchNo { continue }
				if riskOnly && !rec.RiskFlagged { continue }
				if q != "" {
					hay := strings.ToLower(rec.Code + " " + rec.ProductName + " " + rec.BatchNo + " " + rec.GTIN + " " + rec.Brand)
					if !strings.Contains(hay, q) { continue }
				}
				codes = append(codes, rec)
			}
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load codes"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"batches": batches, "codes": codes, "total": len(codes)})
}

// ---------- Generate codes ----------

func (s *Server) handleGenerateCodes(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		ProductName string `json:"productName"`
		Brand       string `json:"brand"`
		GTIN        string `json:"gtin"`
		SKU         string `json:"sku"`
		BatchNo     string `json:"batchNo"`
		Origin      string `json:"origin"`
		MfgDate     string `json:"mfgDate"`
		ExpDate     string `json:"expDate"`
		Quantity    int    `json:"quantity"`
		AutoActivate bool  `json:"autoActivate"`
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

	paddedGTIN := padLeft(cleanGTIN, 14, '0')
	batchID := newID("batch")
	batchNo := strings.TrimSpace(req.BatchNo)
	now := nowISO()
	brand := strings.TrimSpace(req.Brand)
	if brand == "" { brand = "SN Verified" }
	origin := strings.TrimSpace(req.Origin)
	if origin == "" { origin = "CN" }
	sku := strings.TrimSpace(req.SKU)
	if sku == "" { sku = "SKU-" + batchNo }
	mfg := req.MfgDate
	if mfg == "" { mfg = now[:10] }
	exp := req.ExpDate
	if exp == "" { exp = "2030-12-31" }

	cfg := s.cfgMgr.Get()
	created := []SerialCodeRecord{}
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil { return err }
		defer tx.Rollback()
		for i := 0; i < req.Quantity; i++ {
			code, serial, err := sncrypto.GenerateSingleCode(cfg.CodeHMACKey, batchNo)
			if err != nil { return err }
			status := "unactivated"
			var activatedAt *string
			if req.AutoActivate { status = "active"; activatedAt = &now }
			parentBox := fmt.Sprintf("BOX-%s-%02d", batchNo, i/10+1)
			rec := SerialCodeRecord{
				Code: code, Serial: serial, GTIN: paddedGTIN, BatchID: batchID, BatchNo: batchNo,
				ProductName: strings.TrimSpace(req.ProductName), Brand: brand, Status: status,
				ScanCount: 0, DistinctRegions: []string{}, DistinctDevices: []string{}, RiskFlagged: false,
				CreatedAt: now, ActivatedAt: activatedAt, ParentBoxCode: &parentBox,
			}
			_, err = tx.ExecContext(r.Context(),
				`INSERT INTO serial_codes (code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count, distinct_regions_json, distinct_devices_json, risk_flagged, created_at, activated_at, parent_box_code) VALUES (?,?,?,?,?,?,?,?,0,'[]','[]',0,?,?,?)`,
				code, serial, paddedGTIN, batchID, batchNo, strings.TrimSpace(req.ProductName), brand, status, now, activatedAt, parentBox)
			if err != nil { return err }
			bizStep, disposition, note := "commissioning", "active", "Cryptographic code commissioned (awaiting activation)"
			if req.AutoActivate { bizStep, disposition, note = "shipping", "sellable_accessible", "Generated and activated for distribution" }
			_, _ = tx.ExecContext(r.Context(),
				`INSERT INTO epcis_events (id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, note) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
				newID("epc"), "ObjectEvent", code, paddedGTIN, batchNo, bizStep, disposition, "urn:epc:id:sgln:0697123.00001.0", origin, u.Username, now, note)
			created = append(created, rec)
		}
		_, err = tx.ExecContext(r.Context(),
			`INSERT INTO batches (id, gtin, sku, product_name, brand, batch_no, origin, mfg_date, exp_date, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			batchID, paddedGTIN, sku, strings.TrimSpace(req.ProductName), brand, batchNo, origin, mfg, exp, now)
		if err != nil { return err }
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
		if err != nil { return err }
		defer tx.Rollback()
		for _, code := range req.Codes {
			var gtin, batchNo string
			if err := tx.QueryRowContext(r.Context(), `SELECT gtin, batch_no FROM serial_codes WHERE code=?`, code).Scan(&gtin, &batchNo); err != nil { continue }
			if req.Action == "activate" {
				_, _ = tx.ExecContext(r.Context(), `UPDATE serial_codes SET status='active', activated_at=?, revoked_at=NULL, revoke_reason=NULL WHERE code=?`, now, code)
			} else {
				reason := strings.TrimSpace(req.Reason)
				if reason == "" { reason = "Administratively revoked" }
				_, _ = tx.ExecContext(r.Context(), `UPDATE serial_codes SET status='revoked', revoked_at=?, revoke_reason=? WHERE code=?`, now, reason, code)
			}
			bizStep, disposition, note := "shipping", "sellable_accessible", "Batch activated"
			if req.Action == "revoke" { bizStep, disposition = "decommissioning", "recalled"; note = strings.TrimSpace(req.Reason) }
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

// ---------- Code detail ----------

func (s *Server) handleCodeDetail(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	code := r.PathValue("code")
	var rec SerialCodeRecord
	err := s.withStore(func(db *sql.DB) error {
		var firstAt, firstRegion, lastAt, lastRegion, activatedAt, revokedAt, revokeReason, parentBox, regionsJSON, devicesJSON string
		var riskFlag int
		err := db.QueryRow(`SELECT code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count,
			COALESCE(first_scan_at,''), COALESCE(first_scan_region,''), COALESCE(last_scan_at,''), COALESCE(last_scan_region,''),
			distinct_regions_json, distinct_devices_json, risk_flagged, created_at,
			COALESCE(activated_at,''), COALESCE(revoked_at,''), COALESCE(revoke_reason,''), COALESCE(parent_box_code,'')
			FROM serial_codes WHERE code=?`, code).
			Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status, &rec.ScanCount,
				&firstAt, &firstRegion, &lastAt, &lastRegion, &regionsJSON, &devicesJSON, &riskFlag, &rec.CreatedAt,
				&activatedAt, &revokedAt, &revokeReason, &parentBox)
		if err != nil { return err }
		rec.FirstScanAt, rec.FirstScanRegion = nullIfEmpty(firstAt), nullIfEmpty(firstRegion)
		rec.LastScanAt, rec.LastScanRegion = nullIfEmpty(lastAt), nullIfEmpty(lastRegion)
		rec.ActivatedAt, rec.RevokedAt = nullIfEmpty(activatedAt), nullIfEmpty(revokedAt)
		rec.RevokeReason, rec.ParentBoxCode = nullIfEmpty(revokeReason), nullIfEmpty(parentBox)
		rec.DistinctRegions = parseJSONArray(regionsJSON)
		rec.DistinctDevices = parseJSONArray(devicesJSON)
		rec.RiskFlagged = riskFlag != 0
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
	if eventType != "AggregationEvent" && eventType != "TransactionEvent" { eventType = "ObjectEvent" }
	bizStep := req.BizStep
	if bizStep == "" { bizStep = "inspecting" }
	disposition := req.Disposition
	if disposition == "" { disposition = "active" }
	location := strings.TrimSpace(req.BizLocation)
	if location == "" { location = "Regional Distribution Hub" }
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
	if req.Format == "" { req.Format = "csv" }

	selected := map[string]bool{}
	for _, c := range req.SelectedCodes { selected[c] = true }
	q := strings.ToLower(strings.TrimSpace(req.Query))

	rows := []SerialCodeRecord{}
	_ = s.withStore(func(db *sql.DB) error {
		rrows, err := db.Query(`SELECT code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count,
			COALESCE(first_scan_at,''), COALESCE(first_scan_region,''), distinct_regions_json, distinct_devices_json,
			risk_flagged, created_at FROM serial_codes`)
		if err != nil { return err }
		defer rrows.Close()
		for rrows.Next() {
			var rec SerialCodeRecord
			var firstAt, firstRegion, regionsJSON, devicesJSON string
			var riskFlag int
			if err := rrows.Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status, &rec.ScanCount,
				&firstAt, &firstRegion, &regionsJSON, &devicesJSON, &riskFlag, &rec.CreatedAt); err == nil {
				rec.FirstScanAt, rec.FirstScanRegion = nullIfEmpty(firstAt), nullIfEmpty(firstRegion)
				rec.DistinctRegions = parseJSONArray(regionsJSON)
				rec.DistinctDevices = parseJSONArray(devicesJSON)
				rec.RiskFlagged = riskFlag != 0
				if len(selected) > 0 && !selected[rec.Code] { continue }
				if req.Status != "" && req.Status != "all" && rec.Status != req.Status { continue }
				if req.BatchNo != "" && req.BatchNo != "all" && rec.BatchNo != req.BatchNo { continue }
				if req.RiskOnly && !rec.RiskFlagged { continue }
				if q != "" {
					hay := strings.ToLower(rec.Code + " " + rec.ProductName + " " + rec.BatchNo + " " + rec.GTIN + " " + rec.Brand)
					if !strings.Contains(hay, q) { continue }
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
	_ = cw.Write([]string{"code", "gtin", "batch_no", "product_name", "brand", "status", "scan_count", "first_scan_at", "first_scan_region", "distinct_regions", "distinct_devices", "risk_flagged", "created_at"})
	for _, c := range rows {
		firstAt := ""
		if c.FirstScanAt != nil { firstAt = *c.FirstScanAt }
		firstRegion := ""
		if c.FirstScanRegion != nil { firstRegion = *c.FirstScanRegion }
		_ = cw.Write([]string{c.Code, c.GTIN, c.BatchNo, c.ProductName, c.Brand, c.Status,
			strconv.Itoa(c.ScanCount), firstAt, firstRegion, strings.Join(c.DistinctRegions, "|"),
			strconv.Itoa(len(c.DistinctDevices)), strconv.FormatBool(c.RiskFlagged), c.CreatedAt})
	}
}

// ---------- Import templates ----------

var importTemplates = map[string]struct{ Filename, Content string }{
	"batches": {
		"sn_batch_import_template.csv",
		"gtin,sku,product_name,brand,batch_no,origin,mfg_date,exp_date,quantity,auto_activate\n" +
		"06971234567892,SN-PRO-01,Alpine Reserve Single Malt 750ml,Kestrel Spirits,B202612-01,Hangzhou CN,2026-11-20,2031-11-20,50,true\n" +
		"06971234567908,SN-MED-02,Precision Glucose Sensor Pack,NovaMed Bio,B202612-02,Suzhou CN,2026-11-28,2028-11-28,30,false",
	},
	"codes_activate": {
		"sn_code_status_template.csv",
		"code,action,parent_box_code,reason\n" +
		"SN-XXXX-XXXX-XXXX-CC,activate,BOX-202612-001,Warehouse outbound scan\n" +
		"SN-YYYY-YYYY-YYYY-DD,revoke,,Damaged packaging recall",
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
	Quantity int
	AutoActivate bool
}

func (s *Server) handleImportBatches(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct{ CSVText string `json:"csvText"` }
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	rows, parseErrors := parseBatchCSV(req.CSVText)
	if len(rows) == 0 {
		msg := "No valid rows in CSV"
		if len(parseErrors) > 0 { msg = parseErrors[0] }
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg, "errors": parseErrors})
		return
	}
	cfg := s.cfgMgr.Get()
	now := nowISO()
	totalGenerated := 0
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil { return err }
		defer tx.Rollback()
		for _, row := range rows {
			batchID := newID("batch-imp")
			for i := 0; i < row.Quantity; i++ {
				code, serial, err := sncrypto.GenerateSingleCode(cfg.CodeHMACKey, row.BatchNo)
				if err != nil { return err }
				status := "unactivated"
				var activatedAt *string
				if row.AutoActivate { status = "active"; activatedAt = &now }
				_, err = tx.ExecContext(r.Context(),
					`INSERT INTO serial_codes (code, serial, gtin, batch_id, batch_no, product_name, brand, status, scan_count, distinct_regions_json, distinct_devices_json, risk_flagged, created_at, activated_at) VALUES (?,?,?,?,?,?,?,?,0,'[]','[]',0,?,?)`,
					code, serial, row.GTIN, batchID, row.BatchNo, row.ProductName, row.Brand, status, now, activatedAt)
				if err != nil { return err }
				totalGenerated++
			}
			_, err = tx.ExecContext(r.Context(),
				`INSERT INTO batches (id, gtin, sku, product_name, brand, batch_no, origin, mfg_date, exp_date, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
				batchID, row.GTIN, row.SKU, row.ProductName, row.Brand, row.BatchNo, row.Origin, row.MfgDate, row.ExpDate, now)
			if err != nil { return err }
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
		if t := strings.TrimSpace(l); t != "" { clean = append(clean, t) }
	}
	errors := []string{}
	if len(clean) < 2 {
		return nil, []string{"CSV must include a header row and at least one data row"}
	}
	r := csv.NewReader(strings.NewReader(clean[0]))
	headerRow, err := r.Read()
	if err != nil { return nil, []string{"Invalid CSV header"} }
	headers := map[string]int{}
	for i, h := range headerRow { headers[strings.ToLower(strings.TrimSpace(h))] = i }
	for _, req := range []string{"gtin", "product_name", "batch_no", "quantity"} {
		if _, ok := headers[req]; !ok { return nil, []string{"Missing required CSV column: " + req} }
	}
	get := func(cols []string, key string) string {
		if idx, ok := headers[key]; ok && idx < len(cols) { return strings.TrimSpace(cols[idx]) }
		return ""
	}
	rows := []importRow{}
	rr := csv.NewReader(strings.NewReader(strings.Join(clean[1:], "\n")))
	all, err := rr.ReadAll()
	if err != nil { return nil, []string{"Invalid CSV data: " + err.Error()} }
	for i, cols := range all {
		gtin := digitsOnly(get(cols, "gtin"))
		qty, _ := strconv.Atoi(get(cols, "quantity"))
		lineNo := i + 2
		if len(gtin) < 8 || len(gtin) > 14 { errors = append(errors, fmt.Sprintf("Row %d: Invalid GTIN", lineNo)); continue }
		productName := get(cols, "product_name")
		batchNo := get(cols, "batch_no")
		if productName == "" || batchNo == "" { errors = append(errors, fmt.Sprintf("Row %d: Missing product_name or batch_no", lineNo)); continue }
		if qty < 1 || qty > 1000 { errors = append(errors, fmt.Sprintf("Row %d: Quantity must be between 1 and 1000", lineNo)); continue }
		if qty > 500 { qty = 500 }
		auto, _ := strconv.ParseBool(strings.ToLower(get(cols, "auto_activate")))
		mfg := get(cols, "mfg_date")
		if mfg == "" { mfg = time.Now().UTC().Format("2006-01-02") }
		exp := get(cols, "exp_date")
		if exp == "" { exp = "2030-12-31" }
		rows = append(rows, importRow{
			GTIN: padLeft(gtin, 14, '0'), SKU: get(cols, "sku"), ProductName: productName,
			Brand: get(cols, "brand"), BatchNo: batchNo, Origin: get(cols, "origin"),
			MfgDate: mfg, ExpDate: exp, Quantity: qty, AutoActivate: auto,
		})
	}
	return rows, errors
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, c := range s { if c >= '0' && c <= '9' { b.WriteRune(c) } }
	return b.String()
}

func padLeft(s string, n int, pad rune) string {
	if len(s) >= n { return s }
	return strings.Repeat(string(pad), n-len(s)) + s
}
