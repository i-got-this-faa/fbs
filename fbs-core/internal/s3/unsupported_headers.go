package s3

import (
	"net/http"
	"strings"
)

var unsupportedEncryptionHeaders = []string{
	"x-amz-server-side-encryption",
	"x-amz-server-side-encryption-aws-kms-key-id",
	"x-amz-server-side-encryption-context",
	"x-amz-server-side-encryption-bucket-key-enabled",
	"x-amz-server-side-encryption-customer-algorithm",
	"x-amz-server-side-encryption-customer-key",
	"x-amz-server-side-encryption-customer-key-md5",
	"x-amz-copy-source-server-side-encryption-customer-algorithm",
	"x-amz-copy-source-server-side-encryption-customer-key",
	"x-amz-copy-source-server-side-encryption-customer-key-md5",
}

var unsupportedSSECHeaders = []string{
	"x-amz-server-side-encryption-customer-algorithm",
	"x-amz-server-side-encryption-customer-key",
	"x-amz-server-side-encryption-customer-key-md5",
}

func hasAnyHeader(r *http.Request, names []string) bool {
	for _, name := range names {
		if strings.TrimSpace(r.Header.Get(name)) != "" {
			return true
		}
	}
	return false
}

// rejectUnsupportedWriteHeaders returns true and writes 501 NotImplemented when
// a write request asks for SSE before encryption is implemented.
func (h *ObjectHandlers) rejectUnsupportedWriteHeaders(w http.ResponseWriter, r *http.Request) bool {
	if hasAnyHeader(r, unsupportedEncryptionHeaders) {
		h.NotImplemented(w, r)
		return true
	}
	return false
}

// rejectUnsupportedReadHeaders returns true and writes 501 NotImplemented when
// a GET/HEAD request supplies SSE-C headers before encryption is implemented.
func (h *ObjectHandlers) rejectUnsupportedReadHeaders(w http.ResponseWriter, r *http.Request) bool {
	if hasAnyHeader(r, unsupportedSSECHeaders) {
		h.NotImplemented(w, r)
		return true
	}
	return false
}
