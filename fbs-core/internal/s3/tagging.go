package s3

import (
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

const (
	maxBucketTags = 50
	maxObjectTags = 10
	maxTagKeyLen  = 128
	maxTagValLen  = 256
)

type taggingXML struct {
	XMLName xml.Name   `xml:"Tagging"`
	Xmlns   string     `xml:"xmlns,attr,omitempty"`
	TagSet  tagSetXML  `xml:"TagSet"`
}

type tagSetXML struct {
	Tags []tagEntryXML `xml:"Tag"`
}

type tagEntryXML struct {
	Key   string `xml:"Key"`
	Value string `xml:"Value"`
}

var (
	errTagLimitExceeded = errors.New("tag limit exceeded")
	errInvalidTagEntry  = errors.New("invalid tag key or value")
	errDuplicateTagKey  = errors.New("duplicate tag key")
)

func validateTagEntries(entries []tagEntryXML, limit int) (map[string]string, error) {
	if len(entries) > limit {
		return nil, errTagLimitExceeded
	}
	out := make(map[string]string, len(entries))
	for _, e := range entries {
		if len(e.Key) == 0 || len(e.Key) > maxTagKeyLen || len(e.Value) > maxTagValLen {
			return nil, errInvalidTagEntry
		}
		if _, dup := out[e.Key]; dup {
			return nil, errDuplicateTagKey
		}
		out[e.Key] = e.Value
	}
	return out, nil
}

func parseTaggingHeader(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, errInvalidTagEntry
	}
	entries := make([]tagEntryXML, 0, len(values))
	for k, vals := range values {
		if len(vals) != 1 {
			return nil, errDuplicateTagKey
		}
		entries = append(entries, tagEntryXML{Key: k, Value: vals[0]})
	}
	return validateTagEntries(entries, maxObjectTags)
}

func writeTagValidationError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errTagLimitExceeded):
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidTag, "The number of tags exceeds the allowed maximum.")
	case errors.Is(err, errDuplicateTagKey):
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidTag, "Cannot provide multiple tags with the same key.")
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidTag, "The tag key or value you provided is not valid.")
	}
}

func sortedTagEntries(tags map[string]string) []tagEntryXML {
	if len(tags) == 0 {
		return nil
	}
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	entries := make([]tagEntryXML, 0, len(keys))
	for _, k := range keys {
		entries = append(entries, tagEntryXML{Key: k, Value: tags[k]})
	}
	return entries
}

func (h *ObjectHandlers) GetBucketTagging(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketTagging, "", "")
	if !ok {
		return
	}
	if len(bucket.Tags) == 0 {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchTagSet, "The TagSet does not exist")
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(taggingXML{
		Xmlns:  "http://s3.amazonaws.com/doc/2006-03-01/",
		TagSet: tagSetXML{Tags: sortedTagEntries(bucket.Tags)},
	})
}

func (h *ObjectHandlers) PutBucketTagging(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketTagging, "", ""); !ok {
		return
	}
	payload, err := httpapi.ReadBody(w, r, 64<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var doc taggingXML
	if err := decodeXMLRequest(payload, &doc); err != nil || doc.XMLName.Local != "Tagging" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	tags, err := validateTagEntries(doc.TagSet.Tags, maxBucketTags)
	if err != nil {
		writeTagValidationError(w, r, err)
		return
	}
	if err := h.Buckets.UpdateTags(r.Context(), bucketName, tags); err != nil {
		h.logError("update bucket tags", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *ObjectHandlers) DeleteBucketTagging(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketTagging, "", ""); !ok {
		return
	}
	if err := h.Buckets.UpdateTags(r.Context(), bucketName, nil); err != nil {
		h.logError("delete bucket tags", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *ObjectHandlers) GetObjectTagging(w http.ResponseWriter, r *http.Request) {
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetObject, key, "")
	if !ok {
		return
	}
	obj, ok := h.loadObjectVersionForSubresource(w, r, bucket, key)
	if !ok {
		return
	}
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", obj.EffectiveVersionID())
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(taggingXML{
		Xmlns:  "http://s3.amazonaws.com/doc/2006-03-01/",
		TagSet: tagSetXML{Tags: sortedTagEntries(obj.Tags)},
	})
}

func (h *ObjectHandlers) PutObjectTagging(w http.ResponseWriter, r *http.Request) {
	if h.Versions == nil {
		h.NotImplemented(w, r)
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
	payload, err := httpapi.ReadBody(w, r, 64<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var doc taggingXML
	if err := decodeXMLRequest(payload, &doc); err != nil || doc.XMLName.Local != "Tagging" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	tags, err := validateTagEntries(doc.TagSet.Tags, maxObjectTags)
	if err != nil {
		writeTagValidationError(w, r, err)
		return
	}

	versionID := r.URL.Query().Get("versionId")
	if _, ok := h.loadObjectVersionForSubresource(w, r, bucket, key); !ok {
		return
	}
	effectiveVID, err := h.Versions.UpdateObjectTags(r.Context(), bucketName, key, versionID, tags)
	if errors.Is(err, metadata.ErrObjectNotFound) {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
		return
	}
	if err != nil {
		h.logError("update object tags", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", effectiveVID)
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) DeleteObjectTagging(w http.ResponseWriter, r *http.Request) {
	if h.Versions == nil {
		h.NotImplemented(w, r)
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
	if _, ok := h.loadObjectVersionForSubresource(w, r, bucket, key); !ok {
		return
	}
	versionID := r.URL.Query().Get("versionId")
	effectiveVID, err := h.Versions.UpdateObjectTags(r.Context(), bucketName, key, versionID, nil)
	if errors.Is(err, metadata.ErrObjectNotFound) {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
		return
	}
	if err != nil {
		h.logError("delete object tags", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", effectiveVID)
	}
	w.WriteHeader(http.StatusNoContent)
}
