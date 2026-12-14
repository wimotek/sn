import type { OrgCustomPortal, OrgPortalTemplate, PortalThemePreset } from './types';

export const PORTAL_THEME_PRESETS: PortalThemePreset[] = [
  'cobalt-trust',
  'emerald-medical',
  'obsidian-luxury',
  'slate-industrial',
];

const FQDN_RE =
  /^(?=.{4,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
const IPV4_RE = /^\d{1,3}(\.\d{1,3}){3}$/;
const BLOCKED_SUFFIXES = ['.local', '.localhost', '.internal', '.lan', '.home.arpa'];

export interface DomainValidationResult {
  valid: boolean;
  normalized: string;
  error?: string;
}

/**
 * Normalize a host header or user-supplied domain (strip port, trailing dot, lowercase).
 */
export function normalizeHostname(raw: string): string {
  const trimmed = String(raw || '').trim().toLowerCase();
  if (!trimmed) return '';
  // Strip port if present (not IPv6)
  const noPort = trimmed.includes(':') && !trimmed.startsWith('[')
    ? trimmed.split(':')[0]
    : trimmed;
  return noPort.replace(/\.+$/, '');
}

/**
 * Strictly validate an organization custom domain FQDN.
 * Rejects schemes, paths, IP literals, localhost, internal TLDs, and the platform's own host.
 */
export function validateCustomDomain(
  raw: string,
  platformHost?: string
): DomainValidationResult {
  const trimmed = String(raw || '').trim().toLowerCase();
  if (!trimmed) {
    return { valid: false, normalized: '', error: 'Domain is required' };
  }
  if (trimmed.includes('://') || trimmed.includes('/') || trimmed.includes('?') || trimmed.includes('#') || /\s/.test(trimmed)) {
    return {
      valid: false,
      normalized: '',
      error: 'Enter only the hostname (e.g. verify.example.com), without http:// or paths',
    };
  }
  if (trimmed.includes(':')) {
    return { valid: false, normalized: '', error: 'Domain must not include a port number' };
  }
  const normalized = trimmed.replace(/\.+$/, '');
  if (
    normalized === 'localhost' ||
    IPV4_RE.test(normalized) ||
    BLOCKED_SUFFIXES.some((s) => normalized.endsWith(s))
  ) {
    return {
      valid: false,
      normalized: '',
      error: 'Localhost, IP addresses, and internal hostnames are not permitted',
    };
  }
  if (!FQDN_RE.test(normalized)) {
    return {
      valid: false,
      normalized: '',
      error: 'Invalid domain format (expected e.g. verify.yourbrand.com)',
    };
  }
  const cleanPlatform = platformHost ? normalizeHostname(platformHost) : '';
  if (cleanPlatform && normalized === cleanPlatform) {
    return {
      valid: false,
      normalized: '',
      error: 'Custom domain cannot be the same as the platform primary domain',
    };
  }
  return { valid: true, normalized };
}

/**
 * Validate optional external URLs in portal templates (logoUrl, officialWebsite).
 * Strictly permits https: only and blocks private/loopback hosts.
 */
export function validateSafeHttpsUrl(raw: string): { valid: boolean; normalized: string; error?: string } {
  const trimmed = String(raw || '').trim();
  if (!trimmed) return { valid: true, normalized: '' };
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { valid: false, normalized: '', error: 'Invalid URL format' };
  }
  if (parsed.protocol !== 'https:') {
    return { valid: false, normalized: '', error: 'Only https:// URLs are allowed' };
  }
  const host = parsed.hostname.toLowerCase();
  if (
    host === 'localhost' ||
    host === '127.0.0.1' ||
    host === '0.0.0.0' ||
    host === '::1' ||
    host === '169.254.169.254' ||
    host.startsWith('10.') ||
    host.startsWith('192.168.') ||
    /^172\.(1[6-9]|2\d|3[0-1])\./.test(host) ||
    BLOCKED_SUFFIXES.some((s) => host.endsWith(s))
  ) {
    return { valid: false, normalized: '', error: 'Private or loopback URLs are not allowed' };
  }
  return { valid: true, normalized: parsed.toString() };
}

export function buildDefaultPortalTemplate(orgName: string): OrgPortalTemplate {
  const safeName = orgName.trim() || 'Brand';
  return {
    brandTitle: `${safeName} 官方防伪查验中心`,
    tagline: `${safeName} · GS1 Digital Link · OpenEPCIS 2.0`,
    heroTitle: `${safeName} 官方正品查验与溯源`,
    heroSubtitle: `输入包装上的 ${safeName} 专属防伪码或扫描 GS1 二维码，实时验证真伪并查看官方供应链流转记录。`,
    searchPlaceholder: '输入防伪码（如 SN-XXXX-XXXX-XXXX-CC）或 GS1 链接',
    accentPreset: 'cobalt-trust',
    logoUrl: '',
    bannerNotice: '',
    supportEmail: '',
    supportPhone: '',
    officialWebsite: '',
    footerCopyright: `© ${new Date().getFullYear()} ${safeName}. All rights reserved.`,
    showGuideSection: true,
    showStandardsSection: true,
    showFaqSection: true,
    customFaq: [],
  };
}

export function buildDnsVerificationRecord(
  domain: string,
  recordType: 'TXT' | 'CNAME',
  token: string,
  cnameTarget: string
): { dnsRecordHost: string; dnsRecordValue: string; cnameTarget: string } {
  const cleanDomain = normalizeHostname(domain);
  const cleanTarget = normalizeHostname(cnameTarget) || 'verify.sn-platform.io';
  if (recordType === 'CNAME') {
    return {
      dnsRecordHost: cleanDomain,
      dnsRecordValue: cleanTarget,
      cnameTarget: cleanTarget,
    };
  }
  return {
    dnsRecordHost: cleanDomain ? `_sn-verify.${cleanDomain}` : '',
    dnsRecordValue: token ? `sn-verify=${token}` : '',
    cnameTarget: cleanTarget,
  };
}

/**
 * Returns true ONLY when the organization's custom portal is enabled by Super Admin,
 * its DNS verification has passed, and the incoming hostname matches.
 */
export function isPortalActiveForDomain(
  portal: Pick<OrgCustomPortal, 'enabled' | 'domainStatus' | 'customDomain'> | undefined | null,
  incomingHost: string
): boolean {
  if (!portal || !portal.enabled || portal.domainStatus !== 'verified') return false;
  const target = normalizeHostname(portal.customDomain);
  const incoming = normalizeHostname(incomingHost);
  return Boolean(target && incoming && target === incoming);
}

/**
 * Sanitize and validate incoming portal template updates.
 */
export function sanitizePortalTemplate(
  patch: Partial<OrgPortalTemplate>,
  base: OrgPortalTemplate
): { ok: true; template: OrgPortalTemplate } | { ok: false; error: string } {
  const logoCheck =
    patch.logoUrl !== undefined
      ? validateSafeHttpsUrl(patch.logoUrl)
      : { valid: true, normalized: base.logoUrl || '' };
  if (!logoCheck.valid) {
    return { ok: false, error: `Logo URL: ${logoCheck.error}` };
  }

  const siteCheck =
    patch.officialWebsite !== undefined
      ? validateSafeHttpsUrl(patch.officialWebsite)
      : { valid: true, normalized: base.officialWebsite || '' };
  if (!siteCheck.valid) {
    return { ok: false, error: `Official website URL: ${siteCheck.error}` };
  }

  const preset =
    patch.accentPreset && PORTAL_THEME_PRESETS.includes(patch.accentPreset)
      ? patch.accentPreset
      : base.accentPreset;

  const cleanText = (val: unknown, fallback: string, maxLen: number) =>
    val === undefined ? fallback : String(val).trim().slice(0, maxLen);

  let customFaq = base.customFaq || [];
  if (Array.isArray(patch.customFaq)) {
    customFaq = patch.customFaq
      .slice(0, 8)
      .map((item) => ({
        q: String(item?.q || '').trim().slice(0, 160),
        a: String(item?.a || '').trim().slice(0, 600),
      }))
      .filter((item) => item.q.length > 0 && item.a.length > 0);
  }

  const brandTitle = cleanText(patch.brandTitle, base.brandTitle, 80);
  const heroTitle = cleanText(patch.heroTitle, base.heroTitle, 100);
  if (!brandTitle) return { ok: false, error: 'Brand title cannot be empty' };
  if (!heroTitle) return { ok: false, error: 'Hero headline cannot be empty' };

  return {
    ok: true,
    template: {
      brandTitle,
      tagline: cleanText(patch.tagline, base.tagline, 120),
      heroTitle,
      heroSubtitle: cleanText(patch.heroSubtitle, base.heroSubtitle, 260),
      searchPlaceholder: cleanText(patch.searchPlaceholder, base.searchPlaceholder, 120),
      accentPreset: preset,
      logoUrl: logoCheck.normalized,
      bannerNotice: cleanText(patch.bannerNotice, base.bannerNotice || '', 160),
      supportEmail: cleanText(patch.supportEmail, base.supportEmail || '', 120),
      supportPhone: cleanText(patch.supportPhone, base.supportPhone || '', 60),
      officialWebsite: siteCheck.normalized,
      footerCopyright: cleanText(patch.footerCopyright, base.footerCopyright || '', 140),
      showGuideSection:
        typeof patch.showGuideSection === 'boolean' ? patch.showGuideSection : base.showGuideSection,
      showStandardsSection:
        typeof patch.showStandardsSection === 'boolean'
          ? patch.showStandardsSection
          : base.showStandardsSection,
      showFaqSection:
        typeof patch.showFaqSection === 'boolean' ? patch.showFaqSection : base.showFaqSection,
      customFaq,
    },
  };
}
