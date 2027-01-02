package s3

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/archive"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/lifecycle"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

type transitionDisk struct {
	disk        storage.DiskEngine
	bucket, key string
}

func (d transitionDisk) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	return d.disk.Read(ctx, path)
}
func (d transitionDisk) Stage(ctx context.Context, class string, r io.Reader) (string, error) {
	path, _, err := storage.WriteForClass(ctx, d.disk, class, d.bucket, d.key, r)
	return path, err
}

func (h *ObjectHandlers) RunLifecycle(ctx context.Context, disk storage.DiskEngine, log *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if h.ArchiveCache != nil {
			if err := h.ArchiveCache.SweepExpired(); err != nil {
				log.Error("expire restored copies", "error", err)
			}
		}
		if err := h.transitionPass(ctx, disk, time.Now()); err != nil && ctx.Err() == nil {
			log.Error("lifecycle pass", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *ObjectHandlers) transitionPass(ctx context.Context, disk storage.DiskEngine, now time.Time) error {
	var after string
	var firstErr error
	recordErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	for {
		bucketName, raw, err := h.Lifecycle.Next(ctx, after)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return err
		}
		after = bucketName
		cfg, err := lifecycle.ParseConfiguration(raw)
		if err != nil {
			return err
		}
		bucket, err := h.Buckets.GetByName(ctx, bucketName)
		if err != nil {
			if errors.Is(err, metadata.ErrBucketNotFound) {
				continue
			}
			return err
		}

		publisher := h.Lifecycle.Publisher(raw)
		for _, rule := range cfg.Rules {
			if rule.Status != "Enabled" {
				continue
			}

			// 1. Abort stale incomplete multipart uploads.
			if rule.AbortIncompleteMultipartDays > 0 && h.MultipartUploads != nil {
				recordErr(h.abortStaleMultipartUploads(ctx, disk, bucketName, rule, now))
			}

			// 2. Current-object expiration and transitions.
			if rule.Expiration != nil && (rule.Expiration.Days > 0 || rule.Expiration.Date != nil) || len(rule.Transitions) > 0 {
				recordErr(h.applyCurrentObjectLifecycle(ctx, disk, bucket, rule, publisher, now))
			}

			// 3. Versioned noncurrent expiration & expired delete marker cleanup.
			if h.Versions != nil && (rule.NoncurrentVersionExpiration != nil || (rule.Expiration != nil && rule.Expiration.ExpiredObjectDeleteMarker)) {
				recordErr(h.applyVersionedLifecycle(ctx, disk, bucket, rule, now))
			}
		}
	}
	return errors.Join(firstErr, h.Lifecycle.Reclaim(ctx, disk.Delete))
}

func (h *ObjectHandlers) abortStaleMultipartUploads(ctx context.Context, disk storage.DiskEngine, bucketName string, rule lifecycle.Rule, now time.Time) error {
	var firstErr error
	var keyMarker, uploadMarker string
	for {
		uploads, truncated, nextKey, nextUpload, err := h.MultipartUploads.ListByBucket(ctx, bucketName, rule.Filter.Prefix, keyMarker, uploadMarker, 128)
		if err != nil {
			return err
		}
		for _, u := range uploads {
			if !lifecycle.DueAfterDays(u.CreatedAt, rule.AbortIncompleteMultipartDays, now) {
				continue
			}
			if err := h.MultipartUploads.Delete(ctx, u.ID); err != nil && !errors.Is(err, metadata.ErrMultipartUploadNotFound) {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			store := disk
			if u.StorageTarget != "" {
				if resolved, err := storage.ForTarget(disk, u.StorageTarget); err == nil {
					store = resolved
				}
			}
			if err := store.DeleteUploadParts(ctx, u.ID); err != nil {
				h.logError("lifecycle abort multipart upload parts", err, bucketName, u.Key, u.ID)
			}
		}
		if !truncated || len(uploads) == 0 {
			break
		}
		keyMarker, uploadMarker = nextKey, nextUpload
	}
	return firstErr
}

func (h *ObjectHandlers) applyCurrentObjectLifecycle(ctx context.Context, disk storage.DiskEngine, bucket *metadata.Bucket, rule lifecycle.Rule, publisher lifecycle.Publisher, now time.Time) error {
	var firstErr error
	var cursor string
	for {
		objects, more, err := h.Objects.List(ctx, bucket.Name, rule.Filter.Prefix, cursor, 128)
		if err != nil {
			return err
		}
		for _, o := range objects {
			cursor = o.Key
			if !rule.MatchesFilter(o.Key, o.Size, o.Tags) {
				continue
			}
			if rule.Expiration != nil && expirationDue(rule.Expiration, o.UpdatedAt, now) {
				if err := h.expireCurrentObject(ctx, disk, bucket, o, now); err != nil && !errors.Is(err, metadata.ErrObjectLocked) {
					h.logError("expire object", err, bucket.Name, o.Key, o.StoragePath)
					if firstErr == nil {
						firstErr = err
					}
				}
				continue
			}
			if strings.HasPrefix(o.StoragePath, metadata.DrivePathPrefix) {
				continue
			}
			for _, tr := range rule.Transitions {
				if !transitionDue(tr, o, now) || !h.transitionAvailable(tr.StorageClass) {
					continue
				}
				source := lifecycle.Source{Bucket: bucket.Name, Key: o.Key, Generation: o.ID, Location: o.StoragePath, Size: o.Size}
				if tr.StorageClass == lifecycle.ArchiveClass {
					err = h.archiveTransition(ctx, disk, source, publisher)
				} else {
					_, err = lifecycle.Move(ctx, source, lifecycle.OnlineClass, transitionDisk{disk, bucket.Name, o.Key}, publisher)
				}
				if err != nil {
					h.logError("transition object", err, bucket.Name, o.Key, o.StoragePath)
					if firstErr == nil {
						firstErr = err
					}
				}
				break
			}
		}
		if !more || len(objects) == 0 {
			break
		}
	}
	return firstErr
}

func expirationDue(exp *lifecycle.Expiration, modified, now time.Time) bool {
	if exp.Days > 0 {
		return lifecycle.DueAfterDays(modified, exp.Days, now)
	}
	if exp.Date != nil {
		return !now.UTC().Before(exp.Date.UTC())
	}
	return false
}

func transitionDue(tr lifecycle.Transition, o metadata.Object, now time.Time) bool {
	class := o.EffectiveStorageClass()
	if tr.StorageClass == lifecycle.OnlineClass {
		if class != metadata.StorageClassStandard || o.Size < 128*1024 {
			return false
		}
	} else if tr.StorageClass == lifecycle.ArchiveClass {
		if class != metadata.StorageClassStandard && class != metadata.StorageClassStandardIA {
			return false
		}
	}
	if tr.Date != nil {
		return !now.UTC().Before(tr.Date.UTC())
	}
	return lifecycle.DueAfterDays(o.UpdatedAt, tr.Days, now)
}

func (h *ObjectHandlers) expireCurrentObject(ctx context.Context, disk storage.DiskEngine, bucket *metadata.Bucket, o metadata.Object, now time.Time) error {
	if h.Versions != nil {
		res, err := h.Versions.DeleteObjectVersioned(ctx, bucket, o.Key, "", "", false, now)
		if err != nil {
			return err
		}
		if res.StoragePathToDelete != "" {
			if delErr := disk.Delete(ctx, res.StoragePathToDelete); delErr != nil {
				h.logError("delete expired object backing file", delErr, bucket.Name, o.Key, res.StoragePathToDelete)
			}
		}
		return nil
	}
	deleted, err := h.Objects.DeleteConditional(ctx, bucket.Name, o.Key, "")
	if err != nil {
		if errors.Is(err, metadata.ErrObjectNotFound) {
			return nil
		}
		return err
	}
	if deleted.StoragePath != "" {
		if delErr := disk.Delete(ctx, deleted.StoragePath); delErr != nil {
			h.logError("delete expired object backing file", delErr, bucket.Name, o.Key, deleted.StoragePath)
		}
	}
	return nil
}

func (h *ObjectHandlers) applyVersionedLifecycle(ctx context.Context, disk storage.DiskEngine, bucket *metadata.Bucket, rule lifecycle.Rule, now time.Time) error {
	keys, err := h.Versions.ListDistinctKeys(ctx, bucket.Name, rule.Filter.Prefix)
	if err != nil {
		return err
	}
	var firstErr error
	for _, key := range keys {
		versions, err := h.Versions.ListVersionsForKey(ctx, bucket.Name, key)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if len(versions) == 0 {
			continue
		}
		if rule.Expiration != nil && rule.Expiration.ExpiredObjectDeleteMarker && len(versions) == 1 && versions[0].IsDeleteMarker {
			if _, err := h.Versions.DeleteObjectVersioned(ctx, bucket, key, versions[0].EffectiveVersionID(), "", false, now); err != nil && !errors.Is(err, metadata.ErrObjectLocked) {
				if firstErr == nil {
					firstErr = err
				}
			}
			continue
		}
		if rule.NoncurrentVersionExpiration == nil {
			continue
		}
		nc := rule.NoncurrentVersionExpiration
		for i := 1; i < len(versions); i++ {
			v := versions[i]
			if nc.NewerNoncurrentVersions > 0 && i <= nc.NewerNoncurrentVersions {
				continue
			}
			if !v.IsDeleteMarker && !rule.MatchesFilter(v.Key, v.Size, v.Tags) {
				continue
			}
			becameNoncurrentAt := versions[i-1].UpdatedAt
			if !lifecycle.DueAfterDays(becameNoncurrentAt, nc.NoncurrentDays, now) {
				continue
			}
			res, err := h.Versions.DeleteObjectVersioned(ctx, bucket, key, v.EffectiveVersionID(), "", false, now)
			if errors.Is(err, metadata.ErrObjectLocked) {
				continue
			}
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if res.StoragePathToDelete != "" {
				if delErr := disk.Delete(ctx, res.StoragePathToDelete); delErr != nil {
					h.logError("delete expired noncurrent version backing file", delErr, bucket.Name, key, res.StoragePathToDelete)
				}
			}
		}
	}
	return firstErr
}

func (h *ObjectHandlers) transitionAvailable(class string) bool {
	return (class == lifecycle.OnlineClass && h.OnlineTransitions) || (class == lifecycle.ArchiveClass && h.StageArchive != nil)
}

func (h *ObjectHandlers) archiveTransition(ctx context.Context, disk storage.DiskEngine, source lifecycle.Source, publish lifecycle.Publisher) error {
	// The single checked PUT limit is intentional: keep larger sources online.
	if source.Size > 5_000_000_000 {
		return nil
	}
	input, err := disk.Open(ctx, source.Location)
	if err != nil {
		return err
	}
	defer input.Close()
	var nonce [24]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(input, source.Size+1))
	if err != nil {
		return err
	}
	if n != source.Size {
		return errors.New("archive source size changed during checksum calculation")
	}
	if _, err = input.Seek(0, io.SeekStart); err != nil {
		return err
	}
	key := "fbs-archive/" + hex.EncodeToString(nonce[:]) + "/" + hex.EncodeToString(digest.Sum(nil))
	location := archive.Location(key)
	// Record cleanup before staging. The lifecycle worker is single-threaded;
	// reclaim only runs after staging/publication has settled.
	if err = h.Lifecycle.QueueGarbage(ctx, location); err != nil {
		return err
	}
	if err = h.StageArchive(ctx, key, input, source.Size); err != nil {
		return err
	}
	_, err = publish.Swap(ctx, source, lifecycle.ArchiveClass, location)
	return err
}
