package archive

import (
	"context"
	"errors"
	"io"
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
