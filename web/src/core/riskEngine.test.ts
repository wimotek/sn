import test from 'node:test';
import assert from 'node:assert/strict';
import { generateSingleCode } from './crypto';
import { evaluateVerification, SlidingWindowRateLimiter } from './riskEngine';
import type { SerialCodeRecord } from './types';

const TEST_SECRET = 'risk-test-secret-key';

function makeRecord(code: string, status: SerialCodeRecord['status'] = 'active'): SerialCodeRecord {
  return {
    code,
    serial: code.replace(/^SN-/, '').replace(/-/g, ''),
    gtin: '06971234567892',
    batchId: 'batch-1',
    batchNo: 'B2026-01',
    productName: 'Test Sensor',
    brand: 'NovaMed',
    status,
    scanCount: 0,
    firstScanAt: null,
    firstScanRegion: null,
    lastScanAt: null,
    lastScanRegion: null,
    distinctRegions: [],
    distinctDevices: [],
    riskFlagged: false,
    createdAt: '2026-12-01T00:00:00.000Z',
    activatedAt: status === 'active' ? '2026-12-01T01:00:00.000Z' : null,
    revokedAt: status === 'revoked' ? '2026-12-01T02:00:00.000Z' : null,
  };
}

test('6-state verification machine distinguishes FIRST_GENUINE, REPEAT_SCAN, UNACTIVATED, FORGED, REVOKED, RATE_LIMITED', () => {
  const { code } = generateSingleCode(TEST_SECRET, 'STATES');

  // Unactivated
  const unact = evaluateVerification({
    rawCode: code,
    record: makeRecord(code, 'unactivated'),
    secretKey: TEST_SECRET,
    ip: '1.1.1.1',
    regionLabel: 'CN / Shanghai',
    deviceHash: 'dev-1',
    rateLimited: false,
    regionThreshold: 2,
    deviceThreshold: 4,
    nowIso: '2026-12-02T00:00:00.000Z',
  });
  assert.equal(unact.outcome, 'UNACTIVATED');

  // Revoked
  const rev = evaluateVerification({
    rawCode: code,
    record: makeRecord(code, 'revoked'),
    secretKey: TEST_SECRET,
    ip: '1.1.1.1',
    regionLabel: 'CN / Shanghai',
    deviceHash: 'dev-1',
    rateLimited: false,
    regionThreshold: 2,
    deviceThreshold: 4,
    nowIso: '2026-12-02T00:00:00.000Z',
  });
  assert.equal(rev.outcome, 'REVOKED');

  // Forged
  const forged = evaluateVerification({
    rawCode: 'SN-FFFF-FFFF-FFFF-FF',
    record: undefined,
    secretKey: TEST_SECRET,
    ip: '1.1.1.1',
    regionLabel: 'CN / Shanghai',
    deviceHash: 'dev-1',
    rateLimited: false,
    regionThreshold: 2,
    deviceThreshold: 4,
    nowIso: '2026-12-02T00:00:00.000Z',
  });
  assert.equal(forged.outcome, 'FORGED');
  assert.equal(forged.validChecksum, false);

  // Rate limited
  const limited = evaluateVerification({
    rawCode: code,
    record: makeRecord(code, 'active'),
    secretKey: TEST_SECRET,
    ip: '9.9.9.9',
    regionLabel: 'CN / Shanghai',
    deviceHash: 'dev-1',
    rateLimited: true,
    regionThreshold: 2,
    deviceThreshold: 4,
    nowIso: '2026-12-02T00:00:00.000Z',
  });
  assert.equal(limited.outcome, 'RATE_LIMITED');
  assert.equal(limited.newRiskAlerts.length, 1);

  // First genuine -> Repeat scan -> Multi-region high risk (>= 2 regions)
  const first = evaluateVerification({
    rawCode: code,
    record: makeRecord(code, 'active'),
    secretKey: TEST_SECRET,
    ip: '1.1.1.1',
    regionLabel: 'CN / Shanghai',
    deviceHash: 'dev-1',
    rateLimited: false,
    regionThreshold: 2,
    deviceThreshold: 4,
    nowIso: '2026-12-02T00:01:00.000Z',
  });
  assert.equal(first.outcome, 'FIRST_GENUINE');
  assert.equal(first.updatedRecord?.scanCount, 1);
  assert.equal(first.updatedRecord?.firstScanRegion, 'CN / Shanghai');
  assert.equal(first.newRiskAlerts.length, 0);

  const secondDiffRegion = evaluateVerification({
    rawCode: code,
    record: first.updatedRecord,
    secretKey: TEST_SECRET,
    ip: '2.2.2.2',
    regionLabel: 'JP / Tokyo',
    deviceHash: 'dev-2',
    rateLimited: false,
    regionThreshold: 2,
    deviceThreshold: 4,
    nowIso: '2026-12-02T00:05:00.000Z',
  });
  assert.equal(secondDiffRegion.outcome, 'REPEAT_SCAN');
  assert.equal(secondDiffRegion.updatedRecord?.scanCount, 2);
  assert.equal(secondDiffRegion.updatedRecord?.riskFlagged, true);
  assert.ok(secondDiffRegion.newRiskAlerts.some((a) => a.reason === 'MULTI_REGION'));
});

test('multi-device risk alert triggers at 4+ distinct devices even in same region', () => {
  const { code } = generateSingleCode(TEST_SECRET, 'DEVICES');
  let rec: SerialCodeRecord | undefined = makeRecord(code, 'active');
  let alertsTriggered = 0;

  for (let i = 1; i <= 4; i++) {
    const res = evaluateVerification({
      rawCode: code,
      record: rec,
      secretKey: TEST_SECRET,
      ip: `10.0.0.${i}`,
      regionLabel: 'CN / Shenzhen',
      deviceHash: `device-${i}`,
      rateLimited: false,
      regionThreshold: 2,
      deviceThreshold: 4,
      nowIso: `2026-12-02T00:0${i}:00.000Z`,
    });
    rec = res.updatedRecord;
    alertsTriggered += res.newRiskAlerts.filter((a) => a.reason === 'MULTI_DEVICE').length;
  }

  assert.equal(rec?.distinctDevices.length, 4);
  assert.equal(rec?.riskFlagged, true);
  assert.equal(alertsTriggered, 1);
});

test('IP sliding window rate limiter enforces 30 requests per 60 seconds', () => {
  const limiter = new SlidingWindowRateLimiter();
  const baseTime = 1_700_000_000_000;

  for (let i = 0; i < 30; i++) {
    const d = limiter.check('203.0.113.55', 30, 60, baseTime + i * 100);
    assert.equal(d.allowed, true);
  }

  const blocked = limiter.check('203.0.113.55', 30, 60, baseTime + 5_000);
  assert.equal(blocked.allowed, false);
  assert.equal(blocked.remaining, 0);

  // After 61 seconds window slides and allows requests again
  const recovered = limiter.check('203.0.113.55', 30, 60, baseTime + 65_000);
  assert.equal(recovered.allowed, true);
});

test('skipRegionRisk suppresses MULTI_REGION alerts for headquarters channels while keeping MULTI_DEVICE active', () => {
  const { code } = generateSingleCode(TEST_SECRET, 'HQCHAN');
  let rec: SerialCodeRecord | undefined = makeRecord(code, 'active');

  const first = evaluateVerification({
    rawCode: code,
    record: rec,
    secretKey: TEST_SECRET,
    ip: '1.1.1.1',
    regionLabel: 'CN / Shanghai',
    deviceHash: 'dev-1',
    rateLimited: false,
    regionThreshold: 2,
    deviceThreshold: 4,
    nowIso: '2026-12-02T00:01:00.000Z',
    skipRegionRisk: true,
  });
  rec = first.updatedRecord;

  const secondDiffRegion = evaluateVerification({
    rawCode: code,
    record: rec,
    secretKey: TEST_SECRET,
    ip: '2.2.2.2',
    regionLabel: 'JP / Tokyo',
    deviceHash: 'dev-2',
    rateLimited: false,
    regionThreshold: 2,
    deviceThreshold: 4,
    nowIso: '2026-12-02T00:05:00.000Z',
    skipRegionRisk: true,
  });
  assert.equal(secondDiffRegion.outcome, 'REPEAT_SCAN');
  assert.equal(secondDiffRegion.updatedRecord?.riskFlagged, false);
  assert.equal(secondDiffRegion.newRiskAlerts.some((a) => a.reason === 'MULTI_REGION'), false);
});

