package s3

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/archive"
	"io"
	"log/slog"
	"strings"
	"time"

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
	for {
		bucket, raw, err := h.Lifecycle.Next(ctx, after)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return err
		}
		after = bucket
		rule, err := lifecycle.Parse(raw)
		if err != nil {
			return err
		}
		if rule.Status != "Enabled" || !h.transitionAvailable(rule.Class) {
			continue
		}
		publisher := h.Lifecycle.Publisher(raw)
		var cursor string
		for {
			objects, more, err := h.Objects.List(ctx, bucket, rule.Prefix, cursor, 128)
			if err != nil {
				return err
			}
			for _, o := range objects {
				cursor = o.Key
				if o.EffectiveStorageClass() != "STANDARD" || strings.HasPrefix(o.StoragePath, metadata.DrivePathPrefix) || !rule.Eligible(o.Key, o.Size, o.UpdatedAt, now) {
					continue
				}
				source := lifecycle.Source{Bucket: bucket, Key: o.Key, Generation: o.ID, Location: o.StoragePath, Size: o.Size}
				if rule.Class == lifecycle.ArchiveClass {
					err = h.archiveTransition(ctx, disk, source, publisher)
				} else {
					_, err = lifecycle.Move(ctx, source, lifecycle.OnlineClass, transitionDisk{disk, bucket, o.Key}, publisher)
				}
				if err != nil {
					h.logError("transition object", err, bucket, o.Key, o.StoragePath)
					if firstErr == nil {
						firstErr = err
					}
				}
			}
			if !more || len(objects) == 0 {
				break
			}
		}
	}
	return errors.Join(firstErr, h.Lifecycle.Reclaim(ctx, disk.Delete))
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
