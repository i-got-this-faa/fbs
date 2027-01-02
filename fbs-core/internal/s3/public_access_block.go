package s3

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"strings"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

type PublicAccessBlockConfig struct {
	XMLName               xml.Name `xml:"PublicAccessBlockConfiguration" json:"-"`
	Xmlns                 string   `xml:"xmlns,attr,omitempty" json:"-"`
	BlockPublicAcls       bool     `xml:"BlockPublicAcls" json:"block_public_acls"`
	IgnorePublicAcls      bool     `xml:"IgnorePublicAcls" json:"ignore_public_acls"`
	BlockPublicPolicy     bool     `xml:"BlockPublicPolicy" json:"block_public_policy"`
	RestrictPublicBuckets bool     `xml:"RestrictPublicBuckets" json:"restrict_public_buckets"`
}

func parseBucketPublicAccessBlock(bucket *metadata.Bucket) PublicAccessBlockConfig {
	if bucket == nil || strings.TrimSpace(bucket.PublicAccessBlockJSON) == "" {
		return PublicAccessBlockConfig{}
	}
	var cfg PublicAccessBlockConfig
	_ = json.Unmarshal([]byte(bucket.PublicAccessBlockJSON), &cfg)
	return cfg
}

func (h *ObjectHandlers) GetPublicAccessBlock(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketPublicAccessBlock, "", "")
	if !ok {
		return
	}
	if strings.TrimSpace(bucket.PublicAccessBlockJSON) == "" {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchPublicAccessBlock, "The public access block configuration was not found")
		return
	}
	cfg := parseBucketPublicAccessBlock(bucket)
	cfg.Xmlns = "http://s3.amazonaws.com/doc/2006-03-01/"
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(cfg)
}

func (h *ObjectHandlers) PutPublicAccessBlock(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketPublicAccessBlock, "", ""); !ok {
		return
	}
	raw, err := httpapi.ReadBody(w, r, 16<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var cfg PublicAccessBlockConfig
	if err := decodeXMLRequest(raw, &cfg); err != nil || cfg.XMLName.Local != "PublicAccessBlockConfiguration" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if err := h.Buckets.UpdatePublicAccessBlock(r.Context(), bucketName, string(encoded)); err != nil {
		h.logError("update public access block", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) DeletePublicAccessBlock(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketPublicAccessBlock, "", ""); !ok {
		return
	}
	if err := h.Buckets.UpdatePublicAccessBlock(r.Context(), bucketName, ""); err != nil {
		h.logError("delete public access block", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
