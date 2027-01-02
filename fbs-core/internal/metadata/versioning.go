package metadata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"
)

const (
	VersioningEnabled   = "Enabled"
	VersioningSuspended = "Suspended"

	RetentionGovernance = "GOVERNANCE"
	RetentionCompliance = "COMPLIANCE"

	LegalHoldOn  = "ON"
	LegalHoldOff = "OFF"
)

// ErrObjectLocked is returned when Object Lock retention or legal hold blocks
// deletion or retention reduction of an object version.
var ErrObjectLocked = errors.New("object version is locked")

// VersionDeleteResult reports the outcome of a version-aware object delete.
type VersionDeleteResult struct {
	Existed             bool
	VersionID           string
	IsDeleteMarker      bool
	StoragePathToDelete string
	DeletedObject       *Object
}

// VersionRepository manages object_versions rows, tags, and Object Lock state
// while keeping the live objects table and cache consistent.
type VersionRepository struct {
	db    *sql.DB
	cache *MetadataCache
}

func NewVersionRepository(db *sql.DB, cache *MetadataCache) *VersionRepository {
	return &VersionRepository{db: db, cache: cache}
}

const objectVersionSelectColumns = `id, bucket_name, key, version_id, is_latest, is_delete_marker,
	size, etag, content_type, content_encoding, content_disposition, content_language, cache_control, expires,
	storage_path, storage_class, is_multipart, parts_count, parts_json,
	checksum_crc32, checksum_crc32c, checksum_crc64nvme, checksum_sha1, checksum_sha256,
	user_metadata, tags_json, retention_mode, retain_until_date, legal_hold_status, acl_json,
	sse_algorithm, sse_key_md5, sse_encrypted_dek, replication_status, created_at, updated_at`

func scanObjectVersion(row rowScanner) (*Object, error) {
	var o Object
	var createdAt, updatedAt string
	var metaStr, partsStr, tagsStr sql.NullString
	var csCRC32, csCRC32C, csCRC64NVME, csSHA1, csSHA256 sql.NullString

	err := row.Scan(
		&o.ID, &o.BucketName, &o.Key, &o.VersionID, &o.IsLatest, &o.IsDeleteMarker,
		&o.Size, &o.ETag, &o.ContentType, &o.ContentEncoding, &o.ContentDisposition, &o.ContentLanguage, &o.CacheControl, &o.Expires,
		&o.StoragePath, &o.StorageClass, &o.IsMultipart, &o.PartsCount, &partsStr,
		&csCRC32, &csCRC32C, &csCRC64NVME, &csSHA1, &csSHA256,
		&metaStr, &tagsStr, &o.RetentionMode, &o.RetainUntilDate, &o.LegalHoldStatus, &o.ACLJSON,
		&o.SSEAlgorithm, &o.SSEKeyMD5, &o.SSEEncryptedDEK, &o.ReplicationStatus, &createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrObjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan object version: %w", err)
	}
	if err := applyScannedExtras(&o, createdAt, updatedAt, metaStr, partsStr, tagsStr, csCRC32, csCRC32C, csCRC64NVME, csSHA1, csSHA256); err != nil {
		return nil, err
	}
	return &o, nil
}

func insertObjectVersion(ctx context.Context, db execer, obj *Object) error {
	const q = `
		INSERT INTO object_versions (
			id, bucket_name, key, version_id, is_latest, is_delete_marker,
			size, etag, content_type, content_encoding, content_disposition, content_language, cache_control, expires,
			storage_path, storage_class, is_multipart, parts_count, parts_json,
			checksum_crc32, checksum_crc32c, checksum_crc64nvme, checksum_sha1, checksum_sha256,
			user_metadata, tags_json, retention_mode, retain_until_date, legal_hold_status, acl_json,
			sse_algorithm, sse_key_md5, sse_encrypted_dek, replication_status, created_at, updated_at
		) VALUES (
			?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?
		)
		ON CONFLICT(bucket_name, key, version_id) DO UPDATE SET
			id = excluded.id,
			is_latest = excluded.is_latest,
			is_delete_marker = excluded.is_delete_marker,
			size = excluded.size,
			etag = excluded.etag,
			content_type = excluded.content_type,
			content_encoding = excluded.content_encoding,
			content_disposition = excluded.content_disposition,
			content_language = excluded.content_language,
			cache_control = excluded.cache_control,
			expires = excluded.expires,
			storage_path = excluded.storage_path,
			storage_class = excluded.storage_class,
			is_multipart = excluded.is_multipart,
			parts_count = excluded.parts_count,
			parts_json = excluded.parts_json,
			checksum_crc32 = excluded.checksum_crc32,
			checksum_crc32c = excluded.checksum_crc32c,
			checksum_crc64nvme = excluded.checksum_crc64nvme,
			checksum_sha1 = excluded.checksum_sha1,
			checksum_sha256 = excluded.checksum_sha256,
			user_metadata = excluded.user_metadata,
			tags_json = excluded.tags_json,
			retention_mode = excluded.retention_mode,
			retain_until_date = excluded.retain_until_date,
			legal_hold_status = excluded.legal_hold_status,
			acl_json = excluded.acl_json,
			sse_algorithm = excluded.sse_algorithm,
			sse_key_md5 = excluded.sse_key_md5,
			sse_encrypted_dek = excluded.sse_encrypted_dek,
			replication_status = excluded.replication_status,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at`

	if obj.CreatedAt.IsZero() {
		obj.CreatedAt = time.Now().UTC()
	}
	if obj.UpdatedAt.IsZero() {
		obj.UpdatedAt = obj.CreatedAt
	}

	var metaStr, partsStr, tagsStr *string
	if len(obj.UserMetadata) > 0 {
		b, err := json.Marshal(obj.UserMetadata)
		if err != nil {
			return err
		}
		s := string(b)
		metaStr = &s
	}
	if len(obj.Parts) > 0 {
		b, err := json.Marshal(obj.Parts)
		if err != nil {
			return err
		}
		s := string(b)
		partsStr = &s
	}
	if len(obj.Tags) > 0 {
		b, err := json.Marshal(obj.Tags)
		if err != nil {
			return err
		}
		s := string(b)
		tagsStr = &s
	}

	_, err := db.ExecContext(ctx, q,
		obj.ID, obj.BucketName, obj.Key, obj.EffectiveVersionID(), obj.IsLatest, obj.IsDeleteMarker,
		obj.Size, obj.ETag, obj.ContentType, obj.ContentEncoding, obj.ContentDisposition, obj.ContentLanguage, obj.CacheControl, obj.Expires,
		obj.StoragePath, obj.EffectiveStorageClass(), obj.IsMultipart, obj.PartsCount, partsStr,
		nullify(obj.ChecksumCRC32), nullify(obj.ChecksumCRC32C), nullify(obj.ChecksumCRC64NVME), nullify(obj.ChecksumSHA1), nullify(obj.ChecksumSHA256),
		metaStr, tagsStr, obj.RetentionMode, obj.RetainUntilDate, obj.LegalHoldStatus, obj.ACLJSON,
		obj.SSEAlgorithm, obj.SSEKeyMD5, obj.SSEEncryptedDEK, obj.ReplicationStatus, obj.CreatedAt.UTC(), obj.UpdatedAt.UTC(),
	)
	return err
}

// snapshotLegacyObject ensures an existing pre-versioning row in objects is
// recorded in object_versions before a new version supersedes it or a targeted
// version delete inspects it.
func snapshotLegacyObject(ctx context.Context, tx *immediateTransaction, bucketName, key string, isLatest bool) error {
	obj, err := scanObject(tx.QueryRowContext(ctx, `SELECT `+objectSelectColumns+` FROM objects WHERE bucket_name = ? AND key = ?`, bucketName, key))
	if errors.Is(err, ErrObjectNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = ?`, bucketName, key, obj.EffectiveVersionID()).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	obj.IsLatest = isLatest
	obj.IsDeleteMarker = false
	return insertObjectVersion(ctx, tx, obj)
}

// PutVersion writes a new object version in a versioned or suspended bucket
// (or performs a regular replace if unversioned). Returns a backing file path
// only when an overwritten unversioned/"null" copy is no longer referenced.
func (r *VersionRepository) PutVersion(ctx context.Context, bucket *Bucket, obj *Object, ifMatch, ifNoneMatch string) (string, error) {
	defer r.cache.evictObject(obj.BucketName, obj.Key)

	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return "", err
	}
	defer tx.close()

	existing, err := loadObjectVersion(ctx, tx.Conn, obj.BucketName, obj.Key)
	if err != nil {
		return "", err
	}
	if err := checkWritePreconditions(existing, ifMatch, ifNoneMatch); err != nil {
		return "", err
	}

	if bucket.VersioningStatus == "" {
		obj.VersionID = "null"
		obj.IsLatest = true
		if err := upsertObject(ctx, tx, obj); err != nil {
			return "", err
		}
		if err := tx.commit(ctx); err != nil {
			return "", err
		}
		return existing.storagePath, nil
	}

	if err := snapshotLegacyObject(ctx, tx, obj.BucketName, obj.Key, false); err != nil {
		return "", err
	}

	var replacedPath string
	if bucket.VersioningStatus == VersioningSuspended {
		obj.VersionID = "null"
		var prevNullPath string
		err := tx.QueryRowContext(ctx, `SELECT storage_path FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = 'null'`, obj.BucketName, obj.Key).Scan(&prevNullPath)
		if err == nil && prevNullPath != "" && prevNullPath != obj.StoragePath {
			replacedPath = prevNullPath
		}
		// Delete old 'null' row so new row gets a fresh monotonic seq.
		if _, err := tx.ExecContext(ctx, `DELETE FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = 'null'`, obj.BucketName, obj.Key); err != nil {
			return "", err
		}
	} else {
		if obj.VersionID == "" || obj.VersionID == "null" {
			obj.VersionID = uuid.New().String()
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE object_versions SET is_latest = 0 WHERE bucket_name = ? AND key = ? AND is_latest = 1`, obj.BucketName, obj.Key); err != nil {
		return "", err
	}

	obj.IsLatest = true
	obj.IsDeleteMarker = false
	if err := insertObjectVersion(ctx, tx, obj); err != nil {
		return "", err
	}
	if err := upsertObject(ctx, tx, obj); err != nil {
		return "", err
	}
	if err := tx.commit(ctx); err != nil {
		return "", err
	}
	return replacedPath, nil
}

// GetVersion loads a specific versionId of an object (including delete markers).
func (r *VersionRepository) GetVersion(ctx context.Context, bucketName, key, versionID string) (*Object, error) {
	if versionID == "" {
		return r.GetLatestVersion(ctx, bucketName, key)
	}
	obj, err := scanObjectVersion(r.db.QueryRowContext(ctx,
		`SELECT `+objectVersionSelectColumns+` FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = ?`,
		bucketName, key, versionID,
	))
	if err == nil {
		return obj, nil
	}
	if !errors.Is(err, ErrObjectNotFound) || versionID != "null" {
		return nil, err
	}
	return scanObject(r.db.QueryRowContext(ctx,
		`SELECT `+objectSelectColumns+` FROM objects WHERE bucket_name = ? AND key = ? AND version_id = 'null'`,
		bucketName, key,
	))
}

// GetLatestVersion returns the latest version row (which may be a delete marker).
func (r *VersionRepository) GetLatestVersion(ctx context.Context, bucketName, key string) (*Object, error) {
	obj, err := scanObjectVersion(r.db.QueryRowContext(ctx,
		`SELECT `+objectVersionSelectColumns+` FROM object_versions WHERE bucket_name = ? AND key = ? AND is_latest = 1 ORDER BY seq DESC LIMIT 1`,
		bucketName, key,
	))
	if err == nil {
		return obj, nil
	}
	if !errors.Is(err, ErrObjectNotFound) {
		return nil, err
	}
	return scanObject(r.db.QueryRowContext(ctx,
		`SELECT `+objectSelectColumns+` FROM objects WHERE bucket_name = ? AND key = ?`,
		bucketName, key,
	))
}

// IsVersionLocked returns true when retention or legal hold prevents deleting obj.
func IsVersionLocked(obj *Object, bypassGovernance bool, now time.Time) bool {
	if obj == nil || obj.IsDeleteMarker {
		return false
	}
	if strings.EqualFold(obj.LegalHoldStatus, LegalHoldOn) {
		return true
	}
	if obj.RetentionMode != "" && obj.RetainUntilDate != "" {
		until, err := time.Parse(time.RFC3339Nano, obj.RetainUntilDate)
		if err == nil && now.UTC().Before(until.UTC()) {
			if strings.EqualFold(obj.RetentionMode, RetentionCompliance) {
				return true
			}
			if strings.EqualFold(obj.RetentionMode, RetentionGovernance) && !bypassGovernance {
				return true
			}
		}
	}
	return false
}

// DeleteObjectVersioned handles unversioned deletes, delete-marker creation, and
// permanent version deletes with Object Lock checks and next-version promotion.
func (r *VersionRepository) DeleteObjectVersioned(ctx context.Context, bucket *Bucket, key, versionID, ifMatch string, bypassGovernance bool, now time.Time) (VersionDeleteResult, error) {
	defer r.cache.evictObject(bucket.Name, key)

	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return VersionDeleteResult{}, err
	}
	defer tx.close()

	// Case 1: unversioned bucket without versionId (or explicit "null") -> plain delete.
	if bucket.VersioningStatus == "" && (versionID == "" || versionID == "null") {
		obj, err := scanObject(tx.QueryRowContext(ctx, `SELECT `+objectSelectColumns+` FROM objects WHERE bucket_name = ? AND key = ?`, bucket.Name, key))
		if errors.Is(err, ErrObjectNotFound) {
			if ifMatch != "" {
				return VersionDeleteResult{}, ErrObjectNotFound
			}
			return VersionDeleteResult{Existed: false, VersionID: versionID}, nil
		}
		if err != nil {
			return VersionDeleteResult{}, err
		}
		if ifMatch != "" {
			if err := checkWritePreconditions(objectVersion{exists: true, etag: obj.ETag, storagePath: obj.StoragePath}, ifMatch, ""); err != nil {
				return VersionDeleteResult{}, err
			}
		}
		if IsVersionLocked(obj, bypassGovernance, now) {
			return VersionDeleteResult{}, ErrObjectLocked
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM objects WHERE bucket_name = ? AND key = ?`, bucket.Name, key); err != nil {
			return VersionDeleteResult{}, err
		}
		if err := tx.commit(ctx); err != nil {
			return VersionDeleteResult{}, err
		}
		return VersionDeleteResult{
			Existed:             true,
			VersionID:           versionID,
			StoragePathToDelete: obj.StoragePath,
			DeletedObject:       obj,
		}, nil
	}

	// Case 2: versioned/suspended bucket without versionId -> insert delete marker.
	if versionID == "" {
		existing, err := loadObjectVersion(ctx, tx.Conn, bucket.Name, key)
		if err != nil {
			return VersionDeleteResult{}, err
		}
		if ifMatch != "" {
			if err := checkWritePreconditions(existing, ifMatch, ""); err != nil {
				return VersionDeleteResult{}, err
			}
		}
		if err := snapshotLegacyObject(ctx, tx, bucket.Name, key, false); err != nil {
			return VersionDeleteResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE object_versions SET is_latest = 0 WHERE bucket_name = ? AND key = ? AND is_latest = 1`, bucket.Name, key); err != nil {
			return VersionDeleteResult{}, err
		}

		dmVersionID := "null"
		if bucket.VersioningStatus == VersioningEnabled {
			dmVersionID = uuid.New().String()
		} else {
			if _, err := tx.ExecContext(ctx, `DELETE FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = 'null'`, bucket.Name, key); err != nil {
				return VersionDeleteResult{}, err
			}
		}
		dm := &Object{
			ID:             uuid.New().String(),
			BucketName:     bucket.Name,
			Key:            key,
			VersionID:      dmVersionID,
			IsLatest:       true,
			IsDeleteMarker: true,
			CreatedAt:      now.UTC(),
			UpdatedAt:      now.UTC(),
		}
		if err := insertObjectVersion(ctx, tx, dm); err != nil {
			return VersionDeleteResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM objects WHERE bucket_name = ? AND key = ?`, bucket.Name, key); err != nil {
			return VersionDeleteResult{}, err
		}
		if err := tx.commit(ctx); err != nil {
			return VersionDeleteResult{}, err
		}
		return VersionDeleteResult{
			Existed:        true,
			VersionID:      dmVersionID,
			IsDeleteMarker: true,
			DeletedObject:  dm,
		}, nil
	}

	// Case 3: permanent delete of a specific versionId.
	if err := snapshotLegacyObject(ctx, tx, bucket.Name, key, true); err != nil {
		return VersionDeleteResult{}, err
	}
	target, err := scanObjectVersion(tx.QueryRowContext(ctx,
		`SELECT `+objectVersionSelectColumns+` FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = ?`,
		bucket.Name, key, versionID,
	))
	if errors.Is(err, ErrObjectNotFound) {
		if ifMatch != "" {
			return VersionDeleteResult{}, ErrObjectNotFound
		}
		return VersionDeleteResult{Existed: false, VersionID: versionID}, nil
	}
	if err != nil {
		return VersionDeleteResult{}, err
	}
	if ifMatch != "" {
		if err := checkWritePreconditions(objectVersion{exists: true, etag: target.ETag, storagePath: target.StoragePath}, ifMatch, ""); err != nil {
			return VersionDeleteResult{}, err
		}
	}
	if IsVersionLocked(target, bypassGovernance, now) {
		return VersionDeleteResult{}, ErrObjectLocked
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = ?`, bucket.Name, key, versionID); err != nil {
		return VersionDeleteResult{}, err
	}

	if target.IsLatest {
		// Promote the newest remaining version, if any.
		next, err := scanObjectVersion(tx.QueryRowContext(ctx,
			`SELECT `+objectVersionSelectColumns+` FROM object_versions WHERE bucket_name = ? AND key = ? ORDER BY seq DESC LIMIT 1`,
			bucket.Name, key,
		))
		if errors.Is(err, ErrObjectNotFound) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM objects WHERE bucket_name = ? AND key = ?`, bucket.Name, key); err != nil {
				return VersionDeleteResult{}, err
			}
		} else if err != nil {
			return VersionDeleteResult{}, err
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE object_versions SET is_latest = 1 WHERE bucket_name = ? AND key = ? AND version_id = ?`, bucket.Name, key, next.VersionID); err != nil {
				return VersionDeleteResult{}, err
			}
			if next.IsDeleteMarker {
				if _, err := tx.ExecContext(ctx, `DELETE FROM objects WHERE bucket_name = ? AND key = ?`, bucket.Name, key); err != nil {
					return VersionDeleteResult{}, err
				}
			} else {
				next.IsLatest = true
				if err := upsertObject(ctx, tx, next); err != nil {
					return VersionDeleteResult{}, err
				}
			}
		}
	}

	if err := tx.commit(ctx); err != nil {
		return VersionDeleteResult{}, err
	}
	deletePath := ""
	if !target.IsDeleteMarker {
		deletePath = target.StoragePath
	}
	return VersionDeleteResult{
		Existed:             true,
		VersionID:           target.VersionID,
		IsDeleteMarker:      target.IsDeleteMarker,
		StoragePathToDelete: deletePath,
		DeletedObject:       target,
	}, nil
}

// ListVersions returns object versions and delete markers ordered by key ASC,
// newest version first, with full prefix, delimiter, and marker pagination.
func (r *VersionRepository) ListVersions(ctx context.Context, bucketName, prefix, delimiter, keyMarker, versionIDMarker string, maxKeys int) (entries []Object, commonPrefixes []string, isTruncated bool, nextKeyMarker, nextVersionIDMarker string, err error) {
	if maxKeys <= 0 {
		return nil, nil, false, "", "", nil
	}

	// Collect rows from object_versions plus any legacy unversioned rows in
	// objects that have not yet been copied into object_versions.
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+objectVersionSelectColumns+` FROM object_versions
		 WHERE bucket_name = ? AND (? = '' OR substr(key, 1, length(?)) = ?)
		 ORDER BY key ASC, seq DESC`,
		bucketName, prefix, prefix, prefix,
	)
	if err != nil {
		return nil, nil, false, "", "", err
	}
	defer rows.Close()

	var all []Object
	seen := make(map[string]bool)
	for rows.Next() {
		obj, scanErr := scanObjectVersion(rows)
		if scanErr != nil {
			return nil, nil, false, "", "", scanErr
		}
		all = append(all, *obj)
		seen[obj.Key+"\x00"+obj.VersionID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, "", "", err
	}

	// Merge legacy rows from objects table not present in object_versions.
	objRows, err := r.db.QueryContext(ctx,
		`SELECT `+objectSelectColumns+` FROM objects
		 WHERE bucket_name = ? AND (? = '' OR substr(key, 1, length(?)) = ?)
		 ORDER BY key ASC`,
		bucketName, prefix, prefix, prefix,
	)
	if err != nil {
		return nil, nil, false, "", "", err
	}
	defer objRows.Close()

	merged := false
	for objRows.Next() {
		obj, scanErr := scanObject(objRows)
		if scanErr != nil {
			return nil, nil, false, "", "", scanErr
		}
		if seen[obj.Key+"\x00"+obj.EffectiveVersionID()] {
			continue
		}
		all = append(all, *obj)
		merged = true
	}
	if err := objRows.Err(); err != nil {
		return nil, nil, false, "", "", err
	}
	if merged {
		slices.SortStableFunc(all, func(a, b Object) int {
			if c := strings.Compare(a.Key, b.Key); c != 0 {
				return c
			}
			if a.IsLatest != b.IsLatest {
				if a.IsLatest {
					return -1
				}
				return 1
			}
			return b.UpdatedAt.Compare(a.UpdatedAt)
		})
	}

	// Apply key-marker + version-id-marker cursor filter.
	startIdx := 0
	if keyMarker != "" {
		foundExact := false
		for i, item := range all {
			if item.Key < keyMarker {
				startIdx = i + 1
				continue
			}
			if item.Key == keyMarker {
				if versionIDMarker == "" {
					startIdx = i + 1
					continue
				}
				if !foundExact {
					startIdx = i + 1
					if item.EffectiveVersionID() == versionIDMarker {
						foundExact = true
					}
					continue
				}
			}
			break
		}
	}

	seenPrefixes := make(map[string]bool)
	count := 0
	for i := startIdx; i < len(all); i++ {
		item := all[i]
		if delimiter != "" {
			remainder := strings.TrimPrefix(item.Key, prefix)
			if idx := strings.Index(remainder, delimiter); idx >= 0 {
				cp := prefix + remainder[:idx+len(delimiter)]
				if keyMarker != "" && cp <= keyMarker {
					continue
				}
				if seenPrefixes[cp] {
					continue
				}
				if count >= maxKeys {
					isTruncated = true
					break
				}
				seenPrefixes[cp] = true
				commonPrefixes = append(commonPrefixes, cp)
				nextKeyMarker = cp
				nextVersionIDMarker = ""
				count++
				continue
			}
		}
		if count >= maxKeys {
			isTruncated = true
			break
		}
		entries = append(entries, item)
		nextKeyMarker = item.Key
		nextVersionIDMarker = item.EffectiveVersionID()
		count++
	}
	if !isTruncated {
		nextKeyMarker = ""
		nextVersionIDMarker = ""
	}
	return entries, commonPrefixes, isTruncated, nextKeyMarker, nextVersionIDMarker, nil
}

// ListVersionsForKey returns all version rows for one key, newest first.
func (r *VersionRepository) ListVersionsForKey(ctx context.Context, bucketName, key string) ([]Object, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+objectVersionSelectColumns+` FROM object_versions WHERE bucket_name = ? AND key = ? ORDER BY seq DESC`,
		bucketName, key,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		o, err := scanObjectVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// ListDistinctKeys returns distinct keys that have version rows in bucketName.
func (r *VersionRepository) ListDistinctKeys(ctx context.Context, bucketName, prefix string) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT DISTINCT key FROM object_versions WHERE bucket_name = ? AND (? = '' OR substr(key, 1, length(?)) = ?) ORDER BY key ASC`,
		bucketName, prefix, prefix, prefix,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// HasAnyVersionInBucket reports whether any object or version row exists in bucketName.
func (r *VersionRepository) HasAnyVersionInBucket(ctx context.Context, bucketName string) (bool, error) {
	var exists bool
	if err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM objects WHERE bucket_name = ?) OR EXISTS(SELECT 1 FROM object_versions WHERE bucket_name = ?)`,
		bucketName, bucketName,
	).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

// ListAllStoragePaths returns every non-empty storage_path referenced by either
// objects or object_versions in bucketName so startup reconcile preserves versions.
func (r *VersionRepository) ListAllStoragePaths(ctx context.Context, bucketName string) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT storage_path FROM objects WHERE bucket_name = ? AND storage_path <> ''
		 UNION
		 SELECT storage_path FROM object_versions WHERE bucket_name = ? AND storage_path <> ''`,
		bucketName, bucketName,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

// UpdateObjectTags sets or clears tags on the targeted version (or latest live object).
func (r *VersionRepository) UpdateObjectTags(ctx context.Context, bucketName, key, versionID string, tags map[string]string) (string, error) {
	defer r.cache.evictObject(bucketName, key)

	var tagsStr *string
	if len(tags) > 0 {
		s, err := marshalStringMap(tags)
		if err != nil {
			return "", err
		}
		tagsStr = &s
	}

	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return "", err
	}
	defer tx.close()

	target, err := loadTargetForUpdate(ctx, tx, bucketName, key, versionID)
	if err != nil {
		return "", err
	}
	if target.IsDeleteMarker {
		return "", ErrObjectNotFound
	}
	effectiveVID := target.EffectiveVersionID()
	if _, err := tx.ExecContext(ctx, `UPDATE object_versions SET tags_json = ? WHERE bucket_name = ? AND key = ? AND version_id = ?`, tagsStr, bucketName, key, effectiveVID); err != nil {
		return "", err
	}
	if target.IsLatest {
		if _, err := tx.ExecContext(ctx, `UPDATE objects SET tags_json = ? WHERE bucket_name = ? AND key = ?`, tagsStr, bucketName, key); err != nil {
			return "", err
		}
	}
	if err := tx.commit(ctx); err != nil {
		return "", err
	}
	return effectiveVID, nil
}

// UpdateObjectRetention updates retention mode and retain-until timestamp on an object version.
func (r *VersionRepository) UpdateObjectRetention(ctx context.Context, bucketName, key, versionID, mode, retainUntil string) (string, error) {
	defer r.cache.evictObject(bucketName, key)

	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return "", err
	}
	defer tx.close()

	target, err := loadTargetForUpdate(ctx, tx, bucketName, key, versionID)
	if err != nil {
		return "", err
	}
	if target.IsDeleteMarker {
		return "", ErrObjectNotFound
	}
	effectiveVID := target.EffectiveVersionID()
	if _, err := tx.ExecContext(ctx, `UPDATE object_versions SET retention_mode = ?, retain_until_date = ? WHERE bucket_name = ? AND key = ? AND version_id = ?`, mode, retainUntil, bucketName, key, effectiveVID); err != nil {
		return "", err
	}
	if target.IsLatest {
		if _, err := tx.ExecContext(ctx, `UPDATE objects SET retention_mode = ?, retain_until_date = ? WHERE bucket_name = ? AND key = ?`, mode, retainUntil, bucketName, key); err != nil {
			return "", err
		}
	}
	if err := tx.commit(ctx); err != nil {
		return "", err
	}
	return effectiveVID, nil
}

// UpdateObjectLegalHold updates the legal hold status (ON/OFF) on an object version.
func (r *VersionRepository) UpdateObjectLegalHold(ctx context.Context, bucketName, key, versionID, status string) (string, error) {
	defer r.cache.evictObject(bucketName, key)

	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return "", err
	}
	defer tx.close()

	target, err := loadTargetForUpdate(ctx, tx, bucketName, key, versionID)
	if err != nil {
		return "", err
	}
	if target.IsDeleteMarker {
		return "", ErrObjectNotFound
	}
	effectiveVID := target.EffectiveVersionID()
	if _, err := tx.ExecContext(ctx, `UPDATE object_versions SET legal_hold_status = ? WHERE bucket_name = ? AND key = ? AND version_id = ?`, status, bucketName, key, effectiveVID); err != nil {
		return "", err
	}
	if target.IsLatest {
		if _, err := tx.ExecContext(ctx, `UPDATE objects SET legal_hold_status = ? WHERE bucket_name = ? AND key = ?`, status, bucketName, key); err != nil {
			return "", err
		}
	}
	if err := tx.commit(ctx); err != nil {
		return "", err
	}
	return effectiveVID, nil
}

// UpdateObjectACL persists an ACL JSON document on an object version and latest row.
func (r *VersionRepository) UpdateObjectACL(ctx context.Context, bucketName, key, versionID, aclJSON string) (string, error) {
	defer r.cache.evictObject(bucketName, key)

	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return "", err
	}
	defer tx.close()

	target, err := loadTargetForUpdate(ctx, tx, bucketName, key, versionID)
	if err != nil {
		return "", err
	}
	if target.IsDeleteMarker {
		return "", ErrObjectNotFound
	}
	effectiveVID := target.EffectiveVersionID()
	if _, err := tx.ExecContext(ctx, `UPDATE object_versions SET acl_json = ? WHERE bucket_name = ? AND key = ? AND version_id = ?`, aclJSON, bucketName, key, effectiveVID); err != nil {
		return "", err
	}
	if target.IsLatest {
		if _, err := tx.ExecContext(ctx, `UPDATE objects SET acl_json = ? WHERE bucket_name = ? AND key = ?`, aclJSON, bucketName, key); err != nil {
			return "", err
		}
	}
	if err := tx.commit(ctx); err != nil {
		return "", err
	}
	return effectiveVID, nil
}

// UpdateReplicationStatus records the replication status (PENDING, COMPLETED,
// FAILED, REPLICA) on a specific object version and the live objects row if latest.
func (r *VersionRepository) UpdateReplicationStatus(ctx context.Context, bucketName, key, versionID, status string) error {
	defer r.cache.evictObject(bucketName, key)

	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return err
	}
	defer tx.close()

	target, err := loadTargetForUpdate(ctx, tx, bucketName, key, versionID)
	if err != nil {
		return err
	}
	effectiveVID := target.EffectiveVersionID()
	if _, err := tx.ExecContext(ctx, `UPDATE object_versions SET replication_status = ? WHERE bucket_name = ? AND key = ? AND version_id = ?`, status, bucketName, key, effectiveVID); err != nil {
		return err
	}
	if target.IsLatest && !target.IsDeleteMarker {
		if _, err := tx.ExecContext(ctx, `UPDATE objects SET replication_status = ? WHERE bucket_name = ? AND key = ?`, status, bucketName, key); err != nil {
			return err
		}
	}
	return tx.commit(ctx)
}

func loadTargetForUpdate(ctx context.Context, tx *immediateTransaction, bucketName, key, versionID string) (*Object, error) {
	if versionID != "" {
		obj, err := scanObjectVersion(tx.QueryRowContext(ctx,
			`SELECT `+objectVersionSelectColumns+` FROM object_versions WHERE bucket_name = ? AND key = ? AND version_id = ?`,
			bucketName, key, versionID,
		))
		if err == nil {
			return obj, nil
		}
		if !errors.Is(err, ErrObjectNotFound) || versionID != "null" {
			return nil, err
		}
		return scanObject(tx.QueryRowContext(ctx,
			`SELECT `+objectSelectColumns+` FROM objects WHERE bucket_name = ? AND key = ? AND version_id = 'null'`,
			bucketName, key,
		))
	}
	obj, err := scanObjectVersion(tx.QueryRowContext(ctx,
		`SELECT `+objectVersionSelectColumns+` FROM object_versions WHERE bucket_name = ? AND key = ? AND is_latest = 1 ORDER BY seq DESC LIMIT 1`,
		bucketName, key,
	))
	if err == nil {
		return obj, nil
	}
	if !errors.Is(err, ErrObjectNotFound) {
		return nil, err
	}
	return scanObject(tx.QueryRowContext(ctx,
		`SELECT `+objectSelectColumns+` FROM objects WHERE bucket_name = ? AND key = ?`,
		bucketName, key,
	))
}
