package api

import (
	"database/sql"
	"net/http"
	"strings"
	"time"

	sncrypto "github.com/wimotek/sn/internal/crypto"
)

// VerifyOutcome is the six-state authenticity result.
// FIRST_GENUINE | REPEAT_SCAN | UNACTIVATED | FORGED | REVOKED | RATE_LIMITED

func (s *Server) handleVerifyV2(w http.ResponseWriter, r *http.Request) {
	if !s.cfgMgr.IsInitialized() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "system not initialized"})
		return
	}
	// /api/verify is a public, unauthenticated endpoint. Client-supplied IP,
	// GeoIP region and device-fingerprint overrides are deliberately NOT
	// accepted: trusting them would let anyone bypass the rate limiter and
	// forge the evidence that risk rules and scan_logs are built on. Those
	// knobs exist only in the local mock server for debugging six-state
	// outcomes. Real requests always use the observed transport identity.
	var req struct {
		Code string `json:"code"`
	}
	if decodeJSON(r, &req) != nil || strings.TrimSpace(req.Code) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please enter a serial code or GS1 Digital Link URL"})
		return
	}

	cfg := s.cfgMgr.Get()
	ip := extractClientIP(r)
	geo := resolveGeo(ip, "")
	userAgent := r.Header.Get("User-Agent")
	if userAgent == "" {
		userAgent = "WebClient"
	}
	device := deviceHashOf(ip + ":" + userAgent)

	start := time.Now()
	now := nowISO()

	// Resolve a legacy alias BEFORE checksum evaluation. The checksum is always
	// computed on the official signed code, never skipped for an alias.
	schemes := cryptoSchemes(cfg)
	candidate, codeSource := s.resolveOfficialCode(r.Context(), req.Code, schemes)
	queryCode := strings.ToUpper(strings.TrimSpace(req.Code))
	validChecksum, formatted, _ := sncrypto.VerifyCodeChecksum(candidate, cfg.CodeHMACKey, schemes)

	allowed, remaining := s.cache.AllowRate(r.Context(), ip, cfg.RateLimitMaxReq, cfg.RateLimitWindowSec)

	// Load the code record if present.
	var rec SerialCodeRecord
	var firstAt, firstRegion, lastAt, lastRegion, activatedAt, revokedAt, revokeReason, parentBox, regionsJSON, devicesJSON string
	var outboundDate, dealerID, dealerName, authorizedRegion, warrantyStart, warrantyEnd, policyID string
	var riskFlag int
	recErr := s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT code, serial, gtin, COALESCE(sku_code,''), batch_id, batch_no, product_name, brand, status, scan_count,
			COALESCE(first_scan_at,''), COALESCE(first_scan_region,''), COALESCE(last_scan_at,''), COALESCE(last_scan_region,''),
			distinct_regions_json, distinct_devices_json, risk_flagged, created_at,
			COALESCE(activated_at,''), COALESCE(revoked_at,''), COALESCE(revoke_reason,''), COALESCE(parent_box_code,''),
			COALESCE(outbound_date,''), COALESCE(dealer_id,''), COALESCE(dealer_name,''), COALESCE(authorized_region,''),
			COALESCE(warranty_start,''), COALESCE(warranty_end,''), COALESCE(warranty_status,'pending'), COALESCE(warranty_months,0), COALESCE(policy_id,'')
			FROM serial_codes WHERE code=?`, formatted).
			Scan(&rec.Code, &rec.Serial, &rec.GTIN, &rec.SkuCode, &rec.BatchID, &rec.BatchNo, &rec.ProductName, &rec.Brand, &rec.Status, &rec.ScanCount,
				&firstAt, &firstRegion, &lastAt, &lastRegion, &regionsJSON, &devicesJSON, &riskFlag, &rec.CreatedAt,
				&activatedAt, &revokedAt, &revokeReason, &parentBox,
				&outboundDate, &dealerID, &dealerName, &authorizedRegion, &warrantyStart, &warrantyEnd, &rec.WarrantyStatus, &rec.WarrantyMonths, &policyID)
	})
	exists := recErr == nil
	if exists {
		rec.FirstScanAt, rec.FirstScanRegion = nullIfEmpty(firstAt), nullIfEmpty(firstRegion)
		rec.LastScanAt, rec.LastScanRegion = nullIfEmpty(lastAt), nullIfEmpty(lastRegion)
		rec.ActivatedAt, rec.RevokedAt = nullIfEmpty(activatedAt), nullIfEmpty(revokedAt)
		rec.RevokeReason, rec.ParentBoxCode = nullIfEmpty(revokeReason), nullIfEmpty(parentBox)
		rec.OutboundDate, rec.DealerID = nullIfEmpty(outboundDate), nullIfEmpty(dealerID)
		rec.DealerName, rec.AuthorizedRegion = nullIfEmpty(dealerName), nullIfEmpty(authorizedRegion)
		rec.WarrantyStart, rec.WarrantyEnd = nullIfEmpty(warrantyStart), nullIfEmpty(warrantyEnd)
		rec.PolicyID = nullIfEmpty(policyID)
		rec.DistinctRegions = parseJSONArray(regionsJSON)
		rec.DistinctDevices = parseJSONArray(devicesJSON)
		rec.RiskFlagged = riskFlag != 0
	}

	// Six-state outcome evaluation.
	outcome := "FORGED"
	riskReasons := []string{}
	if !validChecksum {
		outcome = "FORGED"
		riskReasons = append(riskReasons, "INVALID_CHECKSUM")
	} else if !allowed {
		outcome = "RATE_LIMITED"
		riskReasons = append(riskReasons, "RATE_LIMIT_BURST")
	} else if !exists {
		outcome = "FORGED"
		riskReasons = append(riskReasons, "UNKNOWN_CODE")
	} else {
		switch rec.Status {
		case "revoked":
			outcome = "REVOKED"
		case "unactivated":
			outcome = "UNACTIVATED"
		default:
			if rec.ScanCount > 0 {
				outcome = "REPEAT_SCAN"
			} else {
				outcome = "FIRST_GENUINE"
			}
		}
		// Look up dealer channel_type if a dealer is bound so headquarters /
		// unrestricted channels skip cross-region diversion alerts while still
		// enforcing multi-device and rate-limit anti-counterfeit checks.
		dealerChannelType := ""
		if rec.DealerID != nil && *rec.DealerID != "" {
			_ = s.withStore(func(db *sql.DB) error {
				return db.QueryRow(`SELECT COALESCE(channel_type,'') FROM dealers WHERE id=?`, *rec.DealerID).Scan(&dealerChannelType)
			})
		}
		authRegion := ""
		if rec.AuthorizedRegion != nil {
			authRegion = *rec.AuthorizedRegion
		}
		skipRegionRisk := isUnrestrictedRegion(authRegion, dealerChannelType)

		// Risk rules: multi-region >= threshold (unless unrestricted), multi-device >= threshold.
		hasRegion := containsString(rec.DistinctRegions, geo.Label)
		if !hasRegion {
			rec.DistinctRegions = append(rec.DistinctRegions, geo.Label)
		}
		hasDevice := containsString(rec.DistinctDevices, device)
		if !hasDevice {
			rec.DistinctDevices = append(rec.DistinctDevices, device)
		}
		if !skipRegionRisk && len(rec.DistinctRegions) >= cfg.RiskRegionThreshold {
			riskReasons = append(riskReasons, "MULTI_REGION")
			rec.RiskFlagged = true
		}
		if len(rec.DistinctDevices) >= cfg.RiskDeviceThreshold {
			riskReasons = append(riskReasons, "MULTI_DEVICE")
			rec.RiskFlagged = true
		}
	}

	// Persist the updated record, risk alerts and scan log.
	if exists && (outcome == "FIRST_GENUINE" || outcome == "REPEAT_SCAN" || outcome == "UNACTIVATED" || outcome == "REVOKED") {
		if rec.FirstScanAt == nil {
			rec.FirstScanAt = &now
			rec.FirstScanRegion = &geo.Label
		}
		rec.LastScanAt = &now
		rec.LastScanRegion = &geo.Label
		if outcome != "UNACTIVATED" && outcome != "REVOKED" {
			rec.ScanCount++
		}
		_ = s.withStore(func(db *sql.DB) error {
			_, err := db.ExecContext(r.Context(),
				`UPDATE serial_codes SET scan_count=?, first_scan_at=?, first_scan_region=?, last_scan_at=?, last_scan_region=?, distinct_regions_json=?, distinct_devices_json=?, risk_flagged=? WHERE code=?`,
				rec.ScanCount, rec.FirstScanAt, rec.FirstScanRegion, rec.LastScanAt, rec.LastScanRegion,
				marshalJSON(rec.DistinctRegions), marshalJSON(rec.DistinctDevices), boolToInt(rec.RiskFlagged), formatted)
			return err
		})
		for _, reason := range riskReasons {
			if reason == "MULTI_REGION" || reason == "MULTI_DEVICE" {
				severity := "medium"
				if reason == "MULTI_REGION" {
					severity = "high"
				}
				_ = s.withStore(func(db *sql.DB) error {
					_, err := db.ExecContext(r.Context(),
						`INSERT OR IGNORE INTO risk_alerts (id, code, reason, severity, status, region_count, device_count, regions_json, detail, created_at) VALUES (?,?,?,?,'open',?,?,?,?,?)`,
						newID("risk"), formatted, reason, severity, len(rec.DistinctRegions), len(rec.DistinctDevices),
						marshalJSON(rec.DistinctRegions), reason+" risk threshold exceeded", now)
					return err
				})
			}
		}
	}

	latency := int(time.Since(start).Milliseconds())
	if latency < 1 {
		latency = 1
	}
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(),
			`INSERT INTO scan_logs (id, code, query_code, code_source, outcome, ip, country, region, city, device_hash, user_agent, latency_ms, scanned_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			newID("scn"), formatted, queryCode, codeSource, outcome, ip, geo.Country, geo.Region, geo.City, device, userAgent, latency, now)
		return err
	})

	// Build response.
	var product any
	var epcisEvents []EpcisEvent = []EpcisEvent{}
	var gs1Link any
	if exists {
		var origin, mfg, exp string
		var warrantyMonths int
		_ = s.withStore(func(db *sql.DB) error {
			return db.QueryRow(`SELECT origin, mfg_date, exp_date, warranty_months FROM batches WHERE id=?`, rec.BatchID).Scan(&origin, &mfg, &exp, &warrantyMonths)
		})
		policyName, policyVersion := "", 0
		if rec.PolicyID != nil && *rec.PolicyID != "" {
			_ = s.withStore(func(db *sql.DB) error {
				return db.QueryRow(`SELECT name, version FROM warranty_policies WHERE id=?`, *rec.PolicyID).Scan(&policyName, &policyVersion)
			})
		}
		product = map[string]any{
			"name": rec.ProductName, "brand": rec.Brand, "gtin": rec.GTIN, "batchNo": rec.BatchNo,
			"origin": origin, "mfgDate": mfg, "expDate": exp,
			"warrantyMonths": func() int {
				if rec.WarrantyMonths > 0 {
					return rec.WarrantyMonths
				}
				return warrantyMonths
			}(),
			"outboundDate": rec.OutboundDate, "dealerName": rec.DealerName, "dealerId": rec.DealerID,
			"authorizedRegion": rec.AuthorizedRegion, "warrantyStart": rec.WarrantyStart,
			"warrantyEnd": rec.WarrantyEnd, "warrantyStatus": rec.WarrantyStatus,
			"policyId": rec.PolicyID, "policyName": policyName, "policyVersion": policyVersion,
		}
		gs1Link = buildProductLink(cfg.IssuerURL, rec.GTIN, rec.SkuCode, rec.Serial)
		_ = s.withStore(func(db *sql.DB) error {
			rows, err := db.Query(`SELECT id, event_type, code, gtin, batch_no, biz_step, disposition, read_point, biz_location, actor, event_time, COALESCE(note,'') FROM epcis_events WHERE code=? ORDER BY event_time ASC`, formatted)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var e EpcisEvent
				if err := rows.Scan(&e.ID, &e.EventType, &e.Code, &e.GTIN, &e.BatchNo, &e.BizStep, &e.Disposition, &e.ReadPoint, &e.BizLocation, &e.Actor, &e.EventTime, &e.Note); err == nil {
					epcisEvents = append(epcisEvents, e)
				}
			}
			return nil
		})
	}

	status := http.StatusOK
	if outcome == "RATE_LIMITED" {
		status = http.StatusTooManyRequests
	}
	writeJSON(w, status, map[string]any{
		"outcome": outcome, "code": formatted, "validChecksum": validChecksum,
		"queryCode": queryCode, "resolvedCode": formatted, "codeSource": codeSource,
		"product": product, "gs1DigitalLink": gs1Link,
		"scanCount": rec.ScanCount, "firstScanAt": rec.FirstScanAt, "firstScanRegion": rec.FirstScanRegion,
		"currentRegion": geo.Label, "riskFlagged": rec.RiskFlagged, "riskReasons": riskReasons,
		"epcisEvents": epcisEvents, "rateLimitRemaining": remaining, "verifiedAt": now,
	})
}

func containsString(arr []string, s string) bool {
	for _, a := range arr {
		if a == s {
			return true
		}
	}
	return false
}

// isUnrestrictedRegion returns true when a channel has no territorial sales
// restriction (headquarters direct-sales, empty authorized region, or global
// tokens such as GLOBAL / ALL / CN / ALL / 全国 / 全域).
func isUnrestrictedRegion(authorizedRegion, channelType string) bool {
	if strings.EqualFold(strings.TrimSpace(channelType), "headquarters") {
		return true
	}
	trimmed := strings.TrimSpace(authorizedRegion)
	if trimmed == "" {
		return true
	}
	upper := strings.ToUpper(trimmed)
	switch upper {
	case "GLOBAL", "ALL", "UNRESTRICTED", "CN / ALL", "CN/ALL", "*", "全国", "全域", "不限", "不限区域", "全球":
		return true
	}
	return false
}
