package storage

import (
	"context"
	"errors"
	"io"
	"os"
)

func (e *engine) Read(ctx context.Context, storagePath string) (io.ReadCloser, error) {
	file, err := e.Open(ctx, storagePath)
	if err != nil {
		return nil, err
	}
	return file, nil
}
func (e *engine) Open(ctx context.Context, storagePath string) (*os.File, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	path, err := normalizeStoragePath(storagePath)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(e.dataDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer root.Close()
	file, err := root.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return file, nil
}
