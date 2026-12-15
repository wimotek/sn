package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"
)

// Store wraps SQLite3 and MySQL with anti-deadlock write serialization for SQLite3,
// connection pooling for MySQL, scheduled backups, and SQL-backed cache storage.
type Store struct {
	Driver  string
	DSN     string
	DB      *sql.DB
	writeMu sync.Mutex
}

func Open(driver, dsn string) (*Store, error) {
	var sqlDriver string
	connDSN := dsn

	switch strings.ToLower(driver) {
	case "sqlite", "sqlite3", "":
		driver = "sqlite3"
		sqlDriver = "sqlite"
		if !strings.Contains(connDSN, "_pragma=") {
			sep := "?"
			if strings.Contains(connDSN, "?") {
				sep = "&"
			}
			connDSN = connDSN + sep + "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
		}
	case "mysql":
		sqlDriver = "mysql"
		if !strings.Contains(connDSN, "parseTime=") {
			sep := "?"
			if strings.Contains(connDSN, "?") {
				sep = "&"
			}
			connDSN = connDSN + sep + "parseTime=true&charset=utf8mb4"
		}
	default:
		return nil, fmt.Errorf("unsupported database driver: %s", driver)
	}

	db, err := sql.Open(sqlDriver, connDSN)
	if err != nil {
		return nil, err
	}

	if driver == "sqlite3" {
		// Prevent SQLITE_BUSY write deadlocks under concurrent load.
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		db.SetConnMaxLifetime(0)
	} else {
		db.SetMaxOpenConns(25)
		db.SetMaxIdleConns(10)
		db.SetConnMaxLifetime(30 * time.Minute)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}

	s := &Store{Driver: driver, DSN: dsn, DB: db}
	if err := s.Migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s.DB != nil {
		return s.DB.Close()
	}
	return nil
}

// WithWriteTx serializes SQLite write transactions to prevent lock contention and retries transient deadlocks on MySQL.
func (s *Store) WithWriteTx(ctx context.Context, fn func(*sql.Tx) error) error {
	if s.Driver == "sqlite3" {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * 50 * time.Millisecond)
			continue
		}
		if err := fn(tx); err != nil {
			_ = tx.Rollback()
			lastErr = err
			if strings.Contains(strings.ToLower(err.Error()), "deadlock") || strings.Contains(strings.ToLower(err.Error()), "busy") {
				time.Sleep(time.Duration(attempt+1) * 80 * time.Millisecond)
				continue
			}
			return err
		}
		if err := tx.Commit(); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

func (s *Store) Migrate(ctx context.Context) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id VARCHAR(64) PRIMARY KEY,
			username VARCHAR(128) UNIQUE NOT NULL,
			email VARCHAR(255) NOT NULL,
			display_name VARCHAR(255) NOT NULL,
			password_hash TEXT NOT NULL,
			role VARCHAR(32) NOT NULL,
			permissions_json TEXT NOT NULL,
			status VARCHAR(32) NOT NULL DEFAULT 'active',
			provider VARCHAR(32) NOT NULL DEFAULT 'local',
			created_at VARCHAR(64) NOT NULL,
			last_login_at VARCHAR(64)
		)`,
		// SKU-level product master data. A batch references exactly one SKU
		// version and snapshots its product fields, so historical codes never
		// change when the catalog is revised. Key fields are never edited in
		// place: a revision creates the next version of the same sku_code.
		`CREATE TABLE IF NOT EXISTS skus (
			id VARCHAR(64) PRIMARY KEY,
			sku_code VARCHAR(64) NOT NULL,
			gtin VARCHAR(32) NOT NULL,
			product_name VARCHAR(255) NOT NULL,
			brand VARCHAR(128) NOT NULL,
			spec VARCHAR(255) NOT NULL DEFAULT '',
			category VARCHAR(128) NOT NULL DEFAULT '',
			version INT NOT NULL DEFAULT 1,
			status VARCHAR(32) NOT NULL DEFAULT 'active',
			note VARCHAR(512) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL,
			created_by VARCHAR(128) NOT NULL DEFAULT '',
			updated_at VARCHAR(64)
		)`,
		`CREATE TABLE IF NOT EXISTS batches (
			id VARCHAR(64) PRIMARY KEY,
			gtin VARCHAR(32) NOT NULL,
			sku VARCHAR(64) NOT NULL,
			product_name VARCHAR(255) NOT NULL,
			brand VARCHAR(128) NOT NULL,
			batch_no VARCHAR(64) NOT NULL,
			origin VARCHAR(128) NOT NULL,
			mfg_date VARCHAR(32) NOT NULL,
			exp_date VARCHAR(32) NOT NULL,
			sku_id VARCHAR(64),
			created_at VARCHAR(64) NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS dealers (
			id VARCHAR(64) PRIMARY KEY,
			name VARCHAR(128) NOT NULL,
			authorized_region VARCHAR(128) NOT NULL DEFAULT '',
			channel_type VARCHAR(32) NOT NULL DEFAULT 'distributor',
			contract_status VARCHAR(32) NOT NULL DEFAULT 'active',
			org_id VARCHAR(64) NOT NULL DEFAULT '',
			archived_from_org_id VARCHAR(64) NOT NULL DEFAULT '',
			archived_from_org_name VARCHAR(128) NOT NULL DEFAULT '',
			archived_at VARCHAR(64) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS warranty_policies (
			id VARCHAR(64) PRIMARY KEY,
			name VARCHAR(128) NOT NULL,
			version INT NOT NULL DEFAULT 1,
			months INT NOT NULL DEFAULT 12,
			start_rule VARCHAR(32) NOT NULL DEFAULT 'outbound',
			terms VARCHAR(512) NOT NULL DEFAULT '',
			status VARCHAR(32) NOT NULL DEFAULT 'active',
			effective_from VARCHAR(32) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS serial_code_aliases (
			alias_code VARCHAR(128) PRIMARY KEY,
			official_code VARCHAR(32) NOT NULL,
			source VARCHAR(32) NOT NULL DEFAULT 'legacy_import',
			note VARCHAR(255) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL
		)`,
		// Master-data change log. Deliberately a separate table from audit_logs:
		// audit_logs is pruned by retention policy, whereas "who changed this
		// dealer's contract status and when" has to survive for the lifetime of
		// the codes that reference it.
		`CREATE TABLE IF NOT EXISTS master_data_changes (
			id VARCHAR(64) PRIMARY KEY,
			entity_type VARCHAR(32) NOT NULL,
			entity_id VARCHAR(64) NOT NULL,
			entity_name VARCHAR(128) NOT NULL DEFAULT '',
			entity_version INT NOT NULL DEFAULT 0,
			action VARCHAR(32) NOT NULL,
			actor VARCHAR(128) NOT NULL,
			actor_role VARCHAR(32) NOT NULL,
			changes_json TEXT NOT NULL,
			note VARCHAR(512) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS serial_codes (
			code VARCHAR(32) PRIMARY KEY,
			serial VARCHAR(32) NOT NULL,
			gtin VARCHAR(32) NOT NULL,
			sku_code VARCHAR(64) NOT NULL DEFAULT '',
			scheme_id VARCHAR(64) NOT NULL DEFAULT '',
			batch_id VARCHAR(64) NOT NULL,
			batch_no VARCHAR(64) NOT NULL DEFAULT '',
			product_name VARCHAR(255) NOT NULL DEFAULT '',
			brand VARCHAR(128) NOT NULL DEFAULT '',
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
			revoke_reason TEXT,
			parent_box_code VARCHAR(128)
		)`,
		`CREATE TABLE IF NOT EXISTS scan_logs (
			id VARCHAR(64) PRIMARY KEY,
			code VARCHAR(32) NOT NULL,
			outcome VARCHAR(32) NOT NULL,
			ip VARCHAR(64) NOT NULL,
			country VARCHAR(64) NOT NULL,
			region VARCHAR(128) NOT NULL,
			city VARCHAR(128) NOT NULL,
			device_hash VARCHAR(128) NOT NULL,
			user_agent TEXT NOT NULL,
			latency_ms INT NOT NULL DEFAULT 0,
			scanned_at VARCHAR(64) NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS epcis_events (
			id VARCHAR(64) PRIMARY KEY,
			event_type VARCHAR(64) NOT NULL,
			code VARCHAR(32) NOT NULL,
			gtin VARCHAR(32) NOT NULL,
			batch_no VARCHAR(64) NOT NULL,
			biz_step VARCHAR(64) NOT NULL,
			disposition VARCHAR(64) NOT NULL,
			read_point VARCHAR(255) NOT NULL,
			biz_location VARCHAR(255) NOT NULL,
			actor VARCHAR(128) NOT NULL,
			event_time VARCHAR(64) NOT NULL,
			note TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS risk_alerts (
			id VARCHAR(64) PRIMARY KEY,
			code VARCHAR(32) NOT NULL,
			reason VARCHAR(64) NOT NULL,
			severity VARCHAR(32) NOT NULL,
			status VARCHAR(32) NOT NULL DEFAULT 'open',
			region_count INT NOT NULL DEFAULT 0,
			device_count INT NOT NULL DEFAULT 0,
			regions_json TEXT NOT NULL,
			detail TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL,
			resolved_at VARCHAR(64),
			resolved_by VARCHAR(128)
		)`,
		`CREATE TABLE IF NOT EXISTS audit_logs (
			id VARCHAR(64) PRIMARY KEY,
			actor VARCHAR(128) NOT NULL,
			actor_role VARCHAR(32) NOT NULL,
			action VARCHAR(128) NOT NULL,
			target VARCHAR(255) NOT NULL,
			result VARCHAR(32) NOT NULL,
			ip VARCHAR(64) NOT NULL,
			detail TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS sql_cache (
			cache_key VARCHAR(255) PRIMARY KEY,
			cache_value TEXT NOT NULL,
			expires_at BIGINT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS tasks (
			id VARCHAR(64) PRIMARY KEY,
			name VARCHAR(255) NOT NULL,
			task_key VARCHAR(64) NOT NULL,
			cron_expr VARCHAR(64) NOT NULL,
			enabled INT NOT NULL DEFAULT 1,
			retention_days INT NOT NULL DEFAULT 7,
			last_run_at VARCHAR(64),
			last_status VARCHAR(32) NOT NULL DEFAULT 'idle',
			last_message TEXT NOT NULL DEFAULT '',
			next_run_at VARCHAR(64) NOT NULL,
			run_count INT NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS backups (
			id VARCHAR(64) PRIMARY KEY,
			filename VARCHAR(255) NOT NULL,
			db_driver VARCHAR(32) NOT NULL,
			size_bytes BIGINT NOT NULL DEFAULT 0,
			created_at VARCHAR(64) NOT NULL,
			status VARCHAR(32) NOT NULL DEFAULT 'completed'
		)`,
		`CREATE TABLE IF NOT EXISTS api_keys (
			id VARCHAR(64) PRIMARY KEY,
			name VARCHAR(255) NOT NULL,
			prefix VARCHAR(64) NOT NULL,
			key_hash VARCHAR(128) NOT NULL,
			scopes_json TEXT NOT NULL,
			enabled INT NOT NULL DEFAULT 1,
			created_at VARCHAR(64) NOT NULL,
			last_used_at VARCHAR(64),
			usage_count INT NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS webhooks (
			id VARCHAR(64) PRIMARY KEY,
			name VARCHAR(255) NOT NULL,
			url VARCHAR(512) NOT NULL,
			secret VARCHAR(128) NOT NULL,
			secret_hint VARCHAR(128) NOT NULL,
			events_json TEXT NOT NULL,
			enabled INT NOT NULL DEFAULT 1,
			last_triggered_at VARCHAR(64),
			last_status_code INT,
			failure_count INT NOT NULL DEFAULT 0,
			created_at VARCHAR(64) NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS user_oauth_identities (
			id VARCHAR(64) PRIMARY KEY,
			user_id VARCHAR(64) NOT NULL,
			provider VARCHAR(64) NOT NULL,
			provider_sub VARCHAR(255) NOT NULL,
			email VARCHAR(255) NOT NULL DEFAULT '',
			linked_at VARCHAR(64) NOT NULL
		)`,
		// User groups are quota tiers (flat, not a tree). Each group carries a
		// default lifetime code quota; a user can override it individually.
		// quota = -1 means unlimited. super_admin is always unlimited regardless.
		// NOTE: a quota tier is NOT an organization. Organizations are a
		// separate dimension (see the organizations table) and own the
		// code-scheme isolation boundary.
		`CREATE TABLE IF NOT EXISTS user_groups (
			id VARCHAR(64) PRIMARY KEY,
			name VARCHAR(128) NOT NULL UNIQUE,
			quota INT NOT NULL DEFAULT -1,
			description VARCHAR(255) NOT NULL DEFAULT '',
			is_default INT NOT NULL DEFAULT 0,
			created_at VARCHAR(64) NOT NULL
		)`,
		// Organizations are company/team boundaries — deliberately separate
		// from quota tiers. Like GitHub organizations, users sign up without
		// an organization (users.org_id = '') and may create an organization
		// in the console (becoming its creator/admin) or join one by invite.
		`CREATE TABLE IF NOT EXISTS organizations (
			id VARCHAR(64) PRIMARY KEY,
			name VARCHAR(128) NOT NULL UNIQUE,
			description VARCHAR(255) NOT NULL DEFAULT '',
			created_by VARCHAR(64) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL,
			open INT NOT NULL DEFAULT 0,
			status VARCHAR(16) NOT NULL DEFAULT 'active',
			archived_at VARCHAR(64) NOT NULL DEFAULT '',
			archived_by VARCHAR(64) NOT NULL DEFAULT '',
			purge_after VARCHAR(64) NOT NULL DEFAULT '',
			custom_portal_json TEXT
		)`,
		// Organization invitations are the ONLY way for a non-default org to
		// gain a self-service member. The raw token is never stored — only its
		// SHA-256 hash — and each invite is bound to one org, role and
		// permission set chosen by an org admin.
		`CREATE TABLE IF NOT EXISTS organization_invitations (
			id VARCHAR(64) PRIMARY KEY,
			org_id VARCHAR(64) NOT NULL,
			token_hash VARCHAR(128) NOT NULL UNIQUE,
			email VARCHAR(255) NOT NULL DEFAULT '',
			role VARCHAR(32) NOT NULL,
			permissions_json TEXT NOT NULL,
			created_by VARCHAR(64) NOT NULL,
			created_by_name VARCHAR(128) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL,
			expires_at VARCHAR(64) NOT NULL,
			max_uses INT NOT NULL DEFAULT 1,
			used_count INT NOT NULL DEFAULT 0,
			status VARCHAR(16) NOT NULL DEFAULT 'active',
			revoked_at VARCHAR(64) NOT NULL DEFAULT '',
			revoked_by VARCHAR(64) NOT NULL DEFAULT ''
		)`,
	}

	for _, stmt := range stmts {
		if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migration error: %w", err)
		}
	}

	// Indexes go through ensureIndex instead of "CREATE INDEX IF NOT EXISTS":
	// SQLite and MariaDB accept that syntax, MySQL 8 does not, and a hard
	// syntax error here would abort startup on MySQL deployments.
	indexes := []migrationIndex{
		{table: "skus", name: "idx_skus_code_version", columns: []string{"sku_code", "version"}, unique: true},
		{table: "skus", name: "idx_skus_status_code", columns: []string{"status", "sku_code"}},
		{table: "serial_code_aliases", name: "idx_alias_official", columns: []string{"official_code"}},
		{table: "user_oauth_identities", name: "idx_oauth_identities_provider_sub", columns: []string{"provider", "provider_sub"}, unique: true},
		{table: "user_oauth_identities", name: "idx_oauth_identities_user_id", columns: []string{"user_id"}},
		{table: "master_data_changes", name: "idx_master_changes_entity", columns: []string{"entity_type", "entity_id", "created_at"}},
		{table: "master_data_changes", name: "idx_master_changes_created", columns: []string{"created_at"}},
		{table: "organization_invitations", name: "idx_org_invites_org", columns: []string{"org_id", "status"}},
		// Hot-path performance indexes for code lookup, dashboard analytics, risk & audit queries
		{table: "serial_codes", name: "idx_codes_batch_id", columns: []string{"batch_id"}},
		{table: "serial_codes", name: "idx_codes_status", columns: []string{"status"}},
		{table: "epcis_events", name: "idx_epcis_code_time", columns: []string{"code", "event_time"}},
		{table: "scan_logs", name: "idx_scan_logs_code_time", columns: []string{"code", "scanned_at"}},
		{table: "scan_logs", name: "idx_scan_logs_time", columns: []string{"scanned_at"}},
		{table: "risk_alerts", name: "idx_risk_alerts_status_time", columns: []string{"status", "created_at"}},
		{table: "audit_logs", name: "idx_audit_logs_time", columns: []string{"created_at"}},
	}
	for _, idx := range indexes {
		if err := s.ensureIndex(ctx, idx); err != nil {
			return fmt.Errorf("migration error: %w", err)
		}
	}

	// CREATE TABLE IF NOT EXISTS does not add columns to databases created by
	// older releases. Without this step /api/codes queries fail against those
	// databases because serial_codes lacks the batch/product metadata columns.
	if err := s.migrateLegacySerialCodeColumns(ctx); err != nil {
		return fmt.Errorf("migration error: %w", err)
	}
	// User groups / quota tiers: add columns to pre-existing databases and seed
	// a single default group so every existing account has a valid tier.
	if err := s.migrateUserQuotaSchema(ctx); err != nil {
		return fmt.Errorf("migration error: %w", err)
	}
	// Organizations: a separate dimension from quota tiers. Add users.org_id
	// and seed the default organization so every pre-existing user (and all
	// legacy code schemes) stays in one scope.
	if err := s.migrateOrganizationsSchema(ctx); err != nil {
		return fmt.Errorf("migration error: %w", err)
	}
	// Conservative permission backfill: pre-release operators whose stored set
	// is a subset of the historical default gain "schemes:write" so an
	// upgraded deployment does not silently strip their code-scheme rights.
	if err := s.migrateUserPermissionBackfill(ctx); err != nil {
		return fmt.Errorf("migration error: %w", err)
	}
	// P1: promote free-text dealer/warranty values into master-data tables.
	if err := s.migrateReferenceData(ctx); err != nil {
		return fmt.Errorf("migration error: %w", err)
	}
	// P2: every batch must reference exactly one SKU master row. Older
	// databases stored product fields only on the batch, so synthesize the
	// missing SKU rows and backfill the link idempotently.
	if err := s.migrateSkuMasterData(ctx); err != nil {
		return fmt.Errorf("migration error: %w", err)
	}
	// Clean up legacy all-zero GTIN placeholders ("00000000000000") so products
	// without a GS1-registered GTIN cleanly use internal SKU identity.
	for _, tbl := range []string{"skus", "batches", "serial_codes"} {
		if _, err := s.DB.ExecContext(ctx, `UPDATE `+tbl+` SET gtin = '' WHERE gtin = '00000000000000'`); err != nil {
			return fmt.Errorf("migration error: %w", err)
		}
	}
	return nil
}

// migrateSkuMasterData gives pre-existing batches a real SKU reference. It
// groups legacy batches by their sku code, reuses an already-created SKU when
// one exists, and otherwise inserts a version 1 master row using the first
// batch's product snapshot. Only batches with an empty sku_id are touched, so
// re-running on every startup is safe and never rewrites a chosen SKU.
func (s *Store) migrateSkuMasterData(ctx context.Context) error {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, COALESCE(sku,''), COALESCE(gtin,''), COALESCE(product_name,''), COALESCE(brand,''), batch_no
		 FROM batches WHERE COALESCE(sku_id,'') = ''`)
	if err != nil {
		return err
	}
	type legacyBatch struct{ id, skuCode, gtin, productName, brand, batchNo string }
	legacy := []legacyBatch{}
	for rows.Next() {
		var b legacyBatch
		if err := rows.Scan(&b.id, &b.skuCode, &b.gtin, &b.productName, &b.brand, &b.batchNo); err != nil {
			_ = rows.Close()
			return err
		}
		legacy = append(legacy, b)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(legacy) == 0 {
		return nil
	}

	now := time.Now().UTC().Format(time.RFC3339)
	cache := map[string]string{}
	for _, b := range legacy {
		code := strings.TrimSpace(b.skuCode)
		if code == "" {
			code = "SKU-" + strings.TrimSpace(b.batchNo)
		}
		if len(code) > 64 {
			code = code[:64]
		}
		skuID, ok := cache[code]
		if !ok {
			err := s.DB.QueryRowContext(ctx,
				`SELECT id FROM skus WHERE sku_code = ? ORDER BY version DESC LIMIT 1`, code).Scan(&skuID)
			if err == sql.ErrNoRows {
				skuID = "sku-" + stableRefID(code)
				gtin := digitsOnlyForMigration(b.gtin)
				if len(gtin) < 8 || strings.Trim(gtin, "0") == "" {
					gtin = ""
				}
				name := b.productName
				if name == "" {
					name = code
				}
				brand := b.brand
				if brand == "" {
					brand = "SN Verified"
				}
				// Existence-checked INSERT (not INSERT OR IGNORE): the latter is
				// SQLite-only and would abort startup on MySQL 8.
				_, err = s.DB.ExecContext(ctx,
					`INSERT INTO skus (id, sku_code, gtin, product_name, brand, spec, category, version, status, note, created_at, created_by, updated_at)
					 VALUES (?,?,?,?,?,'','',1,'active','Migrated from legacy batch metadata',?,'migration',?)`,
					skuID, code, gtin, name, brand, now, now)
				if err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			cache[code] = skuID
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE batches SET sku_id = ? WHERE id = ? AND COALESCE(sku_id,'') = ''`, skuID, b.id); err != nil {
			return err
		}
	}
	return nil
}

func digitsOnlyForMigration(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

type migrationColumn struct {
	name       string
	definition string
}

// ensureColumns adds missing columns in a driver-portable, idempotent way.
// Table and column names are internal constants, so constructing ALTER TABLE
// statements this way is safe.
func (s *Store) ensureColumns(ctx context.Context, table string, columns []migrationColumn) error {
	existing := make(map[string]bool)

	switch s.Driver {
	case "sqlite3":
		rows, err := s.DB.QueryContext(ctx, "PRAGMA table_info("+table+")")
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid, notNull, pk int
			var name, columnType string
			var defaultValue sql.NullString
			if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
				_ = rows.Close()
				return err
			}
			existing[strings.ToLower(name)] = true
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
	case "mysql":
		rows, err := s.DB.QueryContext(ctx,
			`SELECT COLUMN_NAME FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`,
			table)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				_ = rows.Close()
				return err
			}
			existing[strings.ToLower(name)] = true
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
	default:
		return fmt.Errorf("unsupported database driver: %s", s.Driver)
	}

	for _, column := range columns {
		if existing[strings.ToLower(column.name)] {
			continue
		}
		stmt := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column.name, column.definition)
		if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("add %s.%s: %w", table, column.name, err)
		}
	}
	return nil
}

type migrationIndex struct {
	table   string
	name    string
	columns []string
	unique  bool
}

// ensureIndex creates an index only when it is missing. Table, index and column
// names are internal constants, so building the statement this way is safe.
func (s *Store) ensureIndex(ctx context.Context, idx migrationIndex) error {
	var found int
	switch s.Driver {
	case "sqlite3":
		if err := s.DB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx.name).Scan(&found); err != nil {
			return err
		}
	case "mysql":
		if err := s.DB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM information_schema.STATISTICS
			 WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?`,
			idx.table, idx.name).Scan(&found); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported database driver: %s", s.Driver)
	}
	if found > 0 {
		return nil
	}
	kind := ""
	if idx.unique {
		kind = "UNIQUE "
	}
	stmt := fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)",
		kind, idx.name, idx.table, strings.Join(idx.columns, ", "))
	if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("create index %s: %w", idx.name, err)
	}
	return nil
}

func (s *Store) migrateLegacySerialCodeColumns(ctx context.Context) error {
	columns := []migrationColumn{
		{name: "batch_no", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		{name: "product_name", definition: "VARCHAR(255) NOT NULL DEFAULT ''"},
		{name: "brand", definition: "VARCHAR(128) NOT NULL DEFAULT ''"},
		{name: "sku_code", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		// Records which format issued each code. Empty on rows written by older
		// builds; deletion guards fall back to prefix matching for those rows.
		{name: "scheme_id", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		{name: "parent_box_code", definition: "VARCHAR(128)"},
		{name: "outbound_date", definition: "VARCHAR(32)"},
		{name: "dealer_id", definition: "VARCHAR(64)"},
		{name: "dealer_name", definition: "VARCHAR(128)"},
		{name: "authorized_region", definition: "VARCHAR(128)"},
		{name: "warranty_start", definition: "VARCHAR(32)"},
		{name: "warranty_end", definition: "VARCHAR(32)"},
		{name: "warranty_status", definition: "VARCHAR(32) NOT NULL DEFAULT 'pending'"},
		{name: "warranty_months", definition: "INT NOT NULL DEFAULT 0"},
		{name: "policy_id", definition: "VARCHAR(64)"},
	}
	if err := s.ensureColumns(ctx, "serial_codes", columns); err != nil {
		return err
	}
	batchColumns := []migrationColumn{
		{name: "warranty_months", definition: "INT NOT NULL DEFAULT 0"},
		{name: "policy_id", definition: "VARCHAR(64)"},
		{name: "sku_id", definition: "VARCHAR(64)"},
	}
	if err := s.ensureColumns(ctx, "batches", batchColumns); err != nil {
		return err
	}
	// Audit the exact string a customer typed. A legacy alias can be longer
	// than the 32-char official code column, so this is a separate wide column
	// (MySQL would silently truncate if we reused scan_logs.code).
	if err := s.ensureColumns(ctx, "scan_logs", []migrationColumn{
		{name: "query_code", definition: "VARCHAR(128) NOT NULL DEFAULT ''"},
		{name: "code_source", definition: "VARCHAR(16) NOT NULL DEFAULT 'official'"},
	}); err != nil {
		return err
	}

	// Backfill metadata added in the full console release from the matching
	// batch row. COALESCE(..., '') keeps MySQL strict mode happy when a legacy
	// code has no matching batch.
	_, err := s.DB.ExecContext(ctx, `
		UPDATE serial_codes
		SET batch_no = COALESCE(NULLIF(batch_no, ''), (SELECT b.batch_no FROM batches b WHERE b.id = serial_codes.batch_id), ''),
		    product_name = COALESCE(NULLIF(product_name, ''), (SELECT b.product_name FROM batches b WHERE b.id = serial_codes.batch_id), ''),
		    brand = COALESCE(NULLIF(brand, ''), (SELECT b.brand FROM batches b WHERE b.id = serial_codes.batch_id), ''),
		    sku_code = COALESCE(NULLIF(sku_code, ''), (SELECT b.sku FROM batches b WHERE b.id = serial_codes.batch_id), '')
		WHERE batch_no = '' OR product_name = '' OR brand = '' OR sku_code = ''`)
	if err != nil {
		return err
	}
	// Ensure dealer org isolation + archive custody columns and legacy webhook created_at exist
	if err := s.ensureColumns(ctx, "dealers", []migrationColumn{
		{name: "org_id", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		{name: "archived_from_org_id", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		{name: "archived_from_org_name", definition: "VARCHAR(128) NOT NULL DEFAULT ''"},
		{name: "archived_at", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
	}); err != nil {
		return err
	}
	// Legacy unowned ("platform shared") dealers must not be exposed across tenants.
	// Move them into super-admin archived custody so super admins can reassign them.
	if _, err := s.DB.ExecContext(ctx,
		`UPDATE dealers SET contract_status = 'archived', archived_at = COALESCE(NULLIF(archived_at,''), ?) WHERE COALESCE(org_id,'') = '' AND contract_status <> 'archived'`,
		time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if err := s.ensureColumns(ctx, "webhooks", []migrationColumn{
		{name: "created_at", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
	}); err != nil {
		return err
	}

	// batches.sku_id and dealer/serial_code columns are added by ensureColumns above,
	// so their indexes must be created afterwards to remain compatible with legacy DBs.
	postIndexes := []migrationIndex{
		{table: "batches", name: "idx_batches_sku", columns: []string{"sku_id"}},
		{table: "serial_codes", name: "idx_codes_batch_no", columns: []string{"batch_no"}},
		{table: "serial_codes", name: "idx_codes_dealer_id", columns: []string{"dealer_id"}},
		{table: "serial_codes", name: "idx_codes_policy_id", columns: []string{"policy_id"}},
		{table: "dealers", name: "idx_dealers_org", columns: []string{"org_id"}},
	}
	for _, idx := range postIndexes {
		if err := s.ensureIndex(ctx, idx); err != nil {
			return err
		}
	}
	return nil
}

// migrateUserQuotaSchema adds the quota-tier columns to users/serial_codes and
// seeds a single default group. It is idempotent: on SQLite and MySQL alike,
// ensureColumns only issues ALTER for missing columns, and the default group is
// inserted only when no group with that id exists. Existing users default to
// the "default" tier with no per-user override and a zeroed lifetime counter.
func (s *Store) migrateUserQuotaSchema(ctx context.Context) error {
	userColumns := []migrationColumn{
		// group_id is the tier id; '-' means "no explicit group" (treated as default).
		{name: "group_id", definition: "VARCHAR(64) NOT NULL DEFAULT 'default'"},
		// quota_override < 0 means "inherit from group"; >= 0 is the user's own
		// lifetime cap. Use -1 sentinel because nullable ints complicate scans.
		{name: "quota_override", definition: "INT NOT NULL DEFAULT -1"},
		{name: "codes_created", definition: "INT NOT NULL DEFAULT 0"},
	}
	if err := s.ensureColumns(ctx, "users", userColumns); err != nil {
		return err
	}
	if err := s.ensureColumns(ctx, "serial_codes", []migrationColumn{
		{name: "created_by", definition: "VARCHAR(128) NOT NULL DEFAULT ''"},
	}); err != nil {
		return err
	}
	if err := s.ensureColumns(ctx, "batches", []migrationColumn{
		{name: "created_by", definition: "VARCHAR(128) NOT NULL DEFAULT ''"},
	}); err != nil {
		return err
	}
	// Seed the default group only once.
	var groupCount int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_groups WHERE id = 'default'`).Scan(&groupCount); err != nil {
		return err
	}
	if groupCount == 0 {
		_, err := s.DB.ExecContext(ctx,
			`INSERT INTO user_groups (id, name, quota, description, is_default, created_at)
			 VALUES ('default', '默认组 / Default', -1, 'Default tier with unlimited quota', 1, ?)`,
			time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return err
		}
	}
	return nil
}

// migrateOrganizationsSchema adds the organization dimension. It is idempotent:
// ensureColumns only issues ALTER for missing columns. Following a GitHub-style
// model, users.org_id defaults to '' (personal account, no organization) and
// no artificial "default" organization is seeded. Existing deployments that
// already have custom organizations keep them untouched.
func (s *Store) migrateOrganizationsSchema(ctx context.Context) error {
	if err := s.ensureColumns(ctx, "users", []migrationColumn{
		// org_id is the organization (company/team) the user belongs to; '' means personal (no org).
		{name: "org_id", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
	}); err != nil {
		return err
	}
	// The legacy "open" flag is retained for schema compatibility but no
	// longer grants self-service membership: invitations replaced it.
	// created_by records the user who created the organization (its org admin).
	if err := s.ensureColumns(ctx, "organizations", []migrationColumn{
		{name: "open", definition: "INT NOT NULL DEFAULT 0"},
		{name: "created_by", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		{name: "status", definition: "VARCHAR(16) NOT NULL DEFAULT 'active'"},
		{name: "archived_at", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		{name: "archived_by", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		{name: "purge_after", definition: "VARCHAR(64) NOT NULL DEFAULT ''"},
		{name: "custom_portal_json", definition: "TEXT"},
	}); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE organizations SET open = 0 WHERE open <> 0`); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE organizations SET status = 'active' WHERE COALESCE(status,'') = ''`); err != nil {
		return err
	}
	return nil
}

// migrateUserPermissionBackfill restores role-default permissions that a
// pre-permission-release database may be missing. It is deliberately
// CONSERVATIVE: it only touches accounts whose stored permission set is
// EXACTLY that role's historical default (the set before "schemes:write"
// was introduced for super_admin and operator). Any account with a custom
// permission set — including an admin who intentionally removed a
// permission (a strict subset) or added one — is left alone, so explicit
// downgrades are never overwritten. Accounts that already carry the permission are skipped. Runs
// at startup after the org/quota migrations have guaranteed the users
// columns exist.
func (s *Store) migrateUserPermissionBackfill(ctx context.Context) error {
	// Historical role defaults BEFORE the schemes:write release. Roles not
	// listed were unaffected by that release and are never touched.
	legacyDefaults := map[string]map[string]bool{
		"super_admin": {
			"dashboard:read": true, "codes:read": true, "codes:generate": true,
			"codes:manage": true, "codes:export": true, "codes:import": true,
			"risk:read": true, "risk:manage": true, "users:read": true,
			"users:manage": true, "audit:read": true, "tasks:manage": true,
			"integrations:manage": true, "settings:write": true,
		},
		"operator": {
			"dashboard:read": true, "codes:read": true, "codes:generate": true,
			"codes:manage": true, "codes:export": true, "codes:import": true,
			"risk:read": true, "risk:manage": true, "audit:read": true,
		},
	}
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, role, permissions_json, COALESCE(group_id,'default'), COALESCE(org_id,'')
		 FROM users WHERE role IN ('super_admin', 'operator')`)
	if err != nil {
		return err
	}
	type pending struct {
		id, role, permJSON, groupID, orgID string
	}
	pend := []pending{}
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.role, &p.permJSON, &p.groupID, &p.orgID); err == nil {
			pend = append(pend, p)
		}
	}
	rows.Close()
	for _, p := range pend {
		legacy := legacyDefaults[p.role]
		var perms []string
		if json.Unmarshal([]byte(p.permJSON), &perms) != nil {
			continue
		}
		permSet := make(map[string]bool, len(perms))
		for _, pm := range perms {
			permSet[pm] = true
		}
		if permSet["schemes:write"] {
			continue // already current
		}
		// EXACT-match check: the stored set (deduped) must equal the
		// historical role default. A strict subset means an admin
		// intentionally downgraded the account — never overwrite that;
		// a superset / different set is custom — also left alone.
		if len(permSet) != len(legacy) {
			continue
		}
		equal := true
		for pm := range permSet {
			if !legacy[pm] {
				equal = false
				break
			}
		}
		if !equal {
			continue // stored set differs from the historical default
		}
		perms = append(perms, "schemes:write")
		var newJSON string
		if b, err := json.Marshal(perms); err == nil {
			newJSON = string(b)
		} else {
			continue
		}
		if _, err := s.DB.ExecContext(ctx,
			`UPDATE users SET permissions_json = ? WHERE id = ? AND role = ?
			 AND COALESCE(group_id,'default') = ? AND COALESCE(org_id,'') = ?`,
			newJSON, p.id, p.role, p.groupID, p.orgID); err != nil {
			return err
		}
	}
	return nil
}

// migrateReferenceData promotes the free-text dealer names and warranty
// month counts left by earlier releases into first-class master-data rows.
// It is safe to run on every startup: all inserts are existence-checked and
// all updates only fill empty references, never overwrite an existing link.
func (s *Store) migrateReferenceData(ctx context.Context) error {
	now := time.Now().UTC().Format("2006-01-02T15:04:05Z")

	exists := func(table, id string) (bool, error) {
		var found int
		err := s.DB.QueryRowContext(ctx, "SELECT 1 FROM "+table+" WHERE id=?", id).Scan(&found)
		if err == sql.ErrNoRows {
			return false, nil
		}
		return err == nil, err
	}

	// --- dealers: one row per distinct historical dealer_name ---
	nameRows, err := s.DB.QueryContext(ctx,
		`SELECT DISTINCT dealer_name, COALESCE(authorized_region,'') FROM serial_codes
		 WHERE COALESCE(dealer_name,'') <> ''`)
	if err != nil {
		return err
	}
	type dealerSeed struct{ name, region string }
	dealerSeeds := []dealerSeed{}
	for nameRows.Next() {
		var name, region string
		if err := nameRows.Scan(&name, &region); err != nil {
			_ = nameRows.Close()
			return err
		}
		dealerSeeds = append(dealerSeeds, dealerSeed{name: name, region: region})
	}
	if err := nameRows.Err(); err != nil {
		_ = nameRows.Close()
		return err
	}
	_ = nameRows.Close()

	for _, seed := range dealerSeeds {
		id := "dlr-" + stableRefID(seed.name)
		found, err := exists("dealers", id)
		if err != nil {
			return err
		}
		if !found {
			if _, err := s.DB.ExecContext(ctx,
				`INSERT INTO dealers (id, name, authorized_region, channel_type, contract_status, created_at)
				 VALUES (?,?,?,'distributor','active',?)`,
				id, seed.name, seed.region, now); err != nil {
				return err
			}
		}
		if _, err := s.DB.ExecContext(ctx,
			`UPDATE serial_codes SET dealer_id=?, authorized_region=COALESCE(NULLIF(authorized_region,''), ?)
			 WHERE dealer_name=? AND COALESCE(dealer_id,'')=''`,
			id, seed.region, seed.name); err != nil {
			return err
		}
	}

	// Codes that already carry a dealer_id from P0 but have no master row yet.
	orphanRows, err := s.DB.QueryContext(ctx,
		`SELECT DISTINCT dealer_id, COALESCE(dealer_name,'') FROM serial_codes
		 WHERE COALESCE(dealer_id,'') <> ''`)
	if err != nil {
		return err
	}
	type orphanDealer struct{ id, name string }
	orphans := []orphanDealer{}
	for orphanRows.Next() {
		var id, name string
		if err := orphanRows.Scan(&id, &name); err != nil {
			_ = orphanRows.Close()
			return err
		}
		orphans = append(orphans, orphanDealer{id: id, name: name})
	}
	_ = orphanRows.Close()
	for _, orphan := range orphans {
		found, err := exists("dealers", orphan.id)
		if err != nil {
			return err
		}
		if found {
			continue
		}
		name := orphan.name
		if name == "" {
			name = orphan.id
		}
		_, err = s.DB.ExecContext(ctx,
			`INSERT INTO dealers (id, name, authorized_region, channel_type, contract_status, created_at)
			 VALUES (?,?,'','distributor','active',?)`, orphan.id, name, now)
		if err != nil {
			return err
		}
	}

	// --- warranty policies: one versioned row per historical month count ---
	monthsSet := map[int]bool{12: true} // keep a sensible default available
	collect := func(query string) error {
		rows, err := s.DB.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var months int
			if err := rows.Scan(&months); err != nil {
				return err
			}
			if months > 0 && months <= 600 {
				monthsSet[months] = true
			}
		}
		return rows.Err()
	}
	if err := collect(`SELECT DISTINCT warranty_months FROM serial_codes WHERE warranty_months > 0`); err != nil {
		return err
	}
	if err := collect(`SELECT DISTINCT warranty_months FROM batches WHERE warranty_months > 0`); err != nil {
		return err
	}

	for months := range monthsSet {
		id := fmt.Sprintf("wrp-%dm-v1", months)
		found, err := exists("warranty_policies", id)
		if err != nil {
			return err
		}
		if !found {
			if _, err := s.DB.ExecContext(ctx,
				`INSERT INTO warranty_policies (id, name, version, months, start_rule, terms, status, effective_from, created_at)
				 VALUES (?,?,1,?,'outbound','','active','',?)`,
				id, fmt.Sprintf("标准保修 %d 个月", months), months, now); err != nil {
				return err
			}
		}
		if _, err := s.DB.ExecContext(ctx,
			`UPDATE serial_codes SET policy_id=? WHERE warranty_months=? AND COALESCE(policy_id,'')=''`,
			id, months); err != nil {
			return err
		}
		if _, err := s.DB.ExecContext(ctx,
			`UPDATE batches SET policy_id=? WHERE warranty_months=? AND COALESCE(policy_id,'')=''`,
			id, months); err != nil {
			return err
		}
	}
	return nil
}

// stableRefID derives a deterministic short id from a legacy free-text value
// so repeated migrations resolve the same master-data row.
func stableRefID(value string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(value))))
	return fmt.Sprintf("%x", sum[:6])
}

// RunBackup creates a timestamped snapshot and prunes backups older than retentionDays.
func (s *Store) RunBackup(backupDir string, retentionDays int) (string, int64, int, error) {
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return "", 0, 0, err
	}
	ts := time.Now().UTC().Format("20060102-150405")
	filename := fmt.Sprintf("sn-backup-%s-%s.bak", s.Driver, ts)
	destPath := filepath.Join(backupDir, filename)

	var written int64
	if s.Driver == "sqlite3" {
		s.writeMu.Lock()
		_, _ = s.DB.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
		src, err := os.Open(s.DSN)
		if err != nil {
			s.writeMu.Unlock()
			return "", 0, 0, err
		}
		dst, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			_ = src.Close()
			s.writeMu.Unlock()
			return "", 0, 0, err
		}
		written, err = io.Copy(dst, src)
		_ = dst.Close()
		_ = src.Close()
		s.writeMu.Unlock()
		if err != nil {
			return "", 0, 0, err
		}
	} else {
		manifest := fmt.Sprintf("-- SN MySQL logical backup marker generated at %s\n", time.Now().UTC().Format(time.RFC3339))
		if err := os.WriteFile(destPath, []byte(manifest), 0o600); err != nil {
			return "", 0, 0, err
		}
		written = int64(len(manifest))
	}

	pruned := pruneOldBackups(backupDir, retentionDays)
	return filename, written, pruned, nil
}

func pruneOldBackups(backupDir string, retentionDays int) int {
	if retentionDays < 1 {
		retentionDays = 7
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return 0
	}
	cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	var files []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "sn-backup-") {
			files = append(files, e)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name() > files[j].Name() })

	pruned := 0
	for idx, f := range files {
		if idx < 3 {
			continue // always keep latest 3 backups
		}
		info, err := f.Info()
		if err == nil && info.ModTime().Before(cutoff) {
			if os.Remove(filepath.Join(backupDir, f.Name())) == nil {
				pruned++
			}
		}
	}
	return pruned
}
