package storage

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestMultipartPinnedAcrossClassRemap(t *testing.T) {
	ctx := t.Context()
	local, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	router := &targetDisk{DiskEngine: local, targets: map[string]*engine{"archive": archive}, classes: map[string]string{"STANDARD_IA": "archive"}}
	id := TargetForClass(router, "STANDARD_IA")
	delete(router.classes, "STANDARD_IA") // Simulate a config reload after initiation.
	pinned, err := ForTarget(router, id)
	if err != nil {
		t.Fatal(err)
	}
	part, _, err := pinned.WritePart(ctx, "upload-id", 1, strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(part, "@nas/archive/") {
		t.Fatal(part)
	}
	if _, _, err = pinned.AssembleParts(ctx, "bucket", "key", []string{"local/part"}); err == nil {
		t.Fatal("accepted part from wrong target")
	}
	object, _, err := pinned.AssembleParts(ctx, "bucket", "key", []string{part})
	if err != nil {
		t.Fatal(err)
	}
	f, err := router.Read(ctx, object)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(data) != "hello" {
		t.Fatalf("read %q: %v", data, err)
	}
	if err = pinned.DeleteUploadParts(ctx, "upload-id"); err != nil {
		t.Fatal(err)
	}
	if _, err = router.Open(ctx, part); !errors.Is(err, ErrNotFound) {
		t.Fatalf("part after cleanup: %v", err)
	}
	if _, err = ForTarget(router, "removed-target"); err == nil {
		t.Fatal("missing target fell back to local")
	}
}
