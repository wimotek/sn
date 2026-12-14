package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// envBoolOverride returns (value, true) only when the variable is explicitly
// set. Deployment env is authoritative for these two behaviour toggles; when
// unset, config.json (admin UI) wins.
func envBoolOverride(key string) (bool, bool) {
	raw, ok := os.LookupEnv(key)
	if !ok {
		return false, false
	}
	v, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, false
	}
	return v, true
}

func envBoolOr(key string, fallback bool) bool {
	if v, ok := envBoolOverride(key); ok {
		return v
	}
	return fallback
}

// OAuthConfig exposes exactly 4 admin-configurable parameters (plus the
// first-time-user registration toggle). All endpoints are auto-discovered from
// OAUTH_ISSUER's /.well-known/openid-configuration - never configured by hand.
type OAuthConfig struct {
	WimotekEnabled           bool   `json:"wimotekEnabled"`
	IssuerURL                string `json:"issuerUrl"`
	ClientID                 string `json:"clientId"`
	RedirectURI              string `json:"redirectUri"`
	AllowNewUserRegistration bool   `json:"allowNewUserRegistration"`
	// Server-side only. Never persisted to config.json and never sent to the browser.
	ClientSecret      string `json:"-"`
	Scopes            string `json:"scopes"`
	AutoProvisionRole string `json:"autoProvisionRole"`
}

// CodeScheme is an entry in the code-format registry. Prefix and length are
// immutable: changing them NEVER mutates an existing scheme — the old one is
// retired and a new active scheme is appended, so every code ever issued stays
// verifiable. TotalLength counts normalized characters (prefix + payload + 2
// check digits); separators are not counted. Valid range is 8..20.
//
// Status is a three-state lifecycle:
//   - active:   may issue new codes (at most one per owner)
//   - disabled: admin-frozen, no new codes, can be re-enabled
//   - retired:  superseded by a newer scheme, no new codes, terminal
//
// All three states remain verifiable. Verification walks the WHOLE registry,
// including disabled, retired and other organizations' entries, so any code
// ever issued stays verifiable regardless of its scheme's current status.
//
// OwnerOrgID scopes the scheme by ORGANIZATION (company/team): "" means
// global (usable by everyone), any other value is an organization id.
// Organizations are a separate dimension from quota tiers — a scheme is
// NEVER scoped by a user group / quota tier.
// OwnerUserID binds the scheme to its creator: within an organization, a
// scheme with a non-empty OwnerUserID is visible and usable ONLY by that
// creator — other members of the same organization never see it. Schemes
// with an empty OwnerUserID (created by a super admin, or legacy
// pre-creator-binding entries) are ORG-PUBLIC: visible to every member of
// the owning organization.
// Active-scheme buckets are (organization, creator): an organization may
// hold one active public scheme plus one active scheme per member, all
// coexisting. Generation picks from the caller's available active schemes;
// verification walks the WHOLE registry.
type CodeScheme struct {
	ID                  string `json:"id"`
	Prefix              string `json:"prefix"`
	TotalLength         int    `json:"totalLength"`
	Status              string `json:"status"` // active | disabled | retired | archived
	OwnerOrgID          string `json:"ownerOrgId,omitempty"`
	OwnerUserID         string `json:"ownerUserId,omitempty"`
	ArchivedFromOrgID   string `json:"archivedFromOrgId,omitempty"`
	ArchivedFromOrgName string `json:"archivedFromOrgName,omitempty"`
	ArchivedAt          string `json:"archivedAt,omitempty"`
	CreatedAt           string `json:"createdAt"`
	CreatedBy           string `json:"createdBy,omitempty"`
	UpdatedAt           string `json:"updatedAt,omitempty"`
	UpdatedBy           string `json:"updatedBy,omitempty"`
}

func (s CodeScheme) IsArchived() bool {
	return s.Status == "archived" || (s.OwnerOrgID == "" && s.ArchivedFromOrgID != "")
}

func (s CodeScheme) PayloadLength() int { return s.TotalLength - len(s.Prefix) - 2 }

// SMTPConfig holds the outbound mail relay used for account verification,
// notifications and the admin "send a test email" feature. It is entirely
// admin-configurable from the console. The password is persisted to config.json
// (written 0o600, not world-readable) so the relay keeps working across restarts,
// but it is ALWAYS masked in the API/settings response (returned as HasPassword)
// and never echoed back to the browser. If SMTP_PASSWORD is set in the server
// environment, it overrides the persisted value.
type SMTPConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	FromName string `json:"fromName"`
	StartTLS bool   `json:"starttls"`
	// ImplicitTLS forces an SMTPS (port 465) TLS connection from the start.
	ImplicitTLS bool `json:"implicitTls"`
}

type Config struct {
	Initialized           bool   `json:"initialized"`
	SiteName              string `json:"siteName"`
	IssuerURL             string `json:"issuerUrl"`
	DBDriver              string `json:"dbDriver"` // sqlite3 | mysql
	DBDSN                 string `json:"dbDsn"`
	DBBackupRetentionDays int    `json:"dbBackupRetentionDays"`
	CacheMode             string `json:"cacheMode"` // redis | sql_cache
	RedisURL              string `json:"redisUrl,omitempty"`
	AllowRegistration     bool   `json:"allowRegistration"`
	// AllowAnyRegistration is the global kill switch for ALL new-account entry
	// points (local password register + OIDC first-login registration). When
	// false, both are disabled regardless of their individual toggles, and the
	// OIDC toggle becomes read-only. Default false (secure by default).
	AllowAnyRegistration bool `json:"allowAnyRegistration"`
	// AllowPublicDefaultOrgRegistration controls uninvited signups into the
	// shared default organization. It is independent of the global kill switch:
	// turning it OFF blocks anonymous default-org signup while invitation-based
	// registration (local + OIDC) keeps working. Default true for legacy configs.
	AllowPublicDefaultOrgRegistration bool   `json:"allowPublicDefaultOrgRegistration"`
	AuditMaxRows                      int    `json:"auditMaxRows"`
	AuditMaxDays                      int    `json:"auditMaxDays"`
	RateLimitMaxReq                   int    `json:"rateLimitMaxReq"`
	RateLimitWindowSec                int    `json:"rateLimitWindowSec"`
	RiskRegionThreshold               int    `json:"riskRegionThreshold"`
	RiskDeviceThreshold               int    `json:"riskDeviceThreshold"`
	SessionSecret                     string `json:"sessionSecret"`
	CodeHMACKey                       string `json:"codeHmacKey"`
	// CodeSchemes MAY BE EMPTY. An empty registry is a valid state right after
	// installation: no code has been issued yet, so there is no format to
	// preserve. The administrator creates the first entry from the console
	// before any generation is allowed. Entries that have issued codes must not
	// be physically deleted (their codes would become unverifiable); unused
	// entries may be removed from the console. Verification walks ALL entries
	// including disabled/retired ones; generation picks from the caller's
	// available active schemes (global + group-public + own, see
	// AvailableCodeSchemes).
	CodeSchemes        []CodeScheme `json:"codeSchemes"`
	AliasLookupEnabled bool         `json:"aliasLookupEnabled"`
	OAuth              OAuthConfig  `json:"oauth"`
	SMTP               SMTPConfig   `json:"smtp"`
}

// AvailableCodeSchemes returns the active schemes a non-super caller may generate under:
//   - platform-public entries (OwnerOrgID == "" && OwnerUserID == "") — visible to everyone;
//   - caller's own personal entries (OwnerOrgID == "" && OwnerUserID == userID);
//   - entries owned by orgID with an empty OwnerUserID (org-shared);
//   - entries owned by orgID and created by userID (caller's private scheme in org).
//
// A non-super-admin caller NEVER sees schemes created by other users privately
// or belonging to another organization. Retired and disabled entries are excluded
// from generation while remaining in the registry for verification.
func (c Config) AvailableCodeSchemes(orgID, userID string) []CodeScheme {
	out := []CodeScheme{}
	for _, s := range c.CodeSchemes {
		if s.Status != "active" || s.IsArchived() {
			continue
		}
		if s.OwnerOrgID == "" {
			if s.OwnerUserID == "" || (userID != "" && s.OwnerUserID == userID) {
				out = append(out, s)
			}
			continue
		}
		if orgID == "" || s.OwnerOrgID != orgID {
			continue
		}
		if s.OwnerUserID == "" || (userID != "" && s.OwnerUserID == userID) {
			out = append(out, s)
		}
	}
	return out
}

// AvailableCodeSchemesFor returns active schemes available to a caller. Platform
// super admins may generate under any active scheme (platform-public first, then
// org-shared and personal schemes); everyone else is scoped by AvailableCodeSchemes.
func (c Config) AvailableCodeSchemesFor(orgID, userID string, isSuper bool) []CodeScheme {
	if !isSuper {
		return c.AvailableCodeSchemes(orgID, userID)
	}
	public := []CodeScheme{}
	scoped := []CodeScheme{}
	for _, s := range c.CodeSchemes {
		if s.Status != "active" || s.IsArchived() {
			continue
		}
		if s.OwnerOrgID == "" && s.OwnerUserID == "" {
			public = append(public, s)
		} else {
			scoped = append(scoped, s)
		}
	}
	return append(public, scoped...)
}

// ActiveCodeScheme returns the first active scheme (platform-public preferred).
// Kept for legacy callers; new generation code should use AvailableCodeSchemesFor.
func (c Config) ActiveCodeScheme() (CodeScheme, bool) {
	var firstActive *CodeScheme
	for i := range c.CodeSchemes {
		s := c.CodeSchemes[i]
		if s.Status != "active" || s.IsArchived() {
			continue
		}
		if s.OwnerOrgID == "" && s.OwnerUserID == "" {
			return s, true
		}
		if firstActive == nil {
			firstActive = &c.CodeSchemes[i]
		}
	}
	if firstActive != nil {
		return *firstActive, true
	}
	return CodeScheme{}, false
}

type Manager struct {
	mu       sync.RWMutex
	dataDir  string
	cfgPath  string
	lockPath string
	cfg      Config
}

func NewManager(dataDir string) *Manager {
	m := &Manager{
		dataDir:  dataDir,
		cfgPath:  filepath.Join(dataDir, "config.json"),
		lockPath: filepath.Join(dataDir, ".initialized.lock"),
	}
	m.cfg = m.defaultConfig()
	_ = m.load()
	return m
}

func (m *Manager) defaultConfig() Config {
	return Config{
		Initialized:                       false,
		SiteName:                          "SN Anti-Counterfeit Platform",
		IssuerURL:                         "https://localhost:8443",
		DBDriver:                          "sqlite3",
		DBDSN:                             filepath.Join(m.dataDir, "sn.db"),
		DBBackupRetentionDays:             14,
		CacheMode:                         "sql_cache",
		AllowRegistration:                 false,
		AllowAnyRegistration:              true,
		AllowPublicDefaultOrgRegistration: true,
		AuditMaxRows:                      50000,
		AuditMaxDays:                      90,
		RateLimitMaxReq:                   30,
		RateLimitWindowSec:                60,
		RiskRegionThreshold:               2,
		RiskDeviceThreshold:               4,
		SessionSecret:                     randomHex(32),
		CodeHMACKey:                       randomHex(32),
		// No format is pre-registered. Setup only provisions the database and
		// the super admin; the first code format is created afterwards from the
		// console. This keeps a fresh installation free of a never-used SN row.
		CodeSchemes:        []CodeScheme{},
		AliasLookupEnabled: false,
		SMTP: SMTPConfig{
			Enabled:  false,
			Port:     587,
			StartTLS: true,
			From:     "no-reply@sn-verify.io",
			FromName: "SN Anti-Counterfeit Platform",
			Username: "",
			Password: "",
		},
		OAuth: OAuthConfig{
			WimotekEnabled:           envBoolOr("OAUTH_ENABLED", false),
			IssuerURL:                envOr("OAUTH_ISSUER", "https://auth.wimotek.com"),
			ClientID:                 envOr("OAUTH_CLIENT_ID", "wimotek_66d7fde97312"),
			RedirectURI:              envOr("OAUTH_REDIRECT_URI", "https://verify.sn.cn/auth/callback"),
			AllowNewUserRegistration: envBoolOr("OAUTH_ALLOW_REGISTRATION", true),
			ClientSecret:             os.Getenv("OAUTH_CLIENT_SECRET"),
			Scopes:                   "openid profile email",
			AutoProvisionRole:        "viewer",
		},
	}
}

func (m *Manager) DataDir() string {
	return m.dataDir
}

func (m *Manager) IsInitialized() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.cfg.Initialized {
		return false
	}
	_, err := os.Stat(m.lockPath)
	return err == nil
}

func (m *Manager) Get() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

func (m *Manager) load() error {
	raw, err := os.ReadFile(m.cfgPath)
	if err != nil {
		return err
	}
	var loaded Config
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return err
	}
	// Detect whether the new toggle was present in the on-disk config;
	// legacy configs must keep the "default ON" behaviour.
	var probe struct {
		AllowAnyRegistration              *bool `json:"allowAnyRegistration"`
		AllowPublicDefaultOrgRegistration *bool `json:"allowPublicDefaultOrgRegistration"`
		OAuth                             struct {
			AllowNewUserRegistration *bool `json:"allowNewUserRegistration"`
		} `json:"oauth"`
	}
	_ = json.Unmarshal(raw, &probe)
	// Legacy config.json has no global toggle; preserve the historical
	// "registration entry points are open" behaviour instead of locking down
	// an existing deployment on upgrade.
	if probe.AllowAnyRegistration == nil {
		loaded.AllowAnyRegistration = true
	}
	// Existing deployments historically allowed uninvited default-org signup;
	// an absent key must preserve that behaviour instead of locking them out.
	if probe.AllowPublicDefaultOrgRegistration == nil {
		loaded.AllowPublicDefaultOrgRegistration = true
	}
	if probe.OAuth.AllowNewUserRegistration == nil {
		loaded.OAuth.AllowNewUserRegistration = true
	}
	// Deployment environment is authoritative for these two behaviour toggles
	// when explicitly set; otherwise the admin UI (config.json) wins.
	if v, ok := envBoolOverride("OAUTH_ENABLED"); ok {
		loaded.OAuth.WimotekEnabled = v
	}
	if v, ok := envBoolOverride("OAUTH_ALLOW_REGISTRATION"); ok {
		loaded.OAuth.AllowNewUserRegistration = v
	}
	if loaded.SessionSecret == "" {
		loaded.SessionSecret = randomHex(32)
	}
	if loaded.CodeHMACKey == "" {
		loaded.CodeHMACKey = randomHex(32)
	}
	// A config.json written by an older build has no codeSchemes field; an
	// empty registry is deliberately left empty. Such a deployment never issued
	// a code under a built-in format, so there is nothing to preserve. The
	// administrator creates the first entry from the console.
	// Legacy owner migration: builds before the organization dimension stored
	// the scheme scope under "ownerGroupId" — a QUOTA-TIER id. Quota tiers and
	// organizations are separate dimensions, so a non-empty legacy owner is
	// re-scoped into the default organization: the scheme stays visible to
	// every member of that org instead of silently disappearing.
	legacyOwner := migrateLegacySchemeOwners(raw, loaded.CodeSchemes)
	loaded.CodeSchemes = normalizeSchemes(loaded.CodeSchemes)
	// The client secret is ALWAYS sourced from the server environment,
	// never from config.json (which may be world-readable in a container).
	loaded.OAuth.ClientSecret = os.Getenv("OAUTH_CLIENT_SECRET")
	if loaded.OAuth.IssuerURL == "" {
		loaded.OAuth.IssuerURL = envOr("OAUTH_ISSUER", "https://auth.wimotek.com")
	}
	if loaded.OAuth.ClientID == "" {
		loaded.OAuth.ClientID = envOr("OAUTH_CLIENT_ID", "wimotek_66d7fde97312")
	}
	if loaded.OAuth.RedirectURI == "" {
		loaded.OAuth.RedirectURI = envOr("OAUTH_REDIRECT_URI", "https://verify.sn.cn/auth/callback")
	}
	// SMTP: legacy configs written before the SMTP block existed have a zero
	// SMTPConfig. Normalize to sensible defaults so the console form is never
	// blank on a previously working deployment.
	loaded.SMTP = normalizeSMTP(loaded.SMTP)
	// A server-side SMTP_PASSWORD env var overrides the persisted password.
	if env := os.Getenv("SMTP_PASSWORD"); env != "" {
		loaded.SMTP.Password = env
	}
	m.mu.Lock()
	m.cfg = loaded
	m.mu.Unlock()
	if legacyOwner {
		// Persist the re-scoped registry once so config.json stops carrying
		// the quota-tier field. Best effort: a read-only data dir must not
		// break startup, and the in-memory copy is already correct.
		_ = m.writeLocked()
	}
	return nil
}

// migrateLegacySchemeOwners rewrites the scope of code schemes persisted by
// pre-organization builds. A non-empty legacy ownerGroupId (a quota-tier id)
// becomes the default organization; global schemes (empty owner) stay global.
// Returns true when any entry changed.
func migrateLegacySchemeOwners(raw []byte, schemes []CodeScheme) bool {
	type legacyEntry struct {
		OwnerGroupID string `json:"ownerGroupId"`
	}
	var probe struct {
		CodeSchemes []legacyEntry `json:"codeSchemes"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil || len(probe.CodeSchemes) != len(schemes) {
		return false
	}
	changed := false
	for i := range schemes {
		if probe.CodeSchemes[i].OwnerGroupID == "" {
			continue
		}
		if schemes[i].OwnerOrgID == "" {
			schemes[i].OwnerOrgID = "default"
			changed = true
		}
	}
	return changed
}

// writeLocked persists the in-memory config; caller must hold the write lock.
func (m *Manager) writeLocked() error {
	return m.writeAtomicLocked(m.cfg)
}

// CompleteSetup atomically persists initial setup config and writes .initialized.lock
// to prevent re-installation attacks.
func (m *Manager) CompleteSetup(next Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := os.Stat(m.lockPath); err == nil {
		return errors.New("system is already initialized and locked")
	}

	if next.SessionSecret == "" {
		next.SessionSecret = m.cfg.SessionSecret
	}
	if next.CodeHMACKey == "" {
		next.CodeHMACKey = m.cfg.CodeHMACKey
	}
	// An empty code-format registry is valid at the end of setup. Do not seed a
	// default format: first generation is blocked until one is created.
	next.CodeSchemes = normalizeSchemes(next.CodeSchemes)
	next.Initialized = true

	if err := m.writeAtomicLocked(next); err != nil {
		return err
	}
	if err := os.WriteFile(m.lockPath, []byte("LOCKED\n"), 0o600); err != nil {
		return err
	}
	m.cfg = next
	return nil
}

func (m *Manager) Update(fn func(*Config)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.cfg
	fn(&next)
	if err := m.writeAtomicLocked(next); err != nil {
		return err
	}
	m.cfg = next
	return nil
}

func (m *Manager) writeAtomicLocked(cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.cfgPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.cfgPath)
}

func randomHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// normalizeSMTP backfills sensible defaults for a zero SMTPConfig (a config.json
// written before the SMTP block existed). Only zero values are replaced, so an
// operator who deliberately set a custom host/port is preserved.
func normalizeSMTP(s SMTPConfig) SMTPConfig {
	if s.Port == 0 {
		s.Port = 587
	}
	if s.From == "" {
		s.From = "no-reply@sn-verify.io"
	}
	if s.FromName == "" {
		s.FromName = "SN Anti-Counterfeit Platform"
	}
	return s
}

// normalizeSchemes enforces the registry invariants on every load and setup:
//   - each (organization, creator) BUCKET has at most one active row: an
//     organization holds one active public scheme (owner user "") plus one
//     active per member;
//   - disabled and retired rows are preserved for verification;
//   - unknown statuses are repaired to retired.
//
// The owner-scoped rule is what makes multi-scheme coexistence survive a
// service restart: an older build kept only ONE active row globally, which
// silently retired every organization scheme on reboot. An EMPTY registry
// stays empty (a fresh install has issued no codes yet).
//
// Legacy compatibility: builds before the three-state model always left one
// active row. If a registry has neither an active nor an explicitly disabled
// row, revive the newest retired one so an upgraded deployment can still
// generate codes. An admin who deliberately disabled every row is respected.
func normalizeSchemes(in []CodeScheme) []CodeScheme {
	out := make([]CodeScheme, 0, len(in))
	// One active scheme per (organization, creator) bucket: an organization
	// holds one active public scheme (owner user "") plus one active per member.
	activeByOwner := map[string]bool{}
	anyActive, anyDisabled, anyArchived := false, false, false
	for _, s := range in {
		if s.ID == "" || s.Prefix == "" || s.TotalLength == 0 {
			continue
		}
		switch s.Status {
		case "active", "disabled", "retired", "archived":
		default:
			s.Status = "retired"
		}
		if s.IsArchived() {
			s.Status = "archived"
			anyArchived = true
		}
		if s.Status == "active" {
			bucket := s.OwnerOrgID + "\x00" + s.OwnerUserID
			if activeByOwner[bucket] {
				s.Status = "retired"
			} else {
				activeByOwner[bucket] = true
				anyActive = true
			}
		}
		if s.Status == "disabled" {
			anyDisabled = true
		}
		out = append(out, s)
	}
	if !anyActive && !anyDisabled && !anyArchived {
		for i := len(out) - 1; i >= 0; i-- {
			if out[i].Status == "retired" {
				out[i].Status = "active"
				break
			}
		}
	}
	return out
}
