package metadata

import "context"

// Replace checks the current destination and stores the replacement in one write
// transaction. The returned path belongs to the version actually replaced.
func (r *sqliteObjectRepository) Replace(ctx context.Context, object *Object, ifMatch, ifNoneMatch string) (string, error) {
	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return "", err
	}
	defer tx.close()
	existing, err := loadObjectVersion(ctx, tx.Conn, object.BucketName, object.Key)
	if err != nil {
		return "", err
	}
	if err := checkWritePreconditions(existing, ifMatch, ifNoneMatch); err != nil {
		return "", err
	}
	if err := upsertObject(ctx, tx, object); err != nil {
		return "", err
	}
	if err := tx.commit(ctx); err != nil {
		return "", err
	}
	return existing.storagePath, nil
}

func (r *cachedObjectRepository) Replace(ctx context.Context, object *Object, ifMatch, ifNoneMatch string) (string, error) {
	defer r.cache.evictObject(object.BucketName, object.Key)
	return r.delegate.Replace(ctx, object, ifMatch, ifNoneMatch)
}

// DeleteConditional checks If-Match and deletes the object in one SQLite write
// transaction. It returns ErrObjectNotFound if the object is absent and
// ErrPreconditionFailed if ifMatch does not match the current ETag.
func (r *sqliteObjectRepository) DeleteConditional(ctx context.Context, bucketName, key, ifMatch string) (*Object, error) {
	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return nil, err
	}
	defer tx.close()

	const selectQ = `
		SELECT id, bucket_name, key, size, etag, content_type, storage_path, created_at, updated_at,
			is_multipart, parts_count, checksum_crc32, checksum_crc32c, checksum_crc64nvme, checksum_sha1, checksum_sha256, user_metadata, storage_class
		FROM objects
		WHERE bucket_name = ? AND key = ?`
	obj, err := scanObject(tx.QueryRowContext(ctx, selectQ, bucketName, key))
	if err != nil {
		return nil, err
	}
	if ifMatch != "" {
		existing := objectVersion{exists: true, etag: obj.ETag, storagePath: obj.StoragePath}
		if err := checkWritePreconditions(existing, ifMatch, ""); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM objects WHERE bucket_name = ? AND key = ?`, bucketName, key); err != nil {
		return nil, err
	}
	if err := tx.commit(ctx); err != nil {
		return nil, err
	}
	return obj, nil
}

func (r *cachedObjectRepository) DeleteConditional(ctx context.Context, bucketName, key, ifMatch string) (*Object, error) {
	defer r.cache.evictObject(bucketName, key)
	return r.delegate.DeleteConditional(ctx, bucketName, key, ifMatch)
}
