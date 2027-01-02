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

var unsupportedACLGrantHeaders = []string{
	"x-amz-grant-read",
	"x-amz-grant-write",
	"x-amz-grant-read-acp",
	"x-amz-grant-write-acp",
	"x-amz-grant-full-control",
}

var unsupportedTaggingHeaders = []string{
	"x-amz-tagging",
	"x-amz-tagging-directive",
}

var unsupportedObjectLockHeaders = []string{
	"x-amz-bucket-object-lock-enabled",
	"x-amz-object-lock-mode",
	"x-amz-object-lock-retain-until-date",
	"x-amz-object-lock-legal-hold",
	"x-amz-bypass-governance-retention",
}

func hasAnyHeader(r *http.Request, names []string) bool {
	for _, name := range names {
		if strings.TrimSpace(r.Header.Get(name)) != "" {
			return true
		}
	}
	return false
}

func hasUnsupportedACLHeader(r *http.Request) bool {
	if acl := strings.TrimSpace(r.Header.Get("x-amz-acl")); acl != "" && !strings.EqualFold(acl, "private") {
		return true
	}
	return hasAnyHeader(r, unsupportedACLGrantHeaders)
}

// rejectUnsupportedWriteHeaders returns true and writes 501 NotImplemented when
// a write request asks for SSE, non-private ACLs, tagging, or Object Lock.
func (h *ObjectHandlers) rejectUnsupportedWriteHeaders(w http.ResponseWriter, r *http.Request) bool {
	if hasAnyHeader(r, unsupportedEncryptionHeaders) ||
		hasUnsupportedACLHeader(r) ||
		hasAnyHeader(r, unsupportedTaggingHeaders) ||
		hasAnyHeader(r, unsupportedObjectLockHeaders) {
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

// rejectUnsupportedDeleteHeaders returns true and writes 501 NotImplemented
// when a DELETE request uses Object Lock bypass headers before lock exists.
func (h *ObjectHandlers) rejectUnsupportedDeleteHeaders(w http.ResponseWriter, r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("x-amz-bypass-governance-retention")) != "" {
		h.NotImplemented(w, r)
		return true
	}
	return false
}
