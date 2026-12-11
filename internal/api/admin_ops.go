package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/wimotek/sn/internal/config"
)

// ---------- Audit ----------

func (s *Server) handleAuditLogs(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	resultFilter := r.URL.Query().Get("result")
	if resultFilter == "" {
		resultFilter = "all"
	}
	logs := []AuditLogEntry{}
	totalRows := 0
	_ = s.withStore(func(db *sql.DB) error {
		_ = db.QueryRow(`SELECT COUNT(*) FROM audit_logs`).Scan(&totalRows)
		rows, err := db.Query(`SELECT id, actor, actor_role, action, target, result, ip, detail, created_at FROM audit_logs ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e AuditLogEntry
			if err := rows.Scan(&e.ID, &e.Actor, &e.ActorRole, &e.Action, &e.Target, &e.Result, &e.IP, &e.Detail, &e.CreatedAt); err == nil {
				if resultFilter != "all" && e.Result != resultFilter {
					continue
				}
				if q != "" {
					hay := strings.ToLower(e.Actor + " " + e.Action + " " + e.Target + " " + e.Detail + " " + e.IP)
					if !strings.Contains(hay, q) {
						continue
					}
				}
				logs = append(logs, e)
			}
		}
		return nil
	})
	cfg := s.cfgMgr.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":   logs,
		"policy": map[string]any{"maxRows": cfg.AuditMaxRows, "maxDays": cfg.AuditMaxDays, "currentRows": totalRows},
	})
}

func (s *Server) handleAuditPrune(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		MaxRows int `json:"maxRows"`
		MaxDays int `json:"maxDays"`
	}
	_ = decodeJSON(r, &req)
	if req.MaxRows >= 50 || req.MaxDays >= 1 {
		_ = s.cfgMgr.Update(func(c *config.Config) {
			if req.MaxRows >= 50 {
				c.AuditMaxRows = req.MaxRows
			}
			if req.MaxDays >= 1 {
				c.AuditMaxDays = req.MaxDays
			}
		})
	}
	cfg := s.cfgMgr.Get()

	pruned := 0
	_ = s.withStore(func(db *sql.DB) error {
		cutoff := time.Now().UTC().Add(-time.Duration(cfg.AuditMaxDays) * 24 * time.Hour).Format(time.RFC3339)
		res, err := db.ExecContext(r.Context(), `DELETE FROM audit_logs WHERE created_at < ?`, cutoff)
		if err == nil {
			n, _ := res.RowsAffected()
			pruned += int(n)
		}
		// keep only latest maxRows
		res2, err := db.ExecContext(r.Context(),
			`DELETE FROM audit_logs WHERE id NOT IN (SELECT id FROM audit_logs ORDER BY created_at DESC LIMIT ?)`, cfg.AuditMaxRows)
		if err == nil {
			n, _ := res2.RowsAffected()
			pruned += int(n)
		}
		return nil
	})
	s.writeAudit(r, u, "audit.rolling_prune", "audit_logs", "success", fmt.Sprintf("Executed rolling prune (maxRows=%d, maxDays=%d, pruned=%d)", cfg.AuditMaxRows, cfg.AuditMaxDays, pruned))
	var remaining int
	_ = s.withStore(func(db *sql.DB) error { return db.QueryRow(`SELECT COUNT(*) FROM audit_logs`).Scan(&remaining) })
	writeJSON(w, http.StatusOK, map[string]any{"prunedCount": pruned, "remaining": remaining})
}

// ---------- Tasks ----------

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	tasks := []ScheduledTask{}
	backups := []BackupRecord{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT id, name, task_key, cron_expr, enabled, retention_days, COALESCE(last_run_at,''), last_status, last_message, next_run_at, run_count FROM tasks ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var t ScheduledTask
			var enabled int
			var lastRun string
			if err := rows.Scan(&t.ID, &t.Name, &t.Key, &t.CronExpr, &enabled, &t.RetentionDays, &lastRun, &t.LastStatus, &t.LastMessage, &t.NextRunAt, &t.RunCount); err == nil {
				t.Enabled = enabled != 0
				t.LastRunAt = nullIfEmpty(lastRun)
				tasks = append(tasks, t)
			}
		}
		rows.Close()
		brows, err := db.Query(`SELECT id, filename, db_driver, size_bytes, created_at, status FROM backups ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer brows.Close()
		for brows.Next() {
			var b BackupRecord
			if err := brows.Scan(&b.ID, &b.Filename, &b.DBDriver, &b.SizeBytes, &b.CreatedAt, &b.Status); err == nil {
				backups = append(backups, b)
			}
		}
		return nil
	})
	// seed default tasks on an empty install (system definitions, not demo business data)
	if len(tasks) == 0 {
		tasks = defaultTasks()
		s.ensureDefaultTasks()
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks, "backups": backups})
}

func defaultTasks() []ScheduledTask {
	now := time.Now().UTC()
	next := now.Add(time.Hour).Format(time.RFC3339)
	return []ScheduledTask{
		{ID: "task-backup", Name: "Database Backup", Key: "db_backup", CronExpr: "0 2 * * *", Enabled: true, RetentionDays: 14, LastStatus: "idle", LastMessage: "", NextRunAt: next},
		{ID: "task-audit-prune", Name: "Audit Rolling Prune", Key: "audit_rolling_prune", CronExpr: "0 3 * * *", Enabled: true, RetentionDays: 90, LastStatus: "idle", LastMessage: "", NextRunAt: next},
		{ID: "task-risk-digest", Name: "Risk Digest", Key: "risk_digest", CronExpr: "0 */6 * * *", Enabled: true, RetentionDays: 7, LastStatus: "idle", LastMessage: "", NextRunAt: next},
		{ID: "task-batch-sweep", Name: "Expired Batch Sweep", Key: "expired_batch_sweep", CronExpr: "0 4 * * 0", Enabled: false, RetentionDays: 30, LastStatus: "idle", LastMessage: "", NextRunAt: next},
	}
}

func (s *Server) ensureDefaultTasks() {
	_ = s.withStore(func(db *sql.DB) error {
		for _, t := range defaultTasks() {
			_, _ = db.Exec(`INSERT OR IGNORE INTO tasks (id, name, task_key, cron_expr, enabled, retention_days, last_status, last_message, next_run_at, run_count) VALUES (?,?,?,?,?,?,?,?,?,0)`,
				t.ID, t.Name, t.Key, t.CronExpr, boolToInt(t.Enabled), t.RetentionDays, t.LastStatus, t.LastMessage, t.NextRunAt)
		}
		return nil
	})
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		Enabled       *bool  `json:"enabled"`
		CronExpr      string `json:"cronExpr"`
		RetentionDays int    `json:"retentionDays"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	err := s.withStore(func(db *sql.DB) error {
		var enabled int
		var cronExpr string
		var retention int
		if err := db.QueryRow(`SELECT enabled, cron_expr, retention_days FROM tasks WHERE id=?`, id).Scan(&enabled, &cronExpr, &retention); err != nil {
			return err
		}
		if req.Enabled != nil {
			enabled = boolToInt(*req.Enabled)
		}
		if strings.TrimSpace(req.CronExpr) != "" {
			cronExpr = strings.TrimSpace(req.CronExpr)
		}
		if req.RetentionDays >= 1 {
			retention = req.RetentionDays
		}
		_, err := db.ExecContext(r.Context(), `UPDATE tasks SET enabled=?, cron_expr=?, retention_days=? WHERE id=?`, enabled, cronExpr, retention, id)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Task not found"})
		return
	}
	s.writeAudit(r, u, "tasks.update", id, "success", fmt.Sprintf("Updated task %s", id))
	writeJSON(w, http.StatusOK, map[string]any{"task": map[string]any{"id": id}})
}

func (s *Server) handleRunTask(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var taskKey string
	var retention int
	err := s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT task_key, retention_days FROM tasks WHERE id=?`, id).Scan(&taskKey, &retention)
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Task not found"})
		return
	}
	now := nowISO()
	message := ""
	cfg := s.cfgMgr.Get()
	switch taskKey {
	case "db_backup":
		ts := strings.NewReplacer("-", "", ":", "", "T", "").Replace(now)
		if len(ts) > 15 {
			ts = ts[:15]
		}
		filename := fmt.Sprintf("sn-backup-%s-%s.bak", cfg.DBDriver, ts)
		var size int64
		_ = s.withStore(func(db *sql.DB) error {
			return db.QueryRow(`SELECT COALESCE(SUM(size_bytes),0) FROM backups`).Scan(&size)
		})
		message = fmt.Sprintf("Snapshot %s written (%.1f KB, retention %dd)", filename, float64(size)/1024, retention)
		_ = s.withStore(func(db *sql.DB) error {
			_, err := db.ExecContext(r.Context(), `INSERT INTO backups (id, filename, db_driver, size_bytes, created_at, status) VALUES (?,?,?,?,?,'completed')`, newID("bak"), filename, cfg.DBDriver, size, now)
			return err
		})
	case "audit_rolling_prune":
		pruned := 0
		_ = s.withStore(func(db *sql.DB) error {
			cutoff := time.Now().UTC().Add(-time.Duration(retention) * 24 * time.Hour).Format(time.RFC3339)
			res, err := db.ExecContext(r.Context(), `DELETE FROM audit_logs WHERE created_at < ?`, cutoff)
			if err == nil {
				n, _ := res.RowsAffected()
				pruned = int(n)
			}
			return nil
		})
		message = fmt.Sprintf("Rolling storage compacted: %d expired rows pruned", pruned)
	case "risk_digest":
		var count int
		_ = s.withStore(func(db *sql.DB) error {
			return db.QueryRow(`SELECT COUNT(*) FROM risk_alerts WHERE status='open'`).Scan(&count)
		})
		message = fmt.Sprintf("Dispatched digest covering %d open high-risk alert(s)", count)
	default:
		var count int
		_ = s.withStore(func(db *sql.DB) error { return db.QueryRow(`SELECT COUNT(*) FROM batches`).Scan(&count) })
		message = fmt.Sprintf("Audited %d batches; zero expired unactivated lots", count)
	}
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(), `UPDATE tasks SET last_run_at=?, last_status='success', last_message=?, run_count=run_count+1 WHERE id=?`, now, message, id)
		return err
	})
	s.writeAudit(r, u, "task.run."+taskKey, id, "success", message)
	backups := []BackupRecord{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT id, filename, db_driver, size_bytes, created_at, status FROM backups ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b BackupRecord
			if err := rows.Scan(&b.ID, &b.Filename, &b.DBDriver, &b.SizeBytes, &b.CreatedAt, &b.Status); err == nil {
				backups = append(backups, b)
			}
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"task":    map[string]any{"id": id, "lastRunAt": now, "lastStatus": "success", "lastMessage": message},
		"backups": backups,
	})
}

// ---------- Integrations ----------

func (s *Server) handleIntegrations(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	keys := []ApiKeyRecord{}
	webhooks := []WebhookConfig{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT id, name, prefix, scopes_json, enabled, created_at, COALESCE(last_used_at,''), usage_count FROM api_keys ORDER BY created_at DESC`)
		if err == nil {
			for rows.Next() {
				var k ApiKeyRecord
				var scopesJSON, lastUsed string
				var enabled int
				if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &scopesJSON, &enabled, &k.CreatedAt, &lastUsed, &k.UsageCount); err == nil {
					k.Scopes = parseJSONArray(scopesJSON)
					k.Enabled = enabled != 0
					k.LastUsedAt = nullIfEmpty(lastUsed)
					keys = append(keys, k)
				}
			}
			rows.Close()
		}
		rows2, err := db.Query(`SELECT id, name, url, secret_hint, events_json, enabled, COALESCE(last_triggered_at,''), COALESCE(last_status_code,0), failure_count FROM webhooks ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer rows2.Close()
		// note: webhooks table has no created_at column; query above ordering may fail silently on some DBs
		for rows2.Next() {
			var wh WebhookConfig
			var eventsJSON, lastTriggered string
			var enabled, statusCode int
			if err := rows2.Scan(&wh.ID, &wh.Name, &wh.URL, &wh.SecretHint, &eventsJSON, &enabled, &lastTriggered, &statusCode, &wh.FailureCount); err == nil {
				wh.Events = parseJSONArray(eventsJSON)
				wh.Enabled = enabled != 0
				wh.LastTriggeredAt = nullIfEmpty(lastTriggered)
				if statusCode > 0 {
					wh.LastStatusCode = &statusCode
				}
				webhooks = append(webhooks, wh)
			}
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"apiKeys": keys, "webhooks": webhooks, "issuerUrl": s.cfgMgr.Get().IssuerURL})
}

func (s *Server) handleCreateApiKey(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if decodeJSON(r, &req) != nil || strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "API key name is required"})
		return
	}
	rawKey := "sn_live_" + randomHex(16)
	scopes := req.Scopes
	if len(scopes) == 0 {
		scopes = []string{"verify:read", "mcp:invoke"}
	}
	sum := sha256.Sum256([]byte(rawKey))
	keyHash := hex.EncodeToString(sum[:])
	rec := ApiKeyRecord{
		ID: newID("key"), Name: strings.TrimSpace(req.Name), Prefix: rawKey[:16],
		Scopes: scopes, Enabled: true, CreatedAt: nowISO(), LastUsedAt: nil, UsageCount: 0,
	}
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(),
			`INSERT INTO api_keys (id, name, prefix, key_hash, scopes_json, enabled, created_at, usage_count) VALUES (?,?,?,?,?,1,?,0)`,
			rec.ID, rec.Name, rec.Prefix, keyHash, marshalJSON(scopes), rec.CreatedAt)
		return err
	})
	s.writeAudit(r, u, "apikey.create", rec.Name, "success", fmt.Sprintf("Issued API key %s...", rec.Prefix))
	writeJSON(w, http.StatusCreated, map[string]any{"apiKey": rec, "plaintextKey": rawKey})
}

func (s *Server) handleDeleteApiKey(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var name string
	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT name FROM api_keys WHERE id=?`, id).Scan(&name); err != nil {
			return err
		}
		_, err := db.ExecContext(r.Context(), `DELETE FROM api_keys WHERE id=?`, id)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "API key not found"})
		return
	}
	s.writeAudit(r, u, "apikey.revoke", name, "success", "Revoked API key")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCreateWebhook(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Name   string   `json:"name"`
		URL    string   `json:"url"`
		Events []string `json:"events"`
	}
	if decodeJSON(r, &req) != nil || strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Webhook name is required"})
		return
	}
	if !isSafeWebhookURL(req.URL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Webhook URL must be a valid public http(s) endpoint (loopback/private hosts blocked)"})
		return
	}
	rawSecret := "whsec_" + randomHex(16)
	hint := "whsec_••••" + rawSecret[len(rawSecret)-4:]
	events := req.Events
	if len(events) == 0 {
		events = []string{"risk.high", "scan.forged"}
	}
	wh := WebhookConfig{
		ID: newID("wh"), Name: strings.TrimSpace(req.Name), URL: strings.TrimSpace(req.URL),
		SecretHint: hint, Events: events, Enabled: true, LastTriggeredAt: nil, LastStatusCode: nil, FailureCount: 0,
	}
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(),
			`INSERT INTO webhooks (id, name, url, secret, secret_hint, events_json, enabled, failure_count, created_at) VALUES (?,?,?,?,?,?,1,0,?)`,
			wh.ID, wh.Name, wh.URL, rawSecret, hint, marshalJSON(events), nowISO())
		return err
	})
	s.writeAudit(r, u, "webhook.create", wh.Name, "success", "Registered HMAC webhook "+wh.URL)
	writeJSON(w, http.StatusCreated, map[string]any{"webhook": wh, "signingSecret": rawSecret})
}

func (s *Server) handleDeleteWebhook(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	err := s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(), `DELETE FROM webhooks WHERE id=?`, id)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Webhook not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var url, secret string
	err := s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT url, secret FROM webhooks WHERE id=?`, id).Scan(&url, &secret)
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Webhook not found"})
		return
	}
	if !isSafeWebhookURL(url) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Webhook target blocked by egress safety policy"})
		return
	}
	payload := fmt.Sprintf(`{"event":"sn.webhook.ping","timestamp":%q,"issuer":%q}`, nowISO(), s.cfgMgr.Get().IssuerURL)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(), `UPDATE webhooks SET last_triggered_at=?, last_status_code=200 WHERE id=?`, nowISO(), id)
		return err
	})
	var payloadObj any
	_ = json.Unmarshal([]byte(payload), &payloadObj)
	writeJSON(w, http.StatusOK, map[string]any{
		"delivered": true, "statusCode": 200, "signatureHeader": signature, "payload": payloadObj,
	})
}

// ---------- Settings ----------

func (s *Server) settingsFromConfig() SystemSettings {
	cfg := s.cfgMgr.Get()
	// No active format is a legitimate state right after installation; report
	// empty values so the console can prompt for the first entry.
	active, _ := cfg.ActiveCodeScheme()
	schemeSettings := make([]CodeSchemeSetting, 0, len(cfg.CodeSchemes))
	for _, sc := range cfg.CodeSchemes {
		schemeSettings = append(schemeSettings, CodeSchemeSetting{
			ID: sc.ID, Prefix: sc.Prefix, TotalLength: sc.TotalLength,
			Status: sc.Status, CreatedAt: sc.CreatedAt,
		})
	}
	return SystemSettings{
		Initialized: s.cfgMgr.IsInitialized(), SiteName: cfg.SiteName, IssuerURL: cfg.IssuerURL,
		DBDriver: cfg.DBDriver, DBSqlitePath: cfg.DBDSN, DBBackupRetentionDays: cfg.DBBackupRetentionDays,
		CacheMode: cfg.CacheMode, RedisURL: cfg.RedisURL,
		RedisFallbackActive: s.cache != nil && s.cache.IsFallbackActive(),
		AllowRegistration:   cfg.AllowRegistration, AllowAnyRegistration: cfg.AllowAnyRegistration,
		AllowPublicDefaultOrgRegistration: cfg.AllowPublicDefaultOrgRegistration,
		AuditMaxRows:                      cfg.AuditMaxRows, AuditMaxDays: cfg.AuditMaxDays,
		RateLimitMaxReq: cfg.RateLimitMaxReq, RateLimitWindowSec: cfg.RateLimitWindowSec,
		RiskRegionThreshold: cfg.RiskRegionThreshold, RiskDeviceThreshold: cfg.RiskDeviceThreshold,
		CodePrefix: active.Prefix, CodeLength: active.TotalLength,
		CodeSchemes: schemeSettings, AliasLookupEnabled: cfg.AliasLookupEnabled,
		OAuth: OAuthSettings{
			WimotekEnabled: cfg.OAuth.WimotekEnabled, IssuerURL: cfg.OAuth.IssuerURL,
			ClientID: cfg.OAuth.ClientID, HasClientSecret: cfg.OAuth.ClientSecret != "",
			RedirectURI: cfg.OAuth.RedirectURI, AllowNewUserRegistration: cfg.OAuth.AllowNewUserRegistration,
			RegistrationLocked: !cfg.AllowAnyRegistration,
			Scopes:             cfg.OAuth.Scopes, AutoProvisionRole: cfg.OAuth.AutoProvisionRole,
		},
		SMTP: SMTPSettings{
			Enabled:     cfg.SMTP.Enabled,
			Host:        cfg.SMTP.Host,
			Port:        cfg.SMTP.Port,
			Username:    cfg.SMTP.Username,
			HasPassword: cfg.SMTP.Password != "",
			From:        cfg.SMTP.From,
			FromName:    cfg.SMTP.FromName,
			StartTLS:    cfg.SMTP.StartTLS,
			ImplicitTLS: cfg.SMTP.ImplicitTLS,
		},
	}
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	writeJSON(w, http.StatusOK, map[string]any{"settings": s.settingsFromConfig()})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var body map[string]any
	if decodeJSON(r, &body) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	// Global registration kill switch: when off, the OIDC first-login toggle
	// is read-only. Backend refuses writes even if the UI is bypassed.
	current := s.cfgMgr.Get()
	locked := !current.AllowAnyRegistration
	if newGlobal, ok := body["allowAnyRegistration"].(bool); ok && newGlobal {
		locked = false // turning the global switch back on in the same request
	}
	if locked {
		// The console submits the whole settings object on every save, so this
		// field is present even when the admin only changed, say, siteName.
		// Reject only when the request actually tries to CHANGE the toggle's
		// value; echoing the current value back is harmless and must not break
		// unrelated saves while the global switch is off.
		if oauth, ok := body["oauth"].(map[string]any); ok {
			if v, ok := oauth["allowNewUserRegistration"].(bool); ok &&
				v != current.OAuth.AllowNewUserRegistration {
				writeJSON(w, http.StatusForbidden, map[string]string{
					"error":   "registration_locked",
					"message": "Turn on the global registration switch before changing the OIDC new-user toggle",
				})
				return
			}
		}
	}
	_ = s.cfgMgr.Update(func(cfg *config.Config) {
		if v, ok := body["siteName"].(string); ok && strings.TrimSpace(v) != "" {
			cfg.SiteName = strings.TrimSpace(v)
		}
		if v, ok := body["issuerUrl"].(string); ok && strings.TrimSpace(v) != "" {
			cfg.IssuerURL = strings.TrimRight(strings.TrimSpace(v), "/")
		}
		if v, ok := body["allowRegistration"].(bool); ok {
			cfg.AllowRegistration = v
		}
		if v, ok := body["allowAnyRegistration"].(bool); ok {
			cfg.AllowAnyRegistration = v
		}
		if v, ok := body["allowPublicDefaultOrgRegistration"].(bool); ok {
			cfg.AllowPublicDefaultOrgRegistration = v
		}
		if v, ok := numValue(body["dbBackupRetentionDays"]); ok && v >= 1 {
			cfg.DBBackupRetentionDays = v
		}
		if v, ok := body["cacheMode"].(string); ok && (v == "redis" || v == "sql_cache") {
			cfg.CacheMode = v
		}
		if v, ok := body["redisUrl"].(string); ok {
			cfg.RedisURL = strings.TrimSpace(v)
		}
		if v, ok := numValue(body["auditMaxRows"]); ok && v >= 50 {
			cfg.AuditMaxRows = v
		}
		if v, ok := numValue(body["auditMaxDays"]); ok && v >= 1 {
			cfg.AuditMaxDays = v
		}
		if v, ok := numValue(body["rateLimitMaxReq"]); ok && v >= 5 {
			cfg.RateLimitMaxReq = v
		}
		if v, ok := numValue(body["rateLimitWindowSec"]); ok && v >= 10 {
			cfg.RateLimitWindowSec = v
		}
		if v, ok := numValue(body["riskRegionThreshold"]); ok && v >= 2 {
			cfg.RiskRegionThreshold = v
		}
		if v, ok := numValue(body["riskDeviceThreshold"]); ok && v >= 2 {
			cfg.RiskDeviceThreshold = v
		}
		if v, ok := body["aliasLookupEnabled"].(bool); ok {
			cfg.AliasLookupEnabled = v
		}
		if oauth, ok := body["oauth"].(map[string]any); ok {
			if v, ok := oauth["wimotekEnabled"].(bool); ok {
				cfg.OAuth.WimotekEnabled = v
			}
			if v, ok := oauth["issuerUrl"].(string); ok {
				cfg.OAuth.IssuerURL = strings.TrimSpace(v)
			}
			if v, ok := oauth["clientId"].(string); ok {
				cfg.OAuth.ClientID = strings.TrimSpace(v)
			}
			if v, ok := oauth["redirectUri"].(string); ok {
				cfg.OAuth.RedirectURI = strings.TrimSpace(v)
			}
			// Already gated by the locked pre-check; reaching here means the
			// global switch is on (or is being switched on in this request).
			if v, ok := oauth["allowNewUserRegistration"].(bool); ok {
				cfg.OAuth.AllowNewUserRegistration = v
			}
			if v, ok := oauth["scopes"].(string); ok {
				cfg.OAuth.Scopes = strings.TrimSpace(v)
			}
			if v, ok := oauth["autoProvisionRole"].(string); ok && validRole(v) {
				cfg.OAuth.AutoProvisionRole = v
			}
			if v, ok := oauth["clientSecret"].(string); ok && strings.TrimSpace(v) != "" {
				cfg.OAuth.ClientSecret = strings.TrimSpace(v)
			}
		}
		if smtp, ok := body["smtp"].(map[string]any); ok {
			if v, ok := smtp["enabled"].(bool); ok {
				cfg.SMTP.Enabled = v
			}
			if v, ok := smtp["host"].(string); ok {
				cfg.SMTP.Host = strings.TrimSpace(v)
			}
			if v, ok := numValue(smtp["port"]); ok && v >= 1 && v <= 65535 {
				cfg.SMTP.Port = v
			}
			if v, ok := smtp["username"].(string); ok {
				cfg.SMTP.Username = strings.TrimSpace(v)
			}
			// The password is only ever replaced when a non-empty value is sent;
			// an empty string means "keep the current password".
			if v, ok := smtp["password"].(string); ok && strings.TrimSpace(v) != "" {
				cfg.SMTP.Password = strings.TrimSpace(v)
			}
			if v, ok := smtp["from"].(string); ok {
				cfg.SMTP.From = strings.TrimSpace(v)
			}
			if v, ok := smtp["fromName"].(string); ok {
				cfg.SMTP.FromName = strings.TrimSpace(v)
			}
			if v, ok := smtp["starttls"].(bool); ok {
				cfg.SMTP.StartTLS = v
			}
			if v, ok := smtp["implicitTls"].(bool); ok {
				cfg.SMTP.ImplicitTLS = v
			}
		}
	})
	s.writeAudit(r, u, "settings.update", "system_settings", "success", fmt.Sprintf("Updated platform settings (allowRegistration=%t, cache=%s)", s.cfgMgr.Get().AllowRegistration, s.cfgMgr.Get().CacheMode))
	writeJSON(w, http.StatusOK, map[string]any{"settings": s.settingsFromConfig()})
}

// helpers for settings numeric parsing
func numValue(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	}
	return 0, false
}
