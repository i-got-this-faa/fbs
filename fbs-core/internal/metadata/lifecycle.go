package metadata

import (
	"context"
	"database/sql"
	"errors"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/lifecycle"
)

type LifecycleRepository struct {
	db    *sql.DB
	cache *MetadataCache
}

func NewLifecycleRepository(db *sql.DB, cache *MetadataCache) *LifecycleRepository {
	return &LifecycleRepository{db, cache}
}
func (s *LifecycleRepository) Put(ctx context.Context, b *Bucket, raw []byte) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO lifecycle_rules(bucket_name,document)
 SELECT name,? FROM buckets WHERE name=? AND owner_id=? AND created_at=?
 ON CONFLICT(bucket_name) DO UPDATE SET document=excluded.document`, raw, b.Name, b.OwnerID, b.CreatedAt.UTC())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrBucketNotFound
	}
	return err
}
func (s *LifecycleRepository) Get(ctx context.Context, b *Bucket) ([]byte, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT document FROM lifecycle_rules JOIN buckets ON bucket_name=name WHERE name=? AND owner_id=? AND created_at=?", b.Name, b.OwnerID, b.CreatedAt.UTC()).Scan(&raw)
	return raw, err
}
func (s *LifecycleRepository) Delete(ctx context.Context, b *Bucket) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM lifecycle_rules WHERE bucket_name=? AND EXISTS(SELECT 1 FROM buckets WHERE name=? AND owner_id=? AND created_at=?)", b.Name, b.Name, b.OwnerID, b.CreatedAt.UTC())
	return err
}
func (s *LifecycleRepository) Next(ctx context.Context, after string) (string, []byte, error) {
	var b string
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT bucket_name,document FROM lifecycle_rules WHERE bucket_name>? ORDER BY bucket_name LIMIT 1", after).Scan(&b, &raw)
	return b, raw, err
}

type lifecycleSwap struct {
	s        *LifecycleRepository
	document []byte
}

func (s *LifecycleRepository) Publisher(raw []byte) lifecycle.Publisher { return lifecycleSwap{s, raw} }
func (p lifecycleSwap) Swap(ctx context.Context, src lifecycle.Source, class, location string) (bool, error) {
	defer p.s.cache.evictObject(src.Bucket, src.Key)
	tx, err := p.s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE objects SET storage_path=?,storage_class=? WHERE bucket_name=? AND key=? AND id=? AND storage_path=? AND storage_class='STANDARD'
 AND EXISTS(SELECT 1 FROM lifecycle_rules WHERE bucket_name=? AND document=?)`, location, class, src.Bucket, src.Key, src.Generation, src.Location, src.Bucket, p.document)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	_, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO lifecycle_garbage(storage_path) VALUES(?)", src.Location)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// Reclaim uses immutable, unique object paths. Query reference state before
// unlinking, never unlink a reused path, and retain a failed intent for retry.
func (s *LifecycleRepository) Reclaim(ctx context.Context, remove func(context.Context, string) error) error {
	var after string
	var firstErr error
	for {
		var p string
		err := s.db.QueryRowContext(ctx, `SELECT storage_path FROM lifecycle_garbage WHERE storage_path>? ORDER BY storage_path LIMIT 1`, after).Scan(&p)
		if errors.Is(err, sql.ErrNoRows) {
			return firstErr
		}
		if err != nil {
			return err
		}
		after = p
		// Discard a live path in one statement: a concurrent DELETE must
		// either precede this check or leave a new queue entry after it.
		result, err := s.db.ExecContext(ctx, `DELETE FROM lifecycle_garbage
			WHERE storage_path=? AND EXISTS(SELECT 1 FROM objects WHERE storage_path=?)`, p, p)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 0 {
			continue
		}
		if err = remove(ctx, p); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if _, err = s.db.ExecContext(ctx, "DELETE FROM lifecycle_garbage WHERE storage_path=?", p); err != nil {
			return err
		}
	}
}

func (s *LifecycleRepository) QueueGarbage(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR IGNORE INTO lifecycle_garbage(storage_path) VALUES(?)", path)
	return err
}
