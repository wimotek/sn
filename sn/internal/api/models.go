package api

// This file defines JSON response/request models aligned with the SPA's
// src/core/types.ts contracts. Field names and types must stay in sync.

type RoleName = string

var rolePermissions = map[string][]string{
	"super_admin": {"dashboard:read", "codes:read", "codes:generate", "codes:manage", "codes:export", "codes:import", "risk:read", "risk:manage", "users:read", "users:manage", "audit:read", "tasks:manage", "integrations:manage", "settings:write", "schemes:write"},
	"operator":    {"dashboard:read", "codes:read", "codes:generate", "codes:manage", "codes:export", "codes:import", "risk:read", "risk:manage", "audit:read", "schemes:write"},
	"auditor":     {"dashboard:read", "codes:read", "codes:export", "risk:read", "users:read", "audit:read"},
	"viewer":      {"dashboard:read", "codes:read", "risk:read"},
}

func validRole(role string) bool {
	switch role {
	case "super_admin", "operator", "auditor", "viewer":
		return true
	}
	return false
}

type UserAccount struct {
	ID          string   `json:"id"`
	Username    string   `json:"username"`
	Email       string   `json:"email"`
	DisplayName string   `json:"displayName"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	Status      string   `json:"status"`
	Provider    string   `json:"provider"`
	CreatedAt   string   `json:"createdAt"`
	LastLoginAt *string  `json:"lastLoginAt"`
	// Quota tier membership + lifetime code usage. A quota tier is a billing
	// knob only — it is NOT the data-isolation boundary.
	GroupID       string `json:"groupId"`
	GroupName     string `json:"groupName,omitempty"`
	QuotaOverride int    `json:"quotaOverride"` // -1 = inherit group
	CodesCreated  int    `json:"codesCreated"`
	Quota         int    `json:"quota"`     // effective lifetime cap (-1 = unlimited)
	QuotaLeft     int    `json:"quotaLeft"` // -1 = unlimited
	// Organization (company/team) membership — the code-scheme isolation
	// boundary. Every user belongs to exactly one organization.
	OrgID   string `json:"orgId"`
	OrgName string `json:"orgName,omitempty"`
}

// UserGroup is a flat quota tier. quota = -1 means unlimited.
type UserGroup struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Quota       int    `json:"quota"`
	Description string `json:"description"`
	IsDefault   bool   `json:"isDefault"`
	CreatedAt   string `json:"createdAt"`
	MemberCount int    `json:"memberCount"`
}

type ProductBatch struct {
	ID             string `json:"id"`
	GTIN           string `json:"gtin"`
	SKU            string `json:"sku"`
	ProductName    string `json:"productName"`
	Brand          string `json:"brand"`
	BatchNo        string `json:"batchNo"`
	Origin         string `json:"origin"`
	MfgDate        string `json:"mfgDate"`
	ExpDate        string `json:"expDate"`
	WarrantyMonths int    `json:"warrantyMonths"`
	TotalCodes     int    `json:"totalCodes"`
	ActivatedCount int    `json:"activatedCount"`
	CreatedAt      string `json:"createdAt"`
}

// Dealer is a first-class channel master record. AuthorizedRegion is the
// region this dealer may sell into; fulfillment resolves it by dealerId
// instead of trusting a free-text value from the client.
type Dealer struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	AuthorizedRegion    string `json:"authorizedRegion"`
	ChannelType         string `json:"channelType"`
	ContractStatus      string `json:"contractStatus"`
	OrgID               string `json:"orgId"`
	OrgName             string `json:"orgName,omitempty"`
	ArchivedFromOrgID   string `json:"archivedFromOrgId,omitempty"`
	ArchivedFromOrgName string `json:"archivedFromOrgName,omitempty"`
	ArchivedAt          string `json:"archivedAt,omitempty"`
	CreatedAt           string `json:"createdAt"`
	// CodeCount is how many serial codes currently reference this dealer.
	// The console shows it before suspension so operators know the blast
	// radius of deactivating a channel.
	CodeCount int  `json:"codeCount"`
	CanManage bool `json:"canManage"`
}

type CleanupBatchSummary struct {
	BatchID       string `json:"batchId"`
	BatchNo       string `json:"batchNo"`
	ProductName   string `json:"productName"`
	Brand         string `json:"brand"`
	EligibleCount int    `json:"eligibleCount"`
	TotalCount    int    `json:"totalCount"`
	OldestCreated string `json:"oldestCreated"`
}

type CleanupPreview struct {
	OlderThanDays    int                   `json:"olderThanDays"`
	CutoffISO        string                `json:"cutoffIso"`
	EligibleCodes    int                   `json:"eligibleCodes"`
	ProtectedCodes   int                   `json:"protectedCodes"`
	EligibleBatches  []CleanupBatchSummary `json:"eligibleBatches"`
	ArchivedOrgs     int                   `json:"archivedOrgs"`
	ArchivedDealers  int                   `json:"archivedDealers"`
	ArchivedSchemes  int                   `json:"archivedSchemes"`
}

// WarrantyPolicy is a versioned warranty master record. A code keeps both
// policyId and policyVersion so historical terms never change retroactively.
type WarrantyPolicy struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Version       int    `json:"version"`
	Months        int    `json:"months"`
	StartRule     string `json:"startRule"`
	Terms         string `json:"terms"`
	Status        string `json:"status"`
	EffectiveFrom string `json:"effectiveFrom"`
	CreatedAt     string `json:"createdAt"`
	// CodeCount is how many serial codes reference this exact policy version.
	CodeCount int `json:"codeCount"`
	// BatchRefs is how many batches still carry this policy. Retiring a policy
	// with live batch references blocks future outbound fulfilment.
	BatchRefs int `json:"batchRefs"`
}

// SKU is a versioned product master record. Batches reference one SKU version
// by id and snapshot its product fields; key fields (skuCode, gtin,
// productName, brand) are immutable so a catalog revision can never rewrite
// the identity of codes already in the field.
type SKU struct {
	ID          string `json:"id"`
	SkuCode     string `json:"skuCode"`
	GTIN        string `json:"gtin"`
	ProductName string `json:"productName"`
	Brand       string `json:"brand"`
	Spec        string `json:"spec"`
	Category    string `json:"category"`
	Version     int    `json:"version"`
	Status      string `json:"status"`
	Note        string `json:"note"`
	CreatedAt   string `json:"createdAt"`
	CreatedBy   string `json:"createdBy"`
	// BatchRefs / CodeRefs are derived on read and shown before retirement.
	BatchRefs int `json:"batchRefs"`
	CodeRefs  int `json:"codeRefs"`
}

type SerialCodeRecord struct {
	Code             string   `json:"code"`
	Serial           string   `json:"serial"`
	GTIN             string   `json:"gtin"`
	SkuCode          string   `json:"skuCode"`
	BatchID          string   `json:"batchId"`
	BatchNo          string   `json:"batchNo"`
	ProductName      string   `json:"productName"`
	Brand            string   `json:"brand"`
	Status           string   `json:"status"`
	ScanCount        int      `json:"scanCount"`
	FirstScanAt      *string  `json:"firstScanAt"`
	FirstScanRegion  *string  `json:"firstScanRegion"`
	LastScanAt       *string  `json:"lastScanAt"`
	LastScanRegion   *string  `json:"lastScanRegion"`
	DistinctRegions  []string `json:"distinctRegions"`
	DistinctDevices  []string `json:"distinctDevices"`
	RiskFlagged      bool     `json:"riskFlagged"`
	CreatedAt        string   `json:"createdAt"`
	ActivatedAt      *string  `json:"activatedAt"`
	RevokedAt        *string  `json:"revokedAt"`
	RevokeReason     *string  `json:"revokeReason,omitempty"`
	ParentBoxCode    *string  `json:"parentBoxCode,omitempty"`
	WarrantyMonths   int      `json:"warrantyMonths,omitempty"`
	OutboundDate     *string  `json:"outboundDate,omitempty"`
	DealerID         *string  `json:"dealerId,omitempty"`
	DealerName       *string  `json:"dealerName,omitempty"`
	AuthorizedRegion *string  `json:"authorizedRegion,omitempty"`
	WarrantyStart    *string  `json:"warrantyStart,omitempty"`
	WarrantyEnd      *string  `json:"warrantyEnd,omitempty"`
	WarrantyStatus   string   `json:"warrantyStatus"`
	PolicyID         *string  `json:"policyId,omitempty"`
}

type ScanLogRecord struct {
	ID         string `json:"id"`
	Code       string `json:"code"`
	Outcome    string `json:"outcome"`
	IP         string `json:"ip"`
	Country    string `json:"country"`
	Region     string `json:"region"`
	City       string `json:"city"`
	DeviceHash string `json:"deviceHash"`
	UserAgent  string `json:"userAgent"`
	LatencyMs  int    `json:"latencyMs"`
	ScannedAt  string `json:"scannedAt"`
}

type EpcisEvent struct {
	ID          string `json:"id"`
	EventType   string `json:"eventType"`
	Code        string `json:"code"`
	GTIN        string `json:"gtin"`
	BatchNo     string `json:"batchNo"`
	BizStep     string `json:"bizStep"`
	Disposition string `json:"disposition"`
	ReadPoint   string `json:"readPoint"`
	BizLocation string `json:"bizLocation"`
	Actor       string `json:"actor"`
	EventTime   string `json:"eventTime"`
	Note        string `json:"note,omitempty"`
}

type RiskAlert struct {
	ID          string   `json:"id"`
	Code        string   `json:"code"`
	ProductName string   `json:"productName"`
	BatchNo     string   `json:"batchNo"`
	Reason      string   `json:"reason"`
	Severity    string   `json:"severity"`
	Status      string   `json:"status"`
	RegionCount int      `json:"regionCount"`
	DeviceCount int      `json:"deviceCount"`
	Regions     []string `json:"regions"`
	Detail      string   `json:"detail"`
	CreatedAt   string   `json:"createdAt"`
	ResolvedAt  *string  `json:"resolvedAt,omitempty"`
	ResolvedBy  *string  `json:"resolvedBy,omitempty"`
}

type AuditLogEntry struct {
	ID        string `json:"id"`
	Actor     string `json:"actor"`
	ActorRole string `json:"actorRole"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Result    string `json:"result"`
	IP        string `json:"ip"`
	Detail    string `json:"detail"`
	CreatedAt string `json:"createdAt"`
}

type ScheduledTask struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Key           string  `json:"key"`
	CronExpr      string  `json:"cronExpr"`
	Enabled       bool    `json:"enabled"`
	RetentionDays int     `json:"retentionDays"`
	LastRunAt     *string `json:"lastRunAt"`
	LastStatus    string  `json:"lastStatus"`
	LastMessage   string  `json:"lastMessage"`
	NextRunAt     string  `json:"nextRunAt"`
	RunCount      int     `json:"runCount"`
}

type BackupRecord struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	DBDriver  string `json:"dbDriver"`
	SizeBytes int64  `json:"sizeBytes"`
	CreatedAt string `json:"createdAt"`
	Status    string `json:"status"`
}

type ApiKeyRecord struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	Scopes     []string `json:"scopes"`
	Enabled    bool     `json:"enabled"`
	CreatedAt  string   `json:"createdAt"`
	LastUsedAt *string  `json:"lastUsedAt"`
	UsageCount int      `json:"usageCount"`
}

type WebhookConfig struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	URL             string   `json:"url"`
	SecretHint      string   `json:"secretHint"`
	Events          []string `json:"events"`
	Enabled         bool     `json:"enabled"`
	LastTriggeredAt *string  `json:"lastTriggeredAt"`
	LastStatusCode  *int     `json:"lastStatusCode"`
	FailureCount    int      `json:"failureCount"`
}

type OAuthSettings struct {
	WimotekEnabled           bool   `json:"wimotekEnabled"`
	IssuerURL                string `json:"issuerUrl"`
	ClientID                 string `json:"clientId"`
	HasClientSecret          bool   `json:"hasClientSecret"`
	RedirectURI              string `json:"redirectUri"`
	AllowNewUserRegistration bool   `json:"allowNewUserRegistration"`
	// RegistrationLocked is true when the global kill switch is off. The UI
	// greys out the SSO toggle in this state; the backend also refuses writes.
	RegistrationLocked bool   `json:"registrationLocked"`
	Scopes             string `json:"scopes"`
	AutoProvisionRole  string `json:"autoProvisionRole"`
}

// SMTPSettings is the admin-facing view of the mail relay. The password is
// never returned to the browser — only a HasPassword flag — so the UI can show
// "configured" without leaking the credential.
type SMTPSettings struct {
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
	From        string `json:"from"`
	FromName    string `json:"fromName"`
	StartTLS    bool   `json:"starttls"`
	ImplicitTLS bool   `json:"implicitTls"`
}

type CodeSchemeSetting struct {
	ID          string `json:"id"`
	Prefix      string `json:"prefix"`
	TotalLength int    `json:"totalLength"`
	Status      string `json:"status"`
	CreatedAt   string `json:"createdAt"`
}

type SystemSettings struct {
	Initialized           bool   `json:"initialized"`
	SiteName              string `json:"siteName"`
	IssuerURL             string `json:"issuerUrl"`
	DBDriver              string `json:"dbDriver"`
	DBHost                string `json:"dbHost,omitempty"`
	DBPort                int    `json:"dbPort,omitempty"`
	DBName                string `json:"dbName,omitempty"`
	DBSqlitePath          string `json:"dbSqlitePath"`
	DBBackupRetentionDays int    `json:"dbBackupRetentionDays"`
	CacheMode             string `json:"cacheMode"`
	RedisURL              string `json:"redisUrl,omitempty"`
	RedisFallbackActive   bool   `json:"redisFallbackActive"`
	AllowRegistration     bool   `json:"allowRegistration"`
	AllowAnyRegistration  bool   `json:"allowAnyRegistration"`
	// False means uninvited registration into the default org is blocked;
	// invitations remain valid. Independent from the global kill switch.
	AllowPublicDefaultOrgRegistration bool                `json:"allowPublicDefaultOrgRegistration"`
	AuditMaxRows                      int                 `json:"auditMaxRows"`
	AuditMaxDays                      int                 `json:"auditMaxDays"`
	RateLimitMaxReq                   int                 `json:"rateLimitMaxReq"`
	RateLimitWindowSec                int                 `json:"rateLimitWindowSec"`
	RiskRegionThreshold               int                 `json:"riskRegionThreshold"`
	RiskDeviceThreshold               int                 `json:"riskDeviceThreshold"`
	CodePrefix                        string              `json:"codePrefix"`
	CodeLength                        int                 `json:"codeLength"`
	CodeSchemes                       []CodeSchemeSetting `json:"codeSchemes"`
	AliasLookupEnabled                bool                `json:"aliasLookupEnabled"`
	OAuth                             OAuthSettings       `json:"oauth"`
	SMTP                              SMTPSettings        `json:"smtp"`
}
