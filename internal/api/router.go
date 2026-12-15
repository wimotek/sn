package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wimotek/sn/internal/auth"
	"github.com/wimotek/sn/internal/cache"
	"github.com/wimotek/sn/internal/config"
	sncrypto "github.com/wimotek/sn/internal/crypto"
	"github.com/wimotek/sn/internal/db"
)

type Server struct {
	cfgMgr *config.Manager
	mu     sync.RWMutex
	store  *db.Store
	cache  *cache.Cache
	spa    http.Handler
	commit string
}

func NewServer(cfgMgr *config.Manager, spa http.Handler, commit string) (*Server, error) {
	s := &Server{
		cfgMgr: cfgMgr,
		spa:    spa,
		commit: commit,
	}
	if cfgMgr.IsInitialized() {
		if err := s.initStorage(cfgMgr.Get()); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Server) initStorage(cfg config.Config) error {
	store, err := db.Open(cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		return err
	}
	c := cache.New(cfg.RedisURL, store.DB)
	s.mu.Lock()
	if s.cache != nil {
		_ = s.cache.Close()
	}
	if s.store != nil {
		_ = s.store.Close()
	}
	s.store = store
	s.cache = c
	s.mu.Unlock()
	return nil
}

func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache != nil {
		_ = s.cache.Close()
	}
	if s.store != nil {
		_ = s.store.Close()
	}
}

// StartScheduler runs automated production background jobs:
// - Periodic DB backup with retention pruning
// - Rolling audit log retention pruning
func (s *Server) StartScheduler(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.cfgMgr.IsInitialized() {
				continue
			}
			cfg := s.cfgMgr.Get()
			s.mu.RLock()
			store := s.store
			s.mu.RUnlock()
			if store == nil {
				continue
			}
			backupDir := filepath.Join(s.cfgMgr.DataDir(), "backups")
			if file, size, pruned, err := store.RunBackup(backupDir, cfg.DBBackupRetentionDays); err == nil {
				log.Printf("[sn] scheduled backup completed: %s (%d bytes, pruned=%d)", file, size, pruned)
			}
			cutoff := time.Now().UTC().Add(-time.Duration(cfg.AuditMaxDays) * 24 * time.Hour).Format(time.RFC3339)
			_, _ = store.DB.ExecContext(ctx, `DELETE FROM audit_logs WHERE created_at < ?`, cutoff)
		}
	}
}

func (s *Server) Router() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"initialized": s.cfgMgr.IsInitialized(),
			"commit":      s.commit,
		})
	})

	// Built-in OIDC Provider Discovery
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, auth.DiscoveryDocument(s.cfgMgr.Get().IssuerURL))
	})

	// System bootstrap consumed by the SPA on startup
	mux.HandleFunc("GET /api/system/bootstrap", s.handleBootstrap)

	// Setup Wizard endpoints (locked once initialized)
	mux.HandleFunc("GET /api/setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /api/setup/test-db", s.handleTestDB)
	mux.HandleFunc("POST /api/setup/test-redis", s.handleTestRedis)
	mux.HandleFunc("POST /api/setup/complete", s.handleCompleteSetup)

	// Public verification & GS1 Digital Link Resolver; MCP requires integrations:manage
	mux.HandleFunc("POST /api/verify", s.handleVerifyV2)
	mux.HandleFunc("GET /01/{gtin}/21/{serial}", s.handleGS1Resolver)
	mux.HandleFunc("GET /p/{skuCode}/{serial}", s.handleInternalResolver)
	mux.HandleFunc("POST /api/mcp", s.chainPerm("integrations:manage", s.handleMCP))

	// Authentication & session. Local credentials stay intact; Unified SSO
	// (OIDC 1.0 Authorization Code + PKCE S256) is layered on top via /login.
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("GET /api/invitations/{token}", s.handleInvitationPreview)
	mux.HandleFunc("POST /api/invitations/{token}/accept", s.requireAuth(s.handleAcceptInvitation))

	// Unified SSO relying-party. Every handler emits no-store and bypasses CDN
	// caching. The session token only ever lives in JS memory; the exchange
	// cookie is httpOnly and single-use.
	mux.HandleFunc("GET /login", s.handleRPLogin)
	mux.HandleFunc("GET /auth/callback", s.handleRPCallback)
	mux.HandleFunc("POST /api/auth/sso/exchange", s.handleRPExchange)
	mux.HandleFunc("GET /api/auth/sso/pending", s.handleRPPending)
	mux.HandleFunc("POST /api/auth/sso/bind", s.handleRPBind)
	mux.HandleFunc("POST /api/auth/sso/register", s.handleRPRegister)
	mux.HandleFunc("GET /api/auth/sso/discovery", s.handleRPDiscovery)
	mux.HandleFunc("POST /api/auth/wimotek/login", s.handleRPLegacyLogin)
	mux.HandleFunc("GET /api/auth/me", s.handleRPAuthMe)
	mux.HandleFunc("POST /api/auth/logout", s.handleRPLogout)
	mux.HandleFunc("GET /logout", s.handleRPSLO)

	// Dashboard analytics
	mux.HandleFunc("GET /api/dashboard/stats", s.chainPerm("dashboard:read", s.handleDashboardStats))

	// Codes, generation, EPCIS, import & export
	mux.HandleFunc("GET /api/codes", s.chainPerm("codes:read", s.handleListCodes))
	mux.HandleFunc("GET /api/reference/dealers", s.chainPerm("codes:read", s.handleListDealers))
	mux.HandleFunc("GET /api/reference/skus", s.chainPerm("codes:read", s.handleListSkus))
	mux.HandleFunc("GET /api/reference/skus/export", s.chainPerm("codes:read", s.handleExportSkus))
	mux.HandleFunc("POST /api/reference/skus/import", s.chainPerm("codes:manage", s.handleImportSkus))
	mux.HandleFunc("POST /api/reference/skus/batch-action", s.chainPerm("codes:manage", s.handleBatchActionSkus))
	mux.HandleFunc("POST /api/reference/skus", s.chainPerm("codes:manage", s.handleCreateSku))
	mux.HandleFunc("PATCH /api/reference/skus/{id}", s.chainPerm("codes:manage", s.handleUpdateSku))
	mux.HandleFunc("DELETE /api/reference/skus/{id}", s.chainPerm("codes:manage", s.handleDeleteSku))
	mux.HandleFunc("GET /api/code-schemes", s.chainPerm("codes:read", s.handleGetCodeSchemes))
	mux.HandleFunc("POST /api/code-schemes", s.chainPerm("schemes:write", s.handleCreateCodeScheme))
	mux.HandleFunc("PATCH /api/code-schemes/{id}", s.chainPerm("schemes:write", s.handlePatchCodeScheme))
	mux.HandleFunc("POST /api/code-schemes/{id}/reassign", s.requireAuth(s.handleReassignCodeScheme))
	mux.HandleFunc("DELETE /api/code-schemes/{id}", s.chainPerm("schemes:write", s.handleDeleteCodeScheme))
	mux.HandleFunc("GET /api/code-aliases", s.chainPerm("codes:read", s.handleListAliases))
	mux.HandleFunc("POST /api/code-aliases/import", s.chainPerm("codes:import", s.handleImportAliases))
	mux.HandleFunc("DELETE /api/code-aliases/{alias}", s.chainPerm("codes:manage", s.handleDeleteAlias))
	mux.HandleFunc("POST /api/reference/dealers", s.chainAnyPerm([]string{"codes:manage", "orgs:manage"}, s.handleCreateDealer))
	mux.HandleFunc("PATCH /api/reference/dealers/{id}", s.chainAnyPerm([]string{"codes:manage", "orgs:manage"}, s.handleUpdateDealer))
	mux.HandleFunc("POST /api/reference/dealers/{id}/reassign", s.requireAuth(s.handleReassignDealer))
	mux.HandleFunc("DELETE /api/reference/dealers/{id}", s.chainAnyPerm([]string{"codes:manage", "orgs:manage"}, s.handleDeleteDealer))
	mux.HandleFunc("GET /api/reference/warranty-policies", s.chainPerm("codes:read", s.handleListPolicies))
	mux.HandleFunc("GET /api/reference/changes", s.chainPerm("codes:read", s.handleListMasterDataChanges))
	mux.HandleFunc("GET /api/reference/changes/export", s.chainPerm("codes:read", s.handleExportMasterDataChanges))
	mux.HandleFunc("POST /api/reference/warranty-policies", s.chainPerm("codes:manage", s.handleCreatePolicy))
	mux.HandleFunc("PATCH /api/reference/warranty-policies/{id}", s.chainPerm("codes:manage", s.handleUpdatePolicy))
	mux.HandleFunc("DELETE /api/reference/warranty-policies/{id}", s.chainPerm("codes:manage", s.handleDeletePolicy))
	mux.HandleFunc("POST /api/codes/generate", s.chainPerm("codes:generate", s.handleGenerateCodes))
	mux.HandleFunc("PATCH /api/codes/batch-status", s.chainPerm("codes:manage", s.handleBatchStatus))
	mux.HandleFunc("PATCH /api/codes/{code}/fulfillment", s.chainPerm("codes:manage", s.handleCodeFulfillment))
	mux.HandleFunc("POST /api/codes/batch-fulfillment", s.chainPerm("codes:manage", s.handleBatchFulfillment))
	mux.HandleFunc("GET /api/codes/{code}/detail", s.chainPerm("codes:read", s.handleCodeDetail))
	mux.HandleFunc("POST /api/codes/{code}/epcis", s.chainPerm("codes:manage", s.handleAppendEpcis))
	mux.HandleFunc("POST /api/codes/batch-epcis", s.chainPerm("codes:manage", s.handleBatchEpcis))
	mux.HandleFunc("POST /api/codes/export", s.chainPerm("codes:export", s.handleExportCodes))
	mux.HandleFunc("GET /api/import/template/{type}", s.chainPerm("codes:import", s.handleImportTemplate))
	mux.HandleFunc("POST /api/import/batches", s.chainPerm("codes:import", s.handleImportBatches))
	mux.HandleFunc("POST /api/import/outbound", s.chainPerm("codes:import", s.handleImportOutbound))
	mux.HandleFunc("POST /api/import/epcis", s.chainPerm("codes:import", s.handleImportEpcis))

	// Risk control
	mux.HandleFunc("GET /api/risk/alerts", s.chainPerm("risk:read", s.handleRiskAlerts))
	mux.HandleFunc("PATCH /api/risk/alerts/{id}", s.chainPerm("risk:manage", s.handleRiskAlertUpdate))
	mux.HandleFunc("POST /api/risk/rate-limit/reset", s.chainPerm("risk:manage", s.handleRiskRateLimitReset))

	// Users & RBAC
	mux.HandleFunc("GET /api/users", s.handleRPUsers)
	mux.HandleFunc("DELETE /api/users/{id}/oauth-identities/{identityId}", s.handleRPUnlink)
	mux.HandleFunc("POST /api/users", s.chainPerm("users:manage", s.handleCreateUser))
	mux.HandleFunc("PATCH /api/users/{id}", s.chainPerm("users:manage", s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/users/{id}", s.chainPerm("users:manage", s.handleDeleteUser))
	// Quota tiers (flat user groups). Readable by anyone with users:read,
	// mutable only by users:manage.
	mux.HandleFunc("GET /api/user-groups", s.chainPerm("users:read", s.handleListGroups))
	mux.HandleFunc("POST /api/user-groups", s.chainPerm("users:manage", s.handleCreateGroup))
	mux.HandleFunc("PATCH /api/user-groups/{id}", s.chainPerm("users:manage", s.handleUpdateGroup))
	mux.HandleFunc("DELETE /api/user-groups/{id}", s.chainPerm("users:manage", s.handleDeleteGroup))
	// Organizations (GitHub-style company/team boundaries) — separate from
	// quota tiers and the code-scheme isolation boundary. Any authenticated
	// user can list their own organization (super admin sees all) or create a
	// new organization and become its admin; updating/deleting/inviting is
	// scoped to super admin or that organization's admin/creator.
	mux.HandleFunc("GET /api/organizations", s.requireAuth(s.handleListOrganizations))
	mux.HandleFunc("POST /api/organizations", s.requireAuth(s.handleCreateOrganization))
	mux.HandleFunc("PATCH /api/organizations/{id}", s.orgManageOnly(s.handleUpdateOrganization))
	mux.HandleFunc("DELETE /api/organizations/{id}", s.orgManageOnly(s.handleDeleteOrganization))
	mux.HandleFunc("POST /api/organizations/{id}/transfer-owner", s.orgManageOnly(s.handleTransferOrgOwner))
	mux.HandleFunc("POST /api/organizations/{id}/restore", s.requireAuth(s.handleRestoreOrganization))
	mux.HandleFunc("DELETE /api/organizations/{id}/purge", s.requireAuth(s.handlePurgeOrganization))
	mux.HandleFunc("PATCH /api/organizations/{id}/portal-access", s.requireAuth(s.handleToggleOrgPortalAccess))
	mux.HandleFunc("PUT /api/organizations/{id}/portal", s.requireAuth(s.handleUpdateOrgPortal))
	mux.HandleFunc("POST /api/organizations/{id}/portal/verify-dns", s.requireAuth(s.handleVerifyOrgPortalDNS))
	// Super-admin safe draft code cleanup & archive vault summary
	mux.HandleFunc("GET /api/admin/cleanup/preview", s.requireAuth(s.handleCleanupPreview))
	mux.HandleFunc("POST /api/admin/cleanup/draft-codes", s.requireAuth(s.handleCleanupDraftCodes))
	// Invite-only membership: create/list/revoke invitations for one org. The
	// preview endpoint is public but token-gated, so orgs stay unenumerable.
	mux.HandleFunc("POST /api/organizations/{id}/invitations", s.orgManageOnly(s.handleCreateInvitation))
	mux.HandleFunc("GET /api/organizations/{id}/invitations", s.orgManageOnly(s.handleListInvitations))
	mux.HandleFunc("DELETE /api/organizations/{id}/invitations/{inviteId}", s.orgManageOnly(s.handleRevokeInvitation))

	// Audit & scheduled tasks
	mux.HandleFunc("GET /api/audit", s.chainPerm("audit:read", s.handleAuditLogs))
	mux.HandleFunc("POST /api/audit/prune", s.chainPerm("tasks:manage", s.handleAuditPrune))
	mux.HandleFunc("GET /api/tasks", s.chainAnyPerm([]string{"audit:read", "tasks:manage"}, s.handleListTasks))
	mux.HandleFunc("PATCH /api/tasks/{id}", s.chainPerm("tasks:manage", s.handleUpdateTask))
	mux.HandleFunc("POST /api/tasks/{id}/run", s.chainPerm("tasks:manage", s.handleRunTask))

	// Integrations (platform admin only)
	mux.HandleFunc("GET /api/integrations", s.chainPerm("integrations:manage", s.handleIntegrations))
	mux.HandleFunc("POST /api/integrations/api-keys", s.chainPerm("integrations:manage", s.handleCreateApiKey))
	mux.HandleFunc("DELETE /api/integrations/api-keys/{id}", s.chainPerm("integrations:manage", s.handleDeleteApiKey))
	mux.HandleFunc("POST /api/integrations/webhooks", s.chainPerm("integrations:manage", s.handleCreateWebhook))
	mux.HandleFunc("DELETE /api/integrations/webhooks/{id}", s.chainPerm("integrations:manage", s.handleDeleteWebhook))
	mux.HandleFunc("POST /api/integrations/webhooks/{id}/test", s.chainPerm("integrations:manage", s.handleTestWebhook))

	// System settings (platform admin only)
	mux.HandleFunc("GET /api/settings", s.chainPerm("settings:write", s.handleGetSettings))
	mux.HandleFunc("PUT /api/settings", s.chainPerm("settings:write", s.handleUpdateSettings))

	// Outbound mail relay (SMTP): verify the configuration and deliver a test.
	mux.HandleFunc("POST /api/settings/smtp/test-connection", s.chainPerm("settings:write", s.handleTestSMTPConnection))
	mux.HandleFunc("POST /api/settings/smtp/send-test", s.chainPerm("settings:write", s.handleSendTestSMTPEmail))

	// Never let unmatched /api/* endpoints fall through to the SPA HTML fallback.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "API endpoint not found"})
	})

	// Embedded React SPA
	mux.Handle("/", s.spa)
	return mux
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgMgr.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized": s.cfgMgr.IsInitialized(),
		"siteName":    cfg.SiteName,
		"issuerUrl":   cfg.IssuerURL,
		"dbDriver":    cfg.DBDriver,
		"cacheMode":   cfg.CacheMode,
	})
}

// handleBootstrap exposes only production runtime facts. Simulation presets
// (GeoIP overrides, demo serial codes) live exclusively in the local mock
// server at the workspace root and must never be shipped to a deployment.
func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgMgr.Get()
	portalDomain := strings.TrimSpace(r.URL.Query().Get("portalDomain"))
	if portalDomain == "" {
		portalDomain = r.Header.Get("X-Forwarded-Host")
	}
	if portalDomain == "" {
		portalDomain = r.Host
	}
	orgPortal := s.resolveOrgPortalForHost(portalDomain)
	payload := map[string]any{
		"initialized":       s.cfgMgr.IsInitialized(),
		"simulationMode":    false,
		"siteName":          cfg.SiteName,
		"issuerUrl":         cfg.IssuerURL,
		"allowRegistration": cfg.AllowAnyRegistration && cfg.AllowRegistration,
		"wimotekEnabled":    cfg.OAuth.WimotekEnabled,
	}
	if orgPortal != nil {
		payload["orgPortal"] = orgPortal
	}
	// Organization membership is invite-only. The bootstrap endpoint is public,
	// so it deliberately does NOT enumerate organizations any more.
	writeJSON(w, http.StatusOK, payload)
}

// setupDBRequest accepts the DSN form sent by the Setup Wizard (the single
// source of truth) plus the raw structured fields so the local mock server
// at the workspace root — which stores its own settings — keeps working.
type setupDBRequest struct {
	Driver string `json:"driver"`
	DSN    string `json:"dsn"`
	// Structured MySQL fields (mirrored by the wizard for compatibility).
	DBHost     string `json:"dbHost"`
	DBPort     string `json:"dbPort"`
	DBName     string `json:"dbName"`
	DBUser     string `json:"dbUser"`
	DBPass     string `json:"dbPass"`
	SQLitePath string `json:"sqlitePath"`
}

// resolveDSN derives the connection DSN from the request payload.
func (r setupDBRequest) resolveDSN() string {
	if dsn := strings.TrimSpace(r.DSN); dsn != "" {
		return dsn
	}
	if strings.EqualFold(r.Driver, "sqlite3") {
		if p := strings.TrimSpace(r.SQLitePath); p != "" {
			return p
		}
		return ""
	}
	if strings.EqualFold(r.Driver, "mysql") && r.DBHost != "" {
		port := strings.TrimSpace(r.DBPort)
		if port == "" {
			port = "3306"
		}
		user := strings.TrimSpace(r.DBUser)
		if user == "" {
			user = "sn_user"
		}
		name := strings.TrimSpace(r.DBName)
		if name == "" {
			name = "sn_prod"
		}
		return fmt.Sprintf("%s:%s@tcp(%s:%s)/%s", user, r.DBPass, r.DBHost, port, name)
	}
	return ""
}

func (s *Server) handleTestDB(w http.ResponseWriter, r *http.Request) {
	if s.cfgMgr.IsInitialized() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "already initialized"})
		return
	}
	var req setupDBRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	dsn := req.resolveDSN()
	if req.Driver == "sqlite3" && dsn == "" {
		dsn = filepath.Join(s.cfgMgr.DataDir(), "sn.db")
	}
	if dsn == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "no database target provided"})
		return
	}
	testStore, err := db.Open(req.Driver, dsn)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = testStore.Close()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"driver":  req.Driver,
		"message": "Database connection successful",
	})
}

func (s *Server) handleTestRedis(w http.ResponseWriter, r *http.Request) {
	if s.cfgMgr.IsInitialized() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "already initialized"})
		return
	}
	var req struct {
		RedisURL string `json:"redisUrl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	c := cache.New(req.RedisURL, nil)
	defer c.Close()
	if c.IsFallbackActive() {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       false,
			"fallback": "sql_cache",
			"message":  "Redis unavailable, SQL Cache fallback is active",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"mode":    "redis",
		"message": "Redis connection successful",
	})
}

func (s *Server) handleCompleteSetup(w http.ResponseWriter, r *http.Request) {
	if s.cfgMgr.IsInitialized() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "system is already initialized and locked"})
		return
	}
	var req struct {
		SiteName      string `json:"siteName"`
		IssuerURL     string `json:"issuerUrl"`
		DBDriver      string `json:"dbDriver"`
		DBDSN         string `json:"dsn"`
		DBDSNLegacy   string `json:"dbDsn"` // legacy field name, kept for compatibility
		CacheMode     string `json:"cacheMode"`
		RedisURL      string `json:"redisUrl"`
		AdminUsername string `json:"adminUsername"`
		AdminEmail    string `json:"adminEmail"`
		AdminPassword string `json:"adminPassword"`
		// Structured fields (same semantics as setupDBRequest).
		DBHost     string `json:"dbHost"`
		DBPort     string `json:"dbPort"`
		DBName     string `json:"dbName"`
		DBUser     string `json:"dbUser"`
		DBPass     string `json:"dbPass"`
		SQLitePath string `json:"sqlitePath"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if strings.TrimSpace(req.AdminUsername) == "" || len(req.AdminPassword) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "admin username required and password must be >= 8 characters"})
		return
	}
	next := s.cfgMgr.Get()
	if req.SiteName != "" {
		next.SiteName = req.SiteName
	}
	if req.IssuerURL != "" {
		next.IssuerURL = strings.TrimRight(req.IssuerURL, "/")
	}
	next.DBDriver = req.DBDriver
	// Resolve the DSN: explicit field wins, otherwise fall back to the
	// structured host/port/db/user/pass fields the wizard also sends.
	dbDsn := strings.TrimSpace(req.DBDSN)
	if dbDsn == "" {
		dbDsn = strings.TrimSpace(req.DBDSNLegacy)
	}
	if dbDsn == "" {
		dbDsn = setupDBRequest{
			Driver: req.DBDriver, DSN: "",
			DBHost: req.DBHost, DBPort: req.DBPort, DBName: req.DBName,
			DBUser: req.DBUser, DBPass: req.DBPass, SQLitePath: req.SQLitePath,
		}.resolveDSN()
	}
	if req.DBDriver == "sqlite3" && dbDsn == "" {
		next.DBDSN = filepath.Join(s.cfgMgr.DataDir(), "sn.db")
	} else if dbDsn != "" {
		next.DBDSN = dbDsn
	}
	if next.DBDSN == "" && req.DBDriver != "sqlite3" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "database target is required for " + req.DBDriver})
		return
	}
	next.CacheMode = req.CacheMode
	next.RedisURL = req.RedisURL

	if err := s.initStorage(next); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "database initialization failed: " + err.Error()})
		return
	}
	hash, err := auth.HashPassword(req.AdminPassword)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to hash password"})
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.store.DB.ExecContext(r.Context(),
		`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, status, provider, created_at)
		 VALUES (?, ?, ?, ?, ?, 'super_admin', '["*"]', 'active', 'local', ?)`,
		"usr-super-admin", req.AdminUsername, req.AdminEmail, "Super Admin", hash, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create super admin"})
		return
	}
	if err := s.cfgMgr.CompleteSetup(next); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}

	// Issue a session for the freshly created super admin so the SPA can
	// transition straight into the console without a second login round-trip.
	cfg := s.cfgMgr.Get()
	nowUnix := time.Now().Unix()
	token, err := auth.SignToken(auth.Claims{
		Sub:         "usr-super-admin",
		Username:    req.AdminUsername,
		Role:        "super_admin",
		Permissions: []string{"*"},
		Iat:         nowUnix,
		Exp:         nowUnix + int64(sessionTTL.Seconds()),
		Iss:         cfg.IssuerURL,
	}, cfg.SessionSecret)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to issue session token"})
		return
	}
	setSessionCookie(w, r, token)

	writeJSON(w, http.StatusOK, map[string]any{
		"initialized": true,
		"locked":      true,
		"token":       token,
		"user": map[string]any{
			"id":          "usr-super-admin",
			"username":    req.AdminUsername,
			"email":       req.AdminEmail,
			"displayName": "Super Admin",
			"role":        "super_admin",
			"permissions": []string{"*"},
			"status":      "active",
			"provider":    "local",
			"createdAt":   now,
			"lastLoginAt": nil,
		},
	})
}

func wantsJSONResponse(r *http.Request) bool {
	accept := strings.ToLower(r.Header.Get("Accept"))
	return strings.Contains(accept, "application/json") && !strings.Contains(accept, "text/html")
}

func (s *Server) handleGS1Resolver(w http.ResponseWriter, r *http.Request) {
	gtin := r.PathValue("gtin")
	serial := r.PathValue("serial")
	cfg := s.cfgMgr.Get()
	formatted, valid := sncrypto.ResolveSerial(serial, cfg.CodeHMACKey, cryptoSchemes(cfg))
	if !wantsJSONResponse(r) {
		target := formatted
		if target == "" {
			target = serial
		}
		http.Redirect(w, r, "/?verify="+url.QueryEscape(target), http.StatusFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"gs1:gtin":      gtin,
		"gs1:serial":    serial,
		"sn:code":       formatted,
		"validChecksum": valid,
		"linkset": []map[string]string{
			{"rel": "gs1:certificationInfo", "href": s.cfgMgr.Get().IssuerURL + "/api/verify"},
			{"rel": "gs1:traceability", "href": s.cfgMgr.Get().IssuerURL + "/api/epcis/" + formatted},
		},
	})
}

// handleInternalResolver is the product-link resolver for internal-identity
// products (no GS1-registered GTIN). Browser scans redirect straight to the
// public verification page (/?verify=...) so phone cameras verify in one scan.
func (s *Server) handleInternalResolver(w http.ResponseWriter, r *http.Request) {
	skuCode := r.PathValue("skuCode")
	serial := r.PathValue("serial")
	cfg := s.cfgMgr.Get()
	formatted, valid := sncrypto.ResolveSerial(serial, cfg.CodeHMACKey, cryptoSchemes(cfg))
	if !wantsJSONResponse(r) {
		target := formatted
		if target == "" {
			target = serial
		}
		http.Redirect(w, r, "/?verify="+url.QueryEscape(target), http.StatusFound)
		return
	}

	resolvedSku := ""
	var found int
	_ = s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COALESCE(sku_code,''), COUNT(*) FROM serial_codes WHERE code=? AND COALESCE(sku_code,'')=?`, formatted, skuCode).
			Scan(&resolvedSku, &found)
	})
	skuMatch := found > 0

	writeJSON(w, http.StatusOK, map[string]any{
		"sn:skuCode":    skuCode,
		"sn:serial":     serial,
		"sn:code":       formatted,
		"validChecksum": valid,
		"skuMatch":      skuMatch,
		"identity":      "internal",
		"linkset": []map[string]string{
			{"rel": "sn:certificationInfo", "href": s.cfgMgr.Get().IssuerURL + "/api/verify"},
			{"rel": "sn:traceability", "href": s.cfgMgr.Get().IssuerURL + "/api/epcis/" + formatted},
		},
	})
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request, _ *AuthedRequest) {
	var rpc struct {
		JSONRPC string         `json:"jsonrpc"`
		ID      any            `json:"id"`
		Method  string         `json:"method"`
		Params  map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "error": map[string]any{"code": -32700, "message": "Parse error"}})
		return
	}
	switch rpc.Method {
	case "tools/list":
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      rpc.ID,
			"result": map[string]any{
				"tools": []map[string]any{
					{"name": "verify_sn_code", "description": "Verify an anti-counterfeit SN serial code or GS1 Digital Link URI"},
					{"name": "query_epcis_events", "description": "Fetch OpenEPCIS 2.0 traceability timeline for a serial code"},
				},
			},
		})
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0",
			"id":      rpc.ID,
			"result":  map[string]any{"status": "ok", "method": rpc.Method},
		})
	}
}

func extractClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
