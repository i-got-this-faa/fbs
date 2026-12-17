package s3

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/archive"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

func (h *ObjectHandlers) archived(obj *metadata.Object) bool {
	return h.ArchiveObject != nil && h.ArchiveObject(obj)
}

func archiveItem(obj *metadata.Object) archive.Item {
	key, _ := archive.Key(obj.StoragePath)
	checksum := archive.KeyChecksum(key)
	return archive.Item{Generation: obj.StoragePath, Size: obj.Size, SHA256: checksum}
}
func (h *ObjectHandlers) setRestoreHeader(w http.ResponseWriter, obj *metadata.Object) {
	if !h.archived(obj) || h.ArchiveCache == nil {
		return
	}
	pending, expiry := h.ArchiveCache.Status(archiveItem(obj))
	if pending {
		w.Header().Set("x-amz-restore", `ongoing-request="true"`)
	}
	if !expiry.IsZero() {
		w.Header().Set("x-amz-restore", `ongoing-request="false", expiry-date="`+expiry.Format(http.TimeFormat)+`"`)
	}
}

func (h *ObjectHandlers) RestoreObject(w http.ResponseWriter, r *http.Request) {
	bucket, key := objectRouteParams(r)
	if !h.ensureBucketAction(w, r, bucket, iam.ActionRestoreObject, key, "") {
		return
	}
	data, err := httpapi.ReadBody(w, r, 4096)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	checks, err := newChecksumPipeline(r)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidDigest, messageInvalidDigest)
		return
	}
	_, _ = checks.writer.Write(data)
	if checks.Validate() != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeBadDigest, messageBadDigest)
		return
	}
	var req struct {
		XMLName xml.Name `xml:"RestoreRequest"`
		Days    int      `xml:"Days"`
		Tier    string   `xml:"GlacierJobParameters>Tier"`
		Type    string   `xml:"Type"`
	}
	if decodeXMLRequest(data, &req) != nil || req.Days < 1 || req.Days > 365 {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	if req.Type != "" || (req.Tier != "" && req.Tier != "Standard") {
		h.NotImplemented(w, r)
		return
	}
	obj, err := h.Objects.GetByKey(r.Context(), bucket, key)
	if errors.Is(err, metadata.ErrObjectNotFound) {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
		return
	}
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if !h.archived(obj) {
		writeInvalidArchiveState(w, r)
		return
	}
	if h.ArchiveCache == nil || h.RetrieveArchive == nil {
		WriteS3Error(w, r, http.StatusServiceUnavailable, "ServiceUnavailable", "Archive retrieval is unavailable.")
		return
	}
	item := archiveItem(obj)
	if item.SHA256 == "" {
		if h.ArchiveChecksum != nil {
			item.SHA256, err = h.ArchiveChecksum(r.Context(), obj)
		}
		if err != nil || item.SHA256 == "" {
			if err == nil {
				err = archive.ErrUnavailable
			}
			h.logError("missing full-object archive checksum", err, bucket, key, obj.StoragePath)
			WriteS3Error(w, r, http.StatusServiceUnavailable, "ServiceUnavailable", "Archive checksum is temporarily unavailable.")
			return
		}
	}
	hit, err := h.ArchiveCache.Restore(context.WithoutCancel(r.Context()), item, req.Days, func(ctx context.Context) (io.ReadCloser, error) {
		current, err := h.Objects.GetByKey(ctx, bucket, key)
		if err != nil {
			return nil, err
		}
		if current.StoragePath != obj.StoragePath {
			return nil, archive.ErrUnavailable
		}
		return h.RetrieveArchive(ctx, obj)
	})
	if errors.Is(err, archive.ErrCapacity) {
		WriteS3Error(w, r, http.StatusServiceUnavailable, "SlowDown", "Archive restore capacity is temporarily unavailable.")
		return
	}
	if errors.Is(err, archive.ErrInProgress) {
		WriteS3Error(w, r, http.StatusConflict, "RestoreAlreadyInProgress", "Object restore is already in progress.")
		return
	}
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if hit {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
func writeInvalidArchiveState(w http.ResponseWriter, r *http.Request) {
	WriteS3Error(w, r, http.StatusForbidden, "InvalidObjectState", "The operation is not valid for the object's storage class or restore state.")
}
