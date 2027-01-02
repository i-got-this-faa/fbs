package s3

import (
	"net/http"
	"net/url"
)

// unsupportedBucketSubresources lists S3 bucket query subresources that are not
// implemented (AWS-only cloud services). Checking this set before falling
// through prevents destructive wrong answers on unsupported APIs.
var unsupportedBucketSubresources = []string{
	"accelerate",
	"analytics",
	"attributes",
	"intelligent-tiering",
	"inventory",
	"legal-hold",
	"metadataTable",
	"metrics",
	"requestPayment",
	"retention",
	"select",
	"torrent",
}

// unsupportedObjectSubresources lists S3 object query subresources that are not
// implemented (AWS-only services) so GET/HEAD/PUT/POST/DELETE never fall through.
var unsupportedObjectSubresources = []string{
	"select",
	"torrent",
}

func hasAnyQueryKey(query url.Values, keys []string) bool {
	for _, key := range keys {
		if query.Has(key) {
			return true
		}
	}
	return false
}

func hasUnsupportedBucketSubresource(query url.Values) bool {
	return hasAnyQueryKey(query, unsupportedBucketSubresources)
}

func hasUnsupportedObjectSubresource(query url.Values) bool {
	return hasAnyQueryKey(query, unsupportedObjectSubresources)
}

func (h *ObjectHandlers) DispatchBucketGet(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	switch {
	case query.Has("lifecycle"):
		h.bucketLifecycle(w, r)
		return
	case query.Has("versioning"):
		h.GetBucketVersioning(w, r)
		return
	case query.Has("tagging"):
		h.GetBucketTagging(w, r)
		return
	case query.Has("object-lock"):
		h.GetObjectLockConfiguration(w, r)
		return
	case query.Has("policy"):
		h.GetBucketPolicy(w, r)
		return
	case query.Has("policyStatus"):
		h.GetBucketPolicyStatus(w, r)
		return
	case query.Has("publicAccessBlock"):
		h.GetPublicAccessBlock(w, r)
		return
	case query.Has("ownershipControls"):
		h.GetBucketOwnershipControls(w, r)
		return
	case query.Has("acl"):
		h.GetBucketACL(w, r)
		return
	case query.Has("cors"):
		h.GetBucketCORS(w, r)
		return
	case query.Has("encryption"):
		h.GetBucketEncryption(w, r)
		return
	case query.Has("notification"):
		h.GetBucketNotification(w, r)
		return
	case query.Has("website"):
		h.GetBucketWebsite(w, r)
		return
	case query.Has("logging"):
		h.GetBucketLogging(w, r)
		return
	case query.Has("replication"):
		h.GetBucketReplication(w, r)
		return
	}
	if hasUnsupportedBucketSubresource(query) || query.Has("delete") || query.Has("uploadId") {
		h.NotImplemented(w, r)
		return
	}
	switch {
	case query.Has("versions"):
		h.ListObjectVersions(w, r)
	case query.Has("uploads"):
		h.ListMultipartUploads(w, r)
	case query.Has("location"):
		h.GetBucketLocation(w, r)
	case query.Get("list-type") == "2":
		h.ListObjectsV2(w, r)
	case query.Get("list-type") == "" || query.Get("list-type") == "1":
		h.ListObjectsV1(w, r)
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
	}
}

func (h *ObjectHandlers) DispatchBucketHead(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if hasUnsupportedBucketSubresource(query) ||
		query.Has("lifecycle") || query.Has("versioning") || query.Has("tagging") ||
		query.Has("object-lock") || query.Has("policy") || query.Has("policyStatus") ||
		query.Has("publicAccessBlock") || query.Has("ownershipControls") ||
		query.Has("acl") || query.Has("cors") || query.Has("encryption") ||
		query.Has("notification") || query.Has("website") || query.Has("logging") ||
		query.Has("replication") || query.Has("versions") || query.Has("uploads") ||
		query.Has("location") || query.Has("delete") || query.Has("uploadId") {
		h.NotImplemented(w, r)
		return
	}
	h.HeadBucket(w, r)
}

func (h *ObjectHandlers) DispatchBucketPut(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	switch {
	case query.Has("lifecycle"):
		h.bucketLifecycle(w, r)
		return
	case query.Has("versioning"):
		h.PutBucketVersioning(w, r)
		return
	case query.Has("tagging"):
		h.PutBucketTagging(w, r)
		return
	case query.Has("object-lock"):
		h.PutObjectLockConfiguration(w, r)
		return
	case query.Has("policy"):
		h.PutBucketPolicy(w, r)
		return
	case query.Has("publicAccessBlock"):
		h.PutPublicAccessBlock(w, r)
		return
	case query.Has("ownershipControls"):
		h.PutBucketOwnershipControls(w, r)
		return
	case query.Has("acl"):
		h.PutBucketACL(w, r)
		return
	case query.Has("cors"):
		h.PutBucketCORS(w, r)
		return
	case query.Has("encryption"):
		h.PutBucketEncryption(w, r)
		return
	case query.Has("notification"):
		h.PutBucketNotification(w, r)
		return
	case query.Has("website"):
		h.PutBucketWebsite(w, r)
		return
	case query.Has("logging"):
		h.PutBucketLogging(w, r)
		return
	case query.Has("replication"):
		h.PutBucketReplication(w, r)
		return
	}
	if hasUnsupportedBucketSubresource(query) ||
		query.Has("policyStatus") ||
		query.Has("uploads") || query.Has("uploadId") || query.Has("delete") ||
		query.Has("versions") || query.Has("location") {
		h.NotImplemented(w, r)
		return
	}
	h.CreateBucket(w, r)
}

func (h *ObjectHandlers) DispatchBucketPost(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	switch {
	case query.Has("delete"):
		// AWS DeleteObjects: POST /{bucket}?delete
		h.DeleteObjects(w, r)
	case IsBrowserPostUpload(r):
		h.PostObject(w, r)
	case hasUnsupportedBucketSubresource(query) ||
		query.Has("uploads") || query.Has("uploadId") || query.Has("lifecycle") ||
		query.Has("versioning") || query.Has("tagging") || query.Has("object-lock") ||
		query.Has("policy") || query.Has("policyStatus") || query.Has("publicAccessBlock") ||
		query.Has("ownershipControls") || query.Has("acl") || query.Has("cors") ||
		query.Has("encryption") || query.Has("notification") || query.Has("website") ||
		query.Has("logging") || query.Has("replication") ||
		query.Has("versions") || query.Has("location"):
		h.NotImplemented(w, r)
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
	}
}

func (h *ObjectHandlers) DispatchBucketDelete(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	switch {
	case query.Has("lifecycle"):
		h.bucketLifecycle(w, r)
		return
	case query.Has("tagging"):
		h.DeleteBucketTagging(w, r)
		return
	case query.Has("policy"):
		h.DeleteBucketPolicy(w, r)
		return
	case query.Has("publicAccessBlock"):
		h.DeletePublicAccessBlock(w, r)
		return
	case query.Has("ownershipControls"):
		h.DeleteBucketOwnershipControls(w, r)
		return
	case query.Has("cors"):
		h.DeleteBucketCORS(w, r)
		return
	case query.Has("encryption"):
		h.DeleteBucketEncryption(w, r)
		return
	case query.Has("website"):
		h.DeleteBucketWebsite(w, r)
		return
	case query.Has("replication"):
		h.DeleteBucketReplication(w, r)
		return
	}
	switch {
	case hasUnsupportedBucketSubresource(query) ||
		query.Has("versioning") || query.Has("object-lock") ||
		query.Has("policyStatus") || query.Has("acl") ||
		query.Has("notification") || query.Has("logging") ||
		query.Has("uploads") || query.Has("uploadId") ||
		query.Has("versions") || query.Has("location"):
		h.NotImplemented(w, r)
	case query.Has("delete"):
		// Non-standard verb: fbs-web sends DeleteObjects as DELETE /{bucket}?delete.
		h.DeleteObjects(w, r)
	default:
		h.DeleteBucket(w, r)
	}
}

func (h *ObjectHandlers) DispatchObjectGet(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if hasUnsupportedObjectSubresource(query) || query.Has("uploads") || query.Has("restore") {
		h.NotImplemented(w, r)
		return
	}
	switch {
	case query.Has("tagging"):
		h.GetObjectTagging(w, r)
	case query.Has("retention"):
		h.GetObjectRetention(w, r)
	case query.Has("legal-hold"):
		h.GetObjectLegalHold(w, r)
	case query.Has("acl"):
		h.GetObjectACL(w, r)
	case query.Has("uploadId"):
		h.ListParts(w, r)
	case query.Has("attributes"):
		h.GetObjectAttributes(w, r)
	default:
		h.GetObject(w, r)
	}
}

func (h *ObjectHandlers) DispatchObjectHead(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if hasUnsupportedObjectSubresource(query) ||
		query.Has("tagging") || query.Has("retention") || query.Has("legal-hold") || query.Has("acl") ||
		query.Has("uploadId") || query.Has("attributes") ||
		query.Has("uploads") || query.Has("restore") {
		h.NotImplemented(w, r)
		return
	}
	h.HeadObject(w, r)
}

func (h *ObjectHandlers) DispatchObjectPut(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if hasUnsupportedObjectSubresource(query) ||
		query.Has("uploads") || query.Has("attributes") || query.Has("restore") {
		h.NotImplemented(w, r)
		return
	}
	switch {
	case query.Has("tagging"):
		h.PutObjectTagging(w, r)
		return
	case query.Has("retention"):
		h.PutObjectRetention(w, r)
		return
	case query.Has("legal-hold"):
		h.PutObjectLegalHold(w, r)
		return
	case query.Has("acl"):
		h.PutObjectACL(w, r)
		return
	}
	if query.Has("versionId") {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	if query.Has("uploadId") || query.Has("partNumber") {
		h.DispatchPut(w, r)
		return
	}
	if r.Header.Get("x-amz-copy-source") != "" {
		h.CopyObject(w, r)
		return
	}
	h.PutObject(w, r)
}

func (h *ObjectHandlers) DispatchObjectDelete(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if hasUnsupportedObjectSubresource(query) ||
		query.Has("retention") || query.Has("legal-hold") || query.Has("acl") ||
		query.Has("uploads") || query.Has("attributes") || query.Has("restore") {
		h.NotImplemented(w, r)
		return
	}
	if query.Has("tagging") {
		h.DeleteObjectTagging(w, r)
		return
	}
	if query.Has("uploadId") {
		h.DispatchDelete(w, r)
		return
	}
	h.DeleteObject(w, r)
}

// DispatchPut routes PUT requests to either PutObject or UploadPart.
func (h *ObjectHandlers) DispatchPut(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	hasUploadID := q.Has("uploadId")
	hasPartNumber := q.Has("partNumber")
	if hasUploadID && hasPartNumber && q.Get("uploadId") != "" && q.Get("partNumber") != "" {
		if r.Header.Get("x-amz-copy-source") != "" {
			h.UploadPartCopy(w, r)
			return
		}
		h.UploadPart(w, r)
		return
	}
	if hasUploadID || hasPartNumber {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	if r.Header.Get("x-amz-copy-source") != "" {
		h.CopyObject(w, r)
		return
	}
	h.PutObject(w, r)
}

// DispatchPost routes POST requests to either CreateMultipartUpload or CompleteMultipartUpload.
func (h *ObjectHandlers) DispatchPost(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if hasUnsupportedObjectSubresource(q) ||
		q.Has("tagging") || q.Has("retention") || q.Has("legal-hold") || q.Has("acl") || q.Has("attributes") {
		h.NotImplemented(w, r)
		return
	}
	if q.Has("restore") {
		h.RestoreObject(w, r)
		return
	}
	if q.Has("uploads") {
		h.CreateMultipartUpload(w, r)
		return
	}
	if q.Get("uploadId") != "" {
		h.CompleteMultipartUpload(w, r)
		return
	}
	WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
}

// DispatchDelete routes DELETE requests to either DeleteObject or AbortMultipartUpload.
func (h *ObjectHandlers) DispatchDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Has("uploadId") {
		if q.Get("uploadId") == "" {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
			return
		}
		h.AbortMultipartUpload(w, r)
		return
	}
	h.DeleteObject(w, r)
}
