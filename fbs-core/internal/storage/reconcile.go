package storage

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	// massOrphanMinCount is the smallest number of unexpected files on disk
	// that triggers the database-mismatch safety stop.
	massOrphanMinCount = 5
	// massOrphanRatioDenominator triggers the stop when orphans are at least
	// 1/5 (20%) of all on-disk backing files.
	massOrphanRatioDenominator = 5
)

// ErrMassOrphanDetected is returned when startup reconciliation sees enough
// unknown backing files to suspect an older database backup was restored
// against a newer data directory.
var ErrMassOrphanDetected = errors.New("mass orphan backing files detected")

// MassOrphanError describes a blocked reconciliation so operators can inspect
// the database and data directory before deciding whether to quarantine.
type MassOrphanError struct {
	Orphans int
	Known   int
}

func (e *MassOrphanError) Error() string {
	return fmt.Sprintf("%v: %d backing files have no database row (%d known); refusing to start without FBS_ALLOW_ORPHAN_QUARANTINE=true", ErrMassOrphanDetected, e.Orphans, e.Known)
}

func (e *MassOrphanError) Unwrap() error {
	return ErrMassOrphanDetected
}

func (e *engine) Reconcile(ctx context.Context, knownObjects func(bucketName string) ([]string, error), opts ReconcileOptions) (ReconcileReport, error) {
	if err := ctx.Err(); err != nil {
		return ReconcileReport{}, err
	}

	root, err := e.openRoot()
	if err != nil {
		return ReconcileReport{}, err
	}
	defer root.Close()
	return reconcileRoot(ctx, root, knownObjects, opts)
}

func reconcileRoot(ctx context.Context, root *os.Root, knownObjects func(string) ([]string, error), opts ReconcileOptions) (ReconcileReport, error) {
	if err := purgeTmp(ctx, root); err != nil {
		return ReconcileReport{}, err
	}

	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return ReconcileReport{}, err
	}

	type orphanFile struct {
		bucket  string
		relPath string
	}
	var orphans []orphanFile
	var buckets []string
	knownCount := 0

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return ReconcileReport{}, err
		}
		if !entry.IsDir() || entry.Name() == tempDirectory || entry.Name() == quarantineDirectory {
			continue
		}

		bucketName := entry.Name()
		buckets = append(buckets, bucketName)
		known, err := knownObjects(bucketName)
		if err != nil {
			return ReconcileReport{}, err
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
				knownCount++
				return nil
			}

			orphans = append(orphans, orphanFile{bucket: bucketName, relPath: relPath})
			return nil
		}); err != nil {
			return ReconcileReport{}, err
		}
	}

	if !opts.AllowMassQuarantine && shouldBlockMassOrphans(len(orphans), knownCount) {
		return ReconcileReport{}, &MassOrphanError{Orphans: len(orphans), Known: knownCount}
	}

	var report ReconcileReport
	if len(orphans) > 0 {
		batchDir, err := createQuarantineBatchDir(root)
		if err != nil {
			return ReconcileReport{}, err
		}
		for _, orphan := range orphans {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			dstRelPath := filepath.Join(batchDir, orphan.relPath)
			if err := root.MkdirAll(filepath.Dir(dstRelPath), 0o755); err != nil {
				return report, err
			}
			if err := root.Rename(orphan.relPath, dstRelPath); err != nil && !os.IsNotExist(err) {
				return report, err
			}
			report.Quarantined++
		}
		report.QuarantineDir = batchDir
	}

	for _, bucketName := range buckets {
		pruneEmptyDirs(root, bucketName)
	}

	return report, nil
}

func shouldBlockMassOrphans(orphanCount, knownCount int) bool {
	if orphanCount < massOrphanMinCount {
		return false
	}
	total := orphanCount + knownCount
	return orphanCount*massOrphanRatioDenominator >= total
}

func createQuarantineBatchDir(root *os.Root) (string, error) {
	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	base := filepath.Join(quarantineDirectory, stamp)
	for suffix := 0; suffix < 1000; suffix++ {
		candidate := base
		if suffix > 0 {
			candidate = fmt.Sprintf("%s-%d", base, suffix)
		}
		if _, err := root.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			if err := root.MkdirAll(candidate, 0o755); err != nil {
				return "", err
			}
			return candidate, nil
		}
	}
	return "", fmt.Errorf("create quarantine directory under %s: exhausted suffixes", quarantineDirectory)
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
