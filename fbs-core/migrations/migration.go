package migrations

import (
	"database/sql"
	"fmt"
	"regexp"
)

type migration struct {
	version int
	name    string
	sql     string
	run     func(*sql.Tx) error
}

var migrations = []migration{
	{
		version: 1,
		name:    "initial schema",
		sql: `
CREATE TABLE IF NOT EXISTS users (
    id            TEXT PRIMARY KEY,
    display_name  TEXT NOT NULL,
    access_key_id TEXT NOT NULL UNIQUE,
    secret_hash   TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    is_active     INTEGER NOT NULL DEFAULT 1,
    created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS buckets (
    name       TEXT PRIMARY KEY,
    owner_id   TEXT NOT NULL REFERENCES users(id),
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS objects (
    id             TEXT PRIMARY KEY,
    bucket_name    TEXT NOT NULL REFERENCES buckets(name),
    key            TEXT NOT NULL,
    size           INTEGER NOT NULL,
    etag           TEXT NOT NULL,
    content_type   TEXT NOT NULL DEFAULT 'application/octet-stream',
    storage_path   TEXT NOT NULL,
    created_at     TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(bucket_name, key)
);

CREATE INDEX IF NOT EXISTS idx_objects_bucket_prefix ON objects(bucket_name, key);

CREATE TABLE IF NOT EXISTS multipart_uploads (
    id           TEXT PRIMARY KEY,
    bucket_name  TEXT NOT NULL REFERENCES buckets(name),
    key          TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    status       TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'completing', 'aborted')),
    created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    status_updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS multipart_parts (
    upload_id   TEXT NOT NULL REFERENCES multipart_uploads(id) ON DELETE CASCADE,
    part_number INTEGER NOT NULL,
    size        INTEGER NOT NULL,
    etag        TEXT NOT NULL,
    storage_path TEXT NOT NULL,
    created_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (upload_id, part_number)
);

CREATE TRIGGER IF NOT EXISTS validate_multipart_upload_status_insert
BEFORE INSERT ON multipart_uploads
FOR EACH ROW
WHEN NEW.status NOT IN ('active', 'completing', 'aborted')
BEGIN
    SELECT RAISE(ABORT, 'invalid multipart upload status');
END;

CREATE TRIGGER IF NOT EXISTS validate_multipart_upload_status_update
BEFORE UPDATE OF status ON multipart_uploads
FOR EACH ROW
WHEN NEW.status NOT IN ('active', 'completing', 'aborted')
BEGIN
    SELECT RAISE(ABORT, 'invalid multipart upload status');
END;
	`,
	},
	{
		version: 2,
		name:    "add sigv4 credentials",
		sql: `
ALTER TABLE users ADD COLUMN sigv4_access_key_id TEXT;
ALTER TABLE users ADD COLUMN sigv4_secret_key    TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_sigv4_access_key_id ON users(sigv4_access_key_id);
`,
	},
	{
		version: 3,
		name:    "add object activity",
		sql: `
CREATE TABLE object_activity (
    id            TEXT PRIMARY KEY,
    action        TEXT NOT NULL,
    bucket_name   TEXT NOT NULL,
    object_key    TEXT,
    size          INTEGER,
    etag          TEXT,
    actor_user_id TEXT,
    created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_object_activity_created_at ON object_activity(created_at DESC, id DESC);
CREATE INDEX idx_object_activity_bucket ON object_activity(bucket_name, created_at DESC);
`,
	},
	{
		version: 4,
		name:    "add multipart content_type",
		run: func(tx *sql.Tx) error {
			return addColumnIfMissing(tx, "multipart_uploads", "content_type", "TEXT", "'application/octet-stream'")
		},
	},
	{
		version: 5,
		name:    "add multipart upload status",
		run: func(tx *sql.Tx) error {
			return addColumnIfMissing(tx, "multipart_uploads", "status", "TEXT", "'active'")
		},
	},
	{
		version: 6,
		name:    "add multipart status updated timestamp",
		run: func(tx *sql.Tx) error {
			if err := addColumnIfMissing(tx, "multipart_uploads", "status_updated_at", "TIMESTAMP", ""); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE multipart_uploads SET status_updated_at = CURRENT_TIMESTAMP WHERE status_updated_at IS NULL`)
			return err
		},
	},
	{
		version: 7,
		name:    "validate multipart upload status",
		sql: `
CREATE TRIGGER IF NOT EXISTS validate_multipart_upload_status_insert
BEFORE INSERT ON multipart_uploads
FOR EACH ROW
WHEN NEW.status NOT IN ('active', 'completing', 'aborted')
BEGIN
    SELECT RAISE(ABORT, 'invalid multipart upload status');
END;

CREATE TRIGGER IF NOT EXISTS validate_multipart_upload_status_update
BEFORE UPDATE OF status ON multipart_uploads
FOR EACH ROW
WHEN NEW.status NOT IN ('active', 'completing', 'aborted')
BEGIN
    SELECT RAISE(ABORT, 'invalid multipart upload status');
END;
`,
	},
	{
		version: 8,
		name:    "add resource grants",
		sql: `
CREATE TABLE IF NOT EXISTS grants (
    id              TEXT PRIMARY KEY,
    bucket_name     TEXT NOT NULL REFERENCES buckets(name) ON DELETE CASCADE,
    grantee_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    action          TEXT NOT NULL,
    key_prefix      TEXT NOT NULL DEFAULT '',
    is_active       INTEGER NOT NULL DEFAULT 1,
    created_by      TEXT REFERENCES users(id) ON DELETE SET NULL,
    note            TEXT,
    created_at      TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_grants_unique_active
    ON grants(bucket_name, grantee_user_id, action, key_prefix)
    WHERE is_active = 1;

CREATE INDEX IF NOT EXISTS idx_grants_bucket_grantee
    ON grants(bucket_name, grantee_user_id);

CREATE INDEX IF NOT EXISTS idx_grants_grantee
    ON grants(grantee_user_id);

CREATE INDEX IF NOT EXISTS idx_grants_bucket
    ON grants(bucket_name);
`,
	},
	{
		version: 9,
		name:    "add multipart part checksums",
		run: func(tx *sql.Tx) error {
			for _, col := range []string{"checksum_crc32", "checksum_crc32c", "checksum_crc64nvme", "checksum_sha1", "checksum_sha256"} {
				if err := addColumnIfMissing(tx, "multipart_parts", col, "TEXT", ""); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 10,
		name:    "add object is_multipart and checksums",
		run: func(tx *sql.Tx) error {
			for _, col := range []struct{ name, typ, def string }{
				{"is_multipart", "INTEGER", "0"},
				{"checksum_crc32", "TEXT", ""},
				{"checksum_crc32c", "TEXT", ""},
				{"checksum_crc64nvme", "TEXT", ""},
				{"checksum_sha1", "TEXT", ""},
				{"checksum_sha256", "TEXT", ""},
			} {
				if err := addColumnIfMissing(tx, "objects", col.name, col.typ, col.def); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 11,
		name:    "add checksum_algorithm, parts_count, user_metadata",
		run: func(tx *sql.Tx) error {
			for _, col := range []struct{ name, typ, def string }{
				{"checksum_algorithm", "TEXT", ""},
				{"user_metadata", "TEXT", ""},
			} {
				if err := addColumnIfMissing(tx, "multipart_uploads", col.name, col.typ, col.def); err != nil {
					return err
				}
			}
			for _, col := range []struct{ name, typ, def string }{
				{"parts_count", "INTEGER", "0"},
				{"user_metadata", "TEXT", ""},
			} {
				if err := addColumnIfMissing(tx, "objects", col.name, col.typ, col.def); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 12,
		name:    "add share links",
		sql: `
CREATE TABLE IF NOT EXISTS share_links (
    code                         TEXT PRIMARY KEY,
    bucket_name                  TEXT NOT NULL REFERENCES buckets(name) ON DELETE CASCADE,
    object_key                   TEXT NOT NULL,
    response_content_disposition TEXT NOT NULL DEFAULT '',
    created_by                   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at                   TIMESTAMP,
    created_at                   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_share_links_bucket ON share_links(bucket_name, created_at DESC);
`,
	},
	{
		version: 13,
		name:    "track direct Drive uploads",
		sql: `
CREATE TABLE IF NOT EXISTS drive_uploads (
    id           TEXT PRIMARY KEY,
    bucket_name  TEXT NOT NULL,
    bucket_since TIMESTAMP NOT NULL,
    object_key   TEXT NOT NULL,
    user_id      TEXT NOT NULL,
    expected_path TEXT NOT NULL,
    size         INTEGER NOT NULL CHECK (size >= 0),
    content_type TEXT NOT NULL,
    expires_at   TIMESTAMP NOT NULL,
    state        TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'completed', 'aborted'))
);
CREATE INDEX IF NOT EXISTS idx_drive_uploads_expiry ON drive_uploads(expires_at);
`,
	},
	{
		version: 14,
		name:    "persist object storage class",
		run: func(tx *sql.Tx) error {
			return addColumnIfMissing(tx, "objects", "storage_class", "TEXT", "'STANDARD'")
		},
	},
	{
		version: 15,
		name:    "pin multipart placement and bucket default storage class",
		run: func(tx *sql.Tx) error {
			if err := addColumnIfMissing(tx, "buckets", "default_storage_class", "TEXT", "'STANDARD'"); err != nil {
				return err
			}
			if err := addColumnIfMissing(tx, "multipart_uploads", "storage_class", "TEXT", "'STANDARD'"); err != nil {
				return err
			}
			return addColumnIfMissing(tx, "multipart_uploads", "storage_target", "TEXT", "''")
		},
	},
	{
		version: 16,
		name:    "online lifecycle transition rules and reclamation",
		sql: `CREATE TABLE IF NOT EXISTS lifecycle_rules (
		    bucket_name TEXT PRIMARY KEY REFERENCES buckets(name) ON DELETE CASCADE,
		    document BLOB NOT NULL
		);
		CREATE TABLE IF NOT EXISTS lifecycle_garbage (storage_path TEXT PRIMARY KEY);
		CREATE INDEX IF NOT EXISTS idx_objects_storage_path ON objects(storage_path);
		CREATE TRIGGER IF NOT EXISTS queue_online_lifecycle_delete
		AFTER DELETE ON objects FOR EACH ROW
		WHEN OLD.storage_class = 'STANDARD_IA' AND OLD.storage_path NOT LIKE 'gdrive:%'
		BEGIN
		    INSERT OR IGNORE INTO lifecycle_garbage(storage_path) VALUES(OLD.storage_path);
		END;`,
	},
	{
		version: 17,
		name:    "durably reclaim displaced remote storage objects",
		sql: `
CREATE TRIGGER IF NOT EXISTS enqueue_remote_object_after_delete
AFTER DELETE ON objects
WHEN OLD.storage_path GLOB '@glacier/*' OR OLD.storage_path GLOB '@nas/*'
BEGIN
    INSERT OR IGNORE INTO lifecycle_garbage(storage_path) VALUES(OLD.storage_path);
END;
CREATE TRIGGER IF NOT EXISTS enqueue_remote_object_after_replace
AFTER UPDATE OF storage_path ON objects
WHEN OLD.storage_path <> NEW.storage_path
 AND (OLD.storage_path GLOB '@glacier/*' OR OLD.storage_path GLOB '@nas/*')
BEGIN
    INSERT OR IGNORE INTO lifecycle_garbage(storage_path) VALUES(OLD.storage_path);
END;
`,
	},
	{
		version: 18,
		name:    "add object HTTP headers and multipart part metadata",
		run: func(tx *sql.Tx) error {
			for _, col := range []string{"content_encoding", "content_disposition", "content_language", "cache_control", "expires"} {
				if err := addColumnIfMissing(tx, "objects", col, "TEXT", "''"); err != nil {
					return err
				}
				if err := addColumnIfMissing(tx, "multipart_uploads", col, "TEXT", "''"); err != nil {
					return err
				}
			}
			return addColumnIfMissing(tx, "objects", "parts_json", "TEXT", "")
		},
	},
	{
		version: 19,
		name:    "add bucket versioning, object versions, tagging, and Object Lock",
		run: func(tx *sql.Tx) error {
			if err := addColumnIfMissing(tx, "buckets", "versioning_status", "TEXT", "''"); err != nil {
				return err
			}
			if err := addColumnIfMissing(tx, "buckets", "object_lock_enabled", "INTEGER", "0"); err != nil {
				return err
			}
			if err := addColumnIfMissing(tx, "buckets", "object_lock_default_mode", "TEXT", "''"); err != nil {
				return err
			}
			if err := addColumnIfMissing(tx, "buckets", "object_lock_default_days", "INTEGER", "0"); err != nil {
				return err
			}
			if err := addColumnIfMissing(tx, "buckets", "object_lock_default_years", "INTEGER", "0"); err != nil {
				return err
			}
			if err := addColumnIfMissing(tx, "buckets", "tags_json", "TEXT", ""); err != nil {
				return err
			}

			if err := addColumnIfMissing(tx, "objects", "version_id", "TEXT", "'null'"); err != nil {
				return err
			}
			if err := addColumnIfMissing(tx, "objects", "tags_json", "TEXT", ""); err != nil {
				return err
			}
			for _, col := range []string{"retention_mode", "retain_until_date", "legal_hold_status"} {
				if err := addColumnIfMissing(tx, "objects", col, "TEXT", "''"); err != nil {
					return err
				}
				if err := addColumnIfMissing(tx, "multipart_uploads", col, "TEXT", "''"); err != nil {
					return err
				}
			}
			if err := addColumnIfMissing(tx, "multipart_uploads", "tags_json", "TEXT", ""); err != nil {
				return err
			}

			const versionsTable = `
CREATE TABLE IF NOT EXISTS object_versions (
	seq                 INTEGER PRIMARY KEY AUTOINCREMENT,
	id                  TEXT NOT NULL,
	bucket_name         TEXT NOT NULL REFERENCES buckets(name) ON DELETE CASCADE,
	key                 TEXT NOT NULL,
	version_id          TEXT NOT NULL,
	is_latest           INTEGER NOT NULL DEFAULT 0,
	is_delete_marker    INTEGER NOT NULL DEFAULT 0,
	size                INTEGER NOT NULL DEFAULT 0,
	etag                TEXT NOT NULL DEFAULT '',
	content_type        TEXT NOT NULL DEFAULT '',
	content_encoding    TEXT NOT NULL DEFAULT '',
	content_disposition TEXT NOT NULL DEFAULT '',
	content_language    TEXT NOT NULL DEFAULT '',
	cache_control       TEXT NOT NULL DEFAULT '',
	expires             TEXT NOT NULL DEFAULT '',
	storage_path        TEXT NOT NULL DEFAULT '',
	storage_class       TEXT NOT NULL DEFAULT 'STANDARD',
	is_multipart        INTEGER NOT NULL DEFAULT 0,
	parts_count         INTEGER NOT NULL DEFAULT 0,
	parts_json          TEXT,
	checksum_crc32      TEXT,
	checksum_crc32c     TEXT,
	checksum_crc64nvme  TEXT,
	checksum_sha1       TEXT,
	checksum_sha256     TEXT,
	user_metadata       TEXT,
	tags_json           TEXT,
	retention_mode      TEXT NOT NULL DEFAULT '',
	retain_until_date   TEXT NOT NULL DEFAULT '',
	legal_hold_status   TEXT NOT NULL DEFAULT '',
	created_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at          TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(bucket_name, key, version_id)
);
CREATE INDEX IF NOT EXISTS idx_object_versions_bucket_key_seq
	ON object_versions(bucket_name, key, seq DESC);
CREATE INDEX IF NOT EXISTS idx_object_versions_storage_path
	ON object_versions(storage_path) WHERE storage_path <> '';
`
			_, err := tx.Exec(versionsTable)
			return err
		},
	},
	{
		version: 20,
		name:    "add_bucket_policy_acl_cors_and_ownership",
		run: func(tx *sql.Tx) error {
			cols := []struct {
				table, name, typ, def string
			}{
				{"buckets", "policy_json", "TEXT", "''"},
				{"buckets", "public_access_block_json", "TEXT", "''"},
				{"buckets", "ownership_controls", "TEXT", "'BucketOwnerEnforced'"},
				{"buckets", "acl_json", "TEXT", "''"},
				{"buckets", "cors_json", "TEXT", "''"},
				{"objects", "acl_json", "TEXT", "''"},
				{"object_versions", "acl_json", "TEXT", "''"},
				{"multipart_uploads", "acl_json", "TEXT", "''"},
			}
			for _, c := range cols {
				if err := addColumnIfMissing(tx, c.table, c.name, c.typ, c.def); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 21,
		name:    "add_encryption_notifications_website_logging_replication",
		run: func(tx *sql.Tx) error {
			cols := []struct {
				table, name, typ, def string
			}{
				{"buckets", "encryption_json", "TEXT", "''"},
				{"buckets", "notification_json", "TEXT", "''"},
				{"buckets", "website_json", "TEXT", "''"},
				{"buckets", "logging_json", "TEXT", "''"},
				{"buckets", "replication_json", "TEXT", "''"},
				{"objects", "sse_algorithm", "TEXT", "''"},
				{"objects", "sse_key_md5", "TEXT", "''"},
				{"objects", "sse_encrypted_dek", "TEXT", "''"},
				{"objects", "replication_status", "TEXT", "''"},
				{"object_versions", "sse_algorithm", "TEXT", "''"},
				{"object_versions", "sse_key_md5", "TEXT", "''"},
				{"object_versions", "sse_encrypted_dek", "TEXT", "''"},
				{"object_versions", "replication_status", "TEXT", "''"},
				{"multipart_uploads", "sse_algorithm", "TEXT", "''"},
				{"multipart_uploads", "sse_key_md5", "TEXT", "''"},
				{"multipart_uploads", "sse_encrypted_dek", "TEXT", "''"},
			}
			for _, c := range cols {
				if err := addColumnIfMissing(tx, c.table, c.name, c.typ, c.def); err != nil {
					return err
				}
			}
			return nil
		},
	},
}

// validSQLIdentifier matches simple SQLite identifiers: letter/digit/underscore,
// starting with a letter. Used to guard against SQL injection in DDL helpers
// that build statements from string concatenation.
var validSQLIdentifier = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)

// addColumnIfMissing adds a column to a table if it does not already exist.
// All arguments must be trusted literal strings (compile-time constants).
// Passing runtime/user input will cause SQL injection.
func addColumnIfMissing(tx *sql.Tx, table, name, typ, def string) error {
	if !validSQLIdentifier.MatchString(table) || !validSQLIdentifier.MatchString(name) {
		return fmt.Errorf("addColumnIfMissing: invalid identifier (table=%q, name=%q)", table, name)
	}
	var count int
	err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name = ?`, name).Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	sql := `ALTER TABLE ` + table + ` ADD COLUMN ` + name + ` ` + typ
	if def != "" {
		sql += ` NOT NULL DEFAULT ` + def
	}
	if _, err := tx.Exec(sql); err != nil {
		return err
	}
	return nil
}

func ensureMigrationsTable(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			name    TEXT NOT NULL,
			applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)
	`)
	return err
}

func getAppliedVersion(db *sql.DB) (int, error) {
	var version int
	err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version)
	if err != nil {
		return 0, err
	}
	return version, nil
}

// runMigration executes a single migration inside a transaction and records it.
// If any statement fails, the entire migration is rolled back.
func runMigration(db *sql.DB, m migration) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()

	var execErr error
	if m.run != nil {
		execErr = m.run(tx)
	} else {
		_, execErr = tx.Exec(m.sql)
	}
	if execErr != nil {
		return fmt.Errorf("exec migration: %w", execErr)
	}

	if _, err := tx.Exec(`INSERT INTO schema_migrations (version, name) VALUES (?, ?)`, m.version, m.name); err != nil {
		return fmt.Errorf("record migration: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}

	return nil
}

// Run executes schema migrations sequentially on the provided db.
// It is safe to call multiple times; already-applied migrations are skipped.
func Run(db *sql.DB) error {
	return runMigrations(db, migrations)
}

func runMigrations(db *sql.DB, migs []migration) error {
	if err := ensureMigrationsTable(db); err != nil {
		return fmt.Errorf("ensure migrations table: %w", err)
	}

	appliedVersion, err := getAppliedVersion(db)
	if err != nil {
		return fmt.Errorf("get applied version: %w", err)
	}

	for _, m := range migs {
		if m.version <= appliedVersion {
			continue
		}

		if err := runMigration(db, m); err != nil {
			return fmt.Errorf("migration %d (%s): %w", m.version, m.name, err)
		}
	}

	return nil
}
