package metadata

import (
	"context"
	"errors"
	"testing"
)

func TestDisplacedRemoteObjectRemainsQueuedAfterProviderFailure(t *testing.T) {
	for _, path := range []string{"@glacier/payload", "@nas/vault/payload"} {
		for _, overwrite := range []bool{true, false} {
			t.Run(path+map[bool]string{true: "/replace", false: "/delete"}[overwrite], func(t *testing.T) {
				ctx := t.Context()
				db := openTestDB(t)
				bucket := insertTestBucket(t, db)
				objects := NewObjectRepository(db)
				object := newTestObject(bucket, "report")
				object.StoragePath = path
				if err := objects.Create(ctx, object); err != nil {
					t.Fatal(err)
				}
				if overwrite {
					if _, err := objects.Replace(ctx, newTestObject(bucket, object.Key), "", ""); err != nil {
						t.Fatal(err)
					}
				} else if err := objects.Delete(ctx, bucket, object.Key); err != nil {
					t.Fatal(err)
				}
				offline := errors.New("provider temporarily offline")
				repo := NewLifecycleRepository(db, nil)
				if err := repo.Reclaim(ctx, func(_ context.Context, got string) error {
					if got != path {
						t.Fatalf("got %q, want %q", got, path)
					}
					return offline
				}); !errors.Is(err, offline) {
					t.Fatalf("missing durable cleanup: %v", err)
				}
				recovered := 0
				if err := repo.Reclaim(ctx, func(_ context.Context, got string) error {
					if got != path {
						t.Fatalf("got %q, want %q", got, path)
					}
					recovered++
					return nil
				}); err != nil || recovered != 1 {
					t.Fatalf("retry: %d, %v", recovered, err)
				}
			})
		}
	}
}
