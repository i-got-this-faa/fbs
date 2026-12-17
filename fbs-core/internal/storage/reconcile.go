package storage

import (
	"context"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

func (e *engine) Reconcile(ctx context.Context, knownObjects func(bucketName string) ([]string, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	root, err := e.openRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	return reconcileRoot(ctx, root, knownObjects)
}

func reconcileRoot(ctx context.Context, root *os.Root, knownObjects func(string) ([]string, error)) error {
	if err := purgeTmp(ctx, root); err != nil {
		return err
	}

	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() || entry.Name() == tempDirectory {
			continue
		}

		bucketName := entry.Name()
		known, err := knownObjects(bucketName)
		if err != nil {
			return err
		}

		knownSet := make(map[string]struct{}, len(known))
		for _, storagePath := range known {
			knownSet[normalizeKnownObjectPath(bucketName, storagePath)] = struct{}{}
		}

		if err := fs.WalkDir(root.FS(), bucketName, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}

			relPath := filepath.FromSlash(path)
			if _, ok := knownSet[relPath]; ok {
				return nil
			}

			if err := root.Remove(relPath); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}); err != nil {
			return err
		}

		pruneEmptyDirs(root, bucketName)
	}

	return nil
}

func purgeTmp(ctx context.Context, root *os.Root) error {
	info, err := root.Lstat(tempDirectory)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return fs.WalkDir(root.FS(), tempDirectory, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == tempDirectory {
			return nil
		}
		// Preserve active multipart upload directories.
		if d.IsDir() {
			if path == multipartDirectory {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.ToSlash(filepath.Dir(path)) == tempDirectory+"/archive-restore" {
			if name := filepath.Base(path); len(name) == 64 {
				if _, err := hex.DecodeString(name); err == nil {
					return nil
				}
			}
		}
		if err := root.Remove(filepath.FromSlash(path)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	})
}

func normalizeKnownObjectPath(bucketName, storagePath string) string {
	cleaned := filepath.Clean(storagePath)
	if firstPathElement(cleaned) == bucketName {
		return cleaned
	}
	return filepath.Join(bucketName, cleaned)
}

func (e *engine) ReconcileMultipartTmp(ctx context.Context, knownUploadIDs func() (map[string]struct{}, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	known, err := knownUploadIDs()
	if err != nil {
		return err
	}

	root, err := e.openRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), multipartDirectory)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() {
			continue
		}
		if _, ok := known[entry.Name()]; ok {
			continue
		}
		orphanDir := filepath.Join(multipartDirectory, entry.Name())
		if err := root.RemoveAll(orphanDir); err != nil {
			return err
		}
	}

	return nil
}

func pruneEmptyDirs(root *os.Root, bucketName string) {
	var dirs []string
	_ = fs.WalkDir(root.FS(), bucketName, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})

	for _, dir := range slices.Backward(dirs) {
		if dir == bucketName {
			continue
		}
		_ = root.Remove(filepath.FromSlash(dir))
	}
}
