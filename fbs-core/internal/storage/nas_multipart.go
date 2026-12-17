package storage

import (
	"context"
	"fmt"
	"io"
)

func (d *targetDisk) TargetForClass(class string) string { return d.classes[class] }

func (d *targetDisk) ForTarget(id string) (DiskEngine, error) {
	if id == "" {
		return d.DiskEngine, nil
	}
	inner, ok := d.targets[id]
	if !ok {
		return nil, fmt.Errorf("NAS target %q not configured", id)
	}
	return &pinnedNAS{DiskEngine: inner, id: id}, nil
}

// A pinned writer returns the same durable handles the read/delete router uses.
// Assembly only accepts parts originally written to this exact target.
type pinnedNAS struct {
	DiskEngine
	id string
}

func (d *pinnedNAS) tag(path string, size int64, err error) (string, int64, error) {
	if err != nil {
		return "", 0, err
	}
	return targetPrefix + d.id + "/" + path, size, nil
}
func (d *pinnedNAS) WritePart(ctx context.Context, upload string, n int, r io.Reader) (string, int64, error) {
	return d.tag(d.DiskEngine.WritePart(ctx, upload, n, r))
}
func (d *pinnedNAS) AssembleParts(ctx context.Context, bucket, key string, parts []string) (string, int64, error) {
	inner := make([]string, len(parts))
	for i, p := range parts {
		id, path, err := targetPath(p)
		if err != nil || id != d.id {
			return "", 0, fmt.Errorf("part %d is not on pinned target %q", i+1, d.id)
		}
		inner[i] = path
	}
	return d.tag(d.DiskEngine.AssembleParts(ctx, bucket, key, inner))
}
func (d *targetDisk) ReconcileMultipartTmp(ctx context.Context, known func() (map[string]struct{}, error)) error {
	if err := d.DiskEngine.ReconcileMultipartTmp(ctx, known); err != nil {
		return err
	}
	for _, target := range d.targets {
		if err := target.ReconcileMultipartTmp(ctx, known); err != nil {
			return err
		}
	}
	return nil
}
