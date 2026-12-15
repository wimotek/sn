import type { SerialCodeRecord } from './types';

export interface ProductSnValidation {
  valid: boolean;
  normalized: string;
  error?: string;
}

export interface ParsedSnPair {
  code: string;
  productSn: string;
  line: number;
}

export interface ParsedSnPairResult {
  pairs: ParsedSnPair[];
  errors: string[];
}

export interface ParsedSnListResult {
  snList: string[];
  errors: string[];
}

const SN_ALLOWED_RE = /^[A-Za-z0-9._:/-]+$/;

/**
 * Normalize a physical product serial number for storage.
 * Trims surrounding whitespace and collapses internal runs of whitespace.
 */
export function normalizeProductSn(raw: string): string {
  return String(raw ?? '')
    .replace(/[\r\n\t]+/g, ' ')
    .trim();
}

/**
 * Case-insensitive canonical key for 1:1 uniqueness checks.
 */
export function productSnKey(raw: string): string {
  return normalizeProductSn(raw).toUpperCase();
}

/**
 * Validate a physical product serial number.
 * Empty values are rejected here; callers that support unbinding should check empty first.
 */
export function validateProductSn(raw: string): ProductSnValidation {
  const normalized = normalizeProductSn(raw);
  if (!normalized) {
    return { valid: false, normalized: '', error: 'Product SN cannot be empty' };
  }
  if (normalized.length < 2 || normalized.length > 64) {
    return {
      valid: false,
      normalized,
      error: 'Product SN must be between 2 and 64 characters',
    };
  }
  if (!SN_ALLOWED_RE.test(normalized)) {
    return {
      valid: false,
      normalized,
      error: 'Product SN may only contain letters, digits, and - _ . : /',
    };
  }
  return { valid: true, normalized };
}

/**
 * Enforce 1:1 uniqueness: returns another non-revoked code that already holds
 * the same product SN (case-insensitive), or null if no conflict exists.
 * Revoked codes release their SN so a damaged label can be replaced.
 */
export function findProductSnConflict(
  codes: ReadonlyArray<Pick<SerialCodeRecord, 'code' | 'status' | 'productSn'>>,
  targetCode: string,
  candidateSn: string
): Pick<SerialCodeRecord, 'code' | 'status' | 'productSn'> | null {
  const key = productSnKey(candidateSn);
  if (!key) return null;
  const targetKey = targetCode.trim().toUpperCase();
  for (const rec of codes) {
    if (rec.code.trim().toUpperCase() === targetKey) continue;
    if (rec.status === 'revoked') continue;
    if (rec.productSn && productSnKey(rec.productSn) === key) {
      return rec;
    }
  }
  return null;
}

function splitFlexibleRow(line: string): string[] {
  // Support CSV (comma), TSV (Excel paste), and semicolon-separated rows.
  const delimiter = line.includes('\t') ? '\t' : line.includes(',') ? ',' : line.includes(';') ? ';' : ',';
  const cols: string[] = [];
  let current = '';
  let inQuotes = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (ch === '"') {
      if (inQuotes && line[i + 1] === '"') {
        current += '"';
        i++;
      } else {
        inQuotes = !inQuotes;
      }
    } else if (ch === delimiter && !inQuotes) {
      cols.push(current.trim());
      current = '';
    } else {
      current += ch;
    }
  }
  cols.push(current.trim());
  return cols;
}

/**
 * Parse a 2-column mapping sheet (`code,product_sn`) for batch 1:1 binding.
 * Auto-skips header rows and catches duplicate codes or duplicate SNs inside the file.
 */
export function parseSnPairCsv(text: string): ParsedSnPairResult {
  const rawLines = String(text ?? '')
    .replace(/^\uFEFF/, '')
    .replace(/\r\n/g, '\n')
    .replace(/\r/g, '\n')
    .split('\n');

  const pairs: ParsedSnPair[] = [];
  const errors: string[] = [];
  const seenCodes = new Set<string>();
  const seenSns = new Set<string>();

  for (let idx = 0; idx < rawLines.length; idx++) {
    const trimmed = rawLines[idx].trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const cols = splitFlexibleRow(trimmed);
    const lineNo = idx + 1;

    if (cols.length < 2) {
      errors.push(`Row ${lineNo}: expected 2 columns (code, product_sn)`);
      continue;
    }

    const col0 = cols[0].trim();
    const col1 = cols[1].trim();
    if (
      pairs.length === 0 &&
      seenCodes.size === 0 &&
      /^(code|verify_code|serial_code|防伪码|验证码)$/i.test(col0.replace(/\s+/g, '_')) &&
      /^(product_sn|sn|device_sn|产品sn|机身sn|序列号)$/i.test(col1.replace(/\s+/g, '_'))
    ) {
      continue;
    }

    if (!col0) {
      errors.push(`Row ${lineNo}: missing verification code`);
      continue;
    }

    const snCheck = validateProductSn(col1);
    if (!snCheck.valid) {
      errors.push(`Row ${lineNo}: ${snCheck.error}`);
      continue;
    }

    const codeKey = col0.toUpperCase();
    const snKey = productSnKey(snCheck.normalized);
    if (seenCodes.has(codeKey)) {
      errors.push(`Row ${lineNo}: duplicate verification code ${col0}`);
      continue;
    }
    if (seenSns.has(snKey)) {
      errors.push(`Row ${lineNo}: duplicate product SN ${snCheck.normalized}`);
      continue;
    }

    seenCodes.add(codeKey);
    seenSns.add(snKey);
    pairs.push({ code: col0, productSn: snCheck.normalized, line: lineNo });
  }

  return { pairs, errors };
}

/**
 * Parse a single-column list of product SNs (newline or comma separated)
 * for sequential auto-pairing against unbound codes in a batch.
 */
export function parseSnListLines(text: string): ParsedSnListResult {
  const rawLines = String(text ?? '')
    .replace(/^\uFEFF/, '')
    .replace(/\r\n/g, '\n')
    .replace(/\r/g, '\n')
    .split('\n');

  const snList: string[] = [];
  const errors: string[] = [];
  const seen = new Set<string>();

  for (let idx = 0; idx < rawLines.length; idx++) {
    const trimmed = rawLines[idx].trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const lineNo = idx + 1;
    // Allow first column if pasted from a CSV with header
    const firstCol = splitFlexibleRow(trimmed)[0]?.trim() ?? '';
    if (
      snList.length === 0 &&
      /^(product_sn|sn|device_sn|产品sn|机身sn|序列号)$/i.test(firstCol.replace(/\s+/g, '_'))
    ) {
      continue;
    }
    const check = validateProductSn(firstCol);
    if (!check.valid) {
      errors.push(`Row ${lineNo}: ${check.error}`);
      continue;
    }
    const key = productSnKey(check.normalized);
    if (seen.has(key)) {
      errors.push(`Row ${lineNo}: duplicate product SN ${check.normalized}`);
      continue;
    }
    seen.add(key);
    snList.push(check.normalized);
  }

  return { snList, errors };
}
