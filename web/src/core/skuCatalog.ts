import { escapeCsvCell } from './auditAndExport';
import type { SKU } from './types';

export type SkuSortField = 'createdAt' | 'skuCode' | 'productName' | 'batchRefs' | 'codeRefs' | 'version';
export type SkuSortDir = 'asc' | 'desc';

export interface SkuQueryOptions {
  q?: string;
  status?: string;
  brand?: string;
  category?: string;
  sortBy?: SkuSortField;
  sortDir?: SkuSortDir;
  page?: number;
  pageSize?: number;
}

export interface SkuCatalogFacets {
  brands: string[];
  categories: string[];
  statusCounts: {
    all: number;
    active: number;
    suspended: number;
    retired: number;
  };
}

export interface SkuCatalogResult {
  items: SKU[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  facets: SkuCatalogFacets;
}

export const SKU_IMPORT_TEMPLATE_CSV = [
  'sku_code,product_name,brand,gtin,spec,category,note',
  'NM-CGM-MINI,NovaMed Mini CGM Sensor,NovaMed,06971234567915,10-Day Patch / BLE 5.3,Medical IoT,便携二代贴片传感器',
  'KT-PUER-2026,Kestrel Ancient Tree Pu-erh,Kestrel Tea,06978888000025,357g 饼茶礼盒,Premium Beverage,云南古树春茶头采',
  'WM-SENS-IND01,Wimotek Industrial Temp Probe,Wimotek,,IP68 / -40~125°C,Industrial IoT,无 GTIN 内部标识工业探头',
].join('\n');

/**
 * Multi-token search, facet extraction, sorting, and pagination for SKU catalogs.
 * Designed to scale smoothly across tens of thousands of SKU records.
 */
export function querySkuCatalog(skus: SKU[], options: SkuQueryOptions = {}): SkuCatalogResult {
  const rawQuery = (options.q ?? '').trim().toLowerCase();
  const tokens = rawQuery ? rawQuery.split(/\s+/).filter(Boolean) : [];
  const statusFilter = (options.status ?? 'all').trim().toLowerCase();
  const brandFilter = (options.brand ?? '').trim();
  const categoryFilter = (options.category ?? '').trim();
  const sortBy: SkuSortField = options.sortBy ?? 'createdAt';
  const sortDir: SkuSortDir = options.sortDir ?? (sortBy === 'skuCode' || sortBy === 'productName' ? 'asc' : 'desc');

  // Collect global facets (brands & categories across entire catalog)
  const brandSet = new Set<string>();
  const categorySet = new Set<string>();
  for (const k of skus) {
    if (k.brand && k.brand.trim()) brandSet.add(k.brand.trim());
    if (k.category && k.category.trim()) categorySet.add(k.category.trim());
  }

  // First narrow by search query + brand + category to compute accurate status counts
  const searchMatched: SKU[] = [];
  const statusCounts = { all: 0, active: 0, suspended: 0, retired: 0 };

  for (const k of skus) {
    if (brandFilter && brandFilter !== 'all' && (k.brand || '').trim() !== brandFilter) {
      continue;
    }
    if (categoryFilter && categoryFilter !== 'all' && (k.category || '').trim() !== categoryFilter) {
      continue;
    }
    if (tokens.length > 0) {
      const haystack = `${k.skuCode} ${k.productName} ${k.brand} ${k.gtin} ${k.spec} ${k.category} ${k.note} v${k.version}`.toLowerCase();
      let matchedAll = true;
      for (const tok of tokens) {
        if (!haystack.includes(tok)) {
          matchedAll = false;
          break;
        }
      }
      if (!matchedAll) continue;
    }

    searchMatched.push(k);
    statusCounts.all += 1;
    if (k.status === 'active') statusCounts.active += 1;
    else if (k.status === 'suspended') statusCounts.suspended += 1;
    else statusCounts.retired += 1;
  }

  // Apply status filter
  const filtered =
    statusFilter && statusFilter !== 'all'
      ? searchMatched.filter((k) => k.status.toLowerCase() === statusFilter)
      : searchMatched;

  // Deterministic sort with exact-match boosting when a search query is present
  const dirMul = sortDir === 'asc' ? 1 : -1;
  const sorted = [...filtered].sort((a, b) => {
    if (rawQuery) {
      const aExact = a.skuCode.toLowerCase() === rawQuery ? 2 : a.skuCode.toLowerCase().startsWith(rawQuery) ? 1 : 0;
      const bExact = b.skuCode.toLowerCase() === rawQuery ? 2 : b.skuCode.toLowerCase().startsWith(rawQuery) ? 1 : 0;
      if (aExact !== bExact) return bExact - aExact;
    }
    let cmp = 0;
    switch (sortBy) {
      case 'skuCode':
        cmp = a.skuCode.localeCompare(b.skuCode) || a.version - b.version;
        break;
      case 'productName':
        cmp = a.productName.localeCompare(b.productName);
        break;
      case 'batchRefs':
        cmp = (a.batchRefs ?? 0) - (b.batchRefs ?? 0);
        break;
      case 'codeRefs':
        cmp = (a.codeRefs ?? 0) - (b.codeRefs ?? 0);
        break;
      case 'version':
        cmp = a.version - b.version;
        break;
      case 'createdAt':
      default:
        cmp = (a.createdAt || '').localeCompare(b.createdAt || '');
        break;
    }
    if (cmp !== 0) return cmp * dirMul;
    return a.id.localeCompare(b.id);
  });

  const total = sorted.length;
  const hasPagination = options.page !== undefined || options.pageSize !== undefined;
  const pageSize = hasPagination ? Math.min(200, Math.max(1, Math.floor(options.pageSize ?? 20))) : Math.max(1, total);
  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const page = hasPagination ? Math.min(totalPages, Math.max(1, Math.floor(options.page ?? 1))) : 1;
  const start = (page - 1) * pageSize;
  const items = hasPagination ? sorted.slice(start, start + pageSize) : sorted;

  return {
    items,
    total,
    page,
    pageSize,
    totalPages,
    facets: {
      brands: Array.from(brandSet).sort((a, b) => a.localeCompare(b)),
      categories: Array.from(categorySet).sort((a, b) => a.localeCompare(b)),
      statusCounts,
    },
  };
}

export interface ParsedSkuImportRow {
  skuCode: string;
  productName: string;
  brand: string;
  gtin: string;
  spec: string;
  category: string;
  note: string;
}

function parseDelimitedLine(line: string, delimiter: ',' | '\t'): string[] {
  const out: string[] = [];
  let cur = '';
  let inQuotes = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (ch === '"') {
      if (inQuotes && line[i + 1] === '"') {
        cur += '"';
        i++;
      } else {
        inQuotes = !inQuotes;
      }
    } else if (ch === delimiter && !inQuotes) {
      out.push(cur.trim());
      cur = '';
    } else {
      cur += ch;
    }
  }
  out.push(cur.trim());
  return out;
}

const HEADER_ALIASES: Record<string, keyof ParsedSkuImportRow> = {
  sku_code: 'skuCode',
  skucode: 'skuCode',
  sku: 'skuCode',
  'sku编码': 'skuCode',
  'sku 编码': 'skuCode',
  product_name: 'productName',
  productname: 'productName',
  product: 'productName',
  name: 'productName',
  '产品名称': 'productName',
  '产品名': 'productName',
  brand: 'brand',
  '品牌': 'brand',
  gtin: 'gtin',
  'gs1_gtin': 'gtin',
  '条码': 'gtin',
  spec: 'spec',
  specification: 'spec',
  '规格': 'spec',
  category: 'category',
  '分类': 'category',
  note: 'note',
  remark: 'note',
  '备注': 'note',
};

/**
 * Parses CSV or TSV text into validated SKU import rows.
 * Supports Chinese and English column headers and skips duplicate skuCode entries within the same file.
 */
export function parseSkuImportCsv(rawText: string): { rows: ParsedSkuImportRow[]; errors: string[] } {
  const cleaned = rawText.replace(/^\uFEFF/, '').replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const lines = cleaned
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l.length > 0 && !l.startsWith('#'));

  if (lines.length < 2) {
    return { rows: [], errors: ['CSV must include a header row and at least one SKU row'] };
  }

  const delimiter: ',' | '\t' = lines[0].includes('\t') && !lines[0].includes(',') ? '\t' : ',';
  const rawHeaders = parseDelimitedLine(lines[0], delimiter);
  const mappedHeaders = rawHeaders.map((h) => HEADER_ALIASES[h.trim().toLowerCase()] ?? null);

  if (!mappedHeaders.includes('skuCode')) {
    return { rows: [], errors: ['Missing required column: sku_code (or SKU编码)'] };
  }
  if (!mappedHeaders.includes('productName')) {
    return { rows: [], errors: ['Missing required column: product_name (or 产品名称)'] };
  }

  const rows: ParsedSkuImportRow[] = [];
  const errors: string[] = [];
  const seenCodes = new Set<string>();

  for (let i = 1; i < lines.length; i++) {
    const cols = parseDelimitedLine(lines[i], delimiter);
    const entry: ParsedSkuImportRow = {
      skuCode: '',
      productName: '',
      brand: '',
      gtin: '',
      spec: '',
      category: '',
      note: '',
    };
    mappedHeaders.forEach((field, idx) => {
      if (field) {
        entry[field] = (cols[idx] ?? '').trim();
      }
    });

    entry.skuCode = entry.skuCode.toUpperCase();
    if (!entry.skuCode) {
      errors.push(`Row ${i + 1}: Missing sku_code`);
      continue;
    }
    if (!entry.productName) {
      errors.push(`Row ${i + 1} (${entry.skuCode}): Missing product_name`);
      continue;
    }
    if (entry.gtin) {
      const digits = entry.gtin.replace(/\D/g, '');
      if (digits.length < 8 || digits.length > 14) {
        errors.push(`Row ${i + 1} (${entry.skuCode}): GTIN must be 8-14 digits or left empty`);
        continue;
      }
      entry.gtin = digits;
    }
    if (seenCodes.has(entry.skuCode)) {
      errors.push(`Row ${i + 1}: Duplicate sku_code "${entry.skuCode}" within import file`);
      continue;
    }
    seenCodes.add(entry.skuCode);
    rows.push(entry);
  }

  return { rows, errors };
}

export function serializeSkusToCsv(skus: SKU[]): string {
  const header = [
    'sku_code',
    'version',
    'status',
    'product_name',
    'brand',
    'gtin',
    'spec',
    'category',
    'batch_refs',
    'code_refs',
    'note',
    'created_at',
  ].join(',');

  const lines = [header];
  for (const k of skus) {
    lines.push(
      [
        k.skuCode,
        k.version,
        k.status,
        k.productName,
        k.brand,
        k.gtin,
        k.spec,
        k.category,
        k.batchRefs ?? 0,
        k.codeRefs ?? 0,
        k.note,
        k.createdAt,
      ]
        .map(escapeCsvCell)
        .join(',')
    );
  }
  return `\uFEFF${lines.join('\n')}`;
}

export interface ComboboxOption {
  value: string;
  label: string;
  sublabel?: string;
  badge?: string;
  keywords?: string;
  disabled?: boolean;
}

/**
 * Ranks and filters local combobox options using multi-token case-insensitive matching.
 * Exact and prefix matches on label/value rise to the top.
 */
export function filterComboboxOptions(
  options: ComboboxOption[],
  query: string,
  maxItems?: number
): ComboboxOption[] {
  const trimmed = query.trim().toLowerCase();
  if (!trimmed) {
    return maxItems && maxItems > 0 ? options.slice(0, maxItems) : options;
  }
  const tokens = trimmed.split(/\s+/).filter(Boolean);
  const scored: Array<{ opt: ComboboxOption; score: number; idx: number }> = [];

  options.forEach((opt, idx) => {
    const labelLow = opt.label.toLowerCase();
    const haystack = `${opt.label} ${opt.sublabel ?? ''} ${opt.badge ?? ''} ${opt.keywords ?? ''}`.toLowerCase();
    for (const tok of tokens) {
      if (!haystack.includes(tok)) return;
    }
    let score = 1;
    if (labelLow === trimmed || opt.value.toLowerCase() === trimmed) score = 4;
    else if (labelLow.startsWith(trimmed)) score = 3;
    else if (labelLow.includes(trimmed)) score = 2;
    scored.push({ opt, score, idx });
  });

  scored.sort((a, b) => b.score - a.score || a.idx - b.idx);
  const result = scored.map((s) => s.opt);
  return maxItems && maxItems > 0 ? result.slice(0, maxItems) : result;
}

/**
 * Adds a whole number of months to an ISO YYYY-MM-DD date string with
 * calendar end-of-month clamping (e.g. 2026-08-31 + 6m -> 2027-02-28).
 * Falls back to today's UTC date when baseIsoDate is empty or malformed.
 */
export function addMonthsToIsoDate(baseIsoDate: string, months: number): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(baseIsoDate.trim());
  const now = new Date();
  let year = now.getUTCFullYear();
  let monthIdx = now.getUTCMonth();
  let day = now.getUTCDate();
  if (match) {
    year = Number(match[1]);
    monthIdx = Number(match[2]) - 1;
    day = Number(match[3]);
  }
  const totalMonths = year * 12 + monthIdx + Math.trunc(months);
  const targetYear = Math.floor(totalMonths / 12);
  const targetMonthIdx = ((totalMonths % 12) + 12) % 12;
  const maxDay = new Date(Date.UTC(targetYear, targetMonthIdx + 1, 0)).getUTCDate();
  const clampedDay = Math.min(day, maxDay);
  const mm = String(targetMonthIdx + 1).padStart(2, '0');
  const dd = String(clampedDay).padStart(2, '0');
  return `${targetYear}-${mm}-${dd}`;
}

