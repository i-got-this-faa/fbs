package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/archive"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

type archiveDisk struct {
	storage.DiskEngine
	backend *archive.Glacier
	cache   *archive.Cache
}

func (d *archiveDisk) UnderlyingDisk() storage.DiskEngine { return storage.Underlying(d.DiskEngine) }
func (d *archiveDisk) Open(ctx context.Context, p string) (*os.File, error) {
	if archive.IsLocation(p) {
		return nil, archive.ErrUnavailable
	}
	return d.DiskEngine.Open(ctx, p)
}
func (d *archiveDisk) Read(ctx context.Context, p string) (io.ReadCloser, error) {
	if archive.IsLocation(p) {
		return nil, archive.ErrUnavailable
	}
	return d.DiskEngine.Read(ctx, p)
}
func (d *archiveDisk) Delete(ctx context.Context, p string) error {
	if key, ok := archive.Key(p); ok {
		if d.cache != nil {
			if err := d.cache.Evict(p); err != nil {
				return err
			}
		}
		if d.backend == nil {
			return archive.ErrUnavailable
		}
		return d.backend.Delete(ctx, key)
	}
	return d.DiskEngine.Delete(ctx, p)
}

func configureArchive(ctx context.Context, objects *s3.ObjectHandlers, store storage.DiskEngine, dataDir string, dev bool) (storage.DiskEngine, error) {
	bucket := strings.TrimSpace(os.Getenv("FBS_ARCHIVE_S3_BUCKET"))
	objects.ArchiveObject = func(o *metadata.Object) bool { return archive.IsLocation(o.StoragePath) }
	if bucket == "" {
		return &archiveDisk{DiskEngine: store}, nil
	}
	if dev {
		return nil, errors.New("disable FBS_DEV to use authenticated archive storage")
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	if awsCfg.Region == "" {
		return nil, errors.New("set AWS_REGION for archive storage")
	}
	backend := &archive.Glacier{Bucket: bucket, Client: awss3.NewFromConfig(awsCfg), StageDir: filepath.Join(dataDir, ".tmp", "archive-upload")}
	objects.ArchiveCache = &archive.Cache{Dir: filepath.Join(dataDir, ".tmp", "archive-restore")}
	objects.RetrieveArchive = func(ctx context.Context, o *metadata.Object) (io.ReadCloser, error) {
		key, _ := archive.Key(o.StoragePath)
		return backend.Retrieve(ctx, key)
	}
	objects.ArchiveChecksum = func(ctx context.Context, o *metadata.Object) (string, error) {
		key, _ := archive.Key(o.StoragePath)
		return backend.Checksum(ctx, key)
	}
	objects.StageArchive = func(ctx context.Context, key string, src io.Reader, size int64) error {
		return backend.Store(ctx, key, src, size)
	}
	return &archiveDisk{DiskEngine: store, backend: backend, cache: objects.ArchiveCache}, nil
}
