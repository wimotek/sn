package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateLegacySerialCodeColumns(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	legacy, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}

	legacySchema := []string{
		`CREATE TABLE batches (
			id VARCHAR(64) PRIMARY KEY,
			gtin VARCHAR(32) NOT NULL,
			sku VARCHAR(64) NOT NULL,
			product_name VARCHAR(255) NOT NULL,
			brand VARCHAR(128) NOT NULL,
			batch_no VARCHAR(64) NOT NULL,
			origin VARCHAR(128) NOT NULL,
			mfg_date VARCHAR(32) NOT NULL,
			exp_date VARCHAR(32) NOT NULL,
			created_at VARCHAR(64) NOT NULL
		)`,
		`CREATE TABLE serial_codes (
			code VARCHAR(32) PRIMARY KEY,
			serial VARCHAR(32) NOT NULL,
			gtin VARCHAR(32) NOT NULL,
			batch_id VARCHAR(64) NOT NULL,
			status VARCHAR(32) NOT NULL DEFAULT 'unactivated',
			scan_count INT NOT NULL DEFAULT 0,
			first_scan_at VARCHAR(64),
			first_scan_region VARCHAR(128),
			last_scan_at VARCHAR(64),
			last_scan_region VARCHAR(128),
			distinct_regions_json TEXT NOT NULL,
			distinct_devices_json TEXT NOT NULL,
			risk_flagged INT NOT NULL DEFAULT 0,
			created_at VARCHAR(64) NOT NULL,
			activated_at VARCHAR(64),
			revoked_at VARCHAR(64),
			revoke_reason TEXT
		)`,
		`INSERT INTO batches (id, gtin, sku, product_name, brand, batch_no, origin, mfg_date, exp_date, created_at)
		 VALUES ('batch-1', '06971234567892', 'SKU-1', 'Legacy Product', 'Legacy Brand', 'B-LEGACY', 'CN', '2026-01-01', '2029-01-01', '2026-01-01T00:00:00Z')`,
		`INSERT INTO serial_codes (code, serial, gtin, batch_id, status, scan_count, distinct_regions_json, distinct_devices_json, created_at)
		 VALUES ('SN-TEST-0001-0001-00', 'TEST0001000100', '06971234567892', 'batch-1', 'active', 0, '[]', '[]', '2026-01-01T00:00:00Z')`,
		// Simulate a P0-era row that already carries free-text fulfillment data.
		`ALTER TABLE serial_codes ADD COLUMN dealer_name VARCHAR(128)`,
		`ALTER TABLE serial_codes ADD COLUMN authorized_region VARCHAR(128)`,
		`ALTER TABLE serial_codes ADD COLUMN dealer_id VARCHAR(64)`,
		`ALTER TABLE serial_codes ADD COLUMN warranty_months INT NOT NULL DEFAULT 0`,
		`ALTER TABLE serial_codes ADD COLUMN policy_id VARCHAR(64)`,
		`ALTER TABLE batches ADD COLUMN warranty_months INT NOT NULL DEFAULT 0`,
		`ALTER TABLE batches ADD COLUMN policy_id VARCHAR(64)`,
		`UPDATE serial_codes SET dealer_name='East China Distributor', authorized_region='CN / Shanghai', warranty_months=24 WHERE code='SN-TEST-0001-0001-00'`,
	}
	for _, stmt := range legacySchema {
		if _, err := legacy.Exec(stmt); err != nil {
			t.Fatalf("seed legacy schema: %v", err)
		}
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy database: %v", err)
	}

	store, err := Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("open with migration: %v", err)
	}
	defer func() { _ = store.Close() }()

	// Migration must be idempotent, including a second startup against the
	// already-upgraded database.
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("re-run migration: %v", err)
	}

	var batchNo, productName, brand string
	var parentBoxCode sql.NullString
	err = store.DB.QueryRow(`SELECT batch_no, product_name, brand, parent_box_code FROM serial_codes WHERE code = ?`, "SN-TEST-0001-0001-00").
		Scan(&batchNo, &productName, &brand, &parentBoxCode)
	if err != nil {
		t.Fatalf("query migrated columns: %v", err)
	}
	if batchNo != "B-LEGACY" || productName != "Legacy Product" || brand != "Legacy Brand" {
		t.Fatalf("legacy metadata not backfilled: batch_no=%q product_name=%q brand=%q", batchNo, productName, brand)
	}

	var outboundDate, warrantyStart, warrantyEnd sql.NullString
	var warrantyStatus string
	err = store.DB.QueryRow(`SELECT outbound_date, warranty_start, warranty_end, warranty_status FROM serial_codes WHERE code = ?`, "SN-TEST-0001-0001-00").
		Scan(&outboundDate, &warrantyStart, &warrantyEnd, &warrantyStatus)
	if err != nil {
		t.Fatalf("query fulfillment columns: %v", err)
	}
	if outboundDate.Valid || warrantyStart.Valid || warrantyEnd.Valid {
		t.Fatal("outbound/warranty dates should start empty on legacy rows")
	}
	if warrantyStatus != "pending" {
		t.Fatalf("warranty_status = %q, want pending", warrantyStatus)
	}

	// P1 backfill: free-text dealer becomes a master row and the code links to it.
	var dealerCount int
	if err := store.DB.QueryRow(`SELECT COUNT(*) FROM dealers`).Scan(&dealerCount); err != nil {
		t.Fatalf("count dealers: %v", err)
	}
	if dealerCount != 1 {
		t.Fatalf("dealers count = %d, want 1", dealerCount)
	}
	var linkedDealerID, linkedDealerName, linkedRegion string
	err = store.DB.QueryRow(`SELECT sc.dealer_id, d.name, d.authorized_region FROM serial_codes sc JOIN dealers d ON d.id=sc.dealer_id WHERE sc.code = ?`, "SN-TEST-0001-0001-00").
		Scan(&linkedDealerID, &linkedDealerName, &linkedRegion)
	if err != nil {
		t.Fatalf("dealer backfill link: %v", err)
	}
	if linkedDealerName != "East China Distributor" || linkedRegion != "CN / Shanghai" || linkedDealerID == "" {
		t.Fatalf("dealer backfill wrong: id=%q name=%q region=%q", linkedDealerID, linkedDealerName, linkedRegion)
	}

	// P1 backfill: warranty months become a versioned policy linked to the code.
	var codeWarrantyMonths int
	var linkedPolicyID string
	if err := store.DB.QueryRow(`SELECT warranty_months, policy_id FROM serial_codes WHERE code = ?`, "SN-TEST-0001-0001-00").Scan(&codeWarrantyMonths, &linkedPolicyID); err != nil {
		t.Fatalf("query serial code policy: %v", err)
	}
	if codeWarrantyMonths != 24 {
		t.Fatalf("serial code warranty_months = %d, want 24", codeWarrantyMonths)
	}
	var policyID, policyName string
	var policyVersion, policyMonths int
	err = store.DB.QueryRow(`SELECT id, name, version, months FROM warranty_policies WHERE id = ?`, linkedPolicyID).
		Scan(&policyID, &policyName, &policyVersion, &policyMonths)
	if err != nil {
		t.Fatalf("policy backfill lookup: %v", err)
	}
	if policyID == "" || policyVersion != 1 || policyMonths != 24 {
		t.Fatalf("policy backfill wrong: id=%q version=%d months=%d", policyID, policyVersion, policyMonths)
	}

	// Re-running migration must not duplicate master rows (idempotency).
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("second migration: %v", err)
	}
	var dealerCount2, policyCount2 int
	_ = store.DB.QueryRow(`SELECT COUNT(*) FROM dealers`).Scan(&dealerCount2)
	_ = store.DB.QueryRow(`SELECT COUNT(*) FROM warranty_policies`).Scan(&policyCount2)
	if dealerCount2 != dealerCount {
		t.Fatalf("dealers duplicated after re-run: %d -> %d", dealerCount, dealerCount2)
	}

	// Upgrading a pre-alias database must create the alias table and the two
	// audit columns. A missing column here previously produced HTTP 500 on the
	// console, so assert with real inserts rather than pragma inspection.
	if _, err := store.DB.Exec(
		`INSERT INTO serial_code_aliases (alias_code, official_code, source, note, created_at) VALUES (?,?,?,?,?)`,
		"LEGACY-000001", "SN-TEST-0001-0001-00", "legacy_import", "", "2026-01-01T00:00:00Z"); err != nil {
		t.Fatalf("alias table missing after migration: %v", err)
	}
	var mappedOfficial string
	if err := store.DB.QueryRow(`SELECT official_code FROM serial_code_aliases WHERE alias_code = ?`, "LEGACY-000001").
		Scan(&mappedOfficial); err != nil {
		t.Fatalf("alias lookup after migration: %v", err)
	}
	if mappedOfficial != "SN-TEST-0001-0001-00" {
		t.Fatalf("alias mapped to %q, want the official code", mappedOfficial)
	}

	if _, err := store.DB.Exec(
		`INSERT INTO scan_logs (id, code, query_code, code_source, outcome, ip, country, region, city, device_hash, user_agent, latency_ms, scanned_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"scn-migrate-test", "SN-TEST-0001-0001-00", "LEGACY-000001", "alias", "FIRST_GENUINE",
		"127.0.0.1", "CN", "Shanghai", "Shanghai", "dev", "test", 1, "2026-01-01T00:00:00Z"); err != nil {
		t.Fatalf("scan_logs audit columns missing after migration: %v", err)
	}
	var savedQuery, savedSource string
	if err := store.DB.QueryRow(`SELECT query_code, code_source FROM scan_logs WHERE id = ?`, "scn-migrate-test").
		Scan(&savedQuery, &savedSource); err != nil {
		t.Fatalf("read scan_logs audit columns: %v", err)
	}
	if savedQuery != "LEGACY-000001" || savedSource != "alias" {
		t.Fatalf("scan log audit = %q / %q, want LEGACY-000001 / alias", savedQuery, savedSource)
	}

	// The master-data change log is read by the console on every master-data
	// page load. It must exist after upgrading a database that predates it,
	// and its entity index has to be in place before the first real query.
	if _, err := store.DB.Exec(
		`INSERT INTO master_data_changes (id, entity_type, entity_id, entity_name, entity_version, action, actor, actor_role, changes_json, note, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		"mdc-migrate-test", "dealer", "dlr-legacy", "East China Distributor", 0, "create",
		"admin", "admin", `[{"field":"contractStatus","from":"","to":"active"}]`, "", "2026-01-01T00:00:00Z"); err != nil {
		t.Fatalf("master_data_changes table missing after migration: %v", err)
	}
	var changeAction, changeJSON string
	if err := store.DB.QueryRow(`SELECT action, changes_json FROM master_data_changes WHERE id = ?`, "mdc-migrate-test").
		Scan(&changeAction, &changeJSON); err != nil {
		t.Fatalf("read master_data_changes row: %v", err)
	}
	if changeAction != "create" || changeJSON == "" {
		t.Fatalf("master_data_changes row = %q / %q, want create with a diff payload", changeAction, changeJSON)
	}
	var indexCount int
	if err := store.DB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, "idx_master_changes_entity").
		Scan(&indexCount); err != nil {
		t.Fatalf("inspect master data change index: %v", err)
	}
	if indexCount != 1 {
		t.Fatal("idx_master_changes_entity missing after migration")
	}
}

// TestMigrateUserPermissionBackfill verifies the conservative permission
// backfill: legacy operators (permission set = pre-release default) gain
// schemes:write, while custom / downgraded accounts are left untouched.
func TestMigrateUserPermissionBackfill(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "perms.db")

	legacy, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}
	legacySchema := []string{
		`CREATE TABLE users (
			id VARCHAR(64) PRIMARY KEY,
			username VARCHAR(128) UNIQUE NOT NULL,
			email VARCHAR(255) NOT NULL,
			display_name VARCHAR(255) NOT NULL,
			password_hash TEXT NOT NULL,
			role VARCHAR(32) NOT NULL,
			permissions_json TEXT NOT NULL,
			status VARCHAR(32) NOT NULL DEFAULT 'active',
			provider VARCHAR(32) NOT NULL DEFAULT 'local',
			created_at VARCHAR(64) NOT NULL
		)`,
		// Legacy default set (no schemes:write) — should be backfilled.
		`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, created_at)
		 VALUES ('op-legacy', 'op-legacy', 'op@x.io', 'Op', 'x', 'operator',
		 '["dashboard:read","codes:read","codes:generate","codes:manage","codes:export","codes:import","risk:read","risk:manage","audit:read"]', '2026-01-01T00:00:00Z')`,
		// Admin-downgraded operator (missing risk:manage) — must NOT be touched.
		`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, created_at)
		 VALUES ('op-down', 'op-down', 'down@x.io', 'Down', 'x', 'operator',
		 '["dashboard:read","codes:read","audit:read"]', '2026-01-01T00:00:00Z')`,
		// Upgraded operator with an EXTRA custom perm — must NOT be touched.
		`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, created_at)
		 VALUES ('op-custom', 'op-custom', 'custom@x.io', 'Custom', 'x', 'operator',
		 '["dashboard:read","codes:read","codes:generate","codes:manage","codes:export","codes:import","risk:read","risk:manage","audit:read","tasks:manage"]', '2026-01-01T00:00:00Z')`,
		// Super admin with the LEGACY default set (no schemes:write) —
		// should be backfilled (the release added it to super_admin too).
		`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, created_at)
		 VALUES ('sa-legacy', 'admin2', 'admin2@x.io', 'Admin2', 'x', 'super_admin',
		 '["dashboard:read","codes:read","codes:generate","codes:manage","codes:export","codes:import","risk:read","risk:manage","users:read","users:manage","audit:read","tasks:manage","integrations:manage","settings:write"]', '2026-01-01T00:00:00Z')`,
		// Super admin with a CUSTOM set (extra/missing perms) — must NOT be
		// touched: it is neither the legacy default nor a subset of it.
		`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, created_at)
		 VALUES ('sa-custom', 'admin3', 'admin3@x.io', 'Admin3', 'x', 'super_admin',
		 '["*"]', '2026-01-01T00:00:00Z')`,
	}
	for _, stmt := range legacySchema {
		if _, err := legacy.Exec(stmt); err != nil {
			t.Fatalf("seed legacy users: %v", err)
		}
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy database: %v", err)
	}

	store, err := Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("open with migration: %v", err)
	}
	defer func() { _ = store.Close() }()

	permsOf := func(id string) string {
		var p string
		if err := store.DB.QueryRow(`SELECT permissions_json FROM users WHERE id = ?`, id).Scan(&p); err != nil {
			t.Fatalf("read perms %s: %v", id, err)
		}
		return p
	}

	if got := permsOf("op-legacy"); !containsPerm(got, "schemes:write") {
		t.Fatalf("legacy operator not backfilled: %s", got)
	}
	// Downgraded account must be unchanged: no schemes:write.
	if got := permsOf("op-down"); containsPerm(got, "schemes:write") {
		t.Fatalf("downgraded operator wrongly backfilled: %s", got)
	}
	// Custom-set account keeps its extra perm and gains schemes:write? No —
	// it is a superset of legacy (has tasks:manage), so it is NOT a subset and
	// must be left alone.
	if got := permsOf("op-custom"); containsPerm(got, "schemes:write") {
		t.Fatalf("custom operator wrongly backfilled: %s", got)
	}
	// Super admin with the legacy default set is backfilled too.
	if got := permsOf("sa-legacy"); !containsPerm(got, "schemes:write") {
		t.Fatalf("legacy super_admin not backfilled: %s", got)
	}
	// Custom super admin ("*") untouched.
	if got := permsOf("sa-custom"); got != `["*"]` {
		t.Fatalf("custom super admin perms changed: %s", got)
	}

	// Idempotency: re-run the migration — legacy op keeps exactly one
	// schemes:write, nothing else changes.
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("re-run migration: %v", err)
	}
	if got := permsOf("op-legacy"); strings.Count(got, "schemes:write") != 1 {
		t.Fatalf("idempotency violated (op): %s", got)
	}
	if got := permsOf("sa-legacy"); strings.Count(got, "schemes:write") != 1 {
		t.Fatalf("idempotency violated (sa): %s", got)
	}
}

func containsPerm(permsJSON, perm string) bool {
	return strings.Contains(permsJSON, `"`+perm+`"`)
}
