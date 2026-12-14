export type Language = 'zh-CN' | 'en-US' | 'ja-JP';
export type ThemeMode = 'light' | 'dark';

export type RoleName = 'super_admin' | 'operator' | 'auditor' | 'viewer';

export type Permission =
  | 'dashboard:read'
  | 'codes:read'
  | 'codes:generate'
  | 'codes:manage'
  | 'codes:export'
  | 'codes:import'
  | 'risk:read'
  | 'risk:manage'
  | 'users:read'
  | 'users:manage'
  | 'audit:read'
  | 'tasks:manage'
  | 'integrations:manage'
  | 'settings:write'
  | 'schemes:write'
  | 'orgs:manage';

export const ROLE_PERMISSIONS: Record<RoleName, Permission[]> = {
  super_admin: [
    'dashboard:read',
    'codes:read',
    'codes:generate',
    'codes:manage',
    'codes:export',
    'codes:import',
    'risk:read',
    'risk:manage',
    'users:read',
    'users:manage',
    'audit:read',
    'tasks:manage',
    'integrations:manage',
    'settings:write',
    'schemes:write',
  ],
  operator: [
    'dashboard:read',
    'codes:read',
    'codes:generate',
    'codes:manage',
    'codes:export',
    'codes:import',
    'risk:read',
    'risk:manage',
    'audit:read',
    'schemes:write',
  ],
  auditor: [
    'dashboard:read',
    'codes:read',
    'codes:export',
    'risk:read',
    'users:read',
    'audit:read',
  ],
  viewer: ['dashboard:read', 'codes:read', 'risk:read'],
};

export type CodeStatus = 'unactivated' | 'active' | 'revoked';

export type VerifyOutcome =
  | 'FIRST_GENUINE'
  | 'REPEAT_SCAN'
  | 'UNACTIVATED'
  | 'FORGED'
  | 'REVOKED'
  | 'RATE_LIMITED';

export type EpcisBizStep =
  | 'commissioning'
  | 'packing'
  | 'shipping'
  | 'receiving'
  | 'retail_selling'
  | 'inspecting'
  | 'decommissioning';

export type EpcisDisposition =
  | 'active'
  | 'in_transit'
  | 'in_progress'
  | 'sellable_accessible'
  | 'recalled'
  | 'destroyed';

export interface EpcisEvent {
  id: string;
  eventType: 'ObjectEvent' | 'AggregationEvent' | 'TransactionEvent';
  code: string;
  gtin: string;
  batchNo: string;
  bizStep: EpcisBizStep;
  disposition: EpcisDisposition;
  readPoint: string;
  bizLocation: string;
  actor: string;
  eventTime: string;
  note?: string;
}

export interface Dealer {
  id: string;
  name: string;
  authorizedRegion: string;
  channelType: string;
  contractStatus: string; // 'active' | 'suspended' | 'terminated' | 'archived'
  createdAt: string;
  /** Owning organization id; empty only when archived into super-admin custody. */
  orgId?: string;
  /** Resolved organization display name (derived on read). */
  orgName?: string;
  /** Original organization id when archived after organization closure. */
  archivedFromOrgId?: string;
  /** Snapshot of original organization name when archived. */
  archivedFromOrgName?: string;
  /** Timestamp when this dealer entered the super-admin archive vault. */
  archivedAt?: string;
  /** How many serial codes currently reference this dealer (derived on read). */
  codeCount?: number;
  /** Caller-specific write permission on this dealer (derived on read). */
  canManage?: boolean;
}

export interface WarrantyPolicy {
  id: string;
  name: string;
  version: number;
  months: number;
  startRule: string;
  terms: string;
  status: string;
  effectiveFrom: string;
  createdAt: string;
  /** How many serial codes reference this exact policy version (derived on read). */
  codeCount?: number;
  /** How many production batches still reference this policy (derived on read). */
  batchRefs?: number;
}

/** SKU-level product master data. A batch references exactly one active
 *  version by id and snapshots the product fields; key identity fields are
 *  immutable, so a catalog revision appends the next version instead. */
export interface SKU {
  id: string;
  skuCode: string;
  gtin: string;
  productName: string;
  brand: string;
  spec: string;
  category: string;
  version: number;
  status: string;
  note: string;
  createdAt: string;
  createdBy: string;
  /** Derived on read: batches / codes still referencing this version. */
  batchRefs?: number;
  codeRefs?: number;
}

/** An append-only entry in the code-format registry. Retired & archived entries
 *  stay verifiable forever. `archived` entries are held in super-admin custody
 *  and never exposed to other organizations. */
export interface CodeScheme {
  id: string;
  prefix: string;
  totalLength: number;
  /** active: issues codes; disabled: admin-frozen; retired: terminal; archived: super-admin vault. */
  status: 'active' | 'disabled' | 'retired' | 'archived';
  /** Organization (company/team) scope; empty = platform public (when not archived/personal). */
  ownerOrgId?: string;
  /** Creator-bound row: empty = org-public (or global), set = private to creator. */
  ownerUserId?: string;
  /** Original organization id when archived after org closure. */
  archivedFromOrgId?: string;
  /** Original organization name snapshot when archived. */
  archivedFromOrgName?: string;
  /** Archive timestamp when placed in super-admin custody. */
  archivedAt?: string;
  createdBy?: string;
  createdAt: string;
  updatedAt?: string;
  updatedBy?: string;
  /** Live count of codes issued under this scheme; API-derived, never persisted. */
  issuedCount?: number;
  /** Caller-specific write permission on this row (API-derived per request). */
  canManage?: boolean;
}

export type DomainVerifyStatus = 'unconfigured' | 'pending' | 'verified';

export type PortalThemePreset =
  | 'cobalt-trust'
  | 'emerald-medical'
  | 'obsidian-luxury'
  | 'slate-industrial';

export interface OrgPortalTemplate {
  brandTitle: string;
  tagline: string;
  heroTitle: string;
  heroSubtitle: string;
  searchPlaceholder: string;
  accentPreset: PortalThemePreset;
  logoUrl?: string;
  bannerNotice?: string;
  supportEmail?: string;
  supportPhone?: string;
  officialWebsite?: string;
  footerCopyright?: string;
  showGuideSection: boolean;
  showStandardsSection: boolean;
  showFaqSection: boolean;
  customFaq?: Array<{ q: string; a: string }>;
}

export interface OrgCustomPortal {
  /** Gated strictly by Super Admin. */
  enabled: boolean;
  customDomain: string;
  dnsRecordType: 'TXT' | 'CNAME';
  dnsRecordHost: string;
  dnsRecordValue: string;
  cnameTarget: string;
  domainStatus: DomainVerifyStatus;
  verifiedAt: string | null;
  lastCheckedAt: string | null;
  lastCheckMessage?: string;
  template: OrgPortalTemplate;
}

export interface PublicPortalContext {
  isCustomPortal: boolean;
  orgId: string;
  orgName: string;
  domain: string;
  template: OrgPortalTemplate;
}

/** An organization (company/team) — the isolation boundary for dealers and org schemes.
 *  Closing an organization archives it with a retention window instead of exposing its
 *  assets to other tenants. */
export interface Organization {
  id: string;
  name: string;
  description?: string;
  status?: 'active' | 'archived';
  archivedAt?: string;
  archivedBy?: string;
  purgeAfter?: string;
  createdBy?: string;
  createdByName?: string;
  createdAt?: string;
  memberCount?: number;
  dealerCount?: number;
  schemeCount?: number;
  /** Legacy compatibility flag (always false; membership is invite-only). */
  open?: boolean;
  /** True when the current caller created this organization. */
  isOwner?: boolean;
  /** Caller-specific write permission (API-derived): super admin for any org,
   *  an orgs:manage holder or creator for their own org. */
  canManage?: boolean;
  /** Caller-specific delete/archive permission (API-derived). */
  canDelete?: boolean;
  /** Organization custom domain & branded homepage portal configuration. */
  customPortal?: OrgCustomPortal;
}

export interface CleanupBatchSummary {
  batchId: string;
  batchNo: string;
  productName: string;
  eligibleCount: number;
  totalCount: number;
}

export interface CleanupPreview {
  olderThanDays: number;
  cutoffIso: string;
  eligibleDraftCodes: number;
  protectedCodes: number;
  eligibleBatches: CleanupBatchSummary[];
  archivedOrgsCount: number;
  expiredArchivedOrgsCount: number;
  archivedDealersCount: number;
  archivedSchemesCount: number;
}

/** Public, token-gated preview shown on the registration form. */
export interface InvitationPreview {
  orgId: string;
  orgName: string;
  role: RoleName;
  email: string;
  expiresAt: string;
  maxUses: number;
  usedCount: number;
}

/** Console view of an organization invitation. `token` is returned once. */
export interface OrganizationInvitation {
  id: string;
  orgId: string;
  orgName?: string;
  email: string;
  role: RoleName;
  permissions: Permission[];
  createdBy: string;
  createdByName: string;
  createdAt: string;
  expiresAt: string;
  maxUses: number;
  usedCount: number;
  status: 'active' | 'revoked' | 'expired';
  token?: string;
}

/** A legacy, unsigned customer code mapped to one official signed code.
 *  Aliases are query-only: they never become ownership credentials. */
export interface CodeAlias {
  aliasCode: string;
  officialCode: string;
  source: string;
  note: string;
  createdAt: string;
}

/** One field-level edit inside a master-data change entry. */
export interface MasterFieldChange {
  field: string;
  from: string;
  to: string;
}

/** Append-only log of dealer / policy / SKU mutations. Lives in its own table
 *  so it outlives the retention-pruned audit log: "who suspended this dealer
 *  and when" must stay readable while codes bound to it are still in the field. */
export interface MasterDataChange {
  id: string;
  entityType: 'dealer' | 'policy' | 'sku';
  entityId: string;
  entityName: string;
  entityVersion: number;
  /** create | update | suspend | reactivate | retire | retire_blocked */
  action: string;
  actor: string;
  actorRole: string;
  changes: MasterFieldChange[];
  note: string;
  createdAt: string;
}

export interface ProductBatch {
  id: string;
  gtin: string;
  sku: string;
  /** id of the SKU master version this batch was generated against. */
  skuId?: string;
  productName: string;
  brand: string;
  batchNo: string;
  origin: string;
  mfgDate: string;
  expDate: string;
  warrantyMonths?: number;
  policyId?: string;
  totalCodes: number;
  activatedCount: number;
  createdAt: string;
}

export interface SerialCodeRecord {
  code: string;
  serial: string;
  gtin: string;
  batchId: string;
  batchNo: string;
  productName: string;
  brand: string;
  status: CodeStatus;
  scanCount: number;
  firstScanAt: string | null;
  firstScanRegion: string | null;
  lastScanAt: string | null;
  lastScanRegion: string | null;
  distinctRegions: string[];
  distinctDevices: string[];
  riskFlagged: boolean;
  createdAt: string;
  activatedAt: string | null;
  revokedAt: string | null;
  revokeReason?: string;
  parentBoxCode?: string;
  warrantyMonths?: number;
  outboundDate?: string | null;
  dealerId?: string | null;
  dealerName?: string | null;
  authorizedRegion?: string | null;
  warrantyStart?: string | null;
  warrantyEnd?: string | null;
  warrantyStatus?: string;
  policyId?: string | null;
}

export interface ScanLogRecord {
  id: string;
  code: string;
  outcome: VerifyOutcome;
  ip: string;
  country: string;
  region: string;
  city: string;
  deviceHash: string;
  userAgent: string;
  latencyMs: number;
  scannedAt: string;
}

export type RiskSeverity = 'high' | 'medium' | 'low';
export type RiskStatus = 'open' | 'acknowledged' | 'resolved';

export interface RiskAlert {
  id: string;
  code: string;
  productName: string;
  batchNo: string;
  reason: 'MULTI_REGION' | 'MULTI_DEVICE' | 'RATE_LIMIT_BURST' | 'FORGED_PROBE';
  severity: RiskSeverity;
  status: RiskStatus;
  regionCount: number;
  deviceCount: number;
  regions: string[];
  detail: string;
  createdAt: string;
  resolvedAt?: string;
  resolvedBy?: string;
}

export interface UserAccount {
  id: string;
  username: string;
  email: string;
  displayName: string;
  role: RoleName;
  permissions: Permission[];
  status: 'active' | 'locked';
  provider: 'local' | 'wimotek_oauth';
  createdAt: string;
  lastLoginAt: string | null;
  /** Bound external identities (used by Admin User Management for unlink). */
  oauthIdentities?: OAuthIdentity[];
  /** Whether the account still has a usable local password (unlink lockout guard). */
  hasLocalPassword?: boolean;
  /** Whether the account email has been verified (SMTP / IdP). Read-only in console. */
  emailVerified?: boolean;
  /** Quota tier (flat user group) membership — a billing knob only. */
  groupId?: string;
  groupName?: string;
  /** Organization (company/team) membership — the code-scheme isolation
   *  boundary. A separate dimension from the quota tier. */
  orgId?: string;
  orgName?: string;
  /** -1 = inherit the group's quota; >= 0 = per-user lifetime cap. */
  quotaOverride?: number;
  /** Lifetime number of codes this account has generated. */
  codesCreated?: number;
  /** Effective lifetime cap and remaining allowance (-1 = unlimited). */
  quota?: number;
  quotaLeft?: number;
}

/** A flat quota tier. quota = -1 means unlimited. */
export interface UserGroup {
  id: string;
  name: string;
  quota: number;
  description: string;
  isDefault: boolean;
  createdAt: string;
  memberCount: number;
}

/** user_oauth_identities row: uniquely binds an IdP subject to a local account. */
export interface OAuthIdentity {
  id: string;
  userId: string;
  provider: string;
  providerSub: string;
  email: string;
  linkedAt: string;
}

export interface AuditLogEntry {
  id: string;
  actor: string;
  actorRole: string;
  action: string;
  target: string;
  result: 'success' | 'denied' | 'error';
  ip: string;
  detail: string;
  createdAt: string;
}

export interface ScheduledTask {
  id: string;
  name: string;
  key: 'db_backup' | 'audit_rolling_prune' | 'risk_digest' | 'expired_batch_sweep';
  cronExpr: string;
  enabled: boolean;
  retentionDays: number;
  lastRunAt: string | null;
  lastStatus: 'idle' | 'success' | 'failed';
  lastMessage: string;
  nextRunAt: string;
  runCount: number;
}

export interface BackupRecord {
  id: string;
  filename: string;
  dbDriver: 'sqlite3' | 'mysql';
  sizeBytes: number;
  createdAt: string;
  status: 'completed' | 'pruned';
}

export interface WebhookConfig {
  id: string;
  name: string;
  url: string;
  secretHint: string;
  events: string[];
  enabled: boolean;
  lastTriggeredAt: string | null;
  lastStatusCode: number | null;
  failureCount: number;
}

export interface ApiKeyRecord {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  enabled: boolean;
  createdAt: string;
  lastUsedAt: string | null;
  usageCount: number;
}

export interface OAuthSettings {
  wimotekEnabled: boolean;
  /** 4 configurable parameters (client secret is server-side only). */
  issuerUrl: string;
  clientId: string;
  hasClientSecret: boolean;
  redirectUri: string;
  /** Admin toggle: allow first-time OIDC users to register a new local account. Default ON. */
  allowNewUserRegistration: boolean;
  /** True when the global registration kill switch is off: this toggle is read-only. */
  registrationLocked?: boolean;
  /** Legacy fields kept for state compatibility; no longer admin-editable. */
  scopes: string;
  autoProvisionRole: RoleName;
}

/** Admin-facing view of the outbound mail relay. The password is never echoed
 *  back — only a hasPassword flag — so the UI can show "configured" without
 *  leaking the credential. */
export interface SMTPSettings {
  enabled: boolean;
  host: string;
  port: number;
  username: string;
  hasPassword: boolean;
  from: string;
  fromName: string;
  /** STARTTLS upgrade on a plain connection (default, port 587). */
  starttls: boolean;
  /** Implicit TLS / SMTPS from the start (port 465). */
  implicitTls: boolean;
}

export interface SystemSettings {
  initialized: boolean;
  siteName: string;
  issuerUrl: string;
  dbDriver: 'sqlite3' | 'mysql';
  dbHost?: string;
  dbPort?: number;
  dbName?: string;
  dbSqlitePath: string;
  dbBackupRetentionDays: number;
  cacheMode: 'redis' | 'sql_cache';
  redisUrl?: string;
  redisFallbackActive: boolean;
  allowRegistration: boolean;
  /** Global kill switch for ALL new-account entry points (local + OIDC). */
  allowAnyRegistration?: boolean;
  /** OFF blocks uninvited personal signup; organization invitations still work. */
  allowPublicDefaultOrgRegistration?: boolean;
  auditMaxRows: number;
  auditMaxDays: number;
  rateLimitMaxReq: number;
  rateLimitWindowSec: number;
  riskRegionThreshold: number;
  riskDeviceThreshold: number;
  /** Active code format (read-only, managed through /api/code-schemes). */
  codePrefix: string;
  codeLength: number;
  codeSchemes: CodeScheme[];
  /** When true, legacy unsigned codes resolve through /api/code-aliases. */
  aliasLookupEnabled: boolean;
  oauth: OAuthSettings;
  /** Outbound mail relay. Older backends may omit it; components default it. */
  smtp?: SMTPSettings;
}

export interface VerifyResponse {
  outcome: VerifyOutcome;
  code: string;
  /** Exactly what the customer typed (may be an unsigned legacy code). */
  queryCode?: string;
  /** The official signed code that owns the database row. */
  resolvedCode?: string;
  /** 'official' when the query was already signed, 'alias' when mapped. */
  codeSource?: 'official' | 'alias';
  validChecksum: boolean;
  product?: {
    name: string;
    brand: string;
    gtin: string;
    batchNo: string;
    origin?: string;
    mfgDate?: string;
    expDate?: string;
    warrantyMonths?: number;
    outboundDate?: string | null;
    dealerId?: string | null;
    dealerName?: string | null;
    authorizedRegion?: string | null;
    warrantyStart?: string | null;
    warrantyEnd?: string | null;
    warrantyStatus?: string;
    policyId?: string | null;
    policyName?: string;
    policyVersion?: number;
  };
  gs1DigitalLink?: string;
  scanCount: number;
  firstScanAt: string | null;
  firstScanRegion: string | null;
  currentRegion: string;
  riskFlagged: boolean;
  riskReasons: string[];
  epcisEvents: EpcisEvent[];
  rateLimitRemaining: number;
  verifiedAt: string;
}

export type ToastType = 'success' | 'error' | 'warning' | 'info';

export interface ToastItem {
  id: string;
  type: ToastType;
  message: string;
  count: number;
  durationMs: number;
  createdAt: number;
}
