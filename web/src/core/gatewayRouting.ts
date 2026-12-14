import type { VerifyOutcome } from './types';

export type PublicRoute = 'home' | 'signin';

export interface DemoSamples {
  freshGenuine?: string | null;
  multiRegionRisk?: string | null;
  unactivated?: string | null;
  revoked?: string | null;
  forgedExample?: string | null;
  legacyAliasExample?: string | null;
}

export interface DemoSampleEntry {
  key: 'fresh' | 'risk' | 'unactivated' | 'revoked' | 'forged' | 'alias';
  code: string;
}

export interface RecentQueryEntry {
  code: string;
  outcome: VerifyOutcome;
  checkedAt: string;
}

export interface NormalizedVerifyInput {
  valid: boolean;
  normalized: string;
  kind: 'gs1' | 'sn' | 'alias' | 'empty';
}

/**
 * Determine whether an unauthenticated visitor should land on the public
 * verification homepage ('home') or the dedicated enterprise sign-in page ('signin').
 *
 * Rules:
 * - Pending OIDC identity linking always routes to 'signin'.
 * - Explicit /signin or /auth paths route to 'signin'.
 * - An invitation link (?invite=...) routes to 'signin' so the user can accept it.
 * - Everything else (including / and ?verify=...) lands on the query-focused 'home'.
 */
export function resolveInitialPublicRoute(
  pathname: string,
  search: string,
  hasSsoPending: boolean
): PublicRoute {
  if (hasSsoPending) return 'signin';
  const cleanPath = pathname.replace(/\/+$/, '').toLowerCase() || '/';
  if (cleanPath === '/signin' || cleanPath === '/auth') {
    return 'signin';
  }
  const params = new URLSearchParams(search);
  if ((params.get('invite') || '').trim().length > 0) {
    return 'signin';
  }
  return 'home';
}

/**
 * Normalize and classify user input entered into the public authenticity search bar.
 */
export function normalizeVerifyInput(raw: string): NormalizedVerifyInput {
  const normalized = raw.trim();
  if (!normalized) {
    return { valid: false, normalized: '', kind: 'empty' };
  }
  if (/^https?:\/\//i.test(normalized) || /\/01\/\d{8,14}\/21\//.test(normalized)) {
    return { valid: true, normalized, kind: 'gs1' };
  }
  if (/^[A-Za-z0-9]{2,8}(-[A-Za-z0-9]{2,8}){2,}$/.test(normalized)) {
    return { valid: true, normalized, kind: 'sn' };
  }
  return { valid: true, normalized, kind: 'alias' };
}

/**
 * Maintain a deduplicated, newest-first list of recent verification queries.
 */
export function pushRecentQuery(
  history: RecentQueryEntry[],
  entry: RecentQueryEntry,
  limit = 5
): RecentQueryEntry[] {
  const key = entry.code.trim().toLowerCase();
  if (!key) return history;
  const filtered = history.filter((item) => item.code.trim().toLowerCase() !== key);
  return [{ ...entry, code: entry.code.trim() }, ...filtered].slice(0, Math.max(1, limit));
}

/**
 * Convert server-provided demo samples into an ordered list of non-empty entries.
 */
export function parseDemoSampleEntries(samples?: DemoSamples | null): DemoSampleEntry[] {
  if (!samples) return [];
  const entries: DemoSampleEntry[] = [];
  if (samples.freshGenuine) entries.push({ key: 'fresh', code: samples.freshGenuine });
  if (samples.multiRegionRisk) entries.push({ key: 'risk', code: samples.multiRegionRisk });
  if (samples.unactivated) entries.push({ key: 'unactivated', code: samples.unactivated });
  if (samples.revoked) entries.push({ key: 'revoked', code: samples.revoked });
  if (samples.forgedExample) entries.push({ key: 'forged', code: samples.forgedExample });
  if (samples.legacyAliasExample) entries.push({ key: 'alias', code: samples.legacyAliasExample });
  return entries;
}
