import test from 'node:test';
import assert from 'node:assert/strict';
import {
  escapeCsvCell,
  IMPORT_TEMPLATES,
  parseBatchImportCsv,
  parseEpcisImportCsv,
  pruneAuditLogsRolling,
  serializeCodesToCsv,
} from './auditAndExport';
import type { AuditLogEntry, SerialCodeRecord } from './types';

test('rolling audit pruner enforces both maxDays and maxRows', () => {
  const now = Date.parse('2026-12-02T12:00:00.000Z');
  const logs: AuditLogEntry[] = Array.from({ length: 20 }, (_, i) => ({
    id: `log-${i}`,
    actor: 'admin',
    actorRole: 'super_admin',
    action: 'code.generate',
    target: `B-${i}`,
    result: 'success',
    ip: '127.0.0.1',
    detail: 'Generated batch',
    // First 15 within 5 days, last 5 older than 40 days
    createdAt: new Date(now - (i < 15 ? i * 3600_000 : 45 * 86_400_000)).toISOString(),
  }));

  const { kept, prunedCount } = pruneAuditLogsRolling(logs, 12, 30, now);
  assert.equal(kept.length, 12);
  assert.equal(prunedCount, 8);
});

test('CSV export neutralizes spreadsheet formula injection, strips zero GTIN, and includes verify_url', () => {
  assert.equal(escapeCsvCell('=SUM(A1:A2)'), "'=SUM(A1:A2)");
  const row: SerialCodeRecord = {
    code: 'SN-1234-5678-90AB-CD',
    serial: '1234567890ABCD',
    gtin: '06971234567892',
    batchId: 'b1',
    batchNo: 'B01',
    productName: 'Premium Tea, Special',
    brand: 'Kestrel',
    status: 'active',
    scanCount: 2,
    firstScanAt: '2026-12-01T10:00:00.000Z',
    firstScanRegion: 'CN / Hangzhou',
    lastScanAt: '2026-12-02T10:00:00.000Z',
    lastScanRegion: 'CN / Shanghai',
    distinctRegions: ['CN / Hangzhou', 'CN / Shanghai'],
    distinctDevices: ['d1', 'd2'],
    riskFlagged: true,
    createdAt: '2026-11-30T10:00:00.000Z',
    activatedAt: '2026-11-30T11:00:00.000Z',
    revokedAt: null,
  };
  const csv = serializeCodesToCsv([row], { issuerUrl: 'https://verify.example.com' });
  assert.ok(csv.includes('"Premium Tea, Special"'));
  assert.ok(csv.includes('CN / Hangzhou|CN / Shanghai'));
  assert.ok(csv.includes('https://verify.example.com/01/06971234567892/21/1234567890ABCD'));

  const noGtinRow: SerialCodeRecord = {
    ...row,
    gtin: '00000000000000',
    skuCode: 'WM-001',
  };
  const csv2 = serializeCodesToCsv([noGtinRow], { issuerUrl: 'https://verify.example.com' });
  assert.ok(!csv2.includes('00000000000000'));
  assert.ok(csv2.includes('https://verify.example.com/p/WM-001/SN-1234-5678-90AB-CD'));
});

test('batch CSV import template parses cleanly and leaves missing GTIN empty', () => {
  const parsed = parseBatchImportCsv(IMPORT_TEMPLATES.batches.content);
  assert.equal(parsed.errors.length, 0);
  assert.equal(parsed.rows.length, 2);
  assert.equal(parsed.rows[0].quantity, 50);
  assert.equal(parsed.rows[0].autoActivate, true);
  assert.equal(parsed.rows[1].autoActivate, false);

  const noGtin = parseBatchImportCsv(
    'sku_id,gtin,sku,product_name,brand,batch_no,origin,mfg_date,exp_date,warranty_months,quantity,auto_activate\n, ,WM-01,Probe,Wimotek,B01,CN,2026-12-01,2029-12-01,12,5,false'
  );
  assert.equal(noGtin.errors.length, 0);
  assert.equal(noGtin.rows[0].gtin, '');
});

test('parseEpcisImportCsv parses code and batch_no rows cleanly', () => {
  const parsed = parseEpcisImportCsv(IMPORT_TEMPLATES.epcis_events.content);
  assert.equal(parsed.errors.length, 0);
  assert.equal(parsed.rows.length, 1);
  assert.equal(parsed.rows[0].code, 'SN-XXXX-XXXX-XXXX-CC');
  assert.equal(parsed.rows[0].bizStep, 'shipping');
  assert.equal(parsed.rows[0].disposition, 'in_transit');

  const batchCsv = parseEpcisImportCsv(
    'batch_no,event_type,biz_step,disposition,biz_location,note\nB202612-01,ObjectEvent,receiving,in_progress,Shanghai Hub,Arrived'
  );
  assert.equal(batchCsv.errors.length, 0);
  assert.equal(batchCsv.rows[0].batchNo, 'B202612-01');
  assert.equal(batchCsv.rows[0].bizStep, 'receiving');
});
