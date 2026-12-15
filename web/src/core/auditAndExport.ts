import type { AuditLogEntry, EpcisEvent, SerialCodeRecord } from './types';
import { buildCodeVerifyUrl, normalizeOptionalGtin } from './masterDataRules';

/**
 * Rolling storage pruning for audit logs:
 * Keeps only entries newer than maxDays AND caps total entries at maxRows (newest first).
 */
export function pruneAuditLogsRolling(
  logs: AuditLogEntry[],
  maxRows: number,
  maxDays: number,
  nowMs: number = Date.now()
): { kept: AuditLogEntry[]; prunedCount: number } {
  const safeMaxRows = Math.max(10, maxRows);
  const cutoffMs = nowMs - Math.max(1, maxDays) * 86_400_000;

  const sorted = [...logs].sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt));
  const withinAge = sorted.filter((item) => {
    const ts = Date.parse(item.createdAt);
    return Number.isNaN(ts) || ts >= cutoffMs;
  });

  const kept = withinAge.slice(0, safeMaxRows);
  return {
    kept,
    prunedCount: Math.max(0, logs.length - kept.length),
  };
}

/**
 * CSV cell escaping with spreadsheet formula injection neutralization (=, +, -, @).
 */
export function escapeCsvCell(value: unknown): string {
  let str = value === null || value === undefined ? '' : String(value);
  if (/^[=+\-@]/.test(str)) {
    str = `'${str}`;
  }
  if (/[",\r\n]/.test(str)) {
    return `"${str.replace(/"/g, '""')}"`;
  }
  return str;
}

export interface CodeExportFilter {
  selectedCodes?: string[];
  status?: string;
  batchNo?: string;
  riskOnly?: boolean;
  query?: string;
}

export function filterCodesForExport(
  codes: SerialCodeRecord[],
  filter: CodeExportFilter
): SerialCodeRecord[] {
  const selectedSet =
    filter.selectedCodes && filter.selectedCodes.length > 0
      ? new Set(filter.selectedCodes)
      : null;
  const q = (filter.query ?? '').trim().toLowerCase();

  return codes.filter((item) => {
    if (selectedSet && !selectedSet.has(item.code)) return false;
    if (filter.status && filter.status !== 'all' && item.status !== filter.status) return false;
    if (filter.batchNo && filter.batchNo !== 'all' && item.batchNo !== filter.batchNo) return false;
    if (filter.riskOnly && !item.riskFlagged) return false;
    if (q) {
      const hay = `${item.code} ${item.productSn || ''} ${item.productName} ${item.batchNo} ${item.gtin} ${item.brand}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });
}

export function serializeCodesToCsv(
  codes: SerialCodeRecord[],
  options?: { issuerUrl?: string; skuByBatchId?: Map<string, string> }
): string {
  const headers = [
    'code',
    'verify_url',
    'product_sn',
    'gtin',
    'batch_no',
    'product_name',
    'brand',
    'status',
    'scan_count',
    'first_scan_at',
    'first_scan_region',
    'distinct_regions',
    'distinct_devices',
    'risk_flagged',
    'created_at',
    'outbound_date',
    'dealer_id',
    'dealer_name',
    'authorized_region',
    'warranty_start',
    'warranty_end',
    'warranty_months',
    'warranty_status',
  ];
  const issuerUrl = options?.issuerUrl ?? '';
  const lines = [headers.join(',')];
  for (const c of codes) {
    const cleanGtin = normalizeOptionalGtin(c.gtin);
    const skuCode = c.skuCode || options?.skuByBatchId?.get(c.batchId) || '';
    const verifyUrl = issuerUrl
      ? buildCodeVerifyUrl(issuerUrl, {
          gtin: cleanGtin,
          skuCode,
          code: c.code,
          serial: c.serial,
        })
      : '';
    lines.push(
      [
        c.code,
        verifyUrl,
        c.productSn ?? '',
        cleanGtin,
        c.batchNo,
        c.productName,
        c.brand,
        c.status,
        c.scanCount,
        c.firstScanAt ?? '',
        c.firstScanRegion ?? '',
        c.distinctRegions.join('|'),
        c.distinctDevices.length,
        c.riskFlagged ? 'true' : 'false',
        c.createdAt,
        c.outboundDate ?? '',
        c.dealerId ?? '',
        c.dealerName ?? '',
        c.authorizedRegion ?? '',
        c.warrantyStart ?? '',
        c.warrantyEnd ?? '',
        c.warrantyMonths ?? 0,
        c.warrantyStatus ?? '',
      ]
        .map(escapeCsvCell)
        .join(',')
    );
  }
  return lines.join('\n');
}

export const IMPORT_TEMPLATES: Record<
  'batches' | 'codes_activate' | 'epcis_events' | 'codes_outbound' | 'sn_binding' | 'skus',
  { filename: string; content: string }
> = {
  batches: {
    filename: 'sn_batch_import_template.csv',
    content: [
      'sku_id,gtin,sku,product_name,brand,batch_no,origin,mfg_date,exp_date,warranty_months,quantity,auto_activate',
      ',06971234567892,SN-PRO-01,Alpine Reserve Single Malt 750ml,Kestrel Spirits,B202612-01,Hangzhou CN,2026-11-20,2031-11-20,36,50,true',
      ',06971234567908,SN-MED-02,Precision Glucose Sensor Pack,NovaMed Bio,B202612-02,Suzhou CN,2026-11-28,2028-11-28,12,30,false',
    ].join('\n'),
  },
  codes_activate: {
    filename: 'sn_code_status_template.csv',
    content: [
      'code,action,parent_box_code,reason',
      'SN-XXXX-XXXX-XXXX-CC,activate,BOX-202612-001,Warehouse outbound scan',
      'SN-YYYY-YYYY-YYYY-DD,revoke,,Damaged packaging recall',
    ].join('\n'),
  },
  epcis_events: {
    filename: 'sn_epcis_events_template.csv',
    content: [
      'code,event_type,biz_step,disposition,read_point,biz_location,note',
      'SN-XXXX-XXXX-XXXX-CC,ObjectEvent,shipping,in_transit,urn:epc:id:sgln:0697123.00001.0,Shanghai Logistics Hub,Dispatched to regional distributor',
    ].join('\n'),
  },
  // One row ships a whole batch (code empty) or a single code.
  codes_outbound: {
    filename: 'sn_outbound_template.csv',
    content: [
      'batch_no,code,dealer_id,policy_id,outbound_date',
      'B202612-01,,dlr-1a2b3c,wrp-12m-v1,2026-12-08',
      'B202612-02,SN-XXXX-XXXX-XXXX-CC,dlr-1a2b3c,wrp-12m-v1,2026-12-08',
    ].join('\n'),
  },
  sn_binding: {
    filename: 'sn_product_binding_template.csv',
    content: [
      'code,product_sn',
      'SN-XXXX-XXXX-XXXX-CC,DEV-202612-0001',
      'SN-YYYY-YYYY-YYYY-DD,DEV-202612-0002',
    ].join('\n'),
  },
  skus: {
    filename: 'sn_sku_import_template.csv',
    content: [
      'sku_code,product_name,brand,gtin,spec,category,note',
      'NM-CGM-MINI,NovaMed Mini CGM Sensor,NovaMed,06971234567915,10-Day Patch / BLE 5.3,Medical IoT,便携二代贴片传感器',
      'KT-PUER-2026,Kestrel Ancient Tree Pu-erh,Kestrel Tea,06978888000025,357g 饼茶礼盒,Premium Beverage,云南古树春茶头采',
      'WM-SENS-IND01,Wimotek Industrial Temp Probe,Wimotek,,IP68 / -40~125°C,Industrial IoT,无 GTIN 内部标识工业探头',
    ].join('\n'),
  },
};

export interface ParsedBatchRow {
  /** sku_id is preferred; sku is the legacy code used to resolve/create one. */
  skuId: string;
  gtin: string;
  sku: string;
  productName: string;
  brand: string;
  batchNo: string;
  origin: string;
  mfgDate: string;
  expDate: string;
  warrantyMonths: number;
  quantity: number;
  autoActivate: boolean;
}

export function parseBatchImportCsv(csvText: string): { rows: ParsedBatchRow[]; errors: string[] } {
  const lines = csvText
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l.length > 0);

  if (lines.length < 2) {
    return { rows: [], errors: ['CSV must include a header row and at least one data row'] };
  }

  const headers = parseCsvLine(lines[0]).map((h) => h.trim().toLowerCase());
  const required = ['batch_no', 'quantity'];
  for (const req of required) {
    if (!headers.includes(req)) {
      return { rows: [], errors: [`Missing required CSV column: ${req}`] };
    }
  }
  // Every row must resolve to one SKU: by sku_id (preferred) or by the legacy
  // sku code. Product columns may then be omitted and are taken from the SKU.
  if (!headers.includes('sku_id') && !headers.includes('sku')) {
    return { rows: [], errors: ['Missing required CSV column: sku_id (or legacy sku)'] };
  }

  const rows: ParsedBatchRow[] = [];
  const errors: string[] = [];

  for (let i = 1; i < lines.length; i++) {
    const cols = parseCsvLine(lines[i]);
    const map: Record<string, string> = {};
    headers.forEach((h, idx) => {
      map[h] = (cols[idx] ?? '').trim();
    });

    const gtin = map.gtin.replace(/\D/g, '');
    const skuId = map.sku_id || '';
    const skuCode = map.sku || '';
    const qty = Number.parseInt(map.quantity, 10);
    if ((gtin.length < 8 || gtin.length > 14) && !skuId && !skuCode) {
      errors.push(`Row ${i + 1}: Invalid GTIN "${map.gtin}" and no sku_id / sku`);
      continue;
    }
    if (!map.batch_no) {
      errors.push(`Row ${i + 1}: Missing batch_no`);
      continue;
    }
    if (!Number.isFinite(qty) || qty < 1 || qty > 1000) {
      errors.push(`Row ${i + 1}: Quantity must be between 1 and 1000`);
      continue;
    }

    rows.push({
      skuId,
      gtin: normalizeOptionalGtin(gtin),
      sku: skuCode || `SKU-${map.batch_no}`,
      productName: map.product_name || '',
      brand: map.brand || 'SN Verified',
      batchNo: map.batch_no,
      origin: map.origin || 'CN',
      mfgDate: map.mfg_date || new Date().toISOString().slice(0, 10),
      expDate: map.exp_date || '2029-12-31',
      warrantyMonths: Math.max(0, Math.min(600, Number.parseInt(map.warranty_months ?? '', 10) || 0)),
      quantity: qty,
      autoActivate: map.auto_activate?.toLowerCase() === 'true' || map.auto_activate === '1',
    });
  }

  return { rows, errors };
}

export interface ParsedOutboundRow {
  lineNo: number;
  batchNo: string;
  code: string;
  dealerId: string;
  policyId: string;
  outboundDate: string;
}

/** Parses the outbound sheet. `code` empty means "ship every code of batch_no". */
export function parseOutboundCsv(csvText: string): { rows: ParsedOutboundRow[]; errors: string[] } {
  const lines = csvText
    .replace(/^\uFEFF/, '')
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l.length > 0);

  if (lines.length < 2) {
    return { rows: [], errors: ['CSV must include a header row and at least one data row'] };
  }

  const headers = parseCsvLine(lines[0]).map((h) => h.trim().toLowerCase());
  if (!headers.includes('dealer_id')) {
    return { rows: [], errors: ['Missing required CSV column: dealer_id'] };
  }
  if (!headers.includes('batch_no') && !headers.includes('code')) {
    return { rows: [], errors: ['Missing required CSV column: batch_no or code'] };
  }

  const rows: ParsedOutboundRow[] = [];
  const errors: string[] = [];
  for (let i = 1; i < lines.length; i++) {
    const cols = parseCsvLine(lines[i]);
    const map: Record<string, string> = {};
    headers.forEach((h, idx) => {
      map[h] = (cols[idx] ?? '').trim();
    });
    const lineNo = i + 1;
    if (!map.dealer_id) {
      errors.push(`Row ${lineNo}: dealer_id is required`);
      continue;
    }
    if (!map.batch_no && !map.code) {
      errors.push(`Row ${lineNo}: batch_no or code is required`);
      continue;
    }
    if (map.outbound_date && !/^\d{4}-\d{2}-\d{2}$/.test(map.outbound_date)) {
      errors.push(`Row ${lineNo}: outbound_date must be YYYY-MM-DD`);
      continue;
    }
    rows.push({
      lineNo,
      batchNo: map.batch_no || '',
      code: map.code || '',
      dealerId: map.dealer_id,
      policyId: map.policy_id || '',
      outboundDate: map.outbound_date || '',
    });
  }
  return { rows, errors };
}

export interface ParsedEpcisRow {
  lineNo: number;
  code: string;
  batchNo: string;
  eventType: EpcisEvent['eventType'];
  bizStep: EpcisEvent['bizStep'];
  disposition: EpcisEvent['disposition'];
  readPoint: string;
  bizLocation: string;
  note: string;
}

const VALID_EPCIS_TYPES = new Set<EpcisEvent['eventType']>([
  'ObjectEvent',
  'AggregationEvent',
  'TransactionEvent',
]);
const VALID_BIZ_STEPS = new Set<EpcisEvent['bizStep']>([
  'commissioning',
  'packing',
  'shipping',
  'receiving',
  'retail_selling',
  'inspecting',
]);
const VALID_DISPOSITIONS = new Set<EpcisEvent['disposition']>([
  'active',
  'in_transit',
  'in_progress',
  'sellable_accessible',
  'recalled',
]);

/** Parses an OpenEPCIS 2.0 batch CSV. Each row targets either a single `code` or an entire `batch_no`. */
export function parseEpcisImportCsv(csvText: string): { rows: ParsedEpcisRow[]; errors: string[] } {
  const lines = csvText
    .replace(/^\uFEFF/, '')
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l.length > 0);

  if (lines.length < 2) {
    return { rows: [], errors: ['CSV must include a header row and at least one data row'] };
  }

  const headers = parseCsvLine(lines[0]).map((h) => h.trim().toLowerCase());
  if (!headers.includes('code') && !headers.includes('batch_no')) {
    return { rows: [], errors: ['Missing required CSV column: code or batch_no'] };
  }

  const rows: ParsedEpcisRow[] = [];
  const errors: string[] = [];
  for (let i = 1; i < lines.length; i++) {
    const cols = parseCsvLine(lines[i]);
    const map: Record<string, string> = {};
    headers.forEach((h, idx) => {
      map[h] = (cols[idx] ?? '').trim();
    });
    const lineNo = i + 1;
    const code = map.code || '';
    const batchNo = map.batch_no || '';
    if (!code && !batchNo) {
      errors.push(`Row ${lineNo}: code or batch_no is required`);
      continue;
    }
    const rawType = (map.event_type || 'ObjectEvent') as EpcisEvent['eventType'];
    const rawStep = (map.biz_step || 'shipping') as EpcisEvent['bizStep'];
    const rawDisp = (map.disposition || 'in_transit') as EpcisEvent['disposition'];
    rows.push({
      lineNo,
      code,
      batchNo,
      eventType: VALID_EPCIS_TYPES.has(rawType) ? rawType : 'ObjectEvent',
      bizStep: VALID_BIZ_STEPS.has(rawStep) ? rawStep : 'inspecting',
      disposition: VALID_DISPOSITIONS.has(rawDisp) ? rawDisp : 'active',
      readPoint: map.read_point || 'urn:epc:id:sgln:0697123.node.1',
      bizLocation: map.biz_location || 'Regional Distribution Hub',
      note: map.note || '',
    });
  }
  return { rows, errors };
}

function parseCsvLine(line: string): string[] {
  const result: string[] = [];
  let current = '';
  let inQuotes = false;

  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (inQuotes) {
      if (ch === '"' && line[i + 1] === '"') {
        current += '"';
        i++;
      } else if (ch === '"') {
        inQuotes = false;
      } else {
        current += ch;
      }
    } else if (ch === '"') {
      inQuotes = true;
    } else if (ch === ',') {
      result.push(current);
      current = '';
    } else {
      current += ch;
    }
  }
  result.push(current);
  return result;
}
