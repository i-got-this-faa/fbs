package s3

import (
	"encoding/xml"
	"net/http"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

// CreateMultipartUpload handles POST /{bucket}/{key}?uploads.
func (h *ObjectHandlers) CreateMultipartUpload(w http.ResponseWriter, r *http.Request) {
	if h.rejectUnsupportedWriteHeaders(w, r) {
		return
	}
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutObject, key, "")
	if !ok {
		return
	}
	if err := storage.ValidateKey(key); err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	class, ok := requestDestinationClass(w, r, bucket)
	if !ok {
		return
	}
	target := storage.TargetForClass(h.Storage, class)
	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// Read the x-amz-checksum-algorithm header if provided.
	checksumAlgo := strings.TrimSpace(r.Header.Get("x-amz-checksum-algorithm"))
	switch checksumAlgo {
	case "SHA256", "SHA1", "CRC32", "CRC32C", "CRC64NVME", "":
		// valid values
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
		return
	}

	tags, err := parseTaggingHeader(r.Header.Get("x-amz-tagging"))
	if err != nil {
		writeTagValidationError(w, r, err)
		return
	}
	lockHeaders, ok := h.parseObjectLockWriteHeaders(w, r, bucket)
	if !ok {
		return
	}
	aclJSON, ok := h.parseWriteObjectACL(w, r, bucket)
	if !ok {
		return
	}
	enc, ok := h.parseWriteEncryption(w, r, bucket)
	if !ok {
		return
	}

	upload := &metadata.MultipartUpload{
		ID:                 h.newID(),
		BucketName:         bucketName,
		Key:                key,
		ContentType:        contentType,
		ContentEncoding:    strings.TrimSpace(r.Header.Get("Content-Encoding")),
		ContentDisposition: strings.TrimSpace(r.Header.Get("Content-Disposition")),
		ContentLanguage:    strings.TrimSpace(r.Header.Get("Content-Language")),
		CacheControl:       strings.TrimSpace(r.Header.Get("Cache-Control")),
		Expires:            strings.TrimSpace(r.Header.Get("Expires")),
		StorageClass:       class,
		StorageTarget:      target,
		ChecksumAlgorithm:  checksumAlgo,
		Status:             metadata.MultipartUploadStatusActive,
		CreatedAt:          h.now(),
		UserMetadata:       parseMetadataHeaders(r),
		Tags:               tags,
		RetentionMode:      lockHeaders.retentionMode,
		RetainUntilDate:    lockHeaders.retainUntilDate,
		LegalHoldStatus:    lockHeaders.legalHoldStatus,
		ACLJSON:            aclJSON,
		SSEAlgorithm:       enc.algorithm,
		SSEKeyMD5:          enc.keyMD5,
		SSEEncryptedDEK:    enc.encryptedDEK,
	}
	if err := h.MultipartUploads.Create(r.Context(), upload); err != nil {
		h.logError("create multipart upload", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	w.Header().Set("Content-Type", "application/xml")
	setEncryptionWriteResponseHeaders(w, enc)
	if checksumAlgo != "" {
		w.Header().Set("x-amz-checksum-algorithm", checksumAlgo)
	}
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(InitiateMultipartUploadResult{
		Bucket:            bucketName,
		Key:               key,
		UploadID:          upload.ID,
		ChecksumAlgorithm: checksumAlgo,
		Xmlns:             "http://s3.amazonaws.com/doc/2006-03-01/",
	})
}
