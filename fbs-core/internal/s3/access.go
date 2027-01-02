package s3

import (
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/authz"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3policy"
)

// authorize checks whether the request principal may perform action on the
// given bucket/key. On deny it writes AccessDenied; on evaluator failure it
// writes InternalError. Returns true only when access is allowed.
func (h *ObjectHandlers) authorize(w http.ResponseWriter, r *http.Request, action iam.Action, bucketName, objectKey, listPrefix string, bucket *metadata.Bucket) bool {
	allowed, err := h.evaluateAccess(r, action, bucketName, objectKey, listPrefix, bucket)
	if err != nil {
		h.logError("authorize", err, bucketName, objectKey, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return false
	}
	if !allowed {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
		return false
	}
	return true
}

// authorizeQuiet is like authorize but does not write an HTTP response.
// Used for multi-object delete per-key checks.
func (h *ObjectHandlers) authorizeQuiet(r *http.Request, action iam.Action, bucketName, objectKey string, bucket *metadata.Bucket) (bool, error) {
	return h.evaluateAccess(r, action, bucketName, objectKey, "", bucket)
}

func (h *ObjectHandlers) evaluateAccess(r *http.Request, action iam.Action, bucketName, objectKey, listPrefix string, bucket *metadata.Bucket) (bool, error) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		return false, nil
	}
	if !principal.Anonymous && strings.TrimSpace(principal.UserID) == "" {
		return false, nil
	}

	pab := parseBucketPublicAccessBlock(bucket)
	var policyDoc *s3policy.Document
	policyDecision := s3policy.DecisionImplicitDeny
	if bucket != nil && strings.TrimSpace(bucket.PolicyJSON) != "" {
		if parsed, err := s3policy.Parse([]byte(bucket.PolicyJSON), bucket.Name); err == nil {
			policyDoc = parsed
			policyDecision = s3policy.Evaluate(policyDoc, h.buildPolicyEvalRequest(r, principal, action, bucket, objectKey, listPrefix))
		}
	}

	// Explicit Deny in bucket policy overrides grants and owner access (except
	// system admin DeleteBucketPolicy recovery).
	if policyDecision == s3policy.DecisionDeny {
		if !(action == iam.ActionDeleteBucketPolicy && !principal.Anonymous && principal.Role == iam.RoleAdmin) {
			return false, nil
		}
	}

	// Authenticated admin, bucket owner, or matching FBS resource grant.
	if !principal.Anonymous {
		ownerID := ""
		if bucket != nil {
			ownerID = bucket.OwnerID
		}
		allowed, err := h.evaluator().Allow(r.Context(), authz.DecisionRequest{
			Principal:     principal,
			Action:        action,
			Bucket:        bucketName,
			ObjectKey:     objectKey,
			ListPrefix:    listPrefix,
			BucketOwnerID: ownerID,
		})
		if err != nil {
			return false, err
		}
		if allowed {
			return true, nil
		}
	}

	// Bucket policy Allow (blocked for non-owners when RestrictPublicBuckets is set
	// on a public bucket policy).
	if policyDecision == s3policy.DecisionAllow {
		if !(pab.RestrictPublicBuckets && s3policy.IsPublic(policyDoc)) {
			return true, nil
		}
	}

	// Bucket and object ACL evaluation (skipped under BucketOwnerEnforced).
	if bucket != nil && bucket.EffectiveOwnershipControls() != ownershipBucketOwnerEnforced {
		if acl := parseStoredACL(bucket.ACLJSON); aclAllowsAction(acl, principal, action, pab) {
			return true, nil
		}
		if objectKey != "" && h.Objects != nil {
			if obj, err := h.Objects.GetByKey(r.Context(), bucketName, objectKey); err == nil && obj != nil {
				if acl := parseStoredACL(obj.ACLJSON); aclAllowsAction(acl, principal, action, pab) {
					return true, nil
				}
			}
		}
	}

	return false, nil
}

func (h *ObjectHandlers) buildPolicyEvalRequest(r *http.Request, principal auth.Principal, action iam.Action, bucket *metadata.Bucket, objectKey, listPrefix string) s3policy.EvalRequest {
	sourceIP := ""
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil {
		sourceIP = host
	} else {
		sourceIP = strings.TrimSpace(r.RemoteAddr)
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if first, _, _ := strings.Cut(xff, ","); strings.TrimSpace(first) != "" {
			sourceIP = strings.TrimSpace(first)
		}
	}

	secureTransport := r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
	q := r.URL.Query()
	prefix := listPrefix
	if prefix == "" {
		prefix = q.Get("prefix")
	}

	var existingTags map[string]string
	if objectKey != "" && h.Objects != nil {
		if obj, err := h.Objects.GetByKey(r.Context(), bucket.Name, objectKey); err == nil && obj != nil {
			existingTags = obj.Tags
		}
	}
	reqTags, _ := parseTaggingHeader(r.Header.Get("x-amz-tagging"))

	return s3policy.EvalRequest{
		PrincipalUserID:      principal.UserID,
		PrincipalAccessKeyID: principal.AccessKeyID,
		Anonymous:            principal.Anonymous,
		Action:               string(action),
		Bucket:               bucket.Name,
		ObjectKey:            objectKey,
		SourceIP:             sourceIP,
		SecureTransport:      secureTransport,
		Referer:              r.Header.Get("Referer"),
		UserAgent:            r.UserAgent(),
		Prefix:               prefix,
		Delimiter:            q.Get("delimiter"),
		MaxKeys:              q.Get("max-keys"),
		ACLHeader:            r.Header.Get("x-amz-acl"),
		CopySource:           r.Header.Get("x-amz-copy-source"),
		StorageClass:         r.Header.Get(storageClassHeader),
		ExistingObjectTags:   existingTags,
		RequestObjectTags:    reqTags,
	}
}

// authorizeBucketRelationship allows the request only when the principal is an
// admin, the bucket owner, holds an active grant, or has bucket policy/ACL
// access on the bucket.
func (h *ObjectHandlers) authorizeBucketRelationship(w http.ResponseWriter, r *http.Request, bucket *metadata.Bucket) bool {
	if bucket == nil {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
		return false
	}

	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
		return false
	}
	if !principal.Anonymous {
		if strings.TrimSpace(principal.UserID) == "" {
			WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
			return false
		}
		if principal.Role == iam.RoleAdmin || bucket.OwnerID == principal.UserID {
			return true
		}
		if h.Grants != nil {
			grants, err := h.Grants.ListActiveForGranteeBucket(r.Context(), principal.UserID, bucket.Name)
			if err != nil {
				h.logError("list grants for bucket relationship", err, bucket.Name, "", "")
				WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
				return false
			}
			if len(grants) > 0 {
				return true
			}
		}
	}

	// Allow DeleteObjects when a bucket policy or bucket ACL grants access.
	if strings.TrimSpace(bucket.PolicyJSON) != "" {
		return true
	}
	if bucket.EffectiveOwnershipControls() != ownershipBucketOwnerEnforced {
		pab := parseBucketPublicAccessBlock(bucket)
		if aclAllowsAction(parseStoredACL(bucket.ACLJSON), principal, iam.ActionDeleteObject, pab) {
			return true
		}
	}

	WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
	return false
}

func (h *ObjectHandlers) evaluator() *authz.Evaluator {
	if h.Authz != nil {
		return h.Authz
	}
	// Fail closed when no evaluator is wired.
	return &authz.Evaluator{}
}

// loadBucket loads bucket metadata without authorization.
func (h *ObjectHandlers) loadBucket(w http.ResponseWriter, r *http.Request, bucketName string) (*metadata.Bucket, bool) {
	if strings.TrimSpace(bucketName) == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return nil, false
	}

	bucket, err := h.Buckets.GetByName(r.Context(), bucketName)
	if errors.Is(err, metadata.ErrBucketNotFound) {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchBucket, messageNoSuchBucket)
		return nil, false
	}
	if err != nil {
		h.logError("load bucket", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return nil, false
	}
	return bucket, true
}

// loadBucketForAction loads the bucket and authorizes action-specific access.
func (h *ObjectHandlers) loadBucketForAction(w http.ResponseWriter, r *http.Request, bucketName string, action iam.Action, objectKey, listPrefix string) (*metadata.Bucket, bool) {
	bucket, ok := h.loadBucket(w, r, bucketName)
	if !ok {
		return nil, false
	}
	if !h.authorize(w, r, action, bucketName, objectKey, listPrefix, bucket) {
		return nil, false
	}
	return bucket, true
}

// ensureBucketAction authorizes the given action on an existing bucket.
// objectKey and listPrefix are optional depending on the action.
func (h *ObjectHandlers) ensureBucketAction(w http.ResponseWriter, r *http.Request, bucketName string, action iam.Action, objectKey, listPrefix string) bool {
	_, ok := h.loadBucketForAction(w, r, bucketName, action, objectKey, listPrefix)
	return ok
}

func requireSignedHeader(w http.ResponseWriter, r *http.Request, headerName string) bool {
	if requestHasSignedHeader(r, headerName) {
		return true
	}

	WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
	return false
}

func requestHasSignedHeader(r *http.Request, headerName string) bool {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || strings.TrimSpace(principal.SignedHeaders) == "" {
		return true
	}

	needle := strings.ToLower(headerName)
	for signedHeader := range strings.SplitSeq(principal.SignedHeaders, ";") {
		if strings.EqualFold(strings.TrimSpace(signedHeader), needle) {
			return true
		}
	}
	return false
}
