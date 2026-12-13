import { createHmac, randomBytes } from 'node:crypto';

/**
 * Crockford Base32 alphabet (excludes I, L, O, U to eliminate human reading/OCR ambiguity).
 */
export const CROCKFORD_ALPHABET = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';
const ALPHABET_MAP: Record<string, number> = Object.fromEntries(
  CROCKFORD_ALPHABET.split('').map((ch, idx) => [ch, idx])
);

const DEFAULT_DEV_HMAC_KEY = 'sn-ephemeral-runtime-hmac-fallback';

/** Bounds for the normalized code length. GS1 AI(21) serial stays 1..20 chars. */
export const MIN_TOTAL_LENGTH = 8;
export const MAX_TOTAL_LENGTH = 20;

/** Describes one registered code format. */
export interface CodeFormat {
  prefix: string;
  totalLength: number;
}

/** The legacy V1 format. Kept as the default so all existing callers and
 *  tests keep producing byte-for-byte identical codes. */
export const DEFAULT_FORMAT: CodeFormat = { prefix: 'SN', totalLength: 16 };

export function payloadLength(format: CodeFormat): number {
  return format.totalLength - format.prefix.length - 2;
}

/** Returns a human-readable error, or null when the format is valid. */
export function validateFormat(format: CodeFormat): string | null {
  if (
    !Number.isInteger(format.totalLength) ||
    format.totalLength < MIN_TOTAL_LENGTH ||
    format.totalLength > MAX_TOTAL_LENGTH
  ) {
    return `total length must be between ${MIN_TOTAL_LENGTH} and ${MAX_TOTAL_LENGTH}`;
  }
  const prefix = (format.prefix || '').toUpperCase();
  if (prefix.length < 1 || prefix.length > 4) return 'prefix must be 1 to 4 characters';
  for (const ch of prefix) {
    if (ALPHABET_MAP[ch] === undefined) {
      return `prefix contains ambiguous character "${ch}" (use 0-9 A-Z excluding I, L, O, U)`;
    }
  }
  if (payloadLength({ prefix, totalLength: format.totalLength }) < 2) {
    return 'total length leaves no room for a payload';
  }
  return null;
}

/**
 * Normalize an anti-counterfeit code input: strip spaces/hyphens, uppercase, map common OCR lookalikes.
 */
export function normalizeCode(raw: string | null | undefined): string {
  return (raw ?? '')
    .trim()
    .toUpperCase()
    .replace(/[\s\-_]/g, '')
    .replace(/O/g, '0')
    .replace(/[IL]/g, '1');
}

/**
 * Canonicalize a legacy code for exact-match lookup. Unlike normalizeCode it
 * does NOT fold O/I/L into digits: two distinct historical codes must never
 * collapse onto the same alias key.
 */
export function normalizeAlias(raw: string | null | undefined): string {
  return (raw ?? '').trim().toUpperCase().replace(/[\s\-_\t]/g, '');
}

/** Longest prefix first, so "SN" wins over "S" at the same total length. */
export function formatsLongestFirst(formats: CodeFormat[]): CodeFormat[] {
  return [...formats].sort((a, b) => b.prefix.length - a.prefix.length);
}

export function resolveFormat(norm: string, formats: CodeFormat[]): CodeFormat | undefined {
  return formatsLongestFirst(formats).find(
    (f) => norm.length === f.totalLength && norm.startsWith(f.prefix)
  );
}

/**
 * Render a normalized code in grouped display form. For the legacy V1 format
 * (SN / 16) the output is byte-for-byte the historical SN-XXXX-XXXX-XXXX-CC
 * layout; other lengths are grouped in fours with the two check digits last.
 */
export function formatSerialCode(normalized: string, prefix: string = 'SN'): string {
  const clean = normalizeCode(normalized);
  if (!prefix || !clean.startsWith(prefix)) return rawFallback(normalized);
  const body = clean.slice(prefix.length);
  if (body.length < 4) return rawFallback(normalized);
  const payload = body.slice(0, -2);
  const check = body.slice(-2);
  const parts: string[] = [];
  for (let i = 0; i < payload.length; i += 4) parts.push(payload.slice(i, i + 4));
  parts.push(check);
  return `${prefix}-${parts.join('-')}`;
}

function rawFallback(s: string | null | undefined): string {
  return (s ?? '').trim().toUpperCase();
}

/**
 * Compute 2 Crockford Base32 check characters for a payload of any length >= 2:
 * - Character 1: Weighted Mod-32 Luhn-like structural checksum
 * - Character 2: Keyed HMAC-SHA256 truncated to 5 bits
 *
 * The weighting formula and the "SN:V1:" HMAC domain separator are unchanged
 * from V1, so a 12-character payload yields exactly the same digits as before.
 */
export function computeCheckDigits(payload: string, secretKey: string = DEFAULT_DEV_HMAC_KEY): string {
  if (payload.length < 2) throw new Error('Payload must be at least 2 Crockford Base32 characters');
  let weightedSum = 0;
  for (let i = 0; i < payload.length; i++) {
    const val = ALPHABET_MAP[payload[i]];
    if (val === undefined) throw new Error(`Invalid Crockford Base32 character: ${payload[i]}`);
    const weight = (i % 2 === 0 ? 1 : 3) + (i % 5);
    weightedSum = (weightedSum + val * weight) % 32;
  }
  const structuralDigit = CROCKFORD_ALPHABET[(32 - weightedSum) % 32];
  const mac = createHmac('sha256', secretKey || DEFAULT_DEV_HMAC_KEY)
    .update(`SN:V1:${payload}`)
    .digest();
  const cryptoDigit = CROCKFORD_ALPHABET[mac[0] & 31];
  return `${structuralDigit}${cryptoDigit}`;
}

/**
 * O(1) cryptographic + structural checksum verification against ALL registered
 * formats, including retired ones. The checksum is always evaluated against an
 * official signed code - never against a legacy alias.
 */
export function verifyCodeChecksum(
  rawCode: string | null | undefined,
  secretKey: string = DEFAULT_DEV_HMAC_KEY,
  formats: CodeFormat[] = [DEFAULT_FORMAT]
): { valid: boolean; normalized: string; formatted: string; prefix?: string; reason?: string } {
  const safeRawCode = rawCode ?? '';
  const normalized = normalizeCode(safeRawCode);
  const format = resolveFormat(normalized, formats);
  if (!format) {
    return {
      valid: false,
      normalized,
      formatted: safeRawCode.trim().toUpperCase(),
      reason: 'INVALID_LENGTH_OR_PREFIX',
    };
  }
  const payload = normalized.slice(format.prefix.length, -2);
  const suppliedCheck = normalized.slice(-2);

  for (const ch of payload + suppliedCheck) {
    if (ALPHABET_MAP[ch] === undefined) {
      return {
        valid: false,
        normalized,
        formatted: safeRawCode.trim().toUpperCase(),
        prefix: format.prefix,
        reason: 'INVALID_ALPHABET',
      };
    }
  }

  const expectedCheck = computeCheckDigits(payload, secretKey);
  if (expectedCheck !== suppliedCheck) {
    return {
      valid: false,
      normalized,
      formatted: formatSerialCode(normalized, format.prefix),
      prefix: format.prefix,
      reason: 'CHECKSUM_MISMATCH',
    };
  }

  return {
    valid: true,
    normalized,
    formatted: formatSerialCode(normalized, format.prefix),
    prefix: format.prefix,
  };
}

/** Generate a single globally unique, unpredictable cryptographic code. */
export function generateSingleCode(
  secretKey: string = DEFAULT_DEV_HMAC_KEY,
  batchSalt: string = '',
  format: CodeFormat = DEFAULT_FORMAT
): { code: string; serial: string } {
  const err = validateFormat(format);
  if (err) throw new Error(err);
  const prefix = format.prefix.toUpperCase();
  const len = payloadLength({ prefix, totalLength: format.totalLength });

  const entropy = randomBytes(16);
  const mixed = createHmac('sha256', secretKey || DEFAULT_DEV_HMAC_KEY)
    .update(entropy)
    .update(batchSalt)
    .update(String(Date.now()))
    .digest();

  let payload = '';
  for (let i = 0; i < len; i++) {
    const idx = (mixed[i] ^ mixed[i + 12]) & 31;
    payload += CROCKFORD_ALPHABET[idx];
  }
  const ck = computeCheckDigits(payload, secretKey);
  const normalized = `${prefix}${payload}${ck}`;
  return {
    code: formatSerialCode(normalized, prefix),
    serial: `${payload}${ck}`,
  };
}

/** Generate a guaranteed-unique batch of cryptographic serial codes. */
export function generateSerialBatch(
  count: number,
  secretKey: string = DEFAULT_DEV_HMAC_KEY,
  batchSalt: string = '',
  existingCodes: Set<string> = new Set(),
  format: CodeFormat = DEFAULT_FORMAT
): Array<{ code: string; serial: string }> {
  const safeCount = Math.max(1, Math.min(count, 5000));
  const results: Array<{ code: string; serial: string }> = [];
  const localSet = new Set<string>(existingCodes);

  let attempts = 0;
  while (results.length < safeCount && attempts < safeCount * 5) {
    attempts++;
    const item = generateSingleCode(secretKey, `${batchSalt}:${attempts}`, format);
    if (!localSet.has(item.code)) {
      localSet.add(item.code);
      results.push(item);
    }
  }
  return results;
}

/**
 * Build a GS1 Digital Link compliant URI:
 *   https://issuer.example.com/01/{gtin}/21/{serial}
 */
export function buildGs1DigitalLink(
  issuerUrl: string,
  gtin: string,
  serialOrCode: string,
  prefix: string = 'SN'
): string {
  const base = issuerUrl.replace(/\/+$/, '');
  const cleanGtin = gtin.replace(/\D/g, '').padStart(14, '0').slice(0, 14);
  const clean = normalizeCode(serialOrCode);
  const cleanSerial = clean.startsWith(prefix) ? clean.slice(prefix.length) : clean;
  return `${base}/01/${cleanGtin}/21/${cleanSerial}`;
}

/** Parse a GS1 Digital Link URL or direct code into a formatted official code. */
export function extractCodeFromInput(
  input: string | null | undefined,
  formats: CodeFormat[] = [DEFAULT_FORMAT]
): { code: string; gtin?: string } {
  const trimmed = (input ?? '').trim();
  const gs1Match = trimmed.match(/\/01\/(\d{8,14})\/21\/([A-Za-z0-9\-_]+)/i);
  if (gs1Match) {
    const gtin = gs1Match[1];
    const serial = normalizeCode(gs1Match[2]);
    const format = formatsLongestFirst(formats).find(
      (f) => f.prefix.length + serial.length === f.totalLength
    );
    const resolved = format ?? formats[0] ?? DEFAULT_FORMAT;
    return { code: formatSerialCode(resolved.prefix + serial, resolved.prefix), gtin };
  }
  const norm = normalizeCode(trimmed);
  const format = resolveFormat(norm, formats);
  return { code: format ? formatSerialCode(norm, format.prefix) : rawFallback(trimmed) };
}

/** Reconstruct and verify an official code from a GS1 AI(21) serial alone. */
export function resolveSerial(
  serial: string,
  secretKey: string = DEFAULT_DEV_HMAC_KEY,
  formats: CodeFormat[] = [DEFAULT_FORMAT]
): { formatted: string; valid: boolean } {
  const clean = normalizeCode(serial);
  if (clean.length < 4) return { formatted: rawFallback(serial), valid: false };
  for (const f of formatsLongestFirst(formats)) {
    if (f.prefix.length + clean.length !== f.totalLength) continue;
    const payload = clean.slice(0, -2);
    const supplied = clean.slice(-2);
    if (computeCheckDigits(payload, secretKey) === supplied) {
      return { formatted: formatSerialCode(f.prefix + clean, f.prefix), valid: true };
    }
  }
  return { formatted: rawFallback(serial), valid: false };
}
