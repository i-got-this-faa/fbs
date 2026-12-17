package s3

import (
	"context"
	"database/sql"
	"errors"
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
		if rule.Status != "Enabled" || !h.OnlineTransitions {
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
				_, err = lifecycle.Move(ctx, lifecycle.Source{Bucket: bucket, Key: o.Key, Generation: o.ID, Location: o.StoragePath, Size: o.Size}, lifecycle.OnlineClass, transitionDisk{disk, bucket, o.Key}, publisher)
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
