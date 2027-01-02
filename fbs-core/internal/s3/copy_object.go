package s3

import (
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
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
	if source.versionID != "" {
		h.NotImplemented(w, r)
		return
	}

	// Copy requires get on source and put on destination (both checks always).
	if !h.ensureBucketAction(w, r, source.bucketName, iam.ActionGetObject, source.key, "") {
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

	sourceObject, err := h.Objects.GetByKey(r.Context(), source.bucketName, source.key)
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
	if source.bucketName == destinationBucket && source.key == destinationKey &&
		(directive == "" || directive == "COPY") && class == sourceObject.EffectiveStorageClass() {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "This copy request is illegal because it is trying to copy an object to itself without changing the object's metadata or storage class.")
		return
	}

	sourceFile, err := h.openStoredObject(r.Context(), sourceObject)
	if err != nil {
		mapAuthenticatedStorageReadError(w, r, h, err, sourceObject)
		return
	}
	defer sourceFile.Close()

	contentType, ok := copyObjectContentType(r, sourceObject.ContentType)
	if !ok {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	storagePath, size, err := storage.WriteForClass(r.Context(), h.Storage, class, destinationBucket, destinationKey, sourceFile)
	if err != nil {
		h.writeStorageMutationError(w, r, err, destinationBucket, destinationKey, "")
		return
	}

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
	}
	replacedPath, err := h.Objects.Replace(r.Context(), destinationObject, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
	if err != nil {
		h.logError("create copied object metadata", err, destinationBucket, destinationKey, storagePath)
		h.deleteStoredFile(storagePath, "discard failed object copy", destinationBucket, destinationKey)
		h.writeObjectReplaceError(w, r, err)
		return
	}
	h.recordActivity(r, metadata.ActivityCopyObject, destinationBucket, destinationKey, size, destinationObject.ETag)

	if replacedPath != "" && replacedPath != storagePath {
		h.deleteStoredFile(replacedPath, "delete old object backing file after copy", destinationBucket, destinationKey)
	}

	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("ETag", quoteETag(destinationObject.ETag))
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
