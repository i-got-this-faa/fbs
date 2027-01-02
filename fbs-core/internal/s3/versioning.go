package s3

import (
	"encoding/xml"
	"net/http"
	"strings"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

type versioningConfigurationXML struct {
	XMLName xml.Name `xml:"VersioningConfiguration"`
	Xmlns   string   `xml:"xmlns,attr,omitempty"`
	Status  string   `xml:"Status,omitempty"`
}

func (h *ObjectHandlers) GetBucketVersioning(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketVersioning, "", "")
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(versioningConfigurationXML{
		Xmlns:  "http://s3.amazonaws.com/doc/2006-03-01/",
		Status: bucket.VersioningStatus,
	})
}

func (h *ObjectHandlers) PutBucketVersioning(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketVersioning, "", "")
	if !ok {
		return
	}

	payload, err := httpapi.ReadBody(w, r, 16<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var cfg versioningConfigurationXML
	if err := decodeXMLRequest(payload, &cfg); err != nil || cfg.XMLName.Local != "VersioningConfiguration" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}

	status := strings.TrimSpace(cfg.Status)
	if status != metadata.VersioningEnabled && status != metadata.VersioningSuspended {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "Versioning status must be Enabled or Suspended.")
		return
	}
	if bucket.ObjectLockEnabled && status == metadata.VersioningSuspended {
		WriteS3Error(w, r, http.StatusConflict, codeInvalidBucketState, "An Object Lock configuration is present on this bucket, so the versioning state cannot be changed.")
		return
	}

	if err := h.Buckets.UpdateVersioning(r.Context(), bucketName, status); err != nil {
		h.logError("update bucket versioning", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}
