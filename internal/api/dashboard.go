package api

import (
	"database/sql"
	"net/http"
	"sort"
	"time"
)

func (s *Server) handleDashboardStats(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var totalCodes, activeCodes, unactivatedCodes, revokedCodes, totalBatches, totalScans int
	var totalSkus, activeSkus, totalEpcisEvents int
	var riskFlaggedCodes int
	outcomeCounts := map[string]int{
		"FIRST_GENUINE": 0, "REPEAT_SCAN": 0, "UNACTIVATED": 0,
		"FORGED": 0, "REVOKED": 0, "RATE_LIMITED": 0,
	}

	type geoBucket struct {
		Region    string `json:"region"`
		Country   string `json:"country"`
		Scans     int    `json:"scans"`
		Forged    int    `json:"forged"`
		RiskCount int    `json:"riskCount"`
	}
	type dayBucket struct {
		Date    string `json:"date"`
		Genuine int    `json:"genuine"`
		Repeat  int    `json:"repeat"`
		Blocked int    `json:"blocked"`
	}

	geoMap := map[string]*geoBucket{}
	dayMap := map[string]*dayBucket{}

	// Initialize last 7 days
	now := time.Now().UTC()
	for d := 6; d >= 0; d-- {
		dateStr := now.Add(-time.Duration(d) * 24 * time.Hour).Format("01-02")
		dayMap[dateStr] = &dayBucket{Date: dateStr}
	}

	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT COUNT(*) FROM serial_codes`).Scan(&totalCodes); err != nil {
			return err
		}
		_ = db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE status='active'`).Scan(&activeCodes)
		_ = db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE status='unactivated'`).Scan(&unactivatedCodes)
		_ = db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE status='revoked'`).Scan(&revokedCodes)
		_ = db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE risk_flagged=1`).Scan(&riskFlaggedCodes)
		_ = db.QueryRow(`SELECT COUNT(*) FROM batches`).Scan(&totalBatches)
		_ = db.QueryRow(`SELECT COUNT(*) FROM skus`).Scan(&totalSkus)
		_ = db.QueryRow(`SELECT COUNT(*) FROM skus WHERE status='active'`).Scan(&activeSkus)
		_ = db.QueryRow(`SELECT COUNT(*) FROM epcis_events`).Scan(&totalEpcisEvents)

		rows, err := db.Query(`SELECT outcome, country, city, scanned_at FROM scan_logs ORDER BY scanned_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var outcome, country, city, scannedAt string
			if err := rows.Scan(&outcome, &country, &city, &scannedAt); err != nil {
				continue
			}
			totalScans++
			outcomeCounts[outcome]++
			geoKey := country + " / " + city
			g := geoMap[geoKey]
			if g == nil {
				g = &geoBucket{Region: geoKey, Country: country}
				geoMap[geoKey] = g
			}
			g.Scans++
			if outcome == "FORGED" || outcome == "RATE_LIMITED" {
				g.Forged++
			}
			if outcome == "REPEAT_SCAN" {
				g.RiskCount++
			}
			if len(scannedAt) >= 10 {
				dayKey := scannedAt[5:10]
				if b := dayMap[dayKey]; b != nil {
					switch outcome {
					case "FIRST_GENUINE":
						b.Genuine++
					case "REPEAT_SCAN":
						b.Repeat++
					default:
						b.Blocked++
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load dashboard stats"})
		return
	}

	var openHighRisk int
	_ = s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM risk_alerts WHERE status='open'`).Scan(&openHighRisk)
	})

	topRegions := make([]*geoBucket, 0, len(geoMap))
	for _, g := range geoMap {
		topRegions = append(topRegions, g)
	}
	sort.Slice(topRegions, func(i, j int) bool { return topRegions[i].Scans > topRegions[j].Scans })

	trend := make([]*dayBucket, 0, 7)
	for d := 6; d >= 0; d-- {
		dateStr := now.Add(-time.Duration(d) * 24 * time.Hour).Format("01-02")
		trend = append(trend, dayMap[dateStr])
	}

	// recent scans (top 12)
	recentScans := []ScanLogRecord{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT id, code, outcome, ip, country, region, city, device_hash, user_agent, latency_ms, scanned_at FROM scan_logs ORDER BY scanned_at DESC LIMIT 12`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var rec ScanLogRecord
			if err := rows.Scan(&rec.ID, &rec.Code, &rec.Outcome, &rec.IP, &rec.Country, &rec.Region, &rec.City, &rec.DeviceHash, &rec.UserAgent, &rec.LatencyMs, &rec.ScannedAt); err == nil {
				recentScans = append(recentScans, rec)
			}
		}
		return nil
	})

	// open alerts (top 6)
	openAlerts := []RiskAlert{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT id, code, reason, severity, status, region_count, device_count, regions_json, detail, created_at FROM risk_alerts WHERE status='open' ORDER BY created_at DESC LIMIT 6`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a RiskAlert
			var regionsJSON string
			if err := rows.Scan(&a.ID, &a.Code, &a.Reason, &a.Severity, &a.Status, &a.RegionCount, &a.DeviceCount, &regionsJSON, &a.Detail, &a.CreatedAt); err == nil {
				a.Regions = parseJSONArray(regionsJSON)
				openAlerts = append(openAlerts, a)
			}
		}
		return nil
	})

	// infrastructure
	cfg := s.cfgMgr.Get()
	var latestBackup any
	_ = s.withStore(func(db *sql.DB) error {
		var id, filename, driver, createdAt, status string
		var size int64
		err := db.QueryRow(`SELECT id, filename, db_driver, size_bytes, created_at, status FROM backups ORDER BY created_at DESC LIMIT 1`).
			Scan(&id, &filename, &driver, &size, &createdAt, &status)
		if err == nil {
			latestBackup = BackupRecord{id, filename, driver, size, createdAt, status}
		}
		return nil
	})
	cacheMode := cfg.CacheMode
	if s.cache != nil && s.cache.IsFallbackActive() {
		cacheMode = "sql_cache"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary": map[string]any{
			"totalCodes": totalCodes, "activeCodes": activeCodes,
			"unactivatedCodes": unactivatedCodes, "revokedCodes": revokedCodes,
			"totalBatches": totalBatches, "totalScans": totalScans,
			"forgedIntercepted":  outcomeCounts["FORGED"] + outcomeCounts["RATE_LIMITED"],
			"openHighRiskAlerts": openHighRisk, "riskFlaggedCodes": riskFlaggedCodes,
			"totalSkus": totalSkus, "activeSkus": activeSkus,
			"totalEpcisEvents": totalEpcisEvents,
		},
		"outcomeCounts": outcomeCounts,
		"trend":         trend,
		"geoBreakdown":  topRegions,
		"recentScans":   recentScans,
		"openAlerts":    openAlerts,
		"infrastructure": map[string]any{
			"dbDriver":            cfg.DBDriver,
			"cacheMode":           cacheMode,
			"redisFallbackActive": s.cache != nil && s.cache.IsFallbackActive(),
			"latestBackup":        latestBackup,
		},
	})
}
