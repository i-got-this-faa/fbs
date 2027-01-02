package s3

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3crypto"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

type copyObjectResult struct {
	XMLName      xml.Name `xml:"CopyObjectResult"`
	LastModified string   `xml:"LastModified"`
	ETag         string   `xml:"ETag"`
}

type copySource struct {
	bucketName string
	key        string
	versionID  string
}

func (h *ObjectHandlers) CopyObject(w http.ResponseWriter, r *http.Request) {
	if h.rejectUnsupportedWriteHeaders(w, r) {
		return
	}
	destinationBucket, destinationKey := objectRouteParams(r)
	if destinationKey == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	if !requireSignedHeader(w, r, "x-amz-copy-source") {
		return
	}
	if r.Header.Get("x-amz-metadata-directive") != "" && !requireSignedHeader(w, r, "x-amz-metadata-directive") {
		return
	}

	source, err := parseCopySource(r.Header.Get("x-amz-copy-source"))
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	// Copy requires get on source and put on destination (both checks always).
	sourceBucket, ok := h.loadBucketForAction(w, r, source.bucketName, iam.ActionGetObject, source.key, "")
	if !ok {
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, destinationBucket, iam.ActionPutObject, destinationKey, "")
	if !ok {
		return
	}
	class, ok := requestDestinationClass(w, r, bucket)
	if !ok {
		return
	}

	var sourceObject *metadata.Object
	if source.versionID != "" && h.Versions != nil {
		sourceObject, err = h.Versions.GetVersion(r.Context(), source.bucketName, source.key, source.versionID)
		if errors.Is(err, metadata.ErrObjectNotFound) {
			WriteS3Error(w, r, http.StatusNotFound, codeNoSuchVersion, "The specified version does not exist.")
			return
		}
		if err == nil && sourceObject.IsDeleteMarker {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "The source of a copy request may not specifically refer to a delete marker by version id.")
			return
		}
	} else {
		sourceObject, err = h.Objects.GetByKey(r.Context(), source.bucketName, source.key)
	}
	if errors.Is(err, metadata.ErrObjectNotFound) {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
		return
	}
	if err != nil {
		h.logError("load source object", err, source.bucketName, source.key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	directive := strings.ToUpper(strings.TrimSpace(r.Header.Get("x-amz-metadata-directive")))
	taggingDirective := strings.ToUpper(strings.TrimSpace(r.Header.Get("x-amz-tagging-directive")))
	var tags map[string]string
	switch taggingDirective {
	case "", "COPY":
		tags = sourceObject.Tags
	case "REPLACE":
		tags, err = parseTaggingHeader(r.Header.Get("x-amz-tagging"))
		if err != nil {
			writeTagValidationError(w, r, err)
			return
		}
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Invalid x-amz-tagging-directive value.")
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
	srcKey, ok := h.resolveReadEncryptionKey(w, r, sourceObject, true)
	if !ok {
		return
	}
	destEnc, ok := h.parseWriteEncryption(w, r, bucket)
	if !ok {
		return
	}

	if source.bucketName == destinationBucket && source.key == destinationKey && source.versionID == "" &&
		(directive == "" || directive == "COPY") && (taggingDirective == "" || taggingDirective == "COPY") &&
		class == sourceObject.EffectiveStorageClass() && destEnc.algorithm == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "This copy request is illegal because it is trying to copy an object to itself without changing the object's metadata or storage class.")
		return
	}

	sourceFile, err := h.openDecryptedObject(r.Context(), sourceObject, srcKey)
	if err != nil {
		if isDecryptAuthError(err) {
			WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
			return
		}
		mapAuthenticatedStorageReadError(w, r, h, err, sourceObject)
		return
	}
	defer sourceFile.Close()

	contentType, ok := copyObjectContentType(r, sourceObject.ContentType)
	if !ok {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	counted := &byteCountReader{r: sourceFile}
	var writeStream io.Reader = counted
	if len(destEnc.rawKey) > 0 {
		writeStream, err = s3crypto.NewEncryptReader(counted, destEnc.rawKey)
		if err != nil {
			h.logError("init copy encryption", err, destinationBucket, destinationKey, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
	}

	storagePath, _, err := storage.WriteForClass(r.Context(), h.Storage, class, destinationBucket, destinationKey, writeStream)
	if err != nil {
		h.writeStorageMutationError(w, r, err, destinationBucket, destinationKey, "")
		return
	}
	size := counted.n

	now := h.now()

	// Determine metadata: COPY inherits from source, REPLACE parses from request.
	var (
		userMeta           map[string]string
		contentEncoding    string
		contentDisposition string
		contentLanguage    string
		cacheControl       string
		expires            string
	)
	switch directive {
	case "", "COPY":
		userMeta = sourceObject.UserMetadata
		contentEncoding = sourceObject.ContentEncoding
		contentDisposition = sourceObject.ContentDisposition
		contentLanguage = sourceObject.ContentLanguage
		cacheControl = sourceObject.CacheControl
		expires = sourceObject.Expires
	case "REPLACE":
		userMeta = parseMetadataHeaders(r)
		contentEncoding = strings.TrimSpace(r.Header.Get("Content-Encoding"))
		contentDisposition = strings.TrimSpace(r.Header.Get("Content-Disposition"))
		contentLanguage = strings.TrimSpace(r.Header.Get("Content-Language"))
		cacheControl = strings.TrimSpace(r.Header.Get("Cache-Control"))
		expires = strings.TrimSpace(r.Header.Get("Expires"))
	}

	destinationObject := &metadata.Object{
		ID:                 h.newID(),
		BucketName:         destinationBucket,
		Key:                destinationKey,
		Size:               size,
		ETag:               sourceObject.ETag,
		ContentType:        contentType,
		ContentEncoding:    contentEncoding,
		ContentDisposition: contentDisposition,
		ContentLanguage:    contentLanguage,
		CacheControl:       cacheControl,
		Expires:            expires,
		StorageClass:       class,
		ChecksumCRC32:      sourceObject.ChecksumCRC32,
		ChecksumCRC32C:     sourceObject.ChecksumCRC32C,
		ChecksumCRC64NVME:  sourceObject.ChecksumCRC64NVME,
		ChecksumSHA1:       sourceObject.ChecksumSHA1,
		ChecksumSHA256:     sourceObject.ChecksumSHA256,
		StoragePath:        storagePath,
		CreatedAt:          now,
		UpdatedAt:          now,
		UserMetadata:       userMeta,
		Tags:               tags,
		RetentionMode:      lockHeaders.retentionMode,
		RetainUntilDate:    lockHeaders.retainUntilDate,
		LegalHoldStatus:    lockHeaders.legalHoldStatus,
		ACLJSON:            aclJSON,
		SSEAlgorithm:       destEnc.algorithm,
		SSEKeyMD5:          destEnc.keyMD5,
		SSEEncryptedDEK:    destEnc.encryptedDEK,
	}
	if bucket.VersioningStatus == metadata.VersioningEnabled && len(matchingReplicationRules(bucket, destinationKey)) > 0 {
		destinationObject.ReplicationStatus = replicationStatusPending
	}
	var replacedPath string
	if h.Versions != nil && bucket.VersioningStatus != "" {
		replacedPath, err = h.Versions.PutVersion(r.Context(), bucket, destinationObject, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
	} else {
		replacedPath, err = h.Objects.Replace(r.Context(), destinationObject, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
	}
	if err != nil {
		h.logError("create copied object metadata", err, destinationBucket, destinationKey, storagePath)
		h.deleteStoredFile(storagePath, "discard failed object copy", destinationBucket, destinationKey)
		h.writeObjectReplaceError(w, r, err)
		return
	}
	h.recordActivity(r, metadata.ActivityCopyObject, destinationBucket, destinationKey, size, destinationObject.ETag)
	h.emitBucketNotification(bucket, "s3:ObjectCreated:Copy", destinationObject)
	h.triggerReplication(bucket, destinationObject)

	if replacedPath != "" && replacedPath != storagePath {
		h.deleteStoredFile(replacedPath, "delete old object backing file after copy", destinationBucket, destinationKey)
	}

	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("ETag", quoteETag(destinationObject.ETag))
	setEncryptionWriteResponseHeaders(w, destEnc)
	if sourceBucket.VersioningStatus != "" {
		w.Header().Set("x-amz-copy-source-version-id", sourceObject.EffectiveVersionID())
	}
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", destinationObject.EffectiveVersionID())
	}
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(copyObjectResult{
		LastModified: now.Format("2006-01-02T15:04:05.000Z"),
		ETag:         quoteETag(destinationObject.ETag),
	})
}

func parseCopySource(value string) (copySource, error) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(value), "/")
	if trimmed == "" {
		return copySource{}, errors.New("missing copy source")
	}

	pathPart, rawQuery, _ := strings.Cut(trimmed, "?")
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return copySource{}, err
	}

	bucketPart, keyPart, ok := strings.Cut(pathPart, "/")
	if !ok || bucketPart == "" || keyPart == "" {
		return copySource{}, errors.New("invalid copy source")
	}

	bucketName, err := url.PathUnescape(bucketPart)
	if err != nil {
		return copySource{}, err
	}
	key, err := url.PathUnescape(keyPart)
	if err != nil {
		return copySource{}, err
	}

	return copySource{
		bucketName: bucketName,
		key:        key,
		versionID:  query.Get("versionId"),
	}, nil
}

func copyObjectContentType(r *http.Request, sourceContentType string) (string, bool) {
	directive := strings.ToUpper(strings.TrimSpace(r.Header.Get("x-amz-metadata-directive")))
	switch directive {
	case "", "COPY":
		return sourceContentType, true
	case "REPLACE":
		contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		return contentType, true
	default:
		return "", false
	}
}
