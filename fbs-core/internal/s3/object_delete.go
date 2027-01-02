package s3

import (
	"net/http"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/objectops"
)

func (h *ObjectHandlers) deleteObject(r *http.Request, bucketName, key string) (*metadata.Object, bool, error) {
	return objectops.DeleteObject(r.Context(), h.Objects, h.Storage, bucketName, key)
}

func (h *ObjectHandlers) deleteObjectConditional(r *http.Request, bucketName, key, ifMatch string) (*metadata.Object, bool, error) {
	return objectops.DeleteObjectConditional(r.Context(), h.Objects, h.Storage, bucketName, key, ifMatch)
}
