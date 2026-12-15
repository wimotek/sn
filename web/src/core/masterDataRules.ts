export const CHANNEL_TYPES = [
  'headquarters',
  'distributor',
  'retailer',
  'service_center',
  'other',
] as const;

export type ChannelType = (typeof CHANNEL_TYPES)[number];

export function isValidChannelType(value: string): value is ChannelType {
  return (CHANNEL_TYPES as readonly string[]).includes(value);
}

export function canDeleteDealer(
  dealer: { codeCount?: number | null },
  canManage: boolean
): boolean {
  if (!canManage) return false;
  return (dealer.codeCount ?? 0) === 0;
}

export function canDeletePolicy(
  policy: { codeCount?: number | null; batchRefs?: number | null },
  canManage: boolean
): boolean {
  if (!canManage) return false;
  return (policy.codeCount ?? 0) === 0 && (policy.batchRefs ?? 0) === 0;
}

export function canDeleteSku(
  sku: { batchRefs?: number | null; codeRefs?: number | null },
  canManage: boolean
): boolean {
  if (!canManage) return false;
  return (sku.batchRefs ?? 0) === 0 && (sku.codeRefs ?? 0) === 0;
}

export function buildSessionCookieHeader(
  name: string,
  value: string,
  options: { secure: boolean; maxAgeSeconds: number }
): string {
  const parts = [`${name}=${value}`, 'Path=/', 'HttpOnly', `Max-Age=${options.maxAgeSeconds}`];
  if (options.secure) {
    parts.push('Secure', 'SameSite=None', 'Partitioned');
  } else {
    parts.push('SameSite=Lax');
  }
  return parts.join('; ');
}

const UNRESTRICTED_REGION_RE = /^(global|all|worldwide|any|unrestricted|cn\s*\/\s*all|全国|全域|不限区域)$/i;

/**
 * Headquarters / direct channels or blank/global regions are unrestricted:
 * they sell across regions legitimately, so cross-region diversion alerts
 * are skipped (while multi-device and rate-limit counterfeit checks remain).
 */
export function isUnrestrictedRegion(
  authorizedRegion?: string | null,
  channelType?: string | null
): boolean {
  if ((channelType || '').trim().toLowerCase() === 'headquarters') {
    return true;
  }
  const region = (authorizedRegion || '').trim();
  if (!region) return true;
  return UNRESTRICTED_REGION_RE.test(region);
}

/**
 * Strict multi-tenant visibility for dealers:
 * - Super admin sees all dealers including archived custody items.
 * - Non-super users NEVER see archived dealers or empty-org dealers.
 */
export function canSeeDealerRule(
  viewer: { isSuperAdmin: boolean; orgId?: string | null },
  dealer: { orgId?: string | null; contractStatus?: string | null }
): boolean {
  if (viewer.isSuperAdmin) return true;
  if ((dealer.contractStatus || '').toLowerCase() === 'archived') return false;
  const dOrg = (dealer.orgId || '').trim();
  const uOrg = (viewer.orgId || '').trim();
  if (!dOrg || !uOrg) return false;
  return uOrg === dOrg;
}

/**
 * Normalize an optional GS1 GTIN: empty strings and all-zero placeholders
 * (such as legacy "00000000000000") are treated as absent ("") so products
 * without a GS1-registered GTIN cleanly use internal SKU identity instead.
 */
export function normalizeOptionalGtin(raw?: string | null): string {
  const digits = String(raw || '').replace(/\D/g, '');
  if (!digits || /^0+$/.test(digits)) return '';
  return digits.length >= 8 && digits.length <= 14 ? digits.padStart(14, '0') : digits;
}

export function hasValidGtin(raw?: string | null): boolean {
  const digits = String(raw || '').replace(/\D/g, '');
  return digits.length >= 8 && digits.length <= 14 && !/^0+$/.test(digits);
}

/**
 * Build the scannable QR verification URL for a serial code.
 * - With a valid GS1 GTIN: canonical GS1 Digital Link (/01/{gtin}/21/{serial})
 * - Without a GTIN (internal-identity product): /p/{skuCode}/{serial}
 * - Fallback when SKU code is unavailable: /?verify={code}
 */
export function buildCodeVerifyUrl(
  issuerUrl: string,
  opts: { gtin?: string | null; skuCode?: string | null; code: string; serial?: string | null }
): string {
  const base = String(issuerUrl || '').trim().replace(/\/+$/, '');
  const cleanGtin = normalizeOptionalGtin(opts.gtin);
  const serialPart = (opts.serial || opts.code || '').replace(/[^A-Za-z0-9]/g, '').toUpperCase() || opts.code;
  if (cleanGtin && hasValidGtin(cleanGtin)) {
    return `${base}/01/${cleanGtin}/21/${encodeURIComponent(serialPart)}`;
  }
  const cleanSku = String(opts.skuCode || '').trim();
  if (cleanSku) {
    return `${base}/p/${encodeURIComponent(cleanSku)}/${encodeURIComponent(opts.code)}`;
  }
  return `${base}/?verify=${encodeURIComponent(opts.code)}`;
}

/**
 * Strict multi-tenant visibility for code schemes:
 * - Platform-public (unowned: empty ownerOrgId AND empty ownerUserId) schemes are
 *   retired from multi-tenant use and placed under super-admin archive custody,
 *   matching the strict organization isolation model used for dealers.
 * - Archived schemes (or detached/unowned schemes) are strictly visible ONLY to
 *   platform super admins — never exposed to non-super tenants.
 */
export function isArchivedScheme(scheme: {
  status?: string | null;
  ownerOrgId?: string | null;
  ownerUserId?: string | null;
  archivedFromOrgId?: string | null;
}): boolean {
  if ((scheme.status || '').toLowerCase() === 'archived') return true;
  const sOrg = (scheme.ownerOrgId || '').trim();
  const sUser = (scheme.ownerUserId || '').trim();
  if (scheme.archivedFromOrgId && !sOrg) return true;
  // Unowned legacy "platform-public" schemes are treated as archived custody
  if (!sOrg && !sUser) return true;
  return false;
}

export function canSeeSchemeRule(
  viewer: { isSuperAdmin: boolean; userId: string; orgId?: string | null; isOrgAdmin?: boolean },
  scheme: {
    status?: string | null;
    ownerOrgId?: string | null;
    ownerUserId?: string | null;
    archivedFromOrgId?: string | null;
  }
): boolean {
  if (viewer.isSuperAdmin) return true;
  if (isArchivedScheme(scheme)) return false;
  const sOrg = (scheme.ownerOrgId || '').trim();
  const sUser = (scheme.ownerUserId || '').trim();
  if (!sOrg && sUser) return sUser === viewer.userId; // Personal creator-only scheme
  const uOrg = (viewer.orgId || '').trim();
  if (!uOrg || uOrg !== sOrg) return false;
  if (!sUser) return true; // Org-shared scheme
  return sUser === viewer.userId || Boolean(viewer.isOrgAdmin);
}

export const DEFAULT_ORG_RETENTION_DAYS = 30;
export const MIN_ORG_RETENTION_DAYS = 7;
export const MAX_ORG_RETENTION_DAYS = 365;

export function computePurgeAfterIso(nowMs: number, retentionDays: number = DEFAULT_ORG_RETENTION_DAYS): string {
  const clamped = Math.min(
    MAX_ORG_RETENTION_DAYS,
    Math.max(MIN_ORG_RETENTION_DAYS, Math.floor(retentionDays || DEFAULT_ORG_RETENTION_DAYS))
  );
  return new Date(nowMs + clamped * 24 * 60 * 60 * 1000).toISOString();
}

/**
 * Industry-standard draft code cleanup gate:
 * ONLY codes that were generated but NEVER activated, NEVER bound/shipped to a dealer,
 * NEVER scanned in the field, and older than the cutoff timestamp may be safely purged.
 * Any activated, outbound, or scanned code is strictly protected.
 */
export function isEligibleForDraftCleanup(
  code: {
    status: string;
    dealerId?: string | null;
    outboundDate?: string | null;
    scanCount?: number | null;
    createdAt: string;
  },
  cutoffIso: string
): boolean {
  if (code.status !== 'unactivated') return false;
  if ((code.dealerId || '').trim() !== '') return false;
  if ((code.outboundDate || '').trim() !== '') return false;
  if ((code.scanCount ?? 0) > 0) return false;
  const createdMs = Date.parse(code.createdAt);
  const cutoffMs = Date.parse(cutoffIso);
  if (Number.isNaN(createdMs) || Number.isNaN(cutoffMs)) return false;
  return createdMs <= cutoffMs;
}

