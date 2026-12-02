package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (e *engine) Delete(ctx context.Context, storagePath string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	path, err := normalizeStoragePath(storagePath)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(e.dataDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	if err := root.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	pruneEmptyParents(root, path)
	return nil
}

func pruneEmptyParents(root *os.Root, path string) {
	bucketRoot := firstPathElement(path)
	for dir := filepath.Dir(path); dir != "." && dir != bucketRoot; dir = filepath.Dir(dir) {
		if err := root.Remove(dir); err != nil {
			return
		}
	}
}
func (e *engine) DeleteUploadParts(ctx context.Context, uploadID string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	if err := validateUploadID(uploadID); err != nil {
		return err
	}

	root, err := os.OpenRoot(e.dataDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	partDir := filepath.Join(multipartDirectory, uploadID)
	if err := root.RemoveAll(partDir); err != nil {
		return fmt.Errorf("remove upload parts directory: %w", err)
	}
	return nil
}

func firstPathElement(path string) string {
	cleaned := filepath.Clean(path)
	if cleaned == "." || cleaned == "" {
		return ""
	}
	parts := strings.Split(cleaned, string(filepath.Separator))
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}
