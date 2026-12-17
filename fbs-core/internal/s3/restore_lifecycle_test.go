package s3

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/archive"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

func TestArchiveTransitionAndRestore(t *testing.T) {
	env := newObjectTestEnv(t)
	h := env.handlers
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	h.ArchiveCache = &archive.Cache{Dir: t.TempDir(), Now: func() time.Time { return now }}
	h.ArchiveObject = func(o *metadata.Object) bool { return archive.IsLocation(o.StoragePath) }
	var staged string
	h.StageArchive = func(_ context.Context, key string, r io.Reader, n int64) error {
		b, e := io.ReadAll(r)
		staged = string(b)
		return e
	}
	gate := make(chan struct{})
	h.RetrieveArchive = func(_ context.Context, _ *metadata.Object) (io.ReadCloser, error) {
		<-gate
		return io.NopCloser(strings.NewReader(staged)), nil
	}
	obj := "/" + env.bucket + "/obj"
	raw := `<LifecycleConfiguration><Rule><Status>Enabled</Status><Filter><Prefix>obj</Prefix></Filter><Transition><Days>0</Days><StorageClass>GLACIER</StorageClass></Transition></Rule></LifecycleConfiguration>`
	if rr := env.do(t, http.MethodPut, "/"+env.bucket+"?lifecycle", raw, map[string]string{"Content-MD5": base64MD5(raw)}); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body)
	}
	payload := strings.Repeat("a", 128*1024)
	if rr := env.do(t, http.MethodPut, obj, payload, nil); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body)
	}
	if rr := env.do(t, http.MethodGet, obj, "", nil); rr.Code != 200 {
		t.Fatal(rr.Code, rr.Body)
	}
	stale, err := h.Objects.GetByKey(t.Context(), env.bucket, "obj")
	if err != nil {
		t.Fatal(err)
	}
	stale.IsMultipart = true
	stale.PartsCount = 2
	stale.ChecksumSHA256 = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=-2"
	if err := h.Objects.Create(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	if err := h.transitionPass(context.Background(), env.storage, time.Now().AddDate(1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	head := httptest.NewRecorder()
	h.serveObject(head, httptest.NewRequest(http.MethodHead, obj, nil), stale, "", "", mapAuthenticatedStorageReadError)
	if head.Code != 200 || head.Header().Get("x-amz-storage-class") != "GLACIER" {
		t.Fatalf("stale HEAD: %d %v", head.Code, head.Header())
	}
	testRead := func(code int) {
		t.Helper()
		if r := env.do(t, http.MethodGet, obj, "", nil); r.Code != code || code == 200 && r.Body.String() != payload || code == 403 && !strings.Contains(r.Body.String(), "InvalidObjectState") {
			t.Fatal(r.Code, r.Body)
		}
	}
	testRead(403)
	if r := env.do(t, http.MethodHead, obj, "", map[string]string{"If-Match": "\"wrong\""}); r.Code != http.StatusPreconditionFailed {
		t.Fatalf("conditional archive HEAD returned %d", r.Code)
	}
	restore := `<RestoreRequest><Days>1</Days></RestoreRequest>`
	if r := env.do(t, http.MethodPost, obj+"?restore", restore, nil); r.Code != 202 {
		t.Fatal(r.Code, r.Body)
	}
	if r := env.do(t, http.MethodHead, obj, "", nil); r.Code != 200 || r.Header().Get("x-amz-restore") != `ongoing-request="true"` || r.Header().Get("x-amz-storage-class") != "GLACIER" {
		t.Fatal(r.Code, r.Header())
	}
	if r := env.do(t, http.MethodPost, obj+"?restore", restore, nil); r.Code != 409 {
		t.Fatal(r.Code, r.Body)
	}
	testRead(403)
	close(gate)
	for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
		r := env.do(t, http.MethodHead, obj, "", nil)
		if strings.Contains(r.Header().Get("x-amz-restore"), `ongoing-request="false"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(r.Code, r.Header())
		}
	}
	testRead(200)
	now = now.Add(72 * time.Hour)
	testRead(403)
}
