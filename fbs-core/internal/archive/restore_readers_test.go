package archive

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func restoreAndWait(t *testing.T, c *Cache, item Item, body string) {
	t.Helper()
	retrieve := func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil }
	if _, err := c.Restore(t.Context(), item, 1, retrieve); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, c, item)
}

func waitSettled(t *testing.T, c *Cache, item Item) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if pending, _ := c.Status(item); !pending {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("restore did not settle")
}

func wantActiveBytes(t *testing.T, c *Cache, want int64) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if used, err := c.activeBytes(); err != nil || used != want {
		t.Fatalf("active bytes = %d, %v; want %d", used, err, want)
	}
}

func TestOpenReaderKeepsExpiredCopyCharged(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	c := &Cache{Dir: t.TempDir(), Now: func() time.Time { return now }}
	item := Item{Generation: "expiring", Size: 4}
	restoreAndWait(t, c, item, "data")
	reader, err := c.Open(item)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(96 * time.Hour)
	if err := c.SweepExpired(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Open(item); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expired copy still opens: %v", err)
	}
	wantActiveBytes(t, c, 4)
	if b, err := io.ReadAll(reader); err != nil || string(b) != "data" {
		t.Fatalf("open reader lost its bytes: %q %v", b, err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	wantActiveBytes(t, c, 0)
	_ = reader.Close()
	wantActiveBytes(t, c, 0)
}

func TestEvictedCopyBlocksAdmissionUntilReaderCloses(t *testing.T) {
	c := &Cache{Dir: t.TempDir()}
	item := Item{Generation: "evicted", Size: 4}
	restoreAndWait(t, c, item, "data")
	first, err := c.Open(item)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Open(item)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Evict(item.Generation); err != nil {
		t.Fatal(err)
	}
	wantActiveBytes(t, c, 4)

	big := Item{Generation: "big", Size: maxRestoreBytes - 3}
	retrieve := func(context.Context) (io.ReadCloser, error) { return nil, errors.New("not retrieved in test") }
	if _, err := c.Restore(t.Context(), big, 1, retrieve); !errors.Is(err, ErrCapacity) {
		t.Fatalf("restore admitted past held bytes: %v", err)
	}
	_ = first.Close()
	wantActiveBytes(t, c, 4)
	_ = second.Close()
	wantActiveBytes(t, c, 0)
	if _, err := c.Restore(t.Context(), big, 1, retrieve); err != nil {
		t.Fatalf("restore rejected after readers closed: %v", err)
	}
	waitSettled(t, c, big)
}

func TestAdmissionCountsCopyItExpiresWhileHeldOpen(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	c := &Cache{Dir: t.TempDir(), Now: func() time.Time { return now }}
	item := Item{Generation: "held-past-expiry", Size: 4}
	restoreAndWait(t, c, item, "data")
	reader, err := c.Open(item)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	now = now.Add(96 * time.Hour)
	// Nothing has unlinked the expired copy yet; admission itself must do it
	// and still count the bytes the reader holds.
	big := Item{Generation: "big", Size: maxRestoreBytes - 3}
	retrieve := func(context.Context) (io.ReadCloser, error) { return nil, errors.New("not retrieved in test") }
	if _, err := c.Restore(t.Context(), big, 1, retrieve); !errors.Is(err, ErrCapacity) {
		t.Fatalf("restore admitted past a held expired copy: %v", err)
	}
}

func TestRepublishedCopyIsChargedApartFromHeldOldCopy(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	c := &Cache{Dir: t.TempDir(), Now: func() time.Time { return now }}
	item := Item{Generation: "republished", Size: 4}
	restoreAndWait(t, c, item, "old!")
	old, err := c.Open(item)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(96 * time.Hour)
	restoreAndWait(t, c, item, "new!")
	wantActiveBytes(t, c, 8)
	fresh, err := c.Open(item)
	if err != nil {
		t.Fatal(err)
	}
	_ = old.Close()
	wantActiveBytes(t, c, 4)
	if b, err := io.ReadAll(fresh); err != nil || string(b) != "new!" {
		t.Fatalf("republished copy: %q %v", b, err)
	}
	_ = fresh.Close()
	wantActiveBytes(t, c, 4)
}
