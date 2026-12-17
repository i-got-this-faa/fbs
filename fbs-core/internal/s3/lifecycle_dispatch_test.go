package s3

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLifecycleSubresourceNeverDispatchesToBucketCRUD(t *testing.T) {
	h := new(ObjectHandlers)
	for method, fn := range map[string]http.HandlerFunc{"GET": h.DispatchBucketGet, "PUT": h.DispatchBucketPut, "DELETE": h.DispatchBucketDelete} {
		w := httptest.NewRecorder()
		fn(w, httptest.NewRequest(method, "/bucket?lifecycle", nil))
		if w.Code != http.StatusNotImplemented {
			t.Fatalf("%s lifecycle: got %d", method, w.Code)
		}
	}
}
