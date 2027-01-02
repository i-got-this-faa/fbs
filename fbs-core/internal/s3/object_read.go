package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/archive"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/gdrive"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3crypto"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

type driveObjectReader interface {
	Open(context.Context, string, int64, string) (io.ReadSeekCloser, error)
}

type responseHeaderOverrides struct {
	contentType        string
	contentLanguage    string
	expires            string
	cacheControl       string
	contentDisposition string
	contentEncoding    string
}

func (h *ObjectHandlers) openCurrentObject(ctx context.Context, obj *metadata.Object) (io.ReadSeekCloser, error) {
	if h.archived(obj) {
		if h.ArchiveCache == nil {
			return nil, archive.ErrUnavailable
		}
		f, err := h.ArchiveCache.Open(archiveItem(obj))
		if err != nil {
			return nil, err
		}
		return f, nil
	}
	if id, ok := strings.CutPrefix(obj.StoragePath, metadata.DrivePathPrefix); ok {
		if h.Drive == nil {
			return nil, errors.New("storage on Google Drive is unavailable")
		}
		file, err := h.Drive.Open(ctx, id, obj.Size, obj.ETag)
		if errors.Is(err, gdrive.ErrNotFound) {
			return nil, storage.ErrNotFound
		}
		return file, err
	}
	return h.Storage.Open(ctx, obj.StoragePath)
}

func (h *ObjectHandlers) openStoredObject(ctx context.Context, obj *metadata.Object) (io.ReadSeekCloser, error) {
	f, _, err := h.openStoredObjectWithMetadata(ctx, obj, false)
	return f, err
}

func (h *ObjectHandlers) openStoredObjectWithMetadata(ctx context.Context, obj *metadata.Object, head bool) (io.ReadSeekCloser, *metadata.Object, error) {
	file, err := h.openCurrentObject(ctx, obj)
	if !errors.Is(err, storage.ErrNotFound) || h.Lifecycle == nil {
		return file, obj, err
	}
	current, lookupErr := h.Objects.GetByKey(ctx, obj.BucketName, obj.Key)
	if lookupErr != nil || current.ID != obj.ID || current.StoragePath == obj.StoragePath {
		return nil, obj, err
	}
	if head && h.archived(current) {
		return nil, current, nil
	}
	file, err = h.openCurrentObject(ctx, current)
	return file, current, err
}

func (h *ObjectHandlers) loadObjectForRead(w http.ResponseWriter, r *http.Request, bucketName, key string) (*metadata.Object, bool) {
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return nil, false
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetObject, key, "")
	if !ok {
		return nil, false
	}

	versionID := r.URL.Query().Get("versionId")
	if versionID != "" && h.Versions != nil {
		obj, err := h.Versions.GetVersion(r.Context(), bucketName, key, versionID)
		if errors.Is(err, metadata.ErrObjectNotFound) {
			WriteS3Error(w, r, http.StatusNotFound, codeNoSuchVersion, "The specified version does not exist.")
			return nil, false
		}
		if err != nil {
			h.logError("load object version metadata", err, bucketName, key, "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return nil, false
		}
		if obj.IsDeleteMarker {
			w.Header().Set("x-amz-delete-marker", "true")
			w.Header().Set("x-amz-version-id", obj.EffectiveVersionID())
			WriteS3Error(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "The specified method is not allowed against this resource.")
			return nil, false
		}
		if bucket.VersioningStatus != "" {
			w.Header().Set("x-amz-version-id", obj.EffectiveVersionID())
		}
		return obj, true
	}

	obj, err := h.Objects.GetByKey(r.Context(), bucketName, key)
	if errors.Is(err, metadata.ErrObjectNotFound) {
		if h.Versions != nil && bucket.VersioningStatus != "" {
			if latest, lErr := h.Versions.GetLatestVersion(r.Context(), bucketName, key); lErr == nil && latest.IsDeleteMarker {
				w.Header().Set("x-amz-delete-marker", "true")
				w.Header().Set("x-amz-version-id", latest.EffectiveVersionID())
			}
		}
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
		return nil, false
	}
	if err != nil {
		h.logError("load object metadata", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return nil, false
	}
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", obj.EffectiveVersionID())
	}

	return obj, true
}

type storageReadErrorMapper func(http.ResponseWriter, *http.Request, *ObjectHandlers, error, *metadata.Object)

func (h *ObjectHandlers) serveObject(w http.ResponseWriter, r *http.Request, obj *metadata.Object, cacheControl, responseContentDisposition string, mapReadError storageReadErrorMapper) {
	var decKey []byte
	if obj.SSEKeyMD5 != "" {
		// SSE-C objects require customer headers and cannot be served via unsigned public/share links.
		writePublicReadError(w, http.StatusForbidden)
		return
	}
	if obj.SSEEncryptedDEK != "" {
		kek, err := h.masterEncryptionKey()
		if err != nil {
			mapReadError(w, r, h, err, obj)
			return
		}
		dek, err := s3crypto.UnwrapKey(kek, obj.SSEEncryptedDEK)
		if err != nil {
			mapReadError(w, r, h, err, obj)
			return
		}
		decKey = dek
	}
	h.serveObjectWithKeyAndOverrides(w, r, obj, decKey, cacheControl, responseHeaderOverrides{contentDisposition: responseContentDisposition}, mapReadError)
}

func (h *ObjectHandlers) serveObjectWithKeyAndOverrides(w http.ResponseWriter, r *http.Request, obj *metadata.Object, decKey []byte, defaultCacheControl string, overrides responseHeaderOverrides, mapReadError storageReadErrorMapper) {
	if rangeHeader := strings.TrimSpace(r.Header.Get("Range")); rangeHeader != "" {
		if !isRangeSatisfiableForS3(rangeHeader, obj.Size) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", obj.Size))
			WriteS3Error(w, r, http.StatusRequestedRangeNotSatisfiable, codeInvalidRange, "The requested range is not valid.")
			return
		}
	}

	if h.archived(obj) {
		h.setRestoreHeader(w, obj)
		if r.Method == http.MethodHead {
			setObjectHeadersWithOverrides(w, r, obj, defaultCacheControl, overrides)
			if w.Header().Get("Content-Type") == "" {
				w.Header().Set("Content-Type", "application/octet-stream")
			}
			http.ServeContent(w, r, obj.Key, obj.UpdatedAt.UTC(), io.NewSectionReader(nil, 0, obj.Size))
			return
		}
	}
	file, current, err := h.openStoredObjectWithMetadata(r.Context(), obj, r.Method == http.MethodHead)
	if current != obj && r.Method == http.MethodHead && h.archived(current) {
		h.serveObjectWithKeyAndOverrides(w, r, current, decKey, defaultCacheControl, overrides, mapReadError)
		return
	}
	if current != obj {
		obj = current
		if h.archived(obj) {
			h.setRestoreHeader(w, obj)
		}
	}
	if err != nil {
		mapReadError(w, r, h, err, obj)
		return
	}
	if len(decKey) > 0 {
		var decErr error
		if obj.SSEKeyMD5 != "" && obj.IsMultipart && len(obj.Parts) > 0 {
			segments := make([]s3crypto.Segment, 0, len(obj.Parts))
			var plainOff, cipherOff int64
			for _, p := range obj.Parts {
				cs := s3crypto.EncryptedSize(p.Size)
				segments = append(segments, s3crypto.Segment{
					PlainOffset:  plainOff,
					PlainSize:    p.Size,
					CipherOffset: cipherOff,
					CipherSize:   cs,
				})
				plainOff += p.Size
				cipherOff += cs
			}
			file, decErr = s3crypto.OpenDecryptSegments(file, decKey, segments)
		} else {
			file, decErr = s3crypto.OpenDecrypt(file, decKey, obj.Size)
		}
		if decErr != nil {
			_ = file.Close()
			if isDecryptAuthError(decErr) {
				WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
				return
			}
			mapReadError(w, r, h, decErr, obj)
			return
		}
	}
	defer file.Close()

	if err := httpapi.EnableWriteIdleTimeout(r, h.WriteTimeout); err != nil {
		mapReadError(w, r, h, fmt.Errorf("set object write timeout: %w", err), obj)
		return
	}

	if writeReadPreconditionError(w, r, obj) {
		return
	}

	setObjectHeadersWithOverrides(w, r, obj, defaultCacheControl, overrides)
	http.ServeContent(w, r, obj.Key, obj.UpdatedAt.UTC(), file)
}

func writeReadPreconditionError(w http.ResponseWriter, r *http.Request, obj *metadata.Object) bool {
	if r == nil || obj == nil {
		return false
	}
	etag := unquoteETag(obj.ETag)
	modTime := obj.UpdatedAt.UTC().Truncate(time.Second)

	if im := strings.TrimSpace(r.Header.Get("If-Match")); im != "" {
		if !etagHeaderMatches(im, etag) {
			WriteS3Error(w, r, http.StatusPreconditionFailed, codePreconditionFailed, messagePreconditionFailed)
			return true
		}
	} else if ius := strings.TrimSpace(r.Header.Get("If-Unmodified-Since")); ius != "" {
		if t, err := http.ParseTime(ius); err == nil && modTime.After(t.UTC()) {
			WriteS3Error(w, r, http.StatusPreconditionFailed, codePreconditionFailed, messagePreconditionFailed)
			return true
		}
	}

	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" {
		if etagHeaderMatches(inm, etag) {
			w.Header().Set("ETag", quoteETag(obj.ETag))
			w.Header().Set("Last-Modified", obj.UpdatedAt.UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusNotModified)
			return true
		}
	} else if ims := strings.TrimSpace(r.Header.Get("If-Modified-Since")); ims != "" {
		if t, err := http.ParseTime(ims); err == nil && !modTime.After(t.UTC()) {
			w.Header().Set("ETag", quoteETag(obj.ETag))
			w.Header().Set("Last-Modified", obj.UpdatedAt.UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusNotModified)
			return true
		}
	}
	return false
}

func etagHeaderMatches(header, targetETag string) bool {
	for token := range strings.SplitSeq(header, ",") {
		t := strings.TrimSpace(token)
		if t == "*" {
			return true
		}
		t = strings.TrimPrefix(t, "W/")
		if unquoteETag(t) == targetETag {
			return true
		}
	}
	return false
}

func isRangeSatisfiableForS3(rangeHeader string, size int64) bool {
	if !strings.HasPrefix(strings.ToLower(rangeHeader), "bytes=") {
		return true
	}
	if size == 0 {
		return false
	}
	spec := strings.TrimSpace(rangeHeader[len("bytes="):])
	if spec == "" {
		return false
	}
	for part := range strings.SplitSeq(spec, ",") {
		part = strings.TrimSpace(part)
		startStr, endStr, ok := strings.Cut(part, "-")
		if !ok {
			return false
		}
		startStr = strings.TrimSpace(startStr)
		endStr = strings.TrimSpace(endStr)
		if startStr == "" && endStr == "" {
			return false
		}
		if startStr == "" {
			// Suffix byte range: bytes=-N
			suffix, err := strconv.ParseInt(endStr, 10, 64)
			if err != nil || suffix <= 0 {
				return false
			}
			continue
		}
		start, err := strconv.ParseInt(startStr, 10, 64)
		if err != nil || start < 0 || start >= size {
			return false
		}
		if endStr != "" {
			end, err := strconv.ParseInt(endStr, 10, 64)
			if err != nil || end < start {
				return false
			}
		}
	}
	return true
}

func setObjectHeadersWithOverrides(w http.ResponseWriter, r *http.Request, obj *metadata.Object, defaultCacheControl string, overrides responseHeaderOverrides) {
	w.Header().Set("ETag", quoteETag(obj.ETag))
	if class := obj.EffectiveStorageClass(); class != metadata.StorageClassStandard {
		w.Header().Set(storageClassHeader, class)
	}
	w.Header().Set("Content-Length", strconv.FormatInt(obj.Size, 10))
	w.Header().Set("Last-Modified", obj.UpdatedAt.UTC().Format(http.TimeFormat))

	contentType := obj.ContentType
	if overrides.contentType != "" {
		contentType = overrides.contentType
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}

	contentEncoding := obj.ContentEncoding
	if overrides.contentEncoding != "" {
		contentEncoding = overrides.contentEncoding
	}
	if contentEncoding != "" {
		w.Header().Set("Content-Encoding", contentEncoding)
	}

	contentDisposition := obj.ContentDisposition
	if overrides.contentDisposition != "" {
		contentDisposition = overrides.contentDisposition
	}
	if contentDisposition != "" {
		w.Header().Set("Content-Disposition", contentDisposition)
	}

	contentLanguage := obj.ContentLanguage
	if overrides.contentLanguage != "" {
		contentLanguage = overrides.contentLanguage
	}
	if contentLanguage != "" {
		w.Header().Set("Content-Language", contentLanguage)
	}

	expires := obj.Expires
	if overrides.expires != "" {
		expires = overrides.expires
	}
	if expires != "" {
		w.Header().Set("Expires", expires)
	}

	cacheControl := defaultCacheControl
	if obj.CacheControl != "" {
		cacheControl = obj.CacheControl
	}
	if overrides.cacheControl != "" {
		cacheControl = overrides.cacheControl
	}
	if cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	if obj.VersionID != "" && obj.VersionID != "null" {
		w.Header().Set("x-amz-version-id", obj.VersionID)
	}
	if len(obj.Tags) > 0 {
		w.Header().Set("x-amz-tagging-count", strconv.Itoa(len(obj.Tags)))
	}
	if obj.RetentionMode != "" && obj.RetainUntilDate != "" {
		w.Header().Set("x-amz-object-lock-mode", obj.RetentionMode)
		w.Header().Set("x-amz-object-lock-retain-until-date", obj.RetainUntilDate)
	}
	if obj.LegalHoldStatus != "" {
		w.Header().Set("x-amz-object-lock-legal-hold", obj.LegalHoldStatus)
	}
	setEncryptionResponseHeaders(w, obj)
	if obj.ReplicationStatus != "" {
		w.Header().Set("x-amz-replication-status", obj.ReplicationStatus)
	}
	if obj.IsMultipart && obj.PartsCount > 0 {
		w.Header().Set("x-amz-mp-parts-count", strconv.Itoa(obj.PartsCount))
	}

	// Full-object checksum headers apply to full-object GET/HEAD only, never
	// partial byte-range GET responses (AWS S3 omits them on 206 Partial Content
	// so SDK flexible checksum validators do not hash the slice against the
	// whole-object digest).
	if r != nil && strings.EqualFold(strings.TrimSpace(r.Header.Get("x-amz-checksum-mode")), "ENABLED") &&
		(r.Method == http.MethodHead || strings.TrimSpace(r.Header.Get("Range")) == "") {
		hasChecksum := false
		if obj.ChecksumCRC32 != "" {
			w.Header().Set("x-amz-checksum-crc32", obj.ChecksumCRC32)
			hasChecksum = true
		}
		if obj.ChecksumCRC32C != "" {
			w.Header().Set("x-amz-checksum-crc32c", obj.ChecksumCRC32C)
			hasChecksum = true
		}
		if obj.ChecksumCRC64NVME != "" {
			w.Header().Set("x-amz-checksum-crc64nvme", obj.ChecksumCRC64NVME)
			hasChecksum = true
		}
		if obj.ChecksumSHA1 != "" {
			w.Header().Set("x-amz-checksum-sha1", obj.ChecksumSHA1)
			hasChecksum = true
		}
		if obj.ChecksumSHA256 != "" {
			w.Header().Set("x-amz-checksum-sha256", obj.ChecksumSHA256)
			hasChecksum = true
		}
		if hasChecksum {
			if obj.IsMultipart {
				w.Header().Set("x-amz-checksum-type", "COMPOSITE")
			} else {
				w.Header().Set("x-amz-checksum-type", "FULL_OBJECT")
			}
		}
	}

	for key, val := range obj.UserMetadata {
		// Use direct map write to preserve lowercase x-amz-meta-* header name.
		// Go's Header.Set() would canonicalize "x-amz-meta-foo" to "X-Amz-Meta-Foo",
		// which causes botocore to read the metadata key as "Foo" instead of "foo".
		w.Header()["x-amz-meta-"+key] = []string{val}
	}
}

const responseContentDispositionQuery = "response-content-disposition"

func parseResponseContentDisposition(values []string, present bool) (string, bool) {
	if !present {
		return "", true
	}
	if len(values) != 1 || values[0] == "" {
		return "", false
	}
	if _, _, err := mime.ParseMediaType(values[0]); err != nil {
		return "", false
	}
	return values[0], true
}

func requestedResponseOverrides(w http.ResponseWriter, r *http.Request) (responseHeaderOverrides, bool) {
	q := r.URL.Query()
	dispositionValues, hasDisposition := q[responseContentDispositionQuery]
	disposition, ok := parseResponseContentDisposition(dispositionValues, hasDisposition)
	if !ok {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
		return responseHeaderOverrides{}, false
	}

	checkHeaderSafe := func(name string) (string, bool) {
		vals, present := q[name]
		if !present {
			return "", true
		}
		if len(vals) != 1 || strings.ContainsAny(vals[0], "\r\n") {
			return "", false
		}
		return vals[0], true
	}

	ct, ok1 := checkHeaderSafe("response-content-type")
	cl, ok2 := checkHeaderSafe("response-content-language")
	exp, ok3 := checkHeaderSafe("response-expires")
	cc, ok4 := checkHeaderSafe("response-cache-control")
	ce, ok5 := checkHeaderSafe("response-content-encoding")
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
		return responseHeaderOverrides{}, false
	}

	return responseHeaderOverrides{
		contentType:        ct,
		contentLanguage:    cl,
		expires:            exp,
		cacheControl:       cc,
		contentDisposition: disposition,
		contentEncoding:    ce,
	}, true
}

func mapAuthenticatedStorageReadError(w http.ResponseWriter, r *http.Request, h *ObjectHandlers, err error, obj *metadata.Object) {
	if errors.Is(err, archive.ErrUnavailable) {
		writeInvalidArchiveState(w, r)
		return
	}
	if errors.Is(err, storage.ErrNotFound) {
		h.logError("object metadata exists but backing file is missing", err, obj.BucketName, obj.Key, obj.StoragePath)
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	h.logError("open object backing file", err, obj.BucketName, obj.Key, obj.StoragePath)
	WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
}

func (h *ObjectHandlers) PublicReadObject(w http.ResponseWriter, r *http.Request) {
	responseContentDisposition, ok := h.validatePublicReadSignature(w, r)
	if !ok {
		return
	}

	bucketName, key := objectRouteParams(r)
	if bucketName == "" || key == "" {
		writePublicReadError(w, http.StatusNotFound)
		return
	}

	obj, err := h.Objects.GetByKey(r.Context(), bucketName, key)
	if errors.Is(err, metadata.ErrObjectNotFound) {
		writePublicReadError(w, http.StatusNotFound)
		return
	}
	if err != nil {
		h.logError("load public object metadata", err, bucketName, key, "")
		writePublicReadError(w, http.StatusInternalServerError)
		return
	}

	h.serveObject(w, r, obj, h.publicCacheControl(r), responseContentDisposition, mapPublicStorageReadError)
}

func (h *ObjectHandlers) validatePublicReadSignature(w http.ResponseWriter, r *http.Request) (string, bool) {
	query := r.URL.Query()
	dispositionValues, hasDisposition := query[responseContentDispositionQuery]
	responseContentDisposition, validDisposition := parseResponseContentDisposition(dispositionValues, hasDisposition)
	requiredQueryValues := 2
	if hasDisposition {
		requiredQueryValues++
	}
	if h.PublicReadSigner == nil ||
		len(query) != requiredQueryValues ||
		len(query["expires"]) != 1 ||
		len(query["signature"]) != 1 ||
		!validDisposition {
		writePublicReadError(w, http.StatusForbidden)
		return "", false
	}

	expires := query.Get("expires")
	signature := query.Get("signature")
	if err := h.PublicReadSigner.Verify(r.URL.EscapedPath(), expires, responseContentDisposition, signature); err != nil {
		writePublicReadError(w, http.StatusForbidden)
		return "", false
	}

	return responseContentDisposition, true
}

func (h *ObjectHandlers) publicCacheControl(r *http.Request) string {
	expiresUnix, err := strconv.ParseInt(r.URL.Query().Get("expires"), 10, 64)
	if err != nil {
		return "public, max-age=0, must-revalidate"
	}

	remaining := time.Unix(expiresUnix, 0).Sub(h.now())
	if remaining <= 0 {
		return "public, max-age=0, must-revalidate"
	}

	maxAge := int64(remaining.Truncate(time.Second).Seconds())
	return fmt.Sprintf("public, max-age=%d, must-revalidate", maxAge)
}

func mapPublicStorageReadError(w http.ResponseWriter, r *http.Request, h *ObjectHandlers, err error, obj *metadata.Object) {
	if errors.Is(err, archive.ErrUnavailable) {
		writeInvalidArchiveState(w, r)
		return
	}
	if errors.Is(err, storage.ErrNotFound) {
		h.logError("public object metadata exists but backing file is missing", err, obj.BucketName, obj.Key, obj.StoragePath)
		writePublicReadError(w, http.StatusInternalServerError)
		return
	}

	h.logError("open public object backing file", err, obj.BucketName, obj.Key, obj.StoragePath)
	writePublicReadError(w, http.StatusInternalServerError)
}

func writePublicReadError(w http.ResponseWriter, statusCode int) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, http.StatusText(statusCode), statusCode)
}
