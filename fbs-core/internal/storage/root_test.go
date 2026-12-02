package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestObjectOperationsRejectSymlinkOutsideRoot(t *testing.T) {
	t.Parallel()
	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	fixture := filepath.Join(external, "object")
	if err := os.WriteFile(fixture, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(eng.dataDir, "docs")); err != nil {
		t.Skipf("creating a symlink: %v", err)
	}

	ctx := t.Context()
	path := filepath.Join("docs", "object")
	if file, err := eng.Open(ctx, path); err == nil {
		file.Close()
		t.Error("Open accepted a path outside the storage root")
	}
	if _, _, err := eng.Write(ctx, "docs", "new-object", strings.NewReader("new data")); err == nil {
		t.Error("Write accepted a path outside the storage root")
	}
	if err := eng.Delete(ctx, path); err == nil {
		t.Error("Delete accepted a path outside the storage root")
	}
	requireUnchangedExternalFixture(t, fixture)
}

func TestMultipartOperationsRejectSymlinkOutsideRoot(t *testing.T) {
	t.Parallel()
	eng, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	const uploadID = "fixture-upload"
	externalUpload := filepath.Join(external, uploadID)
	if err := os.Mkdir(externalUpload, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(externalUpload, "part")
	if err := os.WriteFile(fixture, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(eng.dataDir, multipartDirectory)); err != nil {
		t.Skipf("creating a symlink: %v", err)
	}

	ctx := t.Context()
	if _, _, err := eng.WritePart(ctx, uploadID, 1, strings.NewReader("new part")); err == nil {
		t.Error("WritePart accepted a path outside the storage root")
	}
	partPath := filepath.Join(multipartDirectory, uploadID, "part")
	if _, _, err := eng.AssembleParts(ctx, "docs", "assembled", []string{partPath}); err == nil {
		t.Error("AssembleParts accepted a part outside the storage root")
	}
	if err := eng.DeleteUploadParts(ctx, uploadID); err == nil {
		t.Error("DeleteUploadParts accepted a directory outside the storage root")
	}
	if err := eng.ReconcileMultipartTmp(ctx, func() (map[string]struct{}, error) {
		return nil, nil
	}); err == nil {
		t.Error("ReconcileMultipartTmp accepted a directory outside the storage root")
	}
	requireUnchangedExternalFixture(t, fixture)
}

func requireUnchangedExternalFixture(t *testing.T, path string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "fixture" {
		t.Fatalf("external fixture changed: size = %d, error = %v", len(content), err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("external directory changed: entries = %d, error = %v", len(entries), err)
	}
}
