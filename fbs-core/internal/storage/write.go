package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"uuid"
)

func (e *engine) Write(ctx context.Context, bucketName, key string, r io.Reader) (storagePath string, size int64, err error) {
	select {
	case <-ctx.Done():
		return "", 0, ctx.Err()
	default:
	}
	// Validate bucket/key but do not use the key-derived path. Write to a
	// unique UUID path so metadata commit is the commit point, and overwrites
	// never replace the old backing file before metadata is committed.
	if err := validateObjectPath(bucketName, key); err != nil {
		return "", 0, err
	}
	root, err := os.OpenRoot(e.dataDir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()

	storagePath = filepath.Join(bucketName, uuid.New().String())
	tempPath := filepath.Join(tempDirectory, uuid.New().String()+".tmp")
	written, err := writeDurably(root, tempPath, storagePath, func(w io.Writer) (int64, error) {
		return copyWithContext(ctx, w, r)
	})
	if err != nil {
		return "", 0, err
	}
	return storagePath, written, nil
}

func (e *engine) WritePart(ctx context.Context, uploadID string, partNumber int, r io.Reader) (storagePath string, size int64, err error) {
	select {
	case <-ctx.Done():
		return "", 0, ctx.Err()
	default:
	}

	if err := validateUploadID(uploadID); err != nil {
		return "", 0, err
	}

	root, err := os.OpenRoot(e.dataDir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	partDir := filepath.Join(multipartDirectory, uploadID)
	if err := root.MkdirAll(partDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("create multipart part directory: %w", err)
	}

	partName := fmt.Sprintf("%d", partNumber)
	tempName := partName + ".tmp-" + uuid.New().String()
	// Keep the unique filename as the final path so concurrent uploads of the
	// same part number cannot race on a fixed destination, and so a failed
	// re-upload does not overwrite a previously valid part before metadata is
	// committed. Old parts are cleaned up when the upload is completed or aborted.
	partPath := filepath.Join(partDir, tempName)
	written, err := writeDurably(root, partPath, partPath, func(w io.Writer) (int64, error) {
		return copyWithContext(ctx, w, r)
	})
	if err != nil {
		return "", 0, err
	}
	return partPath, written, nil
}

func (e *engine) AssembleParts(ctx context.Context, bucketName, key string, partPaths []string) (storagePath string, size int64, err error) {
	select {
	case <-ctx.Done():
		return "", 0, ctx.Err()
	default:
	}

	if err := validateObjectPath(bucketName, key); err != nil {
		return "", 0, err
	}
	root, err := os.OpenRoot(e.dataDir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()

	// Write the assembled object to a unique path under the bucket directory
	// so an existing object file is not overwritten before metadata commit.
	// Using a UUID filename (independent of the key) avoids exceeding filesystem
	// name limits and prevents races. Metadata is the commit point.
	storagePath = filepath.Join(bucketName, uuid.New().String())
	tempPath := filepath.Join(tempDirectory, uuid.New().String()+".tmp")
	totalSize, err := writeDurably(root, tempPath, storagePath, func(w io.Writer) (int64, error) {
		return copyParts(ctx, root, w, partPaths)
	})
	if err != nil {
		return "", 0, err
	}
	return storagePath, totalSize, nil
}

// copyParts appends each stored part to w in order and returns the byte count.
func copyParts(ctx context.Context, root *os.Root, w io.Writer, partPaths []string) (int64, error) {
	var total int64
	for _, partPath := range partPaths {
		path, err := normalizeStoragePath(partPath)
		if err != nil {
			return total, fmt.Errorf("resolve part path %q: %w", partPath, err)
		}
		partFile, err := root.Open(path)
		if err != nil {
			return total, fmt.Errorf("open part %q: %w", partPath, err)
		}
		written, err := copyWithContext(ctx, w, partFile)
		_ = partFile.Close()
		total += written
		if err != nil {
			return total, fmt.Errorf("copy part %q: %w", partPath, err)
		}
	}
	return total, nil
}

// writeDurably syncs a new file before publishing it at finalPath and syncing
// the parent directory. It removes the new file if the operation fails.
func writeDurably(root *os.Root, tempPath, finalPath string, fill func(io.Writer) (int64, error)) (int64, error) {
	file, err := root.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return 0, err
	}
	written, err := fill(file)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		if mkdirErr := root.MkdirAll(filepath.Dir(finalPath), 0o755); mkdirErr != nil {
			err = fmt.Errorf("create directories for key: %w", mkdirErr)
		}
	}
	if err == nil {
		err = root.Rename(tempPath, finalPath)
	}
	if err != nil {
		_ = root.Remove(tempPath)
		return 0, err
	}
	if err := syncDir(root, filepath.Dir(finalPath)); err != nil {
		_ = root.Remove(finalPath)
		return 0, fmt.Errorf("sync directory: %w", err)
	}
	return written, nil
}

// syncDir makes directory entry changes (create, rename) in dir durable.
func syncDir(root *os.Root, dir string) error {
	d, err := root.Open(dir)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	if closeErr := d.Close(); syncErr == nil {
		syncErr = closeErr
	}
	return syncErr
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buffer := make([]byte, 32*1024)
	var written int64
	for {
		select {
		case <-ctx.Done():
			return written, ctx.Err()
		default:
		}
		nr, readErr := src.Read(buffer)
		if nr > 0 {
			nw, writeErr := dst.Write(buffer[:nr])
			written += int64(nw)
			if writeErr != nil {
				return written, writeErr
			}
			if nw != nr {
				return written, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return written, nil
			}
			return written, readErr
		}
	}
}
