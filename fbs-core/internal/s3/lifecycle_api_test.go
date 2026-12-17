package s3

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLifecycleCRUDAndOnlineMove(t *testing.T) {
	env := newObjectTestEnv(t)
	url := "/" + env.bucket + "?lifecycle"
	raw := `<LifecycleConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Rule><ID>logs</ID><Status>Enabled</Status><Filter><Prefix>logs/</Prefix></Filter><Transition><Days>30</Days><StorageClass>STANDARD_IA</StorageClass></Transition></Rule></LifecycleConfiguration>`
	if r := env.do(t, http.MethodPut, url, raw, map[string]string{"Content-MD5": base64MD5(raw)}); r.Code != 200 {
		t.Fatalf("PUT lifecycle: %d %s", r.Code, r.Body)
	}
	if r := env.do(t, http.MethodGet, url, "", nil); r.Code != 200 || r.Body.String() != raw {
		t.Fatalf("GET lifecycle: %d %s", r.Code, r.Body)
	}
	body := strings.Repeat("z", 128*1024)
	key := "logs/app"
	objURL := "/" + env.bucket + "/" + key
	if r := env.do(t, http.MethodPut, objURL, body, nil); r.Code != 200 {
		t.Fatal(r.Body)
	}
	ctx := context.Background()
	before, e := env.objects.GetByKey(ctx, env.bucket, key)
	if e != nil {
		t.Fatal(e)
	}
	if e := env.handlers.transitionPass(ctx, env.storage, time.Now().AddDate(1, 0, 0)); e != nil {
		t.Fatal(e)
	}
	moved, e := env.objects.GetByKey(ctx, env.bucket, key)
	if e != nil {
		t.Fatal(e)
	}
	if moved.EffectiveStorageClass() != "STANDARD_IA" || moved.StoragePath == before.StoragePath || moved.ID != before.ID || moved.ETag != before.ETag || !moved.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("incorrect published object", moved)
	}
	if f, e := env.storage.Open(ctx, before.StoragePath); e == nil {
		f.Close()
		t.Fatal("old backing copy not reclaimed")
	}
	file, e := env.handlers.openStoredObject(ctx, before)
	if e != nil {
		t.Fatal("open after transition using stale metadata", e)
	}
	file.Close()
	if r := env.do(t, http.MethodGet, objURL, "", nil); r.Code != 200 || r.Body.String() != body {
		t.Fatal("stored bytes not available after transition")
	}
	if r := env.do(t, http.MethodDelete, url, "", nil); r.Code != 204 {
		t.Fatal(r.Body)
	}
	if r := env.do(t, http.MethodGet, url, "", nil); r.Code != 404 || !strings.Contains(r.Body.String(), "NoSuchLifecycleConfiguration") {
		t.Fatal(r.Body)
	}
	if _, err := env.buckets.GetByName(ctx, env.bucket); err != nil {
		t.Fatal("DELETE lifecycle removed bucket", err)
	}
}
