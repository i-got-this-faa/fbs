package metadata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"
)

// MultipartUpload represents a row in the multipart_uploads table.
type MultipartUpload struct {
	ID                 string
	BucketName         string
	Key                string
	ContentType        string
	ContentEncoding    string
	ContentDisposition string
	ContentLanguage    string
	CacheControl       string
	Expires            string
	StorageClass       string
	StorageTarget      string
	ChecksumAlgorithm  string
	Status             MultipartUploadStatus
	CreatedAt          time.Time
	StatusUpdatedAt    time.Time
	UserMetadata       map[string]string
	Tags               map[string]string
	RetentionMode      string
	RetainUntilDate    string
	LegalHoldStatus    string
	ACLJSON            string
	SSEAlgorithm       string
	SSEKeyMD5          string
	SSEEncryptedDEK    string
}

// MultipartPart represents a row in the multipart_parts table.
type MultipartPart struct {
	UploadID          string
	PartNumber        int
	Size              int64
	ETag              string
	StoragePath       string
	CreatedAt         time.Time
	ChecksumCRC32     string
	ChecksumCRC32C    string
	ChecksumCRC64NVME string
	ChecksumSHA1      string
	ChecksumSHA256    string
}

// MultipartUploadRepository defines CRUD operations for multipart uploads.
type MultipartUploadRepository interface {
	Create(ctx context.Context, upload *MultipartUpload) error
	GetByID(ctx context.Context, id string) (*MultipartUpload, error)
	Delete(ctx context.Context, id string) error
	ListStale(ctx context.Context, olderThan time.Time) ([]MultipartUpload, error)
	// AddPart inserts or updates a part and returns the previous storage_path
	// (empty string if the part did not exist before). Uses a database-level
	// write lock for correctness across processes. Returns ErrUploadAlreadyClaimed
	// if the upload is no longer active.
	AddPart(ctx context.Context, part *MultipartPart) (oldStoragePath string, err error)
	ListParts(ctx context.Context, uploadID string) ([]MultipartPart, error)
	// ListAllUploadIDs returns every upload ID in the multipart_uploads table.
	ListAllUploadIDs(ctx context.Context) ([]string, error)
	// CompleteUpload atomically verifies the upload exists, creates/upserts the
	// object, deletes the upload, and returns the previous object storage_path
	// (empty string if the object did not exist before).
	// Returns ErrMultipartUploadNotFound if the upload does not exist.
	// Returns ErrPreconditionFailed if ifMatch/ifNoneMatch preconditions fail.
	// Returns ErrObjectNotFound if ifMatch is set but the object doesn't exist.
	CompleteUpload(ctx context.Context, obj *Object, uploadID string, ifMatch, ifNoneMatch string) (oldStoragePath string, err error)
	// ClaimUpload atomically checks the upload is active and sets its status.
	// Returns ErrMultipartUploadNotFound if the upload does not exist,
	// or ErrUploadAlreadyClaimed if it is no longer active.
	ClaimUpload(ctx context.Context, uploadID string, status MultipartUploadStatus) error
	// SetUploadStatus unconditionally sets the upload status.
	// Returns ErrMultipartUploadNotFound if the upload does not exist.
	SetUploadStatus(ctx context.Context, uploadID string, status MultipartUploadStatus) error
	// ListByBucket returns multipart uploads in a bucket, with optional filtering
	// and pagination. maxUploads is clamped to 1–1000.
	ListByBucket(ctx context.Context, bucketName string, prefix, keyMarker, uploadIDMarker string, maxUploads int) (uploads []MultipartUpload, isTruncated bool, nextKeyMarker string, nextUploadIDMarker string, err error)
}

// ErrMultipartUploadNotFound is returned when an upload lookup yields no rows.
var ErrMultipartUploadNotFound = errors.New("multipart upload not found")

// ErrUploadAlreadyClaimed is returned when an upload is no longer active.
var ErrUploadAlreadyClaimed = errors.New("multipart upload already claimed")

// ErrPreconditionFailed is returned when a precondition check fails.
var ErrPreconditionFailed = errors.New("precondition failed")

// MultipartUploadStatus is the lifecycle state of a multipart upload. Only an
// active upload accepts parts; completing and aborted uploads are claimed by
// one request so that concurrent completes and aborts cannot both proceed.
type MultipartUploadStatus string

const (
	MultipartUploadStatusActive     MultipartUploadStatus = "active"
	MultipartUploadStatusCompleting MultipartUploadStatus = "completing"
	MultipartUploadStatusAborted    MultipartUploadStatus = "aborted"
)

type sqliteMultipartUploadRepository struct {
	db *sql.DB
}

// NewMultipartUploadRepository returns a MultipartUploadRepository backed by the given *sql.DB.
func NewMultipartUploadRepository(db *sql.DB) MultipartUploadRepository {
	return &sqliteMultipartUploadRepository{db: db}
}

const multipartUploadSelectColumns = `id, bucket_name, key, content_type, status, created_at, status_updated_at, checksum_algorithm, user_metadata, storage_class, storage_target, content_encoding, content_disposition, content_language, cache_control, expires, tags_json, retention_mode, retain_until_date, legal_hold_status, acl_json, sse_algorithm, sse_key_md5, sse_encrypted_dek`

func (r *sqliteMultipartUploadRepository) Create(ctx context.Context, upload *MultipartUpload) error {
	const q = `
		INSERT INTO multipart_uploads (id, bucket_name, key, content_type, status, created_at, status_updated_at, checksum_algorithm, user_metadata, storage_class, storage_target, content_encoding, content_disposition, content_language, cache_control, expires, tags_json, retention_mode, retain_until_date, legal_hold_status, acl_json, sse_algorithm, sse_key_md5, sse_encrypted_dek)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	if upload.ContentType == "" {
		upload.ContentType = "application/octet-stream"
	}
	if upload.StorageClass == "" {
		upload.StorageClass = StorageClassStandard
	}
	if upload.Status == "" {
		upload.Status = MultipartUploadStatusActive
	}
	if !validMultipartUploadStatus(upload.Status) {
		return fmt.Errorf("invalid multipart upload status: %s", upload.Status)
	}
	if upload.CreatedAt.IsZero() {
		upload.CreatedAt = time.Now().UTC()
	}
	if upload.StatusUpdatedAt.IsZero() {
		upload.StatusUpdatedAt = upload.CreatedAt
	}

	metaJSON, err := json.Marshal(upload.UserMetadata)
	if err != nil {
		return fmt.Errorf("marshal user metadata: %w", err)
	}
	var tagsStr *string
	if len(upload.Tags) > 0 {
		s, err := marshalStringMap(upload.Tags)
		if err != nil {
			return fmt.Errorf("marshal upload tags: %w", err)
		}
		tagsStr = &s
	}

	_, err = r.db.ExecContext(ctx, q,
		upload.ID,
		upload.BucketName,
		upload.Key,
		upload.ContentType,
		upload.Status,
		upload.CreatedAt.UTC(),
		upload.StatusUpdatedAt.UTC(),
		upload.ChecksumAlgorithm,
		string(metaJSON),
		upload.StorageClass,
		upload.StorageTarget,
		upload.ContentEncoding,
		upload.ContentDisposition,
		upload.ContentLanguage,
		upload.CacheControl,
		upload.Expires,
		tagsStr,
		upload.RetentionMode,
		upload.RetainUntilDate,
		upload.LegalHoldStatus,
		upload.ACLJSON,
		upload.SSEAlgorithm,
		upload.SSEKeyMD5,
		upload.SSEEncryptedDEK,
	)
	if err != nil {
		return fmt.Errorf("create multipart upload: %w", err)
	}

	return nil
}

func (r *sqliteMultipartUploadRepository) GetByID(ctx context.Context, id string) (*MultipartUpload, error) {
	const q = `SELECT ` + multipartUploadSelectColumns + ` FROM multipart_uploads WHERE id = ?`

	row := r.db.QueryRowContext(ctx, q, id)
	return scanMultipartUpload(row)
}

func (r *sqliteMultipartUploadRepository) Delete(ctx context.Context, id string) error {
	const q = `DELETE FROM multipart_uploads WHERE id = ?`

	result, err := r.db.ExecContext(ctx, q, id)
	if err != nil {
		return fmt.Errorf("delete multipart upload: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete multipart upload rows affected: %w", err)
	}
	if rows == 0 {
		return ErrMultipartUploadNotFound
	}

	return nil
}

func (r *sqliteMultipartUploadRepository) ListStale(ctx context.Context, olderThan time.Time) ([]MultipartUpload, error) {
	const q = `
		SELECT ` + multipartUploadSelectColumns + `
		FROM multipart_uploads
		WHERE (status = ? AND created_at < ?)
		   OR (status <> ? AND status_updated_at < ?)
		ORDER BY created_at ASC`

	cutoff := olderThan.UTC()
	rows, err := r.db.QueryContext(ctx, q, MultipartUploadStatusActive, cutoff, MultipartUploadStatusActive, cutoff)
	if err != nil {
		return nil, fmt.Errorf("list stale uploads: %w", err)
	}
	defer rows.Close()

	var uploads []MultipartUpload
	for rows.Next() {
		u, err := scanMultipartUpload(rows)
		if err != nil {
			return nil, fmt.Errorf("list stale uploads scan: %w", err)
		}
		uploads = append(uploads, *u)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list stale uploads rows: %w", err)
	}

	return uploads, nil
}

func (r *sqliteMultipartUploadRepository) ListAllUploadIDs(ctx context.Context) ([]string, error) {
	const q = `SELECT id FROM multipart_uploads`

	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("list all upload ids: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("list all upload ids scan: %w", err)
		}
		ids = append(ids, id)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list all upload ids rows: %w", err)
	}

	return ids, nil
}

func (r *sqliteMultipartUploadRepository) ClaimUpload(ctx context.Context, uploadID string, status MultipartUploadStatus) error {
	if !validMultipartUploadStatus(status) || status == MultipartUploadStatusActive {
		return fmt.Errorf("invalid multipart upload claim status: %s", status)
	}

	conn, err := beginImmediate(ctx, r.db)
	if err != nil {
		return fmt.Errorf("acquire db connection for claim upload: %w", err)
	}
	defer conn.close()

	var currentStatus MultipartUploadStatus
	if err := conn.QueryRowContext(ctx,
		`SELECT status FROM multipart_uploads WHERE id = ?`,
		uploadID,
	).Scan(&currentStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMultipartUploadNotFound
		}
		return fmt.Errorf("select upload status: %w", err)
	}

	if currentStatus != MultipartUploadStatusActive {
		return ErrUploadAlreadyClaimed
	}

	if _, err := conn.ExecContext(ctx,
		`UPDATE multipart_uploads SET status = ?, status_updated_at = ? WHERE id = ?`,
		status, time.Now().UTC(), uploadID,
	); err != nil {
		return fmt.Errorf("update upload status: %w", err)
	}

	if err := conn.commit(ctx); err != nil {
		return fmt.Errorf("commit claim upload tx: %w", err)
	}
	return nil
}

func (r *sqliteMultipartUploadRepository) SetUploadStatus(ctx context.Context, uploadID string, status MultipartUploadStatus) error {
	if !validMultipartUploadStatus(status) {
		return fmt.Errorf("invalid multipart upload status: %s", status)
	}

	result, err := r.db.ExecContext(ctx,
		`UPDATE multipart_uploads SET status = ?, status_updated_at = ? WHERE id = ?`,
		status, time.Now().UTC(), uploadID,
	)
	if err != nil {
		return fmt.Errorf("set upload status: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("set upload status rows affected: %w", err)
	}
	if rows == 0 {
		return ErrMultipartUploadNotFound
	}

	return nil
}

func (r *sqliteMultipartUploadRepository) AddPart(ctx context.Context, part *MultipartPart) (string, error) {
	conn, err := beginImmediate(ctx, r.db)
	if err != nil {
		return "", fmt.Errorf("acquire db connection for add part: %w", err)
	}
	defer conn.close()

	var status MultipartUploadStatus
	if err := conn.QueryRowContext(ctx,
		`SELECT status FROM multipart_uploads WHERE id = ?`,
		part.UploadID,
	).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrMultipartUploadNotFound
		}
		return "", fmt.Errorf("select upload status: %w", err)
	}
	if status != MultipartUploadStatusActive {
		return "", ErrUploadAlreadyClaimed
	}

	var oldStoragePath string
	if err := conn.QueryRowContext(ctx,
		`SELECT storage_path FROM multipart_parts WHERE upload_id = ? AND part_number = ?`,
		part.UploadID, part.PartNumber,
	).Scan(&oldStoragePath); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("select existing part: %w", err)
	}

	const q = `
		INSERT INTO multipart_parts (upload_id, part_number, size, etag, storage_path, created_at,
			checksum_crc32, checksum_crc32c, checksum_crc64nvme, checksum_sha1, checksum_sha256)
		VALUES (?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?)
		ON CONFLICT(upload_id, part_number) DO UPDATE SET
			size = excluded.size,
			etag = excluded.etag,
			storage_path = excluded.storage_path,
			created_at = excluded.created_at,
			checksum_crc32 = excluded.checksum_crc32,
			checksum_crc32c = excluded.checksum_crc32c,
			checksum_crc64nvme = excluded.checksum_crc64nvme,
			checksum_sha1 = excluded.checksum_sha1,
			checksum_sha256 = excluded.checksum_sha256`

	if part.CreatedAt.IsZero() {
		part.CreatedAt = time.Now().UTC()
	}

	if _, err := conn.ExecContext(ctx, q,
		part.UploadID,
		part.PartNumber,
		part.Size,
		part.ETag,
		part.StoragePath,
		part.CreatedAt.UTC(),
		nullify(part.ChecksumCRC32),
		nullify(part.ChecksumCRC32C),
		nullify(part.ChecksumCRC64NVME),
		nullify(part.ChecksumSHA1),
		nullify(part.ChecksumSHA256),
	); err != nil {
		return "", fmt.Errorf("add multipart part: %w", err)
	}

	if err := conn.commit(ctx); err != nil {
		return "", fmt.Errorf("commit add part tx: %w", err)
	}
	return oldStoragePath, nil
}

func (r *sqliteMultipartUploadRepository) CompleteUpload(ctx context.Context, obj *Object, uploadID string, ifMatch, ifNoneMatch string) (string, error) {
	conn, err := beginImmediate(ctx, r.db)
	if err != nil {
		return "", fmt.Errorf("acquire db connection for complete upload: %w", err)
	}
	defer conn.close()

	if err := requireCompletingUpload(ctx, conn.Conn, uploadID); err != nil {
		return "", err
	}
	existing, err := loadObjectVersion(ctx, conn.Conn, obj.BucketName, obj.Key)
	if err != nil {
		return "", err
	}
	if err := checkWritePreconditions(existing, ifMatch, ifNoneMatch); err != nil {
		return "", err
	}

	var versioningStatus string
	if err := conn.QueryRowContext(ctx, `SELECT versioning_status FROM buckets WHERE name = ?`, obj.BucketName).Scan(&versioningStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrBucketNotFound
		}
		return "", fmt.Errorf("load bucket versioning for complete upload: %w", err)
	}

	replacedPath := existing.storagePath
	if versioningStatus == "" {
		obj.VersionID = "null"
		obj.IsLatest = true
		if err := upsertObject(ctx, conn, obj); err != nil {
			return "", err
		}
	} else {
		if err := snapshotLegacyObject(ctx, conn, obj.BucketName, obj.Key, false); err != nil {
			return "", err
		}
		replacedPath = ""
		if versioningStatus == VersioningSuspended {
			obj.VersionID = "null"
			var prevNullPath string
			err := conn.QueryRowContext(ctx, `SELECT storage_path FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = 'null'`, obj.BucketName, obj.Key).Scan(&prevNullPath)
			if err == nil && prevNullPath != "" && prevNullPath != obj.StoragePath {
				replacedPath = prevNullPath
			}
			if _, err := conn.ExecContext(ctx, `DELETE FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = 'null'`, obj.BucketName, obj.Key); err != nil {
				return "", err
			}
		} else if obj.VersionID == "" || obj.VersionID == "null" {
			obj.VersionID = uuid.New().String()
		}
		if _, err := conn.ExecContext(ctx, `UPDATE object_versions SET is_latest = 0 WHERE bucket_name = ? AND key = ? AND is_latest = 1`, obj.BucketName, obj.Key); err != nil {
			return "", err
		}
		obj.IsLatest = true
		obj.IsDeleteMarker = false
		if err := insertObjectVersion(ctx, conn, obj); err != nil {
			return "", err
		}
		if err := upsertObject(ctx, conn, obj); err != nil {
			return "", err
		}
	}

	if _, err := conn.ExecContext(ctx,
		`DELETE FROM multipart_uploads WHERE id = ?`,
		uploadID,
	); err != nil {
		return "", fmt.Errorf("delete multipart upload: %w", err)
	}

	if err := conn.commit(ctx); err != nil {
		return "", fmt.Errorf("commit complete upload tx: %w", err)
	}
	return replacedPath, nil
}

// requireCompletingUpload confirms that this request's claim on the upload
// still holds.
func requireCompletingUpload(ctx context.Context, conn *sql.Conn, uploadID string) error {
	var status MultipartUploadStatus
	err := conn.QueryRowContext(ctx, `SELECT status FROM multipart_uploads WHERE id = ?`, uploadID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMultipartUploadNotFound
	}
	if err != nil {
		return fmt.Errorf("check upload status: %w", err)
	}
	if status != MultipartUploadStatusCompleting {
		return ErrUploadAlreadyClaimed
	}
	return nil
}

// objectVersion is the stored state of a key that a write may replace.
type objectVersion struct {
	exists      bool
	storagePath string
	etag        string
}

func loadObjectVersion(ctx context.Context, conn *sql.Conn, bucketName, key string) (objectVersion, error) {
	var version objectVersion
	var etag sql.NullString
	err := conn.QueryRowContext(ctx,
		`SELECT storage_path, etag FROM objects WHERE bucket_name = ? AND key = ?`,
		bucketName, key,
	).Scan(&version.storagePath, &etag)
	if errors.Is(err, sql.ErrNoRows) {
		return objectVersion{}, nil
	}
	if err != nil {
		return objectVersion{}, fmt.Errorf("select existing object: %w", err)
	}
	version.exists = true
	version.etag = etag.String
	return version, nil
}

// checkWritePreconditions applies If-Match and If-None-Match to the object a
// write would replace. S3 returns NoSuchKey when If-Match names a missing key.
func checkWritePreconditions(existing objectVersion, ifMatch, ifNoneMatch string) error {
	if !existing.exists {
		if ifMatch != "" {
			return ErrObjectNotFound
		}
		return nil
	}
	if ifMatch != "" && ifMatch != "*" && !etagsEqual(ifMatch, existing.etag) {
		return ErrPreconditionFailed
	}
	if ifNoneMatch == "*" || (ifNoneMatch != "" && etagsEqual(ifNoneMatch, existing.etag)) {
		return ErrPreconditionFailed
	}
	return nil
}

func (r *sqliteMultipartUploadRepository) ListParts(ctx context.Context, uploadID string) ([]MultipartPart, error) {
	const q = `
		SELECT upload_id, part_number, size, etag, storage_path, created_at,
			checksum_crc32, checksum_crc32c, checksum_crc64nvme, checksum_sha1, checksum_sha256
		FROM multipart_parts
		WHERE upload_id = ?
		ORDER BY part_number ASC`

	rows, err := r.db.QueryContext(ctx, q, uploadID)
	if err != nil {
		return nil, fmt.Errorf("list multipart parts: %w", err)
	}
	defer rows.Close()

	var parts []MultipartPart
	for rows.Next() {
		p, err := scanMultipartPartRow(rows)
		if err != nil {
			return nil, fmt.Errorf("list multipart parts scan: %w", err)
		}
		parts = append(parts, *p)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list multipart parts rows: %w", err)
	}

	return parts, nil
}

func (r *sqliteMultipartUploadRepository) ListByBucket(ctx context.Context, bucketName string, prefix, keyMarker, uploadIDMarker string, maxUploads int) ([]MultipartUpload, bool, string, string, error) {
	if maxUploads <= 0 || maxUploads > 1000 {
		maxUploads = 1000
	}

	const q = `
		SELECT ` + multipartUploadSelectColumns + `
		FROM multipart_uploads
		WHERE bucket_name = ?
		  AND status = 'active'
		  AND (? = '' OR substr(key, 1, length(?)) = ?)
		  AND (? = '' OR key > ? OR (key = ? AND ? != '' AND id > ?))
		ORDER BY key, id
		LIMIT ?`

	// We query maxUploads+1 to detect truncation.
	limit := maxUploads + 1

	rows, err := r.db.QueryContext(ctx, q, bucketName, prefix, prefix, prefix, keyMarker, keyMarker, keyMarker, uploadIDMarker, uploadIDMarker, limit)
	if err != nil {
		return nil, false, "", "", fmt.Errorf("list multipart uploads by bucket: %w", err)
	}
	defer rows.Close()

	var uploads []MultipartUpload
	for rows.Next() {
		u, err := scanMultipartUpload(rows)
		if err != nil {
			return nil, false, "", "", fmt.Errorf("list multipart uploads by bucket scan: %w", err)
		}
		uploads = append(uploads, *u)
	}

	if err := rows.Err(); err != nil {
		return nil, false, "", "", fmt.Errorf("list multipart uploads by bucket rows: %w", err)
	}

	isTruncated := len(uploads) > maxUploads
	if isTruncated {
		uploads = uploads[:maxUploads]
		last := uploads[len(uploads)-1]
		return uploads, true, last.Key, last.ID, nil
	}

	return uploads, false, "", "", nil
}

func scanMultipartUpload(row rowScanner) (*MultipartUpload, error) {
	var u MultipartUpload
	var createdAt, statusUpdatedAt string
	var metaStr, checksumAlgorithm, tagsStr sql.NullString

	err := row.Scan(&u.ID, &u.BucketName, &u.Key, &u.ContentType, &u.Status, &createdAt, &statusUpdatedAt, &checksumAlgorithm, &metaStr, &u.StorageClass, &u.StorageTarget, &u.ContentEncoding, &u.ContentDisposition, &u.ContentLanguage, &u.CacheControl, &u.Expires, &tagsStr, &u.RetentionMode, &u.RetainUntilDate, &u.LegalHoldStatus, &u.ACLJSON, &u.SSEAlgorithm, &u.SSEKeyMD5, &u.SSEEncryptedDEK)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMultipartUploadNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan multipart upload: %w", err)
	}

	u.ChecksumAlgorithm = checksumAlgorithm.String
	u.CreatedAt, err = parseTimestamp(createdAt)
	if err != nil {
		return nil, err
	}
	u.StatusUpdatedAt, err = parseTimestamp(statusUpdatedAt)
	if err != nil {
		return nil, err
	}

	if metaStr.Valid && metaStr.String != "" {
		if err := json.Unmarshal([]byte(metaStr.String), &u.UserMetadata); err != nil {
			return nil, fmt.Errorf("unmarshal user metadata: %w", err)
		}
	}
	if tagsStr.Valid && tagsStr.String != "" {
		if u.Tags, err = unmarshalStringMap(tagsStr.String); err != nil {
			return nil, fmt.Errorf("unmarshal upload tags: %w", err)
		}
	}

	return &u, nil
}

func scanMultipartPartRow(rows *sql.Rows) (*MultipartPart, error) {
	var p MultipartPart
	var createdAt string
	var csCRC32, csCRC32C, csCRC64NVME, csSHA1, csSHA256 sql.NullString

	if err := rows.Scan(&p.UploadID, &p.PartNumber, &p.Size, &p.ETag, &p.StoragePath, &createdAt,
		&csCRC32, &csCRC32C, &csCRC64NVME, &csSHA1, &csSHA256,
	); err != nil {
		return nil, fmt.Errorf("scan multipart part row: %w", err)
	}

	p.ChecksumCRC32 = csCRC32.String
	p.ChecksumCRC32C = csCRC32C.String
	p.ChecksumCRC64NVME = csCRC64NVME.String
	p.ChecksumSHA1 = csSHA1.String
	p.ChecksumSHA256 = csSHA256.String

	var err error
	p.CreatedAt, err = parseTimestamp(createdAt)
	if err != nil {
		return nil, err
	}

	return &p, nil
}

func validMultipartUploadStatus(status MultipartUploadStatus) bool {
	switch status {
	case MultipartUploadStatusActive, MultipartUploadStatusCompleting, MultipartUploadStatusAborted:
		return true
	default:
		return false
	}
}

// nullify returns nil for empty strings so they are stored as NULL in the database.
func nullify(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// unquoteETag removes surrounding double quotes from an ETag if present.
func unquoteETag(etag string) string {
	if len(etag) >= 2 && etag[0] == '"' && etag[len(etag)-1] == '"' {
		return etag[1 : len(etag)-1]
	}
	return etag
}

// etagsEqual performs case-insensitive comparison of two ETags after unquoting.
func etagsEqual(a, b string) bool {
	return strings.EqualFold(unquoteETag(a), unquoteETag(b))
}
