package s3

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

const (
	ownershipBucketOwnerEnforced  = "BucketOwnerEnforced"
	ownershipBucketOwnerPreferred = "BucketOwnerPreferred"
	ownershipObjectWriter         = "ObjectWriter"

	aclURIAllUsers           = "http://acs.amazonaws.com/groups/global/AllUsers"
	aclURIAuthenticatedUsers = "http://acs.amazonaws.com/groups/global/AuthenticatedUsers"
	aclURILogDelivery        = "http://acs.amazonaws.com/groups/s3/LogDelivery"
)

type ownershipControlsXML struct {
	XMLName xml.Name                 `xml:"OwnershipControls"`
	Xmlns   string                   `xml:"xmlns,attr,omitempty"`
	Rules   []ownershipControlRuleXL `xml:"Rule"`
}

type ownershipControlRuleXL struct {
	ObjectOwnership string `xml:"ObjectOwnership"`
}

type StoredACL struct {
	OwnerID          string          `json:"owner_id"`
	OwnerDisplayName string          `json:"owner_display_name"`
	Grants           []StoredACLRule `json:"grants"`
}

type StoredACLRule struct {
	Type        string `json:"type"` // CanonicalUser | Group
	ID          string `json:"id,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	URI         string `json:"uri,omitempty"`
	Permission  string `json:"permission"` // READ | WRITE | READ_ACP | WRITE_ACP | FULL_CONTROL
}

func (a *StoredACL) IsPublic() bool {
	if a == nil {
		return false
	}
	for _, g := range a.Grants {
		if g.Type == "Group" && (g.URI == aclURIAllUsers || g.URI == aclURIAuthenticatedUsers) {
			return true
		}
	}
	return false
}

func (a *StoredACL) HasNonOwnerGrants(ownerID string) bool {
	if a == nil {
		return false
	}
	for _, g := range a.Grants {
		if g.Type == "Group" {
			return true
		}
		if g.Type == "CanonicalUser" && g.ID != ownerID {
			return true
		}
	}
	return false
}

type accessControlPolicyXML struct {
	XMLName           xml.Name      `xml:"AccessControlPolicy"`
	Xmlns             string        `xml:"xmlns,attr,omitempty"`
	Owner             Owner         `xml:"Owner"`
	AccessControlList aclGrantSetXL `xml:"AccessControlList"`
}

type aclGrantSetXL struct {
	Grants []aclGrantXML `xml:"Grant"`
}

type aclGrantXML struct {
	Grantee    aclGranteeXML `xml:"Grantee"`
	Permission string        `xml:"Permission"`
}

type aclGranteeXML struct {
	XmlnsXsi    string `xml:"xmlns:xsi,attr,omitempty"`
	XsiType     string `xml:"xsi:type,attr,omitempty"`
	Type        string `xml:"type,attr,omitempty"`
	ID          string `xml:"ID,omitempty"`
	DisplayName string `xml:"DisplayName,omitempty"`
	URI         string `xml:"URI,omitempty"`
}

func parseStoredACL(raw string) *StoredACL {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var acl StoredACL
	if err := json.Unmarshal([]byte(raw), &acl); err != nil {
		return nil
	}
	return &acl
}

func defaultOwnerACL(ownerID, displayName string) *StoredACL {
	if displayName == "" {
		displayName = ownerID
	}
	return &StoredACL{
		OwnerID:          ownerID,
		OwnerDisplayName: displayName,
		Grants: []StoredACLRule{
			{Type: "CanonicalUser", ID: ownerID, DisplayName: displayName, Permission: "FULL_CONTROL"},
		},
	}
}

func buildCannedACL(canned, ownerID, ownerName, bucketOwnerID, bucketOwnerName string) (*StoredACL, error) {
	acl := defaultOwnerACL(ownerID, ownerName)
	switch strings.ToLower(strings.TrimSpace(canned)) {
	case "", "private":
		return acl, nil
	case "public-read":
		acl.Grants = append(acl.Grants, StoredACLRule{Type: "Group", URI: aclURIAllUsers, Permission: "READ"})
	case "public-read-write":
		acl.Grants = append(acl.Grants,
			StoredACLRule{Type: "Group", URI: aclURIAllUsers, Permission: "READ"},
			StoredACLRule{Type: "Group", URI: aclURIAllUsers, Permission: "WRITE"},
		)
	case "authenticated-read":
		acl.Grants = append(acl.Grants, StoredACLRule{Type: "Group", URI: aclURIAuthenticatedUsers, Permission: "READ"})
	case "log-delivery-write":
		acl.Grants = append(acl.Grants,
			StoredACLRule{Type: "Group", URI: aclURILogDelivery, Permission: "WRITE"},
			StoredACLRule{Type: "Group", URI: aclURILogDelivery, Permission: "READ_ACP"},
		)
	case "bucket-owner-read":
		if bucketOwnerID != "" && bucketOwnerID != ownerID {
			acl.Grants = append(acl.Grants, StoredACLRule{Type: "CanonicalUser", ID: bucketOwnerID, DisplayName: bucketOwnerName, Permission: "READ"})
		}
	case "bucket-owner-full-control":
		if bucketOwnerID != "" && bucketOwnerID != ownerID {
			acl.Grants = append(acl.Grants, StoredACLRule{Type: "CanonicalUser", ID: bucketOwnerID, DisplayName: bucketOwnerName, Permission: "FULL_CONTROL"})
		}
	default:
		return nil, errors.New("invalid canned ACL")
	}
	return acl, nil
}

func parseACLGrantHeaders(r *http.Request, ownerID, ownerName string) (*StoredACL, bool, error) {
	headerPerms := []struct {
		header string
		perm   string
	}{
		{"x-amz-grant-read", "READ"},
		{"x-amz-grant-write", "WRITE"},
		{"x-amz-grant-read-acp", "READ_ACP"},
		{"x-amz-grant-write-acp", "WRITE_ACP"},
		{"x-amz-grant-full-control", "FULL_CONTROL"},
	}
	var grants []StoredACLRule
	found := false
	for _, hp := range headerPerms {
		val := strings.TrimSpace(r.Header.Get(hp.header))
		if val == "" {
			continue
		}
		found = true
		for item := range strings.SplitSeq(val, ",") {
			item = strings.TrimSpace(item)
			k, v, ok := strings.Cut(item, "=")
			if !ok {
				return nil, true, errors.New("invalid grant header")
			}
			v = strings.Trim(strings.TrimSpace(v), `"`)
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "id":
				grants = append(grants, StoredACLRule{Type: "CanonicalUser", ID: v, DisplayName: v, Permission: hp.perm})
			case "uri":
				grants = append(grants, StoredACLRule{Type: "Group", URI: v, Permission: hp.perm})
			default:
				return nil, true, errors.New("unsupported grant grantee")
			}
		}
	}
	if !found {
		return nil, false, nil
	}
	return &StoredACL{
		OwnerID:          ownerID,
		OwnerDisplayName: ownerName,
		Grants:           grants,
	}, true, nil
}

func parseACLXML(raw []byte, defaultOwnerID, defaultOwnerName string) (*StoredACL, error) {
	var doc accessControlPolicyXML
	if err := decodeXMLRequest(raw, &doc); err != nil || doc.XMLName.Local != "AccessControlPolicy" {
		return nil, errors.New("malformed ACL XML")
	}
	ownerID := strings.TrimSpace(doc.Owner.ID)
	ownerName := strings.TrimSpace(doc.Owner.DisplayName)
	if ownerID == "" {
		ownerID = defaultOwnerID
	}
	if ownerName == "" {
		ownerName = defaultOwnerName
	}
	acl := &StoredACL{OwnerID: ownerID, OwnerDisplayName: ownerName}
	for _, g := range doc.AccessControlList.Grants {
		perm := strings.ToUpper(strings.TrimSpace(g.Permission))
		switch perm {
		case "READ", "WRITE", "READ_ACP", "WRITE_ACP", "FULL_CONTROL":
		default:
			return nil, errors.New("invalid ACL permission")
		}
		gType := g.Grantee.XsiType
		if gType == "" {
			gType = g.Grantee.Type
		}
		if g.Grantee.URI != "" || strings.EqualFold(gType, "Group") {
			acl.Grants = append(acl.Grants, StoredACLRule{
				Type:       "Group",
				URI:        strings.TrimSpace(g.Grantee.URI),
				Permission: perm,
			})
		} else if g.Grantee.ID != "" {
			acl.Grants = append(acl.Grants, StoredACLRule{
				Type:        "CanonicalUser",
				ID:          strings.TrimSpace(g.Grantee.ID),
				DisplayName: strings.TrimSpace(g.Grantee.DisplayName),
				Permission:  perm,
			})
		} else {
			return nil, errors.New("invalid ACL grantee")
		}
	}
	return acl, nil
}

func encodeACLXML(acl *StoredACL) accessControlPolicyXML {
	grants := make([]aclGrantXML, 0, len(acl.Grants))
	// Emit Group grants before CanonicalUser grants to match AWS S3 / ceph/s3-tests ordering.
	for _, wantGroup := range []bool{true, false} {
		for _, g := range acl.Grants {
			isGroup := g.Type == "Group"
			if isGroup != wantGroup {
				continue
			}
			grantee := aclGranteeXML{
				XmlnsXsi: "http://www.w3.org/2001/XMLSchema-instance",
				XsiType:  g.Type,
			}
			if isGroup {
				grantee.URI = g.URI
			} else {
				grantee.ID = g.ID
				grantee.DisplayName = g.DisplayName
			}
			grants = append(grants, aclGrantXML{
				Grantee:    grantee,
				Permission: g.Permission,
			})
		}
	}
	return accessControlPolicyXML{
		Xmlns: "http://s3.amazonaws.com/doc/2006-03-01/",
		Owner: Owner{ID: acl.OwnerID, DisplayName: acl.OwnerDisplayName},
		AccessControlList: aclGrantSetXL{
			Grants: grants,
		},
	}
}

func (h *ObjectHandlers) resolveUserDisplayName(r *http.Request, userID string) string {
	if h.Users != nil && userID != "" {
		if u, err := h.Users.GetByID(r.Context(), userID); err == nil && u != nil && u.DisplayName != "" {
			return u.DisplayName
		}
	}
	return userID
}

// parseWriteObjectACL validates x-amz-acl / x-amz-grant-* headers on object
// writes, enforcing Object Ownership and PublicAccessBlock.BlockPublicAcls.
func (h *ObjectHandlers) parseWriteObjectACL(w http.ResponseWriter, r *http.Request, bucket *metadata.Bucket) (string, bool) {
	canned := strings.TrimSpace(r.Header.Get("x-amz-acl"))
	hasGrants := hasAnyHeader(r, aclGrantHeaderNames)
	if canned == "" && !hasGrants {
		return "", true
	}

	ownership := bucket.EffectiveOwnershipControls()
	if ownership == ownershipBucketOwnerEnforced {
		if !hasGrants && (strings.EqualFold(canned, "private") || strings.EqualFold(canned, "bucket-owner-full-control")) {
			return "", true
		}
		WriteS3Error(w, r, http.StatusBadRequest, codeAccessControlListNotSupported, "The bucket does not allow ACLs")
		return "", false
	}

	principal, _ := auth.PrincipalFromContext(r.Context())
	ownerID := bucket.OwnerID
	if ownership == ownershipObjectWriter && principal.UserID != "" {
		ownerID = principal.UserID
	}
	ownerName := h.resolveUserDisplayName(r, ownerID)
	bucketOwnerName := h.resolveUserDisplayName(r, bucket.OwnerID)

	var acl *StoredACL
	var err error
	if hasGrants {
		if canned != "" {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "Cannot specify both x-amz-acl and grant headers.")
			return "", false
		}
		acl, _, err = parseACLGrantHeaders(r, ownerID, ownerName)
	} else {
		acl, err = buildCannedACL(canned, ownerID, ownerName, bucket.OwnerID, bucketOwnerName)
	}
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, err.Error())
		return "", false
	}

	pab := parseBucketPublicAccessBlock(bucket)
	if pab.BlockPublicAcls && acl.IsPublic() {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, "Access Denied because public ACLs are blocked.")
		return "", false
	}
	b, err := json.Marshal(acl)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return "", false
	}
	return string(b), true
}

var aclGrantHeaderNames = []string{
	"x-amz-grant-read",
	"x-amz-grant-write",
	"x-amz-grant-read-acp",
	"x-amz-grant-write-acp",
	"x-amz-grant-full-control",
}

func (h *ObjectHandlers) GetBucketOwnershipControls(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketOwnershipControls, "", "")
	if !ok {
		return
	}
	if strings.TrimSpace(bucket.OwnershipControls) == "" {
		WriteS3Error(w, r, http.StatusNotFound, codeOwnershipControlsNotFound, "The bucket ownership controls were not found")
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(ownershipControlsXML{
		Xmlns: "http://s3.amazonaws.com/doc/2006-03-01/",
		Rules: []ownershipControlRuleXL{{ObjectOwnership: bucket.OwnershipControls}},
	})
}

func (h *ObjectHandlers) PutBucketOwnershipControls(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketOwnershipControls, "", "")
	if !ok {
		return
	}
	raw, err := httpapi.ReadBody(w, r, 16<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var doc ownershipControlsXML
	if err := decodeXMLRequest(raw, &doc); err != nil || doc.XMLName.Local != "OwnershipControls" || len(doc.Rules) != 1 {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	val := strings.TrimSpace(doc.Rules[0].ObjectOwnership)
	switch val {
	case ownershipBucketOwnerEnforced, ownershipBucketOwnerPreferred, ownershipObjectWriter:
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, "Invalid ObjectOwnership value.")
		return
	}
	if val == ownershipBucketOwnerEnforced {
		if acl := parseStoredACL(bucket.ACLJSON); acl != nil && acl.HasNonOwnerGrants(bucket.OwnerID) {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidBucketAclWithOwnership, "Bucket cannot have ACLs set with ObjectOwnership's BucketOwnerEnforced setting")
			return
		}
	}
	if err := h.Buckets.UpdateOwnershipControls(r.Context(), bucketName, val); err != nil {
		h.logError("update ownership controls", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) DeleteBucketOwnershipControls(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketOwnershipControls, "", ""); !ok {
		return
	}
	if err := h.Buckets.UpdateOwnershipControls(r.Context(), bucketName, ""); err != nil {
		h.logError("delete ownership controls", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *ObjectHandlers) GetBucketACL(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketAcl, "", "")
	if !ok {
		return
	}
	ownerName := h.resolveUserDisplayName(r, bucket.OwnerID)
	var acl *StoredACL
	if bucket.EffectiveOwnershipControls() != ownershipBucketOwnerEnforced {
		acl = parseStoredACL(bucket.ACLJSON)
	}
	if acl == nil {
		acl = defaultOwnerACL(bucket.OwnerID, ownerName)
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(encodeACLXML(acl))
}

func (h *ObjectHandlers) PutBucketACL(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketAcl, "", "")
	if !ok {
		return
	}
	if bucket.EffectiveOwnershipControls() == ownershipBucketOwnerEnforced {
		WriteS3Error(w, r, http.StatusBadRequest, codeAccessControlListNotSupported, "The bucket does not allow ACLs")
		return
	}

	ownerName := h.resolveUserDisplayName(r, bucket.OwnerID)
	acl, ok := h.parsePutACLRequest(w, r, bucket, bucket.OwnerID, ownerName)
	if !ok {
		return
	}
	b, err := json.Marshal(acl)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if err := h.Buckets.UpdateACL(r.Context(), bucketName, string(b)); err != nil {
		h.logError("update bucket acl", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) GetObjectACL(w http.ResponseWriter, r *http.Request) {
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetObjectAcl, key, "")
	if !ok {
		return
	}
	obj, ok := h.loadObjectVersionForSubresource(w, r, bucket, key)
	if !ok {
		return
	}
	ownerName := h.resolveUserDisplayName(r, bucket.OwnerID)
	var acl *StoredACL
	if bucket.EffectiveOwnershipControls() != ownershipBucketOwnerEnforced {
		acl = parseStoredACL(obj.ACLJSON)
	}
	if acl == nil {
		acl = defaultOwnerACL(bucket.OwnerID, ownerName)
	}
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", obj.EffectiveVersionID())
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(encodeACLXML(acl))
}

func (h *ObjectHandlers) PutObjectACL(w http.ResponseWriter, r *http.Request) {
	if h.Versions == nil {
		h.NotImplemented(w, r)
		return
	}
	bucketName, key := objectRouteParams(r)
	if key == "" {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, messageInvalidRequest)
		return
	}
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutObjectAcl, key, "")
	if !ok {
		return
	}
	if bucket.EffectiveOwnershipControls() == ownershipBucketOwnerEnforced {
		WriteS3Error(w, r, http.StatusBadRequest, codeAccessControlListNotSupported, "The bucket does not allow ACLs")
		return
	}
	if _, ok := h.loadObjectVersionForSubresource(w, r, bucket, key); !ok {
		return
	}
	ownerName := h.resolveUserDisplayName(r, bucket.OwnerID)
	acl, ok := h.parsePutACLRequest(w, r, bucket, bucket.OwnerID, ownerName)
	if !ok {
		return
	}
	b, err := json.Marshal(acl)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	effectiveVID, err := h.Versions.UpdateObjectACL(r.Context(), bucketName, key, r.URL.Query().Get("versionId"), string(b))
	if errors.Is(err, metadata.ErrObjectNotFound) {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchKey, messageNoSuchKey)
		return
	}
	if err != nil {
		h.logError("update object acl", err, bucketName, key, "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if bucket.VersioningStatus != "" {
		w.Header().Set("x-amz-version-id", effectiveVID)
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) parsePutACLRequest(w http.ResponseWriter, r *http.Request, bucket *metadata.Bucket, ownerID, ownerName string) (*StoredACL, bool) {
	canned := strings.TrimSpace(r.Header.Get("x-amz-acl"))
	grantACL, hasGrants, err := parseACLGrantHeaders(r, ownerID, ownerName)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, err.Error())
		return nil, false
	}

	raw, err := httpapi.ReadBody(w, r, 64<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return nil, false
	}
	hasBody := len(strings.TrimSpace(string(raw))) > 0

	var acl *StoredACL
	switch {
	case hasBody:
		acl, err = parseACLXML(raw, ownerID, ownerName)
		if err != nil {
			WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
			return nil, false
		}
	case hasGrants:
		acl = grantACL
	case canned != "":
		acl, err = buildCannedACL(canned, ownerID, ownerName, bucket.OwnerID, ownerName)
		if err != nil {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, err.Error())
			return nil, false
		}
	default:
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return nil, false
	}

	pab := parseBucketPublicAccessBlock(bucket)
	if pab.BlockPublicAcls && acl.IsPublic() {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, "Access Denied because public ACLs are blocked.")
		return nil, false
	}
	return acl, true
}

func aclAllowsAction(acl *StoredACL, principal auth.Principal, action iam.Action, pab PublicAccessBlockConfig) bool {
	if acl == nil {
		return false
	}
	requiredPerm := requiredACLPermission(action)
	if requiredPerm == "" {
		return false
	}
	for _, g := range acl.Grants {
		if g.Permission != "FULL_CONTROL" && g.Permission != requiredPerm {
			continue
		}
		if g.Type == "Group" {
			if pab.IgnorePublicAcls && (g.URI == aclURIAllUsers || g.URI == aclURIAuthenticatedUsers) {
				continue
			}
			if g.URI == aclURIAllUsers {
				return true
			}
			if g.URI == aclURIAuthenticatedUsers && !principal.Anonymous && principal.UserID != "" {
				return true
			}
		} else if g.Type == "CanonicalUser" && !principal.Anonymous {
			if g.ID == principal.UserID || (principal.AccessKeyID != "" && g.ID == principal.AccessKeyID) {
				return true
			}
		}
	}
	return false
}

func requiredACLPermission(action iam.Action) string {
	switch action {
	case iam.ActionListBucket, iam.ActionGetObject, iam.ActionRestoreObject:
		return "READ"
	case iam.ActionPutObject, iam.ActionDeleteObject, iam.ActionAbortMultipartUpload:
		return "WRITE"
	case iam.ActionGetBucketAcl, iam.ActionGetObjectAcl:
		return "READ_ACP"
	case iam.ActionPutBucketAcl, iam.ActionPutObjectAcl:
		return "WRITE_ACP"
	default:
		return ""
	}
}
