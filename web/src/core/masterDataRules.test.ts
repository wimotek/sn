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

test('canSeeSchemeRule keeps archived org schemes isolated to super admin while preserving platform-public', () => {
  const superAdmin = { isSuperAdmin: true, userId: 'u-super', orgId: '' };
  const orgBUser = { isSuperAdmin: false, userId: 'u-b', orgId: 'org-b', isOrgAdmin: true };

  // Genuine platform-public scheme is visible to all
  const publicScheme = { status: 'active', ownerOrgId: '', ownerUserId: '', archivedFromOrgId: '' };
  assert.equal(isArchivedScheme(publicScheme), false);
  assert.equal(canSeeSchemeRule(orgBUser, publicScheme), true);

  // Archived org scheme (even with empty ownerOrgId) is NEVER visible to other orgs
  const archivedOrgScheme = { status: 'archived', ownerOrgId: '', ownerUserId: '', archivedFromOrgId: 'org-a' };
  assert.equal(isArchivedScheme(archivedOrgScheme), true);
  assert.equal(canSeeSchemeRule(orgBUser, archivedOrgScheme), false);
  assert.equal(canSeeSchemeRule(superAdmin, archivedOrgScheme), true);

  // Retired scheme with archivedFromOrgId and empty ownerOrgId also stays isolated
  const retiredOrphan = { status: 'retired', ownerOrgId: '', ownerUserId: '', archivedFromOrgId: 'org-a' };
  assert.equal(isArchivedScheme(retiredOrphan), true);
  assert.equal(canSeeSchemeRule(orgBUser, retiredOrphan), false);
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

