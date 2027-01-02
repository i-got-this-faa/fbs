package s3

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"hash/crc64"
	"io"
	"net/http"
	"strconv"
	"strings"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3crypto"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

var (
	errNoCompletedParts = errors.New("no parts in complete request")
	errPartOrder        = errors.New("parts are not in ascending order")
	errUnknownPart      = errors.New("part is missing or its ETag does not match")
	errPartTooSmall     = errors.New("non-final part is smaller than the minimum part size")
)

// CompleteMultipartUpload handles POST /{bucket}/{key}?uploadId={id}.
func (h *ObjectHandlers) CompleteMultipartUpload(w http.ResponseWriter, r *http.Request) {
	bucketName, key, uploadID, ok := h.multipartTarget(w, r, iam.ActionPutObject)
	if !ok {
		return
	}

	upload, err := h.MultipartUploads.GetByID(r.Context(), uploadID)
	if errors.Is(err, metadata.ErrMultipartUploadNotFound) {
		// Per AWS S3: repeating CompleteMultipartUpload with the same uploadId
		// and identical parts after completion succeeds idempotently.
		if h.hasCompletedUpload(uploadID, bucketName, key) {
			var req CompleteMultipartUpload
			if payload, readErr := httpapi.ReadBody(w, r, 2<<20); readErr == nil {
				if decodeErr := decodeXMLRequest(payload, &req); decodeErr == nil {
					if requested, normErr := normalizeCompletedParts(req.Parts); normErr == nil {
						if cached, cachedVersionID, found := h.lookupCompletedUpload(uploadID, bucketName, key, completedPartsFingerprint(requested)); found {
							if cachedVersionID != "" {
								w.Header().Set("x-amz-version-id", cachedVersionID)
							}
							w.Header().Set("Content-Type", "application/xml")
							w.WriteHeader(http.StatusOK)
							_ = xml.NewEncoder(w).Encode(cached)
							return
						}
					}
				}
			}
		}
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchUpload, messageNoSuchUpload)
		return
	}
	if err != nil {
		h.logError("get multipart upload", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if upload.BucketName != bucketName || upload.Key != key {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchUpload, messageNoSuchUpload)
		return
	}

	upload, release, ok := h.lockUpload(w, r, uploadID, bucketName, key)
	if !ok {
		return
	}
	defer release()
	store, ok := h.multipartStorage(w, r, upload)
	if !ok {
		return
	}

	var req CompleteMultipartUpload
	payload, err := httpapi.ReadBody(w, r, 2<<20)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	if err := decodeXMLRequest(payload, &req); err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	requested, err := normalizeCompletedParts(req.Parts)
	if err != nil {
		writeCompletedPartsError(w, r, err)
		return
	}
	partsKey := completedPartsFingerprint(requested)

	claim, ok := h.claimUpload(w, r, uploadID, metadata.MultipartUploadStatusCompleting, bucketName, key)
	if !ok {
		return
	}
	defer claim.release()

	storedParts, err := h.MultipartUploads.ListParts(r.Context(), uploadID)
	if err != nil {
		h.logError("list multipart parts", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	parts, err := matchStoredParts(requested, storedParts, h.minPartSize())
	if err != nil {
		writeCompletedPartsError(w, r, err)
		return
	}

	obj, ok := h.assembleUpload(w, r, store, upload, parts)
	if !ok {
		return
	}

	// CompleteUpload atomically verifies the claim, writes the object, removes
	// the upload, and returns the storage path of the object it replaced.
	replacedPath, err := h.MultipartUploads.CompleteUpload(r.Context(), obj, uploadID, r.Header.Get("If-Match"), r.Header.Get("If-None-Match"))
	if err != nil {
		h.deleteStoredFile(obj.StoragePath, "discard assembled object after failed completion", bucketName, key)
		h.writeCompleteUploadError(w, r, err, claim, obj.StoragePath)
		return
	}
	claim.settle()

	metadata.InvalidateObjectCache(h.Objects, obj.BucketName, obj.Key)
	h.recordActivity(r, metadata.ActivityCompleteMultipartUpload, bucketName, key, obj.Size, obj.ETag)
	if replacedPath != "" && replacedPath != obj.StoragePath {
		h.deleteStoredFile(replacedPath, "delete old object backing file after multipart complete", bucketName, key)
	}
	h.deleteUploadParts(store, uploadID, bucketName, key)

	checksumType := ""
	if obj.ChecksumCRC32 != "" || obj.ChecksumCRC32C != "" || obj.ChecksumCRC64NVME != "" || obj.ChecksumSHA1 != "" || obj.ChecksumSHA256 != "" {
		checksumType = "COMPOSITE"
	}
	result := CompleteMultipartUploadResult{
		Location:          fmt.Sprintf("/%s/%s", bucketName, key),
		Bucket:            bucketName,
		Key:               key,
		ETag:              quoteETag(obj.ETag),
		ChecksumCRC32:     obj.ChecksumCRC32,
		ChecksumCRC32C:    obj.ChecksumCRC32C,
		ChecksumCRC64NVME: obj.ChecksumCRC64NVME,
		ChecksumSHA1:      obj.ChecksumSHA1,
		ChecksumSHA256:    obj.ChecksumSHA256,
		ChecksumType:      checksumType,
		Xmlns:             "http://s3.amazonaws.com/doc/2006-03-01/",
	}
	var respVersionID string
	if bucket, bErr := h.Buckets.GetByName(r.Context(), bucketName); bErr == nil && bucket != nil {
		if bucket.VersioningStatus != "" {
			respVersionID = obj.EffectiveVersionID()
			w.Header().Set("x-amz-version-id", respVersionID)
		}
		h.emitBucketNotification(bucket, "s3:ObjectCreated:CompleteMultipartUpload", obj)
		h.triggerReplication(bucket, obj)
	}
	setEncryptionResponseHeaders(w, obj)
	h.recordCompletedUpload(uploadID, bucketName, key, partsKey, respVersionID, result)

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(result)
}

func completedPartsFingerprint(parts []CompletePart) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(strconv.Itoa(p.PartNumber))
		b.WriteByte(':')
		b.WriteString(strings.ToLower(unquoteETag(p.ETag)))
		b.WriteByte(';')
	}
	return b.String()
}

// assembleUpload concatenates the parts into a new backing file and returns
// the object to commit. The file is removed if the object cannot be built.
func (h *ObjectHandlers) assembleUpload(w http.ResponseWriter, r *http.Request, store storage.DiskEngine, upload *metadata.MultipartUpload, parts []metadata.MultipartPart) (*metadata.Object, bool) {
	partPaths := make([]string, 0, len(parts))
	partETags := make([]string, 0, len(parts))
	objParts := make([]metadata.ObjectPart, 0, len(parts))
	var totalPlainSize int64
	for _, part := range parts {
		totalPlainSize += part.Size
		partPaths = append(partPaths, part.StoragePath)
		partETags = append(partETags, part.ETag)
		objParts = append(objParts, metadata.ObjectPart{
			PartNumber:        part.PartNumber,
			Size:              part.Size,
			ETag:              part.ETag,
			ChecksumCRC32:     part.ChecksumCRC32,
			ChecksumCRC32C:    part.ChecksumCRC32C,
			ChecksumCRC64NVME: part.ChecksumCRC64NVME,
			ChecksumSHA1:      part.ChecksumSHA1,
			ChecksumSHA256:    part.ChecksumSHA256,
		})
	}

	var (
		storagePath string
		size        int64
		err         error
	)
	if upload.SSEEncryptedDEK != "" {
		kek, keyErr := h.masterEncryptionKey()
		if keyErr != nil {
			h.logError("missing SSE-S3 master key for multipart complete", keyErr, upload.BucketName, upload.Key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return nil, false
		}
		dek, keyErr := s3crypto.UnwrapKey(kek, upload.SSEEncryptedDEK)
		if keyErr != nil {
			h.logError("unwrap SSE-S3 DEK for multipart complete", keyErr, upload.BucketName, upload.Key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return nil, false
		}
		readers := make([]io.Reader, 0, len(partPaths))
		closers := make([]io.Closer, 0, len(partPaths))
		for _, p := range partPaths {
			f, openErr := store.Open(r.Context(), p)
			if openErr != nil {
				for _, c := range closers {
					_ = c.Close()
				}
				h.writeStorageMutationError(w, r, openErr, upload.BucketName, upload.Key, p)
				return nil, false
			}
			readers = append(readers, f)
			closers = append(closers, f)
		}
		encStream, encErr := s3crypto.NewEncryptReader(io.MultiReader(readers...), dek)
		if encErr != nil {
			for _, c := range closers {
				_ = c.Close()
			}
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return nil, false
		}
		storagePath, _, err = storage.WriteForClass(r.Context(), store, upload.StorageClass, upload.BucketName, upload.Key, encStream)
		for _, c := range closers {
			_ = c.Close()
		}
		size = totalPlainSize
	} else {
		storagePath, size, err = store.AssembleParts(r.Context(), upload.BucketName, upload.Key, partPaths)
		if upload.SSEKeyMD5 != "" {
			size = totalPlainSize
		}
	}
	if err != nil {
		h.writeStorageMutationError(w, r, err, upload.BucketName, upload.Key, "")
		return nil, false
	}
	etag, err := MultipartETag(partETags)
	if err != nil {
		h.logError("compute multipart etag", err, upload.BucketName, upload.Key, storagePath)
		h.deleteStoredFile(storagePath, "discard assembled object after etag failure", upload.BucketName, upload.Key)
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return nil, false
	}

	contentType := upload.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	now := h.now()
	obj := &metadata.Object{
		ID:                 h.newID(),
		BucketName:         upload.BucketName,
		Key:                upload.Key,
		Size:               size,
		ETag:               etag,
		ContentType:        contentType,
		ContentEncoding:    upload.ContentEncoding,
		ContentDisposition: upload.ContentDisposition,
		ContentLanguage:    upload.ContentLanguage,
		CacheControl:       upload.CacheControl,
		Expires:            upload.Expires,
		StorageClass:       upload.StorageClass,
		StoragePath:        storagePath,
		CreatedAt:          now,
		UpdatedAt:          now,
		IsMultipart:        true,
		PartsCount:         len(parts),
		Parts:              objParts,
		UserMetadata:       upload.UserMetadata,
		Tags:               upload.Tags,
		RetentionMode:      upload.RetentionMode,
		RetainUntilDate:    upload.RetainUntilDate,
		LegalHoldStatus:    upload.LegalHoldStatus,
		ACLJSON:            upload.ACLJSON,
		SSEAlgorithm:       upload.SSEAlgorithm,
		SSEKeyMD5:          upload.SSEKeyMD5,
		SSEEncryptedDEK:    upload.SSEEncryptedDEK,
		ChecksumCRC32:      compositeChecksum(parts, "CRC32"),
		ChecksumCRC32C:     compositeChecksum(parts, "CRC32C"),
		ChecksumCRC64NVME:  compositeChecksum(parts, "CRC64NVME"),
		ChecksumSHA1:       compositeChecksum(parts, "SHA1"),
		ChecksumSHA256:     compositeChecksum(parts, "SHA256"),
	}
	return obj, true
}

func compositeChecksum(parts []metadata.MultipartPart, algo string) string {
	if len(parts) == 0 {
		return ""
	}
	var raw []byte
	for _, p := range parts {
		var encoded string
		switch algo {
		case "CRC32":
			encoded = p.ChecksumCRC32
		case "CRC32C":
			encoded = p.ChecksumCRC32C
		case "CRC64NVME":
			encoded = p.ChecksumCRC64NVME
		case "SHA1":
			encoded = p.ChecksumSHA1
		case "SHA256":
			encoded = p.ChecksumSHA256
		}
		if encoded == "" {
			return ""
		}
		b, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return ""
		}
		raw = append(raw, b...)
	}

	var digest []byte
	switch algo {
	case "CRC32":
		h := crc32.New(crc32.IEEETable)
		_, _ = h.Write(raw)
		digest = make([]byte, crc32.Size)
		binary.BigEndian.PutUint32(digest, h.Sum32())
	case "CRC32C":
		h := crc32.New(crc32.MakeTable(crc32.Castagnoli))
		_, _ = h.Write(raw)
		digest = make([]byte, crc32.Size)
		binary.BigEndian.PutUint32(digest, h.Sum32())
	case "CRC64NVME":
		h := crc64.New(crc64NVMeTable)
		_, _ = h.Write(raw)
		digest = h.Sum(nil)
	case "SHA1":
		s := sha1.Sum(raw)
		digest = s[:]
	case "SHA256":
		s := sha256.Sum256(raw)
		digest = s[:]
	default:
		return ""
	}
	return fmt.Sprintf("%s-%d", base64.StdEncoding.EncodeToString(digest), len(parts))
}

func (h *ObjectHandlers) minPartSize() int64 {
	if h.MinPartSize == 0 {
		return defaultMinPartSize
	}
	return h.MinPartSize
}

// normalizeCompletedParts applies S3's rule that the last entry for a part
// number wins (at the position of its first entry), then requires ascending
// part numbers.
func normalizeCompletedParts(parts []CompletePart) ([]CompletePart, error) {
	if len(parts) == 0 {
		return nil, errNoCompletedParts
	}
	positions := make(map[int]int, len(parts))
	unique := make([]CompletePart, 0, len(parts))
	for _, part := range parts {
		if i, seen := positions[part.PartNumber]; seen {
			unique[i] = part
			continue
		}
		positions[part.PartNumber] = len(unique)
		unique = append(unique, part)
	}
	for i := 1; i < len(unique); i++ {
		if unique[i].PartNumber < unique[i-1].PartNumber {
			return nil, errPartOrder
		}
	}
	return unique, nil
}

// matchStoredParts returns the stored part for each requested part. Each
// requested ETag must match, and every part except the last must be at least
// minPartSize bytes.
func matchStoredParts(requested []CompletePart, stored []metadata.MultipartPart, minPartSize int64) ([]metadata.MultipartPart, error) {
	byNumber := make(map[int]metadata.MultipartPart, len(stored))
	for _, part := range stored {
		byNumber[part.PartNumber] = part
	}

	matched := make([]metadata.MultipartPart, 0, len(requested))
	for i, want := range requested {
		part, ok := byNumber[want.PartNumber]
		if !ok || !etagMatches(want.ETag, part.ETag) {
			return nil, errUnknownPart
		}
		if i < len(requested)-1 && part.Size < minPartSize {
			return nil, errPartTooSmall
		}
		matched = append(matched, part)
	}
	return matched, nil
}

func writeCompletedPartsError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errPartOrder):
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPartOrder, messageInvalidPartOrder)
	case errors.Is(err, errUnknownPart):
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidPart, messageInvalidPart)
	case errors.Is(err, errPartTooSmall):
		WriteS3Error(w, r, http.StatusBadRequest, codeEntityTooSmall, messageEntityTooSmall)
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
	}
}

// writeCompleteUploadError maps a CompleteUpload failure to an S3 error and
// decides whether the claim is released back to active.
func (h *ObjectHandlers) writeCompleteUploadError(w http.ResponseWriter, r *http.Request, err error, claim *uploadClaim, storagePath string) {
	switch {
	case errors.Is(err, metadata.ErrMultipartUploadNotFound):
		claim.settle()
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchUpload, messageNoSuchUpload)
	case errors.Is(err, metadata.ErrUploadAlreadyClaimed):
		// Another request completed or aborted the upload while this one
		// assembled it. Releasing restores the claim this request held.
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchUpload, messageNoSuchUpload)
	case errors.Is(err, metadata.ErrPreconditionFailed):
		// The transaction rolled back; deferred release keeps the upload usable.
		WriteS3Error(w, r, http.StatusPreconditionFailed, codePreconditionFailed, messagePreconditionFailed)
	case errors.Is(err, metadata.ErrObjectNotFound):
		// If-Match was set but the object does not exist.
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
	default:
		h.logError("complete multipart upload", err, claim.bucketName, claim.key, storagePath)
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
	}
}
