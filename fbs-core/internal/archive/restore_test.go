package archive

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRestoreLifecycle(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	c := &Cache{Dir: t.TempDir(), Now: func() time.Time { return now }}
	item := Item{Generation: "object-1", Size: 4}
	if _, err := c.Open(item); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	if _, err := c.Restore(ctx, item, 1, func(context.Context) (io.ReadCloser, error) {
		<-gate
		return io.NopCloser(strings.NewReader("bad")), nil
	}); err != nil {
		t.Fatal(err)
	}
	if p, _ := c.Status(item); !p {
		t.Fatal("missing pending")
	}
	if _, err := c.Restore(ctx, item, 1, nil); !errors.Is(err, ErrInProgress) {
		t.Fatal(err)
	}
	close(gate)
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if p, _ := c.Status(item); !p {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("restore did not settle")
	}
	wait()
	if _, err := c.Open(item); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := c.Restore(ctx, item, 1, func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("good")), nil }); err != nil {
		t.Fatal(err)
	}
	wait()
	reopened := &Cache{Dir: c.Dir, Now: c.Now}
	f, err := reopened.Open(item)
	if err != nil {
		t.Fatal(err)
	}
	b, e := io.ReadAll(f)
	f.Close()
	if e != nil || string(b) != "good" {
		t.Fatal(string(b), e)
	}
	if r, err := reopened.Restore(ctx, item, 2, nil); err != nil || !r {
		t.Fatal(r, err)
	}
	now = now.Add(96 * time.Hour)
	if _, err := reopened.Open(item); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestEvictReleasesRestoredBytesAndCancelsPending(t *testing.T) {
	c := &Cache{Dir: t.TempDir()}
	item := Item{Generation: "archive-location", Size: 4}
	retrieve := func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("data")), nil }
	if _, err := c.Restore(t.Context(), item, 1, retrieve); err != nil {
		t.Fatal(err)
	}
	await := func() {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if p, _ := c.Status(item); !p {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("restore did not settle")
	}
	await()
	if used, err := c.activeBytes(); err != nil || used != 4 {
		t.Fatalf("before removal: %d %v", used, err)
	}
	if err := c.Evict(item.Generation); err != nil {
		t.Fatal(err)
	}
	if used, err := c.activeBytes(); err != nil || used != 0 {
		t.Fatalf("after removal: %d %v", used, err)
	}
	started := make(chan struct{})
	if _, err := c.Restore(t.Context(), item, 1, func(ctx context.Context) (io.ReadCloser, error) { close(started); <-ctx.Done(); return retrieve(ctx) }); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := c.Evict(item.Generation); err != nil {
		t.Fatal(err)
	}
	await()
	if _, err := c.Open(item); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("removed object was republished: %v", err)
	}
}

func TestAdmissionRemovesExpiredBytes(t *testing.T) {
	c := &Cache{Dir: t.TempDir()}
	path := c.path(Item{Generation: "expired"})
	if err := os.WriteFile(path, []byte("expired"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if n, err := c.activeBytes(); err != nil || n != 0 {
		t.Fatalf("expired bytes: %d %v", n, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired copy still exists: %v", err)
	}
}
