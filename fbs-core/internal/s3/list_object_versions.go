package s3

import (
	"encoding/xml"
	"net/http"
	"strconv"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

// ListObjectVersions handles GET /{bucket}?versions.
func (h *ObjectHandlers) ListObjectVersions(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	q := r.URL.Query()
	prefix := q.Get("prefix")
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionListBucket, "", prefix)
	if !ok {
		return
	}

	maxKeys := 1000
	if v := q.Get("max-keys"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil || parsed < 0 {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
			return
		}
		maxKeys = min(parsed, 1000)
	}

	encodingType := q.Get("encoding-type")
	if encodingType != "" && encodingType != "url" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
		return
	}

	keyMarker := q.Get("key-marker")
	versionIDMarker := q.Get("version-id-marker")
	delimiter := q.Get("delimiter")
	if versionIDMarker != "" && keyMarker == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "A version-id marker cannot be specified without a key marker.")
		return
	}

	var (
		entries             []metadata.Object
		commonPrefixes      []string
		isTruncated         bool
		nextKeyMarker       string
		nextVersionIDMarker string
		err                 error
	)
	if h.Versions != nil {
		entries, commonPrefixes, isTruncated, nextKeyMarker, nextVersionIDMarker, err = h.Versions.ListVersions(
			r.Context(), bucketName, prefix, delimiter, keyMarker, versionIDMarker, maxKeys,
		)
	} else {
		entries, isTruncated, err = h.Objects.List(r.Context(), bucketName, prefix, keyMarker, maxKeys)
		if isTruncated && len(entries) > 0 {
			nextKeyMarker = entries[len(entries)-1].Key
			nextVersionIDMarker = "null"
		}
	}
	if err != nil {
		h.logError("list object versions", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	owner := &Owner{ID: bucket.OwnerID, DisplayName: bucket.OwnerID}
	if h.Users != nil && bucket.OwnerID != "" {
		if u, uErr := h.Users.GetByID(r.Context(), bucket.OwnerID); uErr == nil && u != nil {
			owner.DisplayName = u.DisplayName
		}
	}

	var versions []ListVersionsEntry
	var deleteMarkers []ListDeleteMarkerEntry
	for _, obj := range entries {
		encodedKey := encodeListValue(obj.Key, encodingType)
		if obj.IsDeleteMarker {
			deleteMarkers = append(deleteMarkers, ListDeleteMarkerEntry{
				Key:          encodedKey,
				VersionID:    obj.EffectiveVersionID(),
				IsLatest:     obj.IsLatest,
				LastModified: obj.UpdatedAt.UTC().Format(time.RFC3339),
				Owner:        owner,
			})
			continue
		}
		versions = append(versions, ListVersionsEntry{
			Key:          encodedKey,
			VersionID:    obj.EffectiveVersionID(),
			IsLatest:     obj.IsLatest,
			LastModified: obj.UpdatedAt.UTC().Format(time.RFC3339),
			ETag:         quoteETag(obj.ETag),
			Size:         obj.Size,
			StorageClass: obj.EffectiveStorageClass(),
			Owner:        owner,
		})
	}

	var cps []listCommonPrefix
	for _, cp := range commonPrefixes {
		cps = append(cps, listCommonPrefix{Prefix: encodeListValue(cp, encodingType)})
	}

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(ListVersionsResult{
		Xmlns:               "http://s3.amazonaws.com/doc/2006-03-01/",
		Name:                bucketName,
		Prefix:              encodeListValue(prefix, encodingType),
		KeyMarker:           encodeListValue(keyMarker, encodingType),
		VersionIDMarker:     versionIDMarker,
		NextKeyMarker:       encodeListValue(nextKeyMarker, encodingType),
		NextVersionIDMarker: nextVersionIDMarker,
		MaxKeys:             maxKeys,
		Delimiter:           encodeListValue(delimiter, encodingType),
		EncodingType:        encodingType,
		IsTruncated:         isTruncated,
		Version:             versions,
		DeleteMarker:        deleteMarkers,
		CommonPrefixes:      cps,
	})
}
