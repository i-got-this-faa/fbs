//go:build linux

package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingMountFailsClosed(t *testing.T) {
	mount := t.TempDir()
	_, err := mountedData("archive", mount, "nas:/archive")
	if err == nil {
		t.Fatal("accepted ordinary directory")
	}
	entries, e := os.ReadDir(mount)
	if e != nil || len(entries) != 0 {
		t.Fatalf("modified unmounted path: %v %v", entries, e)
	}
}
func TestMountIdentity(t *testing.T) {
	const mi = "101 1 0:9 / /mnt/a\\040b rw - nfs4 nas:/share rw\n"
	if !matchesMount(mi, "101", "/mnt/a b", "nas:/share") || matchesMount(mi, "102", "/mnt/a b", "nas:/share") || matchesMount(mi, "101", "/mnt/a b", "nas:/other") {
		t.Fatal("mount identity mismatch")
	}
}

// Use an already-mounted tmpfs, not a mock path or a privileged mount operation.
func TestMountedTargetRoundTrip(t *testing.T) {
	const mount = "/dev/shm"
	dir, err := os.MkdirTemp(mount, ".fbs-test-")
	if err != nil {
		t.Skip("writable /dev/shm required")
	}
	defer os.RemoveAll(dir)
	id := strings.TrimPrefix(filepath.Base(dir), ".fbs-")
	cfg := filepath.Join(t.TempDir(), "nas.json")
	local := t.TempDir()
	src := "shm"
	mk := func(classes string) DiskEngine {
		b := fmt.Sprintf(`{"targets":{%q:{"mount":%q,"source":%q}},"classes":{%s}}`, id, mount, src, classes)
		if err := os.WriteFile(cfg, []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
		d, e := NewConfigured(local, cfg)
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	mi, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Skip("mountinfo unavailable")
	}
	found := false
	for line := range strings.SplitSeq(string(mi), "\n") {
		l, r, ok := strings.Cut(line, " - ")
		a, b := strings.Fields(l), strings.Fields(r)
		if ok && len(a) > 4 && a[4] == mount && len(b) > 1 && b[0] == "tmpfs" {
			src = b[1]
			found = true
			break
		}
	}
	if !found {
		t.Skip("requires standard Linux /dev/shm mount")
	}
	d := mk(fmt.Sprintf(`"STANDARD_IA":%q`, id))
	c := context.Background()
	p, _, e := WriteForClass(c, d, "STANDARD_IA", "bucket", "key", strings.NewReader("payload"))
	if e != nil {
		t.Fatal(e)
	}
	_, inner, e := targetPath(p)
	if e != nil {
		t.Fatal(e)
	}
	// A local file at the same path must not be preserved by remote metadata or deleted by remote deletion.
	shadow := filepath.Join(local, inner)
	if e = os.MkdirAll(filepath.Dir(shadow), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(shadow, []byte("local"), 0600); e != nil {
		t.Fatal(e)
	}
	d = mk("")
	f, e := d.Read(c, p)
	if e != nil {
		t.Fatal(e)
	}
	b, e := io.ReadAll(f)
	f.Close()
	if e != nil || string(b) != "payload" {
		t.Fatalf("restart read %q, %v", b, e)
	}
	if _, e := d.Reconcile(c, func(string) ([]string, error) { return []string{p}, nil }, ReconcileOptions{}); e != nil {
		t.Fatal(e)
	}
	f, e = d.Read(c, p)
	if e != nil {
		t.Fatalf("reconcile removed live NAS object: %v", e)
	}
	b, e = io.ReadAll(f)
	f.Close()
	if e != nil || string(b) != "payload" {
		t.Fatalf("post-reconcile read %q, %v", b, e)
	}
	if _, e := os.Stat(shadow); !os.IsNotExist(e) {
		t.Fatal("remote metadata retained orphan on local disk")
	}
	if e := os.WriteFile(shadow, []byte("local"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := d.Delete(c, p); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(dir, inner)); !os.IsNotExist(e) {
		t.Fatal("remote file not deleted")
	}
	if _, e := os.Stat(shadow); e != nil {
		t.Fatal("local file incorrectly deleted")
	}
}

func TestRejectNestedMountsBeforeOpening(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "nas.json")
	if err := os.WriteFile(cfg, []byte(`{"targets":{"outer":{"mount":"/mnt/fbs-outer","source":"one"},"inner":{"mount":"/mnt/fbs-outer/.fbs-outer/nested","source":"two"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := NewConfigured(t.TempDir(), cfg)
	if err == nil || !strings.Contains(err.Error(), "must not overlap") {
		t.Fatalf("expected mount overlap error; got %v", err)
	}
}
