package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcilePurgesTmp(t *testing.T) {
	t.Parallel()

	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	tmpFile := filepath.Join(eng.dataDir, tempDirectory, "stale.tmp")
	if err := os.WriteFile(tmpFile, []byte("stale"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	if err := eng.Reconcile(context.Background(), func(bucketName string) ([]string, error) {
		return nil, nil
	}); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if _, err := os.Stat(tmpFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tmp file stat error = %v, want %v", err, os.ErrNotExist)
	}
}

func TestReconcileRemovesOrphansAndKeepsKnownFiles(t *testing.T) {
	t.Parallel()

	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	keptPath, _, err := eng.Write(context.Background(), "docs", "keep.txt", strings.NewReader("keep"))
	if err != nil {
		t.Fatalf("Write keep error = %v", err)
	}
	orphanPath, _, err := eng.Write(context.Background(), "docs", "nested/orphan.txt", strings.NewReader("orphan"))
	if err != nil {
		t.Fatalf("Write orphan error = %v", err)
	}

	if err := eng.Reconcile(context.Background(), func(bucketName string) ([]string, error) {
		if bucketName != "docs" {
			return nil, nil
		}
		return []string{keptPath}, nil
	}); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	keptFullPath := filepath.Join(eng.dataDir, keptPath)
	orphanFullPath := filepath.Join(eng.dataDir, orphanPath)
	if _, err := os.Stat(keptFullPath); err != nil {
		t.Fatalf("kept file stat error = %v", err)
	}
	if _, err := os.Stat(orphanFullPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan file stat error = %v, want %v", err, os.ErrNotExist)
	}
}

func TestReconcileCanceledContext(t *testing.T) {
	t.Parallel()

	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = eng.Reconcile(ctx, func(bucketName string) ([]string, error) {
		return nil, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Reconcile() error = %v, want %v", err, context.Canceled)
	}
}

func TestReconcileMultipartTmpPreservesActiveUploads(t *testing.T) {
	t.Parallel()

	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	activeDir := filepath.Join(eng.dataDir, multipartDirectory, "active-upload")
	if err := os.MkdirAll(activeDir, 0o755); err != nil {
		t.Fatalf("MkdirAll active error = %v", err)
	}
	activeFile := filepath.Join(activeDir, "1")
	if err := os.WriteFile(activeFile, []byte("part"), 0o644); err != nil {
		t.Fatalf("WriteFile active error = %v", err)
	}

	if err := eng.ReconcileMultipartTmp(context.Background(), func() (map[string]struct{}, error) {
		return map[string]struct{}{"active-upload": {}}, nil
	}); err != nil {
		t.Fatalf("ReconcileMultipartTmp() error = %v", err)
	}

	if _, err := os.Stat(activeFile); err != nil {
		t.Fatalf("active file stat error = %v", err)
	}
}

func TestReconcileMultipartTmpDeletesOrphans(t *testing.T) {
	t.Parallel()

	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	orphanDir := filepath.Join(eng.dataDir, multipartDirectory, "orphan-upload")
	if err := os.MkdirAll(orphanDir, 0o755); err != nil {
		t.Fatalf("MkdirAll orphan error = %v", err)
	}
	orphanFile := filepath.Join(orphanDir, "1")
	if err := os.WriteFile(orphanFile, []byte("part"), 0o644); err != nil {
		t.Fatalf("WriteFile orphan error = %v", err)
	}

	if err := eng.ReconcileMultipartTmp(context.Background(), func() (map[string]struct{}, error) {
		return map[string]struct{}{}, nil
	}); err != nil {
		t.Fatalf("ReconcileMultipartTmp() error = %v", err)
	}

	if _, err := os.Stat(orphanDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan dir stat error = %v, want %v", err, os.ErrNotExist)
	}
}

func TestReconcileMultipartTmpIgnoresMissingMultipartDir(t *testing.T) {
	t.Parallel()

	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Remove .tmp/multipart entirely.
	if err := os.RemoveAll(filepath.Join(eng.dataDir, multipartDirectory)); err != nil {
		t.Fatalf("RemoveAll error = %v", err)
	}

	if err := eng.ReconcileMultipartTmp(context.Background(), func() (map[string]struct{}, error) {
		return map[string]struct{}{}, nil
	}); err != nil {
		t.Fatalf("ReconcileMultipartTmp() error = %v", err)
	}
}

func TestReconcilePreservesPublishedArchiveRestore(t *testing.T) {
	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	area := filepath.Join(eng.dataDir, tempDirectory, "archive-restore")
	if err = os.MkdirAll(area, 0700); err != nil {
		t.Fatal(err)
	}
	published := filepath.Join(area, strings.Repeat("a", 64))
	unfinished := filepath.Join(area, ".restore-interrupted")
	for _, p := range []string{published, unfinished} {
		if err = os.WriteFile(p, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = eng.Reconcile(t.Context(), func(string) ([]string, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(published); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(unfinished); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unfinished upload remains: %v", err)
	}
}
