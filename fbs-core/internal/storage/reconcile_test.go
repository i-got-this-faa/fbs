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

	if _, err := eng.Reconcile(context.Background(), func(bucketName string) ([]string, error) {
		return nil, nil
	}, ReconcileOptions{}); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	if _, err := os.Stat(tmpFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tmp file stat error = %v, want %v", err, os.ErrNotExist)
	}
}

func TestReconcileQuarantinesOrphansAndKeepsKnownFiles(t *testing.T) {
	t.Parallel()

	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	keptPath, _, err := eng.Write(context.Background(), "docs", "keep.txt", strings.NewReader("keep"))
	if err != nil {
		t.Fatalf("Write keep error = %v", err)
	}
	orphanPath, _, err := eng.Write(context.Background(), "docs", "nested/orphan.txt", strings.NewReader("orphan-payload"))
	if err != nil {
		t.Fatalf("Write orphan error = %v", err)
	}

	report, err := eng.Reconcile(context.Background(), func(bucketName string) ([]string, error) {
		if bucketName != "docs" {
			return nil, nil
		}
		return []string{keptPath}, nil
	}, ReconcileOptions{})
	if err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if report.Quarantined != 1 || report.QuarantineDir == "" {
		t.Fatalf("report = %+v, want 1 quarantined file with dir", report)
	}

	keptFullPath := filepath.Join(eng.dataDir, keptPath)
	orphanFullPath := filepath.Join(eng.dataDir, orphanPath)
	quarantinedPath := filepath.Join(eng.dataDir, report.QuarantineDir, orphanPath)
	if _, err := os.Stat(keptFullPath); err != nil {
		t.Fatalf("kept file stat error = %v", err)
	}
	if _, err := os.Stat(orphanFullPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan file stat error = %v, want %v", err, os.ErrNotExist)
	}
	got, err := os.ReadFile(quarantinedPath)
	if err != nil {
		t.Fatalf("read quarantined orphan error = %v", err)
	}
	if string(got) != "orphan-payload" {
		t.Fatalf("quarantined bytes = %q, want orphan-payload", string(got))
	}

	// Second reconcile must leave .quarantine untouched and report 0 new orphans.
	second, err := eng.Reconcile(context.Background(), func(bucketName string) ([]string, error) {
		if bucketName != "docs" {
			return nil, nil
		}
		return []string{keptPath}, nil
	}, ReconcileOptions{})
	if err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	if second.Quarantined != 0 {
		t.Fatalf("second report.Quarantined = %d, want 0", second.Quarantined)
	}
	if _, err := os.Stat(quarantinedPath); err != nil {
		t.Fatalf("quarantined file disappeared on second reconcile: %v", err)
	}
}

func TestReconcileBlocksMassOrphanRestoreWithoutOverride(t *testing.T) {
	t.Parallel()

	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	knownPath, _, err := eng.Write(context.Background(), "docs", "monday.txt", strings.NewReader("monday"))
	if err != nil {
		t.Fatalf("Write known error = %v", err)
	}
	var orphanPaths []string
	for i := range 5 {
		p, _, err := eng.Write(context.Background(), "docs", "tuesday-"+string(rune('a'+i))+".txt", strings.NewReader("tuesday"))
		if err != nil {
			t.Fatalf("Write orphan %d error = %v", i, err)
		}
		orphanPaths = append(orphanPaths, p)
	}

	knownFn := func(bucketName string) ([]string, error) {
		if bucketName == "docs" {
			return []string{knownPath}, nil
		}
		return nil, nil
	}

	_, err = eng.Reconcile(context.Background(), knownFn, ReconcileOptions{})
	if !errors.Is(err, ErrMassOrphanDetected) {
		t.Fatalf("Reconcile() error = %v, want ErrMassOrphanDetected", err)
	}
	// Every Tuesday file must remain in place after the blocked startup.
	for _, p := range orphanPaths {
		if _, statErr := os.Stat(filepath.Join(eng.dataDir, p)); statErr != nil {
			t.Fatalf("orphan %q was modified despite blocked reconcile: %v", p, statErr)
		}
	}

	report, err := eng.Reconcile(context.Background(), knownFn, ReconcileOptions{AllowMassQuarantine: true})
	if err != nil {
		t.Fatalf("Reconcile(AllowMassQuarantine=true) error = %v", err)
	}
	if report.Quarantined != 5 {
		t.Fatalf("report.Quarantined = %d, want 5", report.Quarantined)
	}
	for _, p := range orphanPaths {
		if _, statErr := os.Stat(filepath.Join(eng.dataDir, report.QuarantineDir, p)); statErr != nil {
			t.Fatalf("orphan %q missing from quarantine: %v", p, statErr)
		}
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

	_, err = eng.Reconcile(ctx, func(bucketName string) ([]string, error) {
		return nil, nil
	}, ReconcileOptions{})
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
	if _, err = eng.Reconcile(t.Context(), func(string) ([]string, error) { return nil, nil }, ReconcileOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(published); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(unfinished); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unfinished upload remains: %v", err)
	}
}
