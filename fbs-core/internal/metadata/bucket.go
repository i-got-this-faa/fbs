package metadata

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Bucket represents a row in the buckets table.
type Bucket struct {
	Name                   string
	OwnerID                string
	CreatedAt              time.Time
	DefaultStorageClass    string
	VersioningStatus       string
	ObjectLockEnabled      bool
	ObjectLockDefaultMode  string
	ObjectLockDefaultDays  int
	ObjectLockDefaultYears int
	Tags                   map[string]string
	PolicyJSON             string
	PublicAccessBlockJSON  string
	OwnershipControls      string
	ACLJSON                string
	CORSJSON               string
	EncryptionJSON         string
	NotificationJSON       string
	WebsiteJSON            string
	LoggingJSON            string
	ReplicationJSON        string
}

func (b *Bucket) EffectiveOwnershipControls() string {
	if b == nil || b.OwnershipControls == "" {
		return "BucketOwnerEnforced"
	}
	return b.OwnershipControls
}

// BucketRepository defines CRUD operations for buckets.
type BucketRepository interface {
	Create(ctx context.Context, bucket *Bucket) error
	GetByName(ctx context.Context, name string) (*Bucket, error)
	List(ctx context.Context) ([]Bucket, error)
	ListByOwner(ctx context.Context, ownerID string) ([]Bucket, error)
	ListByNames(ctx context.Context, names []string) ([]Bucket, error)
	UpdateOwner(ctx context.Context, name, ownerID string, expectedOwnerID string) error
	UpdateVersioning(ctx context.Context, name, status string) error
	UpdateObjectLock(ctx context.Context, name string, enabled bool, mode string, days, years int) error
	UpdateTags(ctx context.Context, name string, tags map[string]string) error
	UpdatePolicy(ctx context.Context, name, policyJSON string) error
	UpdatePublicAccessBlock(ctx context.Context, name, blockJSON string) error
	UpdateOwnershipControls(ctx context.Context, name, ownership string) error
	UpdateACL(ctx context.Context, name, aclJSON string) error
	UpdateCORS(ctx context.Context, name, corsJSON string) error
	UpdateEncryption(ctx context.Context, name, encryptionJSON string) error
	UpdateNotification(ctx context.Context, name, notificationJSON string) error
	UpdateWebsite(ctx context.Context, name, websiteJSON string) error
	UpdateLogging(ctx context.Context, name, loggingJSON string) error
	UpdateReplication(ctx context.Context, name, replicationJSON string) error
	Delete(ctx context.Context, name string) error
	// DeleteWithObjects atomically removes a bucket and its objects, rejecting
	// any multipart upload state with ErrBucketHasMultipartUploads. Returned
	// objects identify backing files to clean up after the metadata commits.
	DeleteWithObjects(ctx context.Context, name string) ([]Object, error)
}

// ErrBucketNotFound is returned when a bucket lookup yields no rows.
var ErrBucketNotFound = errors.New("bucket not found")

type sqliteBucketRepository struct {
	db *sql.DB
}

// ////-7
// NewBucketRepository returns a BucketRepository backed by the given *sql.DB.
func NewBucketRepository(db *sql.DB) BucketRepository {
	return &sqliteBucketRepository{db: db}
}

const bucketSelectColumns = `name, owner_id, created_at, default_storage_class, versioning_status, object_lock_enabled, object_lock_default_mode, object_lock_default_days, object_lock_default_years, tags_json, policy_json, public_access_block_json, ownership_controls, acl_json, cors_json, encryption_json, notification_json, website_json, logging_json, replication_json`

func (r *sqliteBucketRepository) Create(ctx context.Context, bucket *Bucket) error {
	const q = `
		INSERT INTO buckets (name, owner_id, created_at, default_storage_class, versioning_status, object_lock_enabled, object_lock_default_mode, object_lock_default_days, object_lock_default_years, tags_json, policy_json, public_access_block_json, ownership_controls, acl_json, cors_json, encryption_json, notification_json, website_json, logging_json, replication_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	defaultClass := bucket.DefaultStorageClass
	if defaultClass == "" {
		defaultClass = StorageClassStandard
	}
	ownership := bucket.OwnershipControls
	if ownership == "" {
		ownership = "BucketOwnerEnforced"
	}
	var tagsStr *string
	if len(bucket.Tags) > 0 {
		b, err := marshalStringMap(bucket.Tags)
		if err != nil {
			return fmt.Errorf("marshal bucket tags: %w", err)
		}
		tagsStr = &b
	}
	_, err := r.db.ExecContext(ctx, q,
		bucket.Name,
		bucket.OwnerID,
		bucket.CreatedAt.UTC(),
		defaultClass,
		bucket.VersioningStatus,
		bucket.ObjectLockEnabled,
		bucket.ObjectLockDefaultMode,
		bucket.ObjectLockDefaultDays,
		bucket.ObjectLockDefaultYears,
		tagsStr,
		bucket.PolicyJSON,
		bucket.PublicAccessBlockJSON,
		ownership,
		bucket.ACLJSON,
		bucket.CORSJSON,
		bucket.EncryptionJSON,
		bucket.NotificationJSON,
		bucket.WebsiteJSON,
		bucket.LoggingJSON,
		bucket.ReplicationJSON,
	)
	if err != nil {
		return fmt.Errorf("create bucket: %w", err)
	}

	return nil
}

func (r *sqliteBucketRepository) GetByName(ctx context.Context, name string) (*Bucket, error) {
	const q = `SELECT ` + bucketSelectColumns + ` FROM buckets WHERE name = ?`

	row := r.db.QueryRowContext(ctx, q, name)
	return scanBucket(row)
}

func (r *sqliteBucketRepository) List(ctx context.Context) ([]Bucket, error) {
	const q = `SELECT ` + bucketSelectColumns + ` FROM buckets ORDER BY created_at ASC`

	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("list buckets: %w", err)
	}
	defer rows.Close()

	var buckets []Bucket
	for rows.Next() {
		b, err := scanBucket(rows)
		if err != nil {
			return nil, fmt.Errorf("list buckets scan: %w", err)
		}
		buckets = append(buckets, *b)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list buckets rows: %w", err)
	}

	return buckets, nil
}

func (r *sqliteBucketRepository) ListByOwner(ctx context.Context, ownerID string) ([]Bucket, error) {
	const q = `SELECT ` + bucketSelectColumns + ` FROM buckets WHERE owner_id = ? ORDER BY created_at ASC`

	rows, err := r.db.QueryContext(ctx, q, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list buckets by owner: %w", err)
	}
	defer rows.Close()

	var buckets []Bucket
	for rows.Next() {
		b, err := scanBucket(rows)
		if err != nil {
			return nil, fmt.Errorf("list buckets by owner scan: %w", err)
		}
		buckets = append(buckets, *b)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list buckets by owner rows: %w", err)
	}

	return buckets, nil
}

func (r *sqliteBucketRepository) ListByNames(ctx context.Context, names []string) ([]Bucket, error) {
	if len(names) == 0 {
		return nil, nil
	}

	placeholders := make([]string, len(names))
	args := make([]any, len(names))
	for i, name := range names {
		placeholders[i] = "?"
		args[i] = name
	}

	q := fmt.Sprintf(`SELECT `+bucketSelectColumns+` FROM buckets WHERE name IN (%s) ORDER BY created_at ASC`, strings.Join(placeholders, ", "))

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list buckets by names: %w", err)
	}
	defer rows.Close()

	var buckets []Bucket
	for rows.Next() {
		b, err := scanBucket(rows)
		if err != nil {
			return nil, fmt.Errorf("list buckets by names scan: %w", err)
		}
		buckets = append(buckets, *b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list buckets by names rows: %w", err)
	}
	return buckets, nil
}

func (r *sqliteBucketRepository) UpdateOwner(ctx context.Context, name, ownerID string, expectedOwnerID string) error {
	const q = `UPDATE buckets SET owner_id = ? WHERE name = ? AND owner_id = ?`

	result, err := r.db.ExecContext(ctx, q, ownerID, name, expectedOwnerID)
	if err != nil {
		return fmt.Errorf("update bucket owner: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("update bucket owner rows affected: %w", err)
	}
	if rows == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateVersioning(ctx context.Context, name, status string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET versioning_status = ? WHERE name = ?`, status, name)
	if err != nil {
		return fmt.Errorf("update bucket versioning: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateObjectLock(ctx context.Context, name string, enabled bool, mode string, days, years int) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE buckets SET object_lock_enabled = ?, object_lock_default_mode = ?, object_lock_default_days = ?, object_lock_default_years = ? WHERE name = ?`,
		enabled, mode, days, years, name,
	)
	if err != nil {
		return fmt.Errorf("update bucket object lock: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateTags(ctx context.Context, name string, tags map[string]string) error {
	var tagsStr *string
	if len(tags) > 0 {
		s, err := marshalStringMap(tags)
		if err != nil {
			return fmt.Errorf("marshal bucket tags: %w", err)
		}
		tagsStr = &s
	}
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET tags_json = ? WHERE name = ?`, tagsStr, name)
	if err != nil {
		return fmt.Errorf("update bucket tags: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdatePolicy(ctx context.Context, name, policyJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET policy_json = ? WHERE name = ?`, policyJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket policy: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdatePublicAccessBlock(ctx context.Context, name, blockJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET public_access_block_json = ? WHERE name = ?`, blockJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket public access block: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateOwnershipControls(ctx context.Context, name, ownership string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET ownership_controls = ? WHERE name = ?`, ownership, name)
	if err != nil {
		return fmt.Errorf("update bucket ownership controls: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateACL(ctx context.Context, name, aclJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET acl_json = ? WHERE name = ?`, aclJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket acl: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateCORS(ctx context.Context, name, corsJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET cors_json = ? WHERE name = ?`, corsJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket cors: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateEncryption(ctx context.Context, name, encryptionJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET encryption_json = ? WHERE name = ?`, encryptionJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket encryption: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateNotification(ctx context.Context, name, notificationJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET notification_json = ? WHERE name = ?`, notificationJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket notification: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateWebsite(ctx context.Context, name, websiteJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET website_json = ? WHERE name = ?`, websiteJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket website: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateLogging(ctx context.Context, name, loggingJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET logging_json = ? WHERE name = ?`, loggingJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket logging: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) UpdateReplication(ctx context.Context, name, replicationJSON string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE buckets SET replication_json = ? WHERE name = ?`, replicationJSON, name)
	if err != nil {
		return fmt.Errorf("update bucket replication: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return nil
}

func (r *sqliteBucketRepository) Delete(ctx context.Context, name string) error {
	const q = `DELETE FROM buckets WHERE name = ?`

	result, err := r.db.ExecContext(ctx, q, name)
	if err != nil {
		return fmt.Errorf("delete bucket: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete bucket rows affected: %w", err)
	}
	if rows == 0 {
		return ErrBucketNotFound
	}

	return nil
}

// scanBucket scans a single *sql.Row into a Bucket.
func scanBucket(row rowScanner) (*Bucket, error) {
	var b Bucket
	var createdAt string
	var tagsStr sql.NullString

	err := row.Scan(
		&b.Name, &b.OwnerID, &createdAt, &b.DefaultStorageClass,
		&b.VersioningStatus, &b.ObjectLockEnabled, &b.ObjectLockDefaultMode,
		&b.ObjectLockDefaultDays, &b.ObjectLockDefaultYears, &tagsStr,
		&b.PolicyJSON, &b.PublicAccessBlockJSON, &b.OwnershipControls, &b.ACLJSON, &b.CORSJSON,
		&b.EncryptionJSON, &b.NotificationJSON, &b.WebsiteJSON, &b.LoggingJSON, &b.ReplicationJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBucketNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan bucket: %w", err)
	}

	b.CreatedAt, err = parseTimestamp(createdAt)
	if err != nil {
		return nil, err
	}
	if tagsStr.Valid && tagsStr.String != "" {
		b.Tags, err = unmarshalStringMap(tagsStr.String)
		if err != nil {
			return nil, fmt.Errorf("unmarshal bucket tags: %w", err)
		}
	}

	return &b, nil
}

// scanBucketRow scans a *sql.Rows (multi-row query) into a Bucket.
