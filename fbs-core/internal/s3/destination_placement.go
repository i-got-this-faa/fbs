package s3

import (
	"net/http"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

func requestDestinationClass(w http.ResponseWriter, r *http.Request, bucket *metadata.Bucket) (string, bool) {
	if len(r.Header.Values(storageClassHeader)) != 0 && !requireSignedHeader(w, r, storageClassHeader) {
		return "", false
	}
	class, err := parseStorageClass(r)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidStorageClass, messageInvalidStorageClass)
		return "", false
	}
	if r.Header.Get(storageClassHeader) == "" && r.URL.Query().Get(storageClassHeader) == "" &&
		bucket.DefaultStorageClass != "" {
		return bucket.DefaultStorageClass, true
	}
	return class, true
}

func (h *ObjectHandlers) multipartStorage(w http.ResponseWriter, r *http.Request, upload *metadata.MultipartUpload) (storage.DiskEngine, bool) {
	store, err := storage.ForTarget(h.Storage, upload.StorageTarget)
	if err != nil {
		h.writeStorageMutationError(w, r, err, upload.BucketName, upload.Key, "")
		return nil, false
	}
	return store, true
}
