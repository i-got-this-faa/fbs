package s3

import (
	"net/http"
	"strings"
)

var unsupportedKMSHeaders = []string{
	"x-amz-server-side-encryption-aws-kms-key-id",
	"x-amz-server-side-encryption-context",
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
// a write request asks for AWS KMS encryption (SSE-S3 AES256 and SSE-C are supported).
func (h *ObjectHandlers) rejectUnsupportedWriteHeaders(w http.ResponseWriter, r *http.Request) bool {
	sse := strings.TrimSpace(r.Header.Get("x-amz-server-side-encryption"))
	if strings.EqualFold(sse, "aws:kms") || strings.EqualFold(sse, "aws:kms:dsse") || hasAnyHeader(r, unsupportedKMSHeaders) {
		h.NotImplemented(w, r)
		return true
	}
	return false
}
