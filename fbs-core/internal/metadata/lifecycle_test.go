package metadata

import (
	"context"
	"errors"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/lifecycle"
	"testing"
)

func TestLifecycleRejectsStaleSourceAndRule(t *testing.T) {
	for _, interleave := range []string{"overwrite", "delete", "rule removed", "rule changed"} {
		t.Run(interleave, func(t *testing.T) {
			ctx := t.Context()
			db := openTestDB(t)
			bucket := insertTestBucket(t, db)
			identity, err := NewBucketRepository(db).GetByName(t.Context(), bucket)
			if err != nil {
				t.Fatal(err)
			}
			objects := NewObjectRepository(db)
			src := newTestObject(bucket, "logs/file")
			if err := objects.Create(ctx, src); err != nil {
				t.Fatal(err)
			}
			repo := NewLifecycleRepository(db, nil)
			rule := []byte("source rule")
			if err := repo.Put(ctx, identity, rule); err != nil {
				t.Fatal(err)
			}
			err = nil
			switch interleave {
			case "overwrite":
				err = objects.Create(ctx, newTestObject(bucket, src.Key))
			case "delete":
				err = objects.Delete(ctx, bucket, src.Key)
			case "rule removed":
				err = repo.Delete(ctx, identity)
			case "rule changed":
				err = repo.Put(ctx, identity, []byte("changed rule"))
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.Publisher(rule).Swap(ctx, lifecycle.Source{Bucket: bucket, Key: src.Key, Generation: src.ID, Location: src.StoragePath}, "STANDARD_IA", "staged")
			if err != nil || got {
				t.Fatalf("stale publish: %v, %v", got, err)
			}
			if err := repo.Reclaim(ctx, func(context.Context, string) error { t.Fatal("queued live or unrelated data for deletion"); return nil }); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestLifecycleRetriesCommittedCleanup(t *testing.T) {
	db := openTestDB(t)
	bucket := insertTestBucket(t, db)
	identity, err := NewBucketRepository(db).GetByName(t.Context(), bucket)
	if err != nil {
		t.Fatal(err)
	}
	objects := NewObjectRepository(db)
	src := newTestObject(bucket, "logs/file")
	ctx := t.Context()
	if err := objects.Create(ctx, src); err != nil {
		t.Fatal(err)
	}
	rule := []byte("unchanged rule")
	repo := NewLifecycleRepository(db, nil)
	if err := repo.Put(ctx, identity, rule); err != nil {
		t.Fatal(err)
	}
	ok, err := repo.Publisher(rule).Swap(ctx, lifecycle.Source{Bucket: bucket, Key: src.Key, Generation: src.ID, Location: src.StoragePath}, "STANDARD_IA", "fresh")
	if !ok || err != nil {
		t.Fatalf("publish: %v %v", ok, err)
	}
	offline := errors.New("offline")
	if err := repo.Reclaim(ctx, func(context.Context, string) error { return offline }); !errors.Is(err, offline) {
		t.Fatal(err)
	}
	reopened := NewLifecycleRepository(db, nil)
	var count int
	if err := reopened.Reclaim(ctx, func(_ context.Context, p string) error {
		count++
		if p != src.StoragePath {
			t.Fatalf("deleting %s", p)
		}
		return nil
	}); err != nil || count != 1 {
		t.Fatal("retry", err, count)
	}
	if err := reopened.Reclaim(ctx, func(context.Context, string) error { t.Fatal("unexpected second reclaim"); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleRejectsStaleBucketIdentity(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	name := insertTestBucket(t, db)
	bucket, err := NewBucketRepository(db).GetByName(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	stale := *bucket
	stale.OwnerID = "former-owner"
	repo := NewLifecycleRepository(db, nil)
	if err := repo.Put(ctx, &stale, []byte("wrong")); !errors.Is(err, ErrBucketNotFound) {
		t.Fatalf("stale mutation error = %v", err)
	}
}

func TestLifecycleCleanupDoesNotBlockLaterPaths(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, "INSERT INTO lifecycle_garbage VALUES ('blocked'), ('removable')"); err != nil {
		t.Fatal(err)
	}
	offline := errors.New("offline")
	var removed bool
	repo := NewLifecycleRepository(db, nil)
	err := repo.Reclaim(ctx, func(_ context.Context, p string) error {
		if p == "blocked" {
			return offline
		}
		removed = true
		return nil
	})
	if !errors.Is(err, offline) || !removed {
		t.Fatalf("later path removed = %v, error = %v", removed, err)
	}
}

func TestLifecycleDeleteQueuesPublishedPath(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	name := insertTestBucket(t, db)
	bucket, err := NewBucketRepository(db).GetByName(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	objects := NewObjectRepository(db)
	source := newTestObject(name, "moved")
	if err := objects.Create(ctx, source); err != nil {
		t.Fatal(err)
	}
	repo := NewLifecycleRepository(db, nil)
	raw := []byte("unchanged")
	if err := repo.Put(ctx, bucket, raw); err != nil {
		t.Fatal(err)
	}
	// A reader of the old path could already be preparing this delete.
	src := lifecycle.Source{Bucket: name, Key: source.Key, Generation: source.ID, Location: source.StoragePath}
	const newPath = "local/moved"
	if ok, err := repo.Publisher(raw).Swap(ctx, src, "STANDARD_IA", newPath); !ok || err != nil {
		t.Fatalf("publish: %v %v", ok, err)
	}
	if err := objects.Delete(ctx, name, source.Key); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	if err := repo.Reclaim(ctx, func(_ context.Context, path string) error {
		seen[path] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !seen[source.StoragePath] || !seen[newPath] {
		t.Fatalf("unexpected reclamation set: %v", seen)
	}
}
