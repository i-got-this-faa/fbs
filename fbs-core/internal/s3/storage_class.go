package s3

import (
	"errors"
	"net/http"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

const storageClassHeader = "x-amz-storage-class"

var errInvalidStorageClass = errors.New("invalid storage class")

// SigV4 presigners can hoist x-amz-storage-class into the signed query.
func parseStorageClass(r *http.Request) (string, error) {
	header := r.Header.Values(storageClassHeader)
	query := r.URL.Query()[storageClassHeader]
	if len(header)+len(query) == 0 {
		return metadata.StorageClassStandard, nil
	}
	if len(header) > 1 || len(query) > 1 || len(header) == 1 && len(query) == 1 && header[0] != query[0] {
		return "", errInvalidStorageClass
	}
	class := ""
	if len(header) == 1 {
		class = header[0]
	} else {
		class = query[0]
	}
	switch class {
	case metadata.StorageClassStandard, metadata.StorageClassStandardIA:
		return class, nil
	default:
		return "", errInvalidStorageClass
	}
}
