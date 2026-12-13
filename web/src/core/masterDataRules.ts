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
