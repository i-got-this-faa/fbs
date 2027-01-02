package metadata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
)

const (
	StorageClassStandard   = "STANDARD"
	StorageClassStandardIA = "STANDARD_IA"
)

// ObjectPart records per-part metadata for completed multipart objects so
// partNumber range reads and GetObjectAttributes ObjectParts stay accurate.
type ObjectPart struct {
	PartNumber        int    `json:"part_number"`
	Size              int64  `json:"size"`
	ETag              string `json:"etag"`
	ChecksumCRC32     string `json:"crc32,omitempty"`
	ChecksumCRC32C    string `json:"crc32c,omitempty"`
	ChecksumCRC64NVME string `json:"crc64nvme,omitempty"`
	ChecksumSHA1      string `json:"sha1,omitempty"`
	ChecksumSHA256    string `json:"sha256,omitempty"`
}

type Object struct {
	ID                 string
	BucketName         string
	Key                string
	VersionID          string
	IsLatest           bool
	IsDeleteMarker     bool
	Size               int64
	ETag               string
	ContentType        string
	ContentEncoding    string
	ContentDisposition string
	ContentLanguage    string
	CacheControl       string
	Expires            string
	StoragePath        string
	StorageClass       string
	CreatedAt          time.Time
	UpdatedAt          time.Time
	IsMultipart        bool
	PartsCount         int
	Parts              []ObjectPart
	ChecksumCRC32      string
	ChecksumCRC32C     string
	ChecksumCRC64NVME  string
	ChecksumSHA1       string
	ChecksumSHA256     string
	UserMetadata       map[string]string
	Tags               map[string]string
	RetentionMode      string
	RetainUntilDate    string
	LegalHoldStatus    string
	ACLJSON            string
	SSEAlgorithm       string
	SSEKeyMD5          string
	SSEEncryptedDEK    string
	ReplicationStatus  string
}

func (o *Object) EffectiveVersionID() string {
	if o.VersionID == "" {
		return "null"
	}
	return o.VersionID
}

func (o *Object) EffectiveStorageClass() string {
	if o.StorageClass == "" {
		return StorageClassStandard
	}
	return o.StorageClass
}

// DelimitedListEntry is one result row from ListDelimited. VirtualKey holds
// the grouped key: for direct objects it equals the object key; for common
// prefixes it is the prefix string (ends with the delimiter). CursorKey is
// the last underlying object key in the group and is used as the continuation
// cursor. Object is populated only when IsPrefix is false.
type DelimitedListEntry struct {
	VirtualKey string
	CursorKey  string
	IsPrefix   bool
	Object     *Object
}

// ObjectRepository defines CRUD operations for objects.
type ObjectRepository interface {
	Create(ctx context.Context, obj *Object) error
	Replace(ctx context.Context, obj *Object, ifMatch, ifNoneMatch string) (string, error)
	GetByKey(ctx context.Context, bucketName, key string) (*Object, error)
	List(ctx context.Context, bucketName, prefix, startAfter string, maxKeys int) ([]Object, bool, error)
	// ListDelimited groups keys by their immediate virtual prefix under
	// delimiter, returning at most maxKeys+1 entries so callers can detect
	// truncation by checking len > maxKeys. Common-prefix entries have
	// IsPrefix=true and nil Object; direct-object entries have IsPrefix=false
	// and a populated Object.
	ListDelimited(ctx context.Context, bucketName, prefix, startAfter, delimiter string, maxKeys int) ([]DelimitedListEntry, error)
	Delete(ctx context.Context, bucketName, key string) error
	DeleteConditional(ctx context.Context, bucketName, key, ifMatch string) (*Object, error)
	DeleteAllInBucket(ctx context.Context, bucketName string) error
}

// ErrObjectNotFound is returned when an object lookup yields no rows.
var ErrObjectNotFound = errors.New("object not found")

type sqliteObjectRepository struct {
	db *sql.DB
}

// NewObjectRepository returns a ObjectRepository backed by the given *sql.DB.
func NewObjectRepository(db *sql.DB) ObjectRepository {
	return &sqliteObjectRepository{db: db}
}
func (r *sqliteObjectRepository) Create(ctx context.Context, obj *Object) error {
	return upsertObject(ctx, r.db, obj)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// upsertObject stores obj, replacing any object with the same bucket and key.
// Empty checksums are stored as NULL.
func upsertObject(ctx context.Context, db execer, obj *Object) error {
	const q = `
		INSERT INTO objects (id, bucket_name, key, size, etag, content_type, storage_path, created_at, updated_at,
			is_multipart, parts_count, checksum_crc32, checksum_crc32c, checksum_crc64nvme, checksum_sha1, checksum_sha256, user_metadata, storage_class,
			content_encoding, content_disposition, content_language, cache_control, expires, parts_json,
			version_id, tags_json, retention_mode, retain_until_date, legal_hold_status, acl_json,
			sse_algorithm, sse_key_md5, sse_encrypted_dek, replication_status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?,
			?, ?, ?, ?)
		ON CONFLICT(bucket_name, key) DO UPDATE SET
			id = excluded.id,
			size = excluded.size,
			etag = excluded.etag,
			content_type = excluded.content_type,
			storage_path = excluded.storage_path,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at,
			is_multipart = excluded.is_multipart,
			parts_count = excluded.parts_count,
			checksum_crc32 = excluded.checksum_crc32,
			checksum_crc32c = excluded.checksum_crc32c,
			checksum_crc64nvme = excluded.checksum_crc64nvme,
			checksum_sha1 = excluded.checksum_sha1,
			checksum_sha256 = excluded.checksum_sha256,
			user_metadata = excluded.user_metadata,
			storage_class = excluded.storage_class,
			content_encoding = excluded.content_encoding,
			content_disposition = excluded.content_disposition,
			content_language = excluded.content_language,
			cache_control = excluded.cache_control,
			expires = excluded.expires,
			parts_json = excluded.parts_json,
			version_id = excluded.version_id,
			tags_json = excluded.tags_json,
			retention_mode = excluded.retention_mode,
			retain_until_date = excluded.retain_until_date,
			legal_hold_status = excluded.legal_hold_status,
			acl_json = excluded.acl_json,
			sse_algorithm = excluded.sse_algorithm,
			sse_key_md5 = excluded.sse_key_md5,
			sse_encrypted_dek = excluded.sse_encrypted_dek,
			replication_status = excluded.replication_status`

	if obj.CreatedAt.IsZero() {
		obj.CreatedAt = time.Now().UTC()
	}
	if obj.UpdatedAt.IsZero() {
		obj.UpdatedAt = obj.CreatedAt
	}

	var metaStr *string
	if len(obj.UserMetadata) > 0 {
		b, err := json.Marshal(obj.UserMetadata)
		if err != nil {
			return fmt.Errorf("marshal user metadata: %w", err)
		}
		s := string(b)
		metaStr = &s
	}

	var partsStr *string
	if len(obj.Parts) > 0 {
		b, err := json.Marshal(obj.Parts)
		if err != nil {
			return fmt.Errorf("marshal parts metadata: %w", err)
		}
		s := string(b)
		partsStr = &s
	}

	var tagsStr *string
	if len(obj.Tags) > 0 {
		b, err := json.Marshal(obj.Tags)
		if err != nil {
			return fmt.Errorf("marshal object tags: %w", err)
		}
		s := string(b)
		tagsStr = &s
	}

	_, err := db.ExecContext(ctx, q,
		obj.ID, obj.BucketName, obj.Key, obj.Size, obj.ETag,
		obj.ContentType, obj.StoragePath, obj.CreatedAt.UTC(), obj.UpdatedAt.UTC(),
		obj.IsMultipart, obj.PartsCount,
		nullify(obj.ChecksumCRC32), nullify(obj.ChecksumCRC32C), nullify(obj.ChecksumCRC64NVME),
		nullify(obj.ChecksumSHA1), nullify(obj.ChecksumSHA256),
		metaStr, obj.EffectiveStorageClass(),
		obj.ContentEncoding, obj.ContentDisposition, obj.ContentLanguage, obj.CacheControl, obj.Expires, partsStr,
		obj.EffectiveVersionID(), tagsStr, obj.RetentionMode, obj.RetainUntilDate, obj.LegalHoldStatus, obj.ACLJSON,
		obj.SSEAlgorithm, obj.SSEKeyMD5, obj.SSEEncryptedDEK, obj.ReplicationStatus,
	)
	if err != nil {
		return fmt.Errorf("create object: %w", err)
	}
	return nil
}

const objectSelectColumns = `id, bucket_name, key, size, etag, content_type, storage_path, created_at, updated_at,
	is_multipart, parts_count, checksum_crc32, checksum_crc32c, checksum_crc64nvme, checksum_sha1, checksum_sha256, user_metadata, storage_class,
	content_encoding, content_disposition, content_language, cache_control, expires, parts_json,
	version_id, tags_json, retention_mode, retain_until_date, legal_hold_status, acl_json,
	sse_algorithm, sse_key_md5, sse_encrypted_dek, replication_status`

func (r *sqliteObjectRepository) GetByKey(ctx context.Context, bucketName, key string) (*Object, error) {
	const q = `SELECT ` + objectSelectColumns + ` FROM objects WHERE bucket_name = ? AND key = ?`

	row := r.db.QueryRowContext(ctx, q, bucketName, key)
	return scanObject(row)
}

func (r *sqliteObjectRepository) List(ctx context.Context, bucketName, prefix, startAfter string, maxKeys int) ([]Object, bool, error) {
	if maxKeys <= 0 {
		return []Object{}, false, nil
	}
	q := `SELECT ` + objectSelectColumns + ` FROM objects WHERE bucket_name = ? AND key > ?`
	args := []any{bucketName, startAfter}
	if prefix != "" {
		q += ` AND substr(key, 1, length(?)) = ?`
		args = append(args, prefix, prefix)
	}
	q += ` ORDER BY key ASC LIMIT ?`

	limit := maxKeys + 1
	args = append(args, limit)

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, fmt.Errorf("list objects: %w", err)
	}
	defer rows.Close()

	var objects []Object
	for rows.Next() {
		obj, err := scanObject(rows)
		if err != nil {
			return nil, false, fmt.Errorf("list objects scan: %w", err)
		}
		objects = append(objects, *obj)
	}

	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("list objects rows: %w", err)
	}

	isTruncated := false
	if len(objects) > maxKeys {
		isTruncated = true
		objects = objects[:maxKeys]
	}

	return objects, isTruncated, nil
}

func (r *sqliteObjectRepository) ListDelimited(ctx context.Context, bucketName, prefix, startAfter, delimiter string, maxKeys int) ([]DelimitedListEntry, error) {
	if maxKeys <= 0 {
		return nil, nil
	}

	// The query groups keys by their "virtual key": the portion of the key up
	// to and including the first delimiter after the prefix. Keys with no
	// delimiter in the remainder are their own virtual key (direct objects).
	// Keys that share a virtual key under a delimiter collapse into one
	// CommonPrefix entry whose cursor is MAX(key) within the group.
	//
	// Filter virtual keys as well as underlying keys: a marker inside a group
	// must exclude that group's prefix before it consumes a result slot.
	//
	// Parameters (16 total, in order):
	//   raw CTE : prefixLen, bucketName, startAfter, prefix, prefixLen, prefix
	//   v CTE   : delimiter, delimiter, prefixLen, delimiter, delimiter (virtual_key CASE)
	//             delimiter, delimiter                       (is_cp CASE)
	//   JOIN    : bucketName
	//   WHERE   : startAfter
	//   LIMIT   : maxKeys+1
	const q = `
WITH raw AS (
  SELECT key, substr(key, ?+1) AS remainder
  FROM objects
  WHERE bucket_name = ? AND key > ?
    AND (? = '' OR substr(key, 1, ?) = ?)
),
v AS (
  SELECT key,
    CASE WHEN ? != '' AND instr(remainder, ?) > 0
         THEN substr(key, 1, ? + instr(remainder, ?) + length(?) - 1)
         ELSE key END AS virtual_key,
    CASE WHEN ? != '' AND instr(remainder, ?) > 0 THEN 1 ELSE 0 END AS is_cp
  FROM raw
),
grouped AS (
  SELECT virtual_key, max(key) AS cursor_key, max(is_cp) AS is_cp
  FROM v GROUP BY virtual_key
)
SELECT g.virtual_key, g.cursor_key, g.is_cp,
       o.id, o.bucket_name, o.key, o.size, o.etag, o.content_type, o.storage_path, o.created_at, o.updated_at, o.storage_class
FROM grouped g
LEFT JOIN objects o ON g.is_cp = 0 AND o.bucket_name = ? AND o.key = g.virtual_key
WHERE g.virtual_key > ?
ORDER BY g.virtual_key
LIMIT ?`

	prefixLen := utf8.RuneCountInString(prefix)
	args := []any{
		prefixLen, bucketName, startAfter, prefix, prefixLen, prefix, // raw CTE
		delimiter, delimiter, prefixLen, delimiter, delimiter, // v CTE virtual_key
		delimiter, delimiter, // v CTE is_cp
		bucketName,  // JOIN
		startAfter,  // WHERE
		maxKeys + 1, // LIMIT
	}

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list delimited objects: %w", err)
	}
	defer rows.Close()

	var entries []DelimitedListEntry
	for rows.Next() {
		var (
			virtualKey, cursorKey           string
			isCp                            int
			id, bName, key, etag            sql.NullString
			contentType, storagePath, class sql.NullString
			createdAtStr, updatedAtStr      sql.NullString
			size                            sql.NullInt64
		)
		if err := rows.Scan(
			&virtualKey, &cursorKey, &isCp,
			&id, &bName, &key, &size, &etag, &contentType, &storagePath, &createdAtStr, &updatedAtStr, &class,
		); err != nil {
			return nil, fmt.Errorf("list delimited objects scan: %w", err)
		}

		entry := DelimitedListEntry{
			VirtualKey: virtualKey,
			CursorKey:  cursorKey,
			IsPrefix:   isCp != 0,
		}
		if isCp == 0 {
			obj := &Object{
				ID:           id.String,
				BucketName:   bName.String,
				Key:          key.String,
				Size:         size.Int64,
				ETag:         etag.String,
				ContentType:  contentType.String,
				StoragePath:  storagePath.String,
				StorageClass: class.String,
			}
			var parseErr error
			obj.CreatedAt, parseErr = parseTimestamp(createdAtStr.String)
			if parseErr != nil {
				return nil, parseErr
			}
			obj.UpdatedAt, parseErr = parseTimestamp(updatedAtStr.String)
			if parseErr != nil {
				return nil, parseErr
			}
			entry.Object = obj
		}
		entries = append(entries, entry)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list delimited objects rows: %w", err)
	}

	return entries, nil
}

func (r *sqliteObjectRepository) Delete(ctx context.Context, bucketName, key string) error {
	const q = `DELETE FROM objects WHERE bucket_name = ? AND key = ?`

	result, err := r.db.ExecContext(ctx, q, bucketName, key)
	if err != nil {
		return fmt.Errorf("delete object: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete object rows affected: %w", err)
	}
	if rows == 0 {
		return ErrObjectNotFound
	}

	return nil
}

func (r *sqliteObjectRepository) DeleteAllInBucket(ctx context.Context, bucketName string) error {
	const q = `DELETE FROM objects WHERE bucket_name = ?`
	_, err := r.db.ExecContext(ctx, q, bucketName)
	if err != nil {
		return fmt.Errorf("delete all objects in bucket: %w", err)
	}
	return nil
}

func scanObject(row rowScanner) (*Object, error) {
	var o Object
	var createdAt, updatedAt string
	var metaStr, partsStr, tagsStr sql.NullString
	var csCRC32, csCRC32C, csCRC64NVME, csSHA1, csSHA256 sql.NullString

	err := row.Scan(&o.ID, &o.BucketName, &o.Key, &o.Size, &o.ETag, &o.ContentType, &o.StoragePath, &createdAt, &updatedAt,
		&o.IsMultipart, &o.PartsCount, &csCRC32, &csCRC32C, &csCRC64NVME, &csSHA1, &csSHA256, &metaStr, &o.StorageClass,
		&o.ContentEncoding, &o.ContentDisposition, &o.ContentLanguage, &o.CacheControl, &o.Expires, &partsStr,
		&o.VersionID, &tagsStr, &o.RetentionMode, &o.RetainUntilDate, &o.LegalHoldStatus, &o.ACLJSON,
		&o.SSEAlgorithm, &o.SSEKeyMD5, &o.SSEEncryptedDEK, &o.ReplicationStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan object: %w", err)
	}
	o.IsLatest = true

	if err := applyScannedExtras(&o, createdAt, updatedAt, metaStr, partsStr, tagsStr, csCRC32, csCRC32C, csCRC64NVME, csSHA1, csSHA256); err != nil {
		return nil, err
	}

	return &o, nil
}
func applyScannedExtras(o *Object, createdAt, updatedAt string, metaStr, partsStr, tagsStr sql.NullString, csCRC32, csCRC32C, csCRC64NVME, csSHA1, csSHA256 sql.NullString) error {
	o.ChecksumCRC32 = csCRC32.String
	o.ChecksumCRC32C = csCRC32C.String
	o.ChecksumCRC64NVME = csCRC64NVME.String
	o.ChecksumSHA1 = csSHA1.String
	o.ChecksumSHA256 = csSHA256.String

	var err error
	o.CreatedAt, err = parseTimestamp(createdAt)
	if err != nil {
		return err
	}
	o.UpdatedAt, err = parseTimestamp(updatedAt)
	if err != nil {
		return err
	}

	if metaStr.Valid && metaStr.String != "" {
		if err := json.Unmarshal([]byte(metaStr.String), &o.UserMetadata); err != nil {
			return fmt.Errorf("unmarshal user metadata: %w", err)
		}
	}
	if partsStr.Valid && partsStr.String != "" {
		if err := json.Unmarshal([]byte(partsStr.String), &o.Parts); err != nil {
			return fmt.Errorf("unmarshal parts metadata: %w", err)
		}
	}
	if tagsStr.Valid && tagsStr.String != "" {
		if err := json.Unmarshal([]byte(tagsStr.String), &o.Tags); err != nil {
			return fmt.Errorf("unmarshal object tags: %w", err)
		}
	}
	return nil
}

func marshalStringMap(m map[string]string) (string, error) {
	b, err := json.Marshal(m)
	return string(b), err
}

func unmarshalStringMap(raw string) (map[string]string, error) {
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, err
	}
	return m, nil
}
