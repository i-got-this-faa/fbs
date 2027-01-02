package s3

import (
	"encoding/xml"
	"net/http"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3policy"
)

type policyStatusXML struct {
	XMLName  xml.Name `xml:"PolicyStatus"`
	Xmlns    string   `xml:"xmlns,attr,omitempty"`
	IsPublic bool     `xml:"IsPublic"`
}

func (h *ObjectHandlers) GetBucketPolicy(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketPolicy, "", "")
	if !ok {
		return
	}
	if strings.TrimSpace(bucket.PolicyJSON) == "" {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchBucketPolicy, "The bucket policy does not exist")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(bucket.PolicyJSON))
}

func (h *ObjectHandlers) PutBucketPolicy(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketPolicy, "", "")
	if !ok {
		return
	}
	raw, err := httpapi.ReadBody(w, r, 64<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedPolicy, "Bucket policy payload is invalid.")
		return
	}
	doc, err := s3policy.Parse(raw, bucketName)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedPolicy, err.Error())
		return
	}

	pab := parseBucketPublicAccessBlock(bucket)
	if pab.BlockPublicPolicy && s3policy.IsPublic(doc) {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, "Access Denied because public bucket policies are blocked.")
		return
	}

	confirmSelf := strings.EqualFold(strings.TrimSpace(r.Header.Get("x-amz-confirm-remove-self-bucket-access")), "true")
	if principal, ok := auth.PrincipalFromContext(r.Context()); ok && !principal.Anonymous && !confirmSelf {
		if s3policy.DeniesSelfPolicyPut(doc, principal.UserID, principal.AccessKeyID, bucketName) {
			WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, "Access Denied: policy would deny self PutBucketPolicy without confirmation header.")
			return
		}
	}

	if err := h.Buckets.UpdatePolicy(r.Context(), bucketName, strings.TrimSpace(string(raw))); err != nil {
		h.logError("update bucket policy", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *ObjectHandlers) DeleteBucketPolicy(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionDeleteBucketPolicy, "", ""); !ok {
		return
	}
	if err := h.Buckets.UpdatePolicy(r.Context(), bucketName, ""); err != nil {
		h.logError("delete bucket policy", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *ObjectHandlers) GetBucketPolicyStatus(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketPolicyStatus, "", "")
	if !ok {
		return
	}
	if strings.TrimSpace(bucket.PolicyJSON) == "" && strings.TrimSpace(bucket.ACLJSON) == "" {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchBucketPolicy, "The bucket policy does not exist")
		return
	}

	pab := parseBucketPublicAccessBlock(bucket)
	isPublic := false
	if strings.TrimSpace(bucket.PolicyJSON) != "" && !pab.RestrictPublicBuckets {
		if doc, err := s3policy.Parse([]byte(bucket.PolicyJSON), bucketName); err == nil && s3policy.IsPublic(doc) {
			isPublic = true
		}
	}
	if !isPublic && !pab.IgnorePublicAcls && bucket.EffectiveOwnershipControls() != ownershipBucketOwnerEnforced {
		if acl := parseStoredACL(bucket.ACLJSON); acl != nil && acl.IsPublic() {
			isPublic = true
		}
	}

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(policyStatusXML{
		Xmlns:    "http://s3.amazonaws.com/doc/2006-03-01/",
		IsPublic: isPublic,
	})
}
