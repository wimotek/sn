import test from 'node:test';
import assert from 'node:assert/strict';
import {
  CHANNEL_TYPES,
  isValidChannelType,
  canDeleteDealer,
  canDeletePolicy,
  canDeleteSku,
  buildSessionCookieHeader,
  isUnrestrictedRegion,
  canSeeDealerRule,
  isArchivedScheme,
  canSeeSchemeRule,
  normalizeOptionalGtin,
  hasValidGtin,
  buildCodeVerifyUrl,
  computePurgeAfterIso,
  isEligibleForDraftCleanup,
} from './masterDataRules.ts';

test('CHANNEL_TYPES includes headquarters first and validates allowed values', () => {
  assert.equal(CHANNEL_TYPES[0], 'headquarters');
  assert.equal(isValidChannelType('headquarters'), true);
  assert.equal(isValidChannelType('distributor'), true);
  assert.equal(isValidChannelType('retailer'), true);
  assert.equal(isValidChannelType('service_center'), true);
  assert.equal(isValidChannelType('other'), true);
  assert.equal(isValidChannelType('unknown_channel'), false);
});

test('canDeleteDealer allows deletion only for empty dealers with manage permission', () => {
  assert.equal(canDeleteDealer({ codeCount: 0 }, true), true);
  assert.equal(canDeleteDealer({}, true), true);
  assert.equal(canDeleteDealer({ codeCount: 1 }, true), false);
  assert.equal(canDeleteDealer({ codeCount: 0 }, false), false);
});

test('canDeletePolicy allows deletion only when both codeCount and batchRefs are zero', () => {
  assert.equal(canDeletePolicy({ codeCount: 0, batchRefs: 0 }, true), true);
  assert.equal(canDeletePolicy({ codeCount: 1, batchRefs: 0 }, true), false);
  assert.equal(canDeletePolicy({ codeCount: 0, batchRefs: 2 }, true), false);
  assert.equal(canDeletePolicy({ codeCount: 0, batchRefs: 0 }, false), false);
});

test('canDeleteSku allows deletion only when both batchRefs and codeRefs are zero', () => {
  assert.equal(canDeleteSku({ batchRefs: 0, codeRefs: 0 }, true), true);
  assert.equal(canDeleteSku({ batchRefs: 1, codeRefs: 0 }, true), false);
  assert.equal(canDeleteSku({ batchRefs: 0, codeRefs: 3 }, true), false);
  assert.equal(canDeleteSku({ batchRefs: 0, codeRefs: 0 }, false), false);
});

test('buildSessionCookieHeader sets secure iframe attributes on HTTPS and Lax on HTTP', () => {
  const httpsCookie = buildSessionCookieHeader('sn_session', 'tok123', {
    secure: true,
    maxAgeSeconds: 604800,
  });
  assert.match(httpsCookie, /sn_session=tok123/);
  assert.match(httpsCookie, /HttpOnly/);
  assert.match(httpsCookie, /Secure/);
  assert.match(httpsCookie, /SameSite=None/);
  assert.match(httpsCookie, /Partitioned/);
  assert.match(httpsCookie, /Max-Age=604800/);

  const httpCookie = buildSessionCookieHeader('sn_session', 'tok123', {
    secure: false,
    maxAgeSeconds: 0,
  });
  assert.match(httpCookie, /HttpOnly/);
  assert.match(httpCookie, /SameSite=Lax/);
  assert.doesNotMatch(httpCookie, /Secure/);
  assert.doesNotMatch(httpCookie, /Partitioned/);
  assert.match(httpCookie, /Max-Age=0/);
});

test('isUnrestrictedRegion recognizes headquarters, blank, and global/nationwide regions', () => {
  assert.equal(isUnrestrictedRegion('CN / Shanghai', 'headquarters'), true);
  assert.equal(isUnrestrictedRegion('', 'distributor'), true);
  assert.equal(isUnrestrictedRegion('GLOBAL', 'distributor'), true);
  assert.equal(isUnrestrictedRegion('CN / ALL', 'distributor'), true);
  assert.equal(isUnrestrictedRegion('全国', 'distributor'), true);
  assert.equal(isUnrestrictedRegion('CN / Shanghai', 'distributor'), false);
});

test('canSeeDealerRule strictly blocks archived and empty-org dealers from non-super tenants', () => {
  const superAdmin = { isSuperAdmin: true, orgId: '' };
  const orgAUser = { isSuperAdmin: false, orgId: 'org-a' };
  const orgBUser = { isSuperAdmin: false, orgId: 'org-b' };

  assert.equal(canSeeDealerRule(orgAUser, { orgId: 'org-a', contractStatus: 'active' }), true);
  assert.equal(canSeeDealerRule(orgBUser, { orgId: 'org-a', contractStatus: 'active' }), false);
  // Archived or detached (empty orgId) dealers NEVER leak to other tenants
  assert.equal(canSeeDealerRule(orgAUser, { orgId: '', contractStatus: 'active' }), false);
  assert.equal(canSeeDealerRule(orgBUser, { orgId: '', contractStatus: 'archived' }), false);
  assert.equal(canSeeDealerRule(orgAUser, { orgId: 'org-a', contractStatus: 'archived' }), false);
  // Super admin retains archive custody visibility
  assert.equal(canSeeDealerRule(superAdmin, { orgId: '', contractStatus: 'archived' }), true);
});

test('canSeeSchemeRule treats unowned legacy platform-public and archived schemes as super-admin custody only', () => {
  const superAdmin = { isSuperAdmin: true, userId: 'u-super', orgId: '' };
  const orgBUser = { isSuperAdmin: false, userId: 'u-b', orgId: 'org-b', isOrgAdmin: true };
  const personalUser = { isSuperAdmin: false, userId: 'u-p', orgId: '', isOrgAdmin: false };

  // Unowned legacy platform-public scheme is strictly isolated (never visible to non-super tenants)
  const legacyPublic = { status: 'active', ownerOrgId: '', ownerUserId: '', archivedFromOrgId: '' };
  assert.equal(isArchivedScheme(legacyPublic), true);
  assert.equal(canSeeSchemeRule(orgBUser, legacyPublic), false);
  assert.equal(canSeeSchemeRule(personalUser, legacyPublic), false);
  assert.equal(canSeeSchemeRule(superAdmin, legacyPublic), true);

  // Org-shared scheme is visible only to members of that org and super admin
  const orgBScheme = { status: 'active', ownerOrgId: 'org-b', ownerUserId: '', archivedFromOrgId: '' };
  assert.equal(isArchivedScheme(orgBScheme), false);
  assert.equal(canSeeSchemeRule(orgBUser, orgBScheme), true);
  assert.equal(canSeeSchemeRule(personalUser, orgBScheme), false);

  // Personal scheme is visible only to creator and super admin
  const personalScheme = { status: 'active', ownerOrgId: '', ownerUserId: 'u-p', archivedFromOrgId: '' };
  assert.equal(isArchivedScheme(personalScheme), false);
  assert.equal(canSeeSchemeRule(personalUser, personalScheme), true);
  assert.equal(canSeeSchemeRule(orgBUser, personalScheme), false);

  // Archived org scheme is NEVER visible to other orgs
  const archivedOrgScheme = { status: 'archived', ownerOrgId: '', ownerUserId: '', archivedFromOrgId: 'org-a' };
  assert.equal(isArchivedScheme(archivedOrgScheme), true);
  assert.equal(canSeeSchemeRule(orgBUser, archivedOrgScheme), false);
  assert.equal(canSeeSchemeRule(superAdmin, archivedOrgScheme), true);

  // Retired scheme with archivedFromOrgId and empty ownerOrgId also stays isolated
  const retiredOrphan = { status: 'retired', ownerOrgId: '', ownerUserId: '', archivedFromOrgId: 'org-a' };
  assert.equal(isArchivedScheme(retiredOrphan), true);
  assert.equal(canSeeSchemeRule(orgBUser, retiredOrphan), false);
});

test('normalizeOptionalGtin and buildCodeVerifyUrl strip 00000000000000 placeholders and pick clean QR links', () => {
  assert.equal(normalizeOptionalGtin(''), '');
  assert.equal(normalizeOptionalGtin('00000000000000'), '');
  assert.equal(normalizeOptionalGtin('00000000'), '');
  assert.equal(hasValidGtin('00000000000000'), false);
  assert.equal(normalizeOptionalGtin('6971234567892'), '06971234567892');
  assert.equal(hasValidGtin('06971234567892'), true);

  assert.equal(
    buildCodeVerifyUrl('https://verify.example.com/', {
      gtin: '06971234567892',
      skuCode: 'SKU-01',
      code: 'SN-1234-5678-90AB-CD',
      serial: 'SN1234567890ABCD',
    }),
    'https://verify.example.com/01/06971234567892/21/SN1234567890ABCD'
  );
  // Zero placeholder GTIN must NOT produce /01/00000000000000/21/...
  assert.equal(
    buildCodeVerifyUrl('https://verify.example.com', {
      gtin: '00000000000000',
      skuCode: 'WM-SENS-01',
      code: 'SN-1234-5678-90AB-CD',
      serial: 'SN1234567890ABCD',
    }),
    'https://verify.example.com/p/WM-SENS-01/SN-1234-5678-90AB-CD'
  );
  assert.equal(
    buildCodeVerifyUrl('https://verify.example.com', {
      gtin: '',
      skuCode: '',
      code: 'SN-1234-5678-90AB-CD',
    }),
    'https://verify.example.com/?verify=SN-1234-5678-90AB-CD'
  );
});

test('computePurgeAfterIso clamps retention window between 7 and 365 days', () => {
  const base = Date.parse('2026-01-01T00:00:00.000Z');
  assert.equal(computePurgeAfterIso(base, 30), '2026-01-31T00:00:00.000Z');
  assert.equal(computePurgeAfterIso(base, 1), '2026-01-08T00:00:00.000Z');
  assert.equal(computePurgeAfterIso(base, 999), '2027-01-01T00:00:00.000Z');
});

test('isEligibleForDraftCleanup only allows unactivated, unshipped, unscanned codes older than cutoff', () => {
  const cutoff = '2026-06-01T00:00:00.000Z';
  assert.equal(
    isEligibleForDraftCleanup(
      { status: 'unactivated', dealerId: null, outboundDate: null, scanCount: 0, createdAt: '2026-01-01T00:00:00.000Z' },
      cutoff
    ),
    true
  );
  // Newer than cutoff -> protected
  assert.equal(
    isEligibleForDraftCleanup(
      { status: 'unactivated', dealerId: null, outboundDate: null, scanCount: 0, createdAt: '2026-07-01T00:00:00.000Z' },
      cutoff
    ),
    false
  );
  // Active -> strictly protected
  assert.equal(
    isEligibleForDraftCleanup(
      { status: 'active', dealerId: null, outboundDate: null, scanCount: 0, createdAt: '2026-01-01T00:00:00.000Z' },
      cutoff
    ),
    false
  );
  // Bound to dealer -> strictly protected
  assert.equal(
    isEligibleForDraftCleanup(
      { status: 'unactivated', dealerId: 'dlr-1', outboundDate: null, scanCount: 0, createdAt: '2026-01-01T00:00:00.000Z' },
      cutoff
    ),
    false
  );
  // Scanned -> strictly protected
  assert.equal(
    isEligibleForDraftCleanup(
      { status: 'unactivated', dealerId: null, outboundDate: null, scanCount: 1, createdAt: '2026-01-01T00:00:00.000Z' },
      cutoff
    ),
    false
  );
});

