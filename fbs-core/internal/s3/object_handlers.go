package s3

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/archive"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/go-chi/chi/v5"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/authz"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/publicread"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3crypto"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

type ObjectHandlers struct {
	Lifecycle         *metadata.LifecycleRepository
	Versions          *metadata.VersionRepository
	OnlineTransitions bool
	Users                  metadata.UserRepository
	SigV4Users             metadata.SigV4UserRepository
	DisableSigV2           bool
	DefaultObjectOwnership string
	EncryptionKey          []byte
	WebhookClient          *http.Client
	SyncReplication        bool
	Buckets                metadata.BucketRepository
	Objects           metadata.ObjectRepository
	Activity          metadata.ActivityRepository
	MultipartUploads  metadata.MultipartUploadRepository
	Grants            metadata.GrantRepository
	Authz             *authz.Evaluator
	Storage           storage.DiskEngine
	Now               func() time.Time
	NewID             func() string
	Logger            *slog.Logger
	S3CacheControl    string
	WriteTimeout      time.Duration // zero leaves the server's write deadline unchanged
	PublicReadSigner  *publicread.Signer
	ShareLinks        metadata.ShareLinkRepository
	Drive             driveObjectReader
	MinPartSize       int64 // zero means default 5 MiB

	ArchiveCache    *archive.Cache
	ArchiveChecksum func(context.Context, *metadata.Object) (string, error)
	ArchiveObject   func(*metadata.Object) bool
	StageArchive    func(context.Context, string, io.Reader, int64) error
	RetrieveArchive func(context.Context, *metadata.Object) (io.ReadCloser, error)

	uploadLocksMu sync.Mutex
	uploadLocks   map[string]*uploadLock

	completedMu    sync.Mutex
	completedMap   map[string]completedUploadRecord
	completedOrder []string

	accessLogMu  sync.Mutex
	accessLogBuf []bufferedAccessLog
}

type byteCountReader struct {
	r io.Reader
	n int64
}

func (c *byteCountReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

type completedUploadRecord struct {
	bucketName string
	key        string
	partsKey   string
	versionID  string
	result     CompleteMultipartUploadResult
}

func (h *ObjectHandlers) recordCompletedUpload(uploadID, bucketName, key, partsKey, versionID string, res CompleteMultipartUploadResult) {
	const maxCompletedCache = 256
	h.completedMu.Lock()
	defer h.completedMu.Unlock()
	if h.completedMap == nil {
		h.completedMap = make(map[string]completedUploadRecord, maxCompletedCache)
	}
	if _, exists := h.completedMap[uploadID]; !exists {
		if len(h.completedOrder) >= maxCompletedCache {
			evict := h.completedOrder[0]
			h.completedOrder = h.completedOrder[1:]
			delete(h.completedMap, evict)
		}
		h.completedOrder = append(h.completedOrder, uploadID)
	}
	h.completedMap[uploadID] = completedUploadRecord{
		bucketName: bucketName,
		key:        key,
		partsKey:   partsKey,
		versionID:  versionID,
		result:     res,
	}
}

func (h *ObjectHandlers) hasCompletedUpload(uploadID, bucketName, key string) bool {
	h.completedMu.Lock()
	defer h.completedMu.Unlock()
	rec, ok := h.completedMap[uploadID]
	return ok && rec.bucketName == bucketName && rec.key == key
}

func (h *ObjectHandlers) lookupCompletedUpload(uploadID, bucketName, key, partsKey string) (CompleteMultipartUploadResult, string, bool) {
	h.completedMu.Lock()
	defer h.completedMu.Unlock()
	rec, ok := h.completedMap[uploadID]
	if !ok || rec.bucketName != bucketName || rec.key != key || rec.partsKey != partsKey {
		return CompleteMultipartUploadResult{}, "", false
	}
	return rec.result, rec.versionID, true
}

// parseMetadataHeaders extracts x-amz-meta-* headers from the request.
// It returns the metadata with lowercased keys, matching AWS S3 conventions.
func parseMetadataHeaders(r *http.Request) map[string]string {
	meta := make(map[string]string)
	const prefix = "x-amz-meta-"
	for key, vals := range r.Header {
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, prefix) {
			name := lower[len(prefix):]
			if len(vals) > 0 {
				meta[name] = vals[0]
			}
		}
	}
	if len(meta) == 0 {
		return nil
	}
	return meta
}

type uploadLock struct {
	mu   sync.Mutex
	refs int
}

func (h *ObjectHandlers) acquireUploadLock(uploadID string) func() {
	h.uploadLocksMu.Lock()
	if h.uploadLocks == nil {
		h.uploadLocks = make(map[string]*uploadLock)
	}
	lock := h.uploadLocks[uploadID]
	if lock == nil {
		lock = &uploadLock{}
		h.uploadLocks[uploadID] = lock
	}
	lock.refs++
	h.uploadLocksMu.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()

		h.uploadLocksMu.Lock()
		lock.refs--
		if lock.refs == 0 && h.uploadLocks[uploadID] == lock {
			delete(h.uploadLocks, uploadID)
		}
		h.uploadLocksMu.Unlock()
	}
}

func (h *ObjectHandlers) PutObject(w http.ResponseWriter, r *http.Request) {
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
	storageClass, ok := requestDestinationClass(w, r, bucket)
	if !ok {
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

	pipeline, err := newChecksumPipeline(r)
	if err != nil {
		if errors.Is(err, errInvalidDigest) {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidDigest, messageInvalidDigest)
			return
		}
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	var bodyReader io.Reader = r.Body
	var chunked *awsChunkedReader
	if isAWSChunkedRequest(r) {
		chunked, err = newAWSChunkedReader(r)
		if err != nil {
			if errors.Is(err, errChunkSignatureFailed) {
				WriteS3Error(w, r, http.StatusForbidden, codeSignatureDoesNotMatch, "The request signature we calculated does not match the signature you provided.")
				return
			}
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
			return
		}
		bodyReader = chunked
	}

	counted := &byteCountReader{r: pipeline.Reader(bodyReader)}
	var writeStream io.Reader = counted
	if len(enc.rawKey) > 0 {
		writeStream, err = s3crypto.NewEncryptReader(counted, enc.rawKey)
		if err != nil {
			h.logError("init object encryption", err, bucketName, key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
	}

	storagePath, _, err := storage.WriteForClass(r.Context(), h.Storage, storageClass, bucketName, key, writeStream)
	if err != nil {
		if errors.Is(err, errChunkSignatureFailed) {
			WriteS3Error(w, r, http.StatusForbidden, codeSignatureDoesNotMatch, "The request signature we calculated does not match the signature you provided.")
			return
		}
		if errors.Is(err, errInvalidChunkedStream) {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
			return
		}
		h.writeStorageMutationError(w, r, err, bucketName, key, "")
		return
	}
	size := counted.n

	var trailers http.Header
	if chunked != nil {
		trailers = chunked.Trailers()
	}
	if err := pipeline.ValidateWithTrailers(trailers); err != nil {
		_ = h.Storage.Delete(r.Context(), storagePath)
		if errors.Is(err, errInvalidDigest) {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidDigest, messageInvalidDigest)
			return
		}
		WriteS3Error(w, r, http.StatusBadRequest, codeBadDigest, messageBadDigest)
		return
	}

	now := h.now()
	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	cs := pipeline.Checksums()
	obj := &metadata.Object{
		ID:                 h.newID(),
		BucketName:         bucketName,
		Key:                key,
		Size:               size,
		ETag:               pipeline.ETag(),
		ContentType:        contentType,
		ContentEncoding:    stripAWSChunkedEncoding(r.Header.Get("Content-Encoding")),
		ContentDisposition: strings.TrimSpace(r.Header.Get("Content-Disposition")),
		ContentLanguage:    strings.TrimSpace(r.Header.Get("Content-Language")),
		CacheControl:       strings.TrimSpace(r.Header.Get("Cache-Control")),
		Expires:            strings.TrimSpace(r.Header.Get("Expires")),
		StoragePath:        storagePath,
		StorageClass:       storageClass,
		CreatedAt:          now,
		UpdatedAt:          now,
		UserMetadata:       parseMetadataHeaders(r),
		Tags:               tags,
		RetentionMode:      lockHeaders.retentionMode,
		RetainUntilDate:    lockHeaders.retainUntilDate,
		LegalHoldStatus:    lockHeaders.legalHoldStatus,
		ACLJSON:            aclJSON,
		SSEAlgorithm:       enc.algorithm,
		SSEKeyMD5:          enc.keyMD5,
		SSEEncryptedDEK:    enc.encryptedDEK,
		ChecksumCRC32:      cs["x-amz-checksum-crc32"],
		ChecksumCRC32C:     cs["x-amz-checksum-crc32c"],
		ChecksumCRC64NVME:  cs["x-amz-checksum-crc64nvme"],
		ChecksumSHA1:       cs["x-amz-checksum-sha1"],
		ChecksumSHA256:     cs["x-amz-checksum-sha256"],
	}
	if bucket.VersioningStatus == metadata.VersioningEnabled && len(matchingReplicationRules(bucket, key)) > 0 {
		obj.ReplicationStatus = replicationStatusPending
	}

	var replacedPath string
	if h.Versions != nil && bucket.VersioningStatus != "" {
		replacedPath, err = h.Versions.PutVersion(r.Context(), bucket, obj, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
	} else {
		replacedPath, err = h.Objects.Replace(r.Context(), obj, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
	}
	if err != nil {
		h.logError("create object metadata", err, bucketName, key, storagePath)
		// Write always creates a new unique file, so on metadata failure we must
		// clean it up regardless of whether this is an overwrite.
		h.deleteStoredFile(storagePath, "discard failed object write", bucketName, key)
		h.writeObjectReplaceError(w, r, err)
		return
	}
	h.recordActivity(r, metadata.ActivityPutObject, bucketName, key, size, obj.ETag)
	h.emitBucketNotification(bucket, "s3:ObjectCreated:Put", obj)
	h.triggerReplication(bucket, obj)

	if replacedPath != "" && replacedPath != storagePath {
		h.deleteStoredFile(replacedPath, "delete old object backing file after put", bucketName, key)
	}

	w.Header().Set("ETag", quoteETag(obj.ETag))
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", obj.EffectiveVersionID())
	}
	setEncryptionWriteResponseHeaders(w, enc)
	for name, value := range cs {
		w.Header().Set(name, value)
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) GetObject(w http.ResponseWriter, r *http.Request) {
	bucketName, key := objectRouteParams(r)
	obj, ok := h.loadObjectForRead(w, r, bucketName, key)
	if !ok {
		return
	}
	decKey, ok := h.resolveReadEncryptionKey(w, r, obj, false)
	if !ok {
		return
	}

	if h.handlePartNumber(w, r, obj, decKey) {
		return
	}

	overrides, ok := requestedResponseOverrides(w, r)
	if !ok {
		return
	}
	h.serveObjectWithKeyAndOverrides(w, r, obj, decKey, h.S3CacheControl, overrides, mapAuthenticatedStorageReadError)
}

func (h *ObjectHandlers) HeadObject(w http.ResponseWriter, r *http.Request) {
	bucketName, key := objectRouteParams(r)
	obj, ok := h.loadObjectForRead(w, r, bucketName, key)
	if !ok {
		return
	}
	decKey, ok := h.resolveReadEncryptionKey(w, r, obj, false)
	if !ok {
		return
	}

	if h.handlePartNumber(w, r, obj, decKey) {
		return
	}

	overrides, ok := requestedResponseOverrides(w, r)
	if !ok {
		return
	}
	h.serveObjectWithKeyAndOverrides(w, r, obj, decKey, h.S3CacheControl, overrides, mapAuthenticatedStorageReadError)
}

// handlePartNumber handles the partNumber query parameter for GetObject/HeadObject.
// Returns true if the response was written (error or full part response).
func (h *ObjectHandlers) handlePartNumber(w http.ResponseWriter, r *http.Request, obj *metadata.Object, decKey []byte) bool {
	partNumStr := r.URL.Query().Get("partNumber")
	if partNumStr == "" {
		return false
	}

	partNumber, err := strconv.Atoi(partNumStr)
	if err != nil || partNumber < 1 {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
		return true
	}

	if !obj.IsMultipart {
		if partNumber != 1 {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPart, messageInvalidPart)
			return true
		}
		// PartNumber=1 on a non-multipart object returns the full object.
		// x-amz-mp-parts-count is only returned for multipart objects.
		return false
	}

	if partNumber > obj.PartsCount {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPart, messageInvalidPart)
		return true
	}

	if len(obj.Parts) == 0 {
		w.Header().Set("x-amz-mp-parts-count", strconv.Itoa(obj.PartsCount))
		WriteS3Error(w, r, http.StatusNotImplemented, codeNotImplemented, messageNotImplemented)
		return true
	}

	var offset int64
	var target *metadata.ObjectPart
	for i := range obj.Parts {
		if obj.Parts[i].PartNumber == partNumber {
			target = &obj.Parts[i]
			break
		}
		offset += obj.Parts[i].Size
	}
	if target == nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPart, messageInvalidPart)
		return true
	}

	overrides, ok := requestedResponseOverrides(w, r)
	if !ok {
		return true
	}

	setObjectHeadersWithOverrides(w, r, obj, h.S3CacheControl, overrides)
	w.Header().Set("Content-Length", strconv.FormatInt(target.Size, 10))
	if target.Size > 0 && obj.Size > 0 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, offset+target.Size-1, obj.Size))
	}
	w.Header().Set("Accept-Ranges", "bytes")

	status := http.StatusPartialContent
	if obj.PartsCount == 1 && offset == 0 && target.Size == obj.Size {
		status = http.StatusOK
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return true
	}

	file, err := h.openDecryptedObject(r.Context(), obj, decKey)
	if err != nil {
		if isDecryptAuthError(err) {
			WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
			return true
		}
		mapAuthenticatedStorageReadError(w, r, h, err, obj)
		return true
	}
	defer file.Close()

	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		mapAuthenticatedStorageReadError(w, r, h, err, obj)
		return true
	}
	w.WriteHeader(status)
	_, _ = io.CopyN(w, file, target.Size)
	return true
}

func (h *ObjectHandlers) GetObjectAttributes(w http.ResponseWriter, r *http.Request) {
	bucketName, key := objectRouteParams(r)
	obj, ok := h.loadObjectForRead(w, r, bucketName, key)
	if !ok {
		return
	}
	// AWS requires this header; reject if missing.
	attrHeader := r.Header.Get("x-amz-object-attributes")
	if attrHeader == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "x-amz-object-attributes header is required")
		return
	}
	requested := make(map[string]bool)
	validAttrs := map[string]bool{"etag": true, "checksum": true, "objectparts": true, "storageclass": true, "objectsize": true}
	for attr := range strings.SplitSeq(attrHeader, ",") {
		a := strings.TrimSpace(strings.ToLower(attr))
		if a == "" {
			continue
		}
		if !validAttrs[a] {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, fmt.Sprintf("invalid attribute: %s", a))
			return
		}
		requested[a] = true
	}

	maxParts := 1000
	if rawMax := strings.TrimSpace(r.Header.Get("x-amz-max-parts")); rawMax != "" {
		parsed, err := strconv.Atoi(rawMax)
		if err != nil || parsed < 1 || parsed > 1000 {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
			return
		}
		maxParts = parsed
	}
	partMarker := 0
	if rawMarker := strings.TrimSpace(r.Header.Get("x-amz-part-number-marker")); rawMarker != "" {
		parsed, err := strconv.Atoi(rawMarker)
		if err != nil || parsed < 0 {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
			return
		}
		partMarker = parsed
	}

	var objectParts *ObjectPartsInfo
	if obj.IsMultipart && requested["objectparts"] {
		info := &ObjectPartsInfo{
			PartsCount:       obj.PartsCount,
			PartNumberMarker: partMarker,
			MaxParts:         maxParts,
		}
		for _, p := range obj.Parts {
			if p.PartNumber <= partMarker {
				continue
			}
			if len(info.Parts) >= maxParts {
				info.IsTruncated = true
				break
			}
			info.Parts = append(info.Parts, ObjectPartEntry{
				PartNumber:        p.PartNumber,
				Size:              p.Size,
				ChecksumCRC32:     p.ChecksumCRC32,
				ChecksumCRC32C:    p.ChecksumCRC32C,
				ChecksumCRC64NVME: p.ChecksumCRC64NVME,
				ChecksumSHA1:      p.ChecksumSHA1,
				ChecksumSHA256:    p.ChecksumSHA256,
			})
			info.NextPartNumberMarker = p.PartNumber
		}
		objectParts = info
	}

	var checksum *ObjectChecksum
	if requested["checksum"] && (obj.ChecksumCRC32 != "" || obj.ChecksumCRC32C != "" || obj.ChecksumCRC64NVME != "" || obj.ChecksumSHA1 != "" || obj.ChecksumSHA256 != "") {
		checksumType := "FULL_OBJECT"
		if obj.IsMultipart {
			checksumType = "COMPOSITE"
		}
		checksum = &ObjectChecksum{
			ChecksumCRC32:     obj.ChecksumCRC32,
			ChecksumCRC32C:    obj.ChecksumCRC32C,
			ChecksumCRC64NVME: obj.ChecksumCRC64NVME,
			ChecksumSHA1:      obj.ChecksumSHA1,
			ChecksumSHA256:    obj.ChecksumSHA256,
			ChecksumType:      checksumType,
		}
	}

	result := GetObjectAttributesResult{
		Xmlns: "http://s3.amazonaws.com/doc/2006-03-01/",
	}
	if requested["etag"] {
		result.ETag = unquoteETag(obj.ETag)
	}
	if requested["objectsize"] {
		result.ObjectSize = &obj.Size
	}
	if requested["storageclass"] {
		result.StorageClass = obj.EffectiveStorageClass()
	}
	result.ObjectParts = objectParts
	result.Checksum = checksum

	w.Header().Set("Last-Modified", obj.UpdatedAt.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(result)
}

func (h *ObjectHandlers) DeleteObject(w http.ResponseWriter, r *http.Request) {
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionDeleteObject, key, "")
	if !ok {
		return
	}

	ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
	versionID := r.URL.Query().Get("versionId")
	bypassGovernance := strings.EqualFold(strings.TrimSpace(r.Header.Get("x-amz-bypass-governance-retention")), "true")

	if h.Versions != nil {
		res, err := h.Versions.DeleteObjectVersioned(r.Context(), bucket, key, versionID, ifMatch, bypassGovernance, h.now())
		if errors.Is(err, metadata.ErrPreconditionFailed) {
			WriteS3Error(w, r, http.StatusPreconditionFailed, codePreconditionFailed, messagePreconditionFailed)
			return
		}
		if errors.Is(err, metadata.ErrObjectNotFound) {
			WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
			return
		}
		if errors.Is(err, metadata.ErrObjectLocked) {
			WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, "Access Denied because object is protected by Object Lock.")
			return
		}
		if err != nil {
			h.logError("delete object", err, bucketName, key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
		if res.StoragePathToDelete != "" {
			h.deleteStoredFile(res.StoragePathToDelete, "delete object backing file", bucketName, key)
		}
		if res.IsDeleteMarker {
			w.Header().Set("x-amz-delete-marker", "true")
		}
		if res.VersionID != "" {
			w.Header().Set("x-amz-version-id", res.VersionID)
		}
		if res.Existed && res.DeletedObject != nil {
			h.recordActivity(r, metadata.ActivityDeleteObject, bucketName, key, res.DeletedObject.Size, res.DeletedObject.ETag)
			eventName := "s3:ObjectRemoved:Delete"
			if res.IsDeleteMarker {
				eventName = "s3:ObjectRemoved:DeleteMarkerCreated"
			}
			h.emitBucketNotification(bucket, eventName, res.DeletedObject)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	var (
		obj     *metadata.Object
		existed bool
		err     error
	)
	if ifMatch != "" {
		obj, existed, err = h.deleteObjectConditional(r, bucketName, key, ifMatch)
		if errors.Is(err, metadata.ErrPreconditionFailed) {
			WriteS3Error(w, r, http.StatusPreconditionFailed, codePreconditionFailed, messagePreconditionFailed)
			return
		}
		if errors.Is(err, metadata.ErrObjectNotFound) {
			WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
			return
		}
	} else {
		obj, existed, err = h.deleteObject(r, bucketName, key)
	}
	if err != nil {
		h.logError("delete object", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if !existed {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h.recordActivity(r, metadata.ActivityDeleteObject, bucketName, key, obj.Size, obj.ETag)

	w.WriteHeader(http.StatusNoContent)
}

func (h *ObjectHandlers) writeStorageMutationError(w http.ResponseWriter, r *http.Request, err error, bucketName, key, storagePath string) {
	if errors.Is(err, storage.ErrInvalidKey) || errors.Is(err, storage.ErrPathTraversal) {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}

	h.logError("mutate object backing file", err, bucketName, key, storagePath)
	WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
}

// checkPreconditionFailed returns true and writes an S3 error if the
// conditional headers (If-Match / If-None-Match) reject the request.
func (h *ObjectHandlers) checkPreconditionFailed(w http.ResponseWriter, r *http.Request, obj *metadata.Object) bool {
	ifMatch := r.Header.Get("If-Match")
	ifNoneMatch := r.Header.Get("If-None-Match")
	if ifMatch == "" && ifNoneMatch == "" {
		return false
	}

	if obj == nil && ifMatch != "" {
		// S3 returns NoSuchKey (not PreconditionFailed) when If-Match is
		// specified and the object does not exist. Let the caller handle 404.
		return false
	}

	if obj != nil {
		if ifMatch != "" && ifMatch != "*" && !strings.EqualFold(unquoteETag(ifMatch), unquoteETag(obj.ETag)) {
			WriteS3Error(w, r, http.StatusPreconditionFailed, codePreconditionFailed, messagePreconditionFailed)
			return true
		}
		if ifNoneMatch == "*" {
			WriteS3Error(w, r, http.StatusPreconditionFailed, codePreconditionFailed, messagePreconditionFailed)
			return true
		}
		if ifNoneMatch != "" && ifNoneMatch != "*" && strings.EqualFold(unquoteETag(ifNoneMatch), unquoteETag(obj.ETag)) {
			WriteS3Error(w, r, http.StatusPreconditionFailed, codePreconditionFailed, messagePreconditionFailed)
			return true
		}
	}

	return false
}

func (h *ObjectHandlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h *ObjectHandlers) newID() string {
	if h.NewID != nil {
		return h.NewID()
	}
	return uuid.New().String()
}

func (h *ObjectHandlers) logError(message string, err error, bucketName, key, storagePath string) {
	if h.Logger == nil {
		return
	}
	h.Logger.Error(message, "error", err, "bucket", bucketName, "key", key, "storage_path", storagePath)
}

func objectRouteParams(r *http.Request) (string, string) {
	return chi.URLParam(r, "bucket"), strings.TrimPrefix(chi.URLParam(r, "*"), "/")
}

func quoteETag(etag string) string {
	trimmed := strings.TrimSpace(etag)
	if strings.HasPrefix(trimmed, `"`) && strings.HasSuffix(trimmed, `"`) {
		return trimmed
	}
	return `"` + trimmed + `"`
}
