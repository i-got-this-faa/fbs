package metadata

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const DrivePathPrefix = "gdrive:"

type DriveUploadState string

const (
	DriveUploadPending   DriveUploadState = "pending"
	DriveUploadCompleted DriveUploadState = "completed"
	DriveUploadAborted   DriveUploadState = "aborted"
)

var ErrDriveUploadNotFound = errors.New("direct upload reservation not found")
var ErrDriveUploadClosed = errors.New("direct upload reservation is closed")

type DriveUpload struct {
	ID, Bucket, Key, UserID string
	BucketSince             time.Time
	ExpectedPath            string
	Size                    int64
	ContentType             string
	ExpiresAt               time.Time
	State                   DriveUploadState
}

type DriveUploads struct {
	db    *sql.DB
	cache *MetadataCache
}

func NewDriveUploads(db *sql.DB, cache *MetadataCache) *DriveUploads {
	return &DriveUploads{db: db, cache: cache}
}

func (r *DriveUploads) Reserve(ctx context.Context, upload DriveUpload) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO drive_uploads (id, bucket_name, bucket_since, object_key, user_id, expected_path, size, content_type, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, upload.ID, upload.Bucket, upload.BucketSince.UTC(), upload.Key,
		upload.UserID, upload.ExpectedPath, upload.Size, upload.ContentType, upload.ExpiresAt.UTC())
	return err
}

func (r *DriveUploads) Get(ctx context.Context, id, userID string) (DriveUpload, error) {
	var upload DriveUpload
	err := r.db.QueryRowContext(ctx, `
		SELECT id, bucket_name, bucket_since, object_key, user_id, expected_path, size, content_type, expires_at, state
		FROM drive_uploads WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&upload.ID, &upload.Bucket, &upload.BucketSince, &upload.Key, &upload.UserID, &upload.ExpectedPath, &upload.Size,
			&upload.ContentType, &upload.ExpiresAt, &upload.State)
	if errors.Is(err, sql.ErrNoRows) {
		return DriveUpload{}, ErrDriveUploadNotFound
	}
	return upload, err
}

// Complete publishes the verified backing file and consumes the reservation in one transaction.
func (r *DriveUploads) Complete(ctx context.Context, upload DriveUpload, object *Object, now time.Time) (bool, error) {
	tx, err := beginImmediate(ctx, r.db)
	if err != nil {
		return false, err
	}
	defer tx.close()
	var state DriveUploadState
	if err := tx.QueryRowContext(ctx, "SELECT state FROM drive_uploads WHERE id = ?", upload.ID).Scan(&state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrDriveUploadNotFound
		}
		return false, err
	}
	if state == DriveUploadCompleted {
		return false, nil
	}
	if state != DriveUploadPending || !now.Before(upload.ExpiresAt) {
		return false, ErrDriveUploadClosed
	}
	var created time.Time
	err = tx.QueryRowContext(ctx, "SELECT created_at FROM buckets WHERE name = ?", upload.Bucket).Scan(&created)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !created.Equal(upload.BucketSince)) {
		return false, ErrDriveUploadClosed
	}
	if err != nil {
		return false, err
	}
	existing, err := loadObjectVersion(ctx, tx.Conn, upload.Bucket, upload.Key)
	if err != nil {
		return false, err
	}
	if existing.storagePath != upload.ExpectedPath {
		return false, ErrPreconditionFailed
	}
	if err := upsertObject(ctx, tx, object); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE drive_uploads SET state = 'completed' WHERE id = ?", upload.ID); err != nil {
		return false, err
	}
	if r.cache != nil {
		defer r.cache.evictObject(upload.Bucket, upload.Key)
	}
	if err := tx.commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (r *DriveUploads) Abort(ctx context.Context, upload DriveUpload) error {
	_, err := r.db.ExecContext(ctx, "UPDATE drive_uploads SET state = 'aborted' WHERE id = ? AND state = 'pending'", upload.ID)
	return err
}

// ClaimCollectable closes expired reservations before their files can be deleted.
// Completed rows stay completed, so they cannot be published a second time.
func (r *DriveUploads) ClaimCollectable(ctx context.Context, now time.Time, limit int) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		UPDATE drive_uploads
		SET state = CASE WHEN state = 'pending' THEN 'aborted' ELSE state END
		WHERE id IN (
		SELECT u.id FROM drive_uploads u
		WHERE (u.state != 'completed' AND u.expires_at <= ?)
		   OR (u.state = 'completed' AND NOT EXISTS (
			SELECT 1 FROM objects o WHERE o.bucket_name = u.bucket_name AND o.key = u.object_key
				AND o.storage_path = ? || u.id
		   ))
		ORDER BY u.expires_at, u.id LIMIT ?) RETURNING id`, now.UTC(), DrivePathPrefix, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *DriveUploads) Forget(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM drive_uploads WHERE id = ?", id)
	return err
}
