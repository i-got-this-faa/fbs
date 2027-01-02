package s3

import (
	"encoding/base64"
	"encoding/xml"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

const (
	defaultMaxBuckets = 10000
	maxAllowedBuckets = 10000
)

type listAllMyBucketsResult struct {
	XMLName           xml.Name        `xml:"ListAllMyBucketsResult"`
	Xmlns             string          `xml:"xmlns,attr"`
	Owner             bucketListOwner `xml:"Owner"`
	Buckets           bucketList      `xml:"Buckets"`
	ContinuationToken string          `xml:"ContinuationToken,omitempty"`
	Prefix            string          `xml:"Prefix,omitempty"`
}

type bucketListOwner struct {
	ID          string `xml:"ID"`
	DisplayName string `xml:"DisplayName"`
}

type bucketList struct {
	Buckets []bucketListEntry `xml:"Bucket"`
}

type bucketListEntry struct {
	Name         string `xml:"Name"`
	CreationDate string `xml:"CreationDate"`
}

func (h *ObjectHandlers) ListBuckets(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.UserID == "" {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
		return
	}

	q := r.URL.Query()
	maxBuckets := defaultMaxBuckets
	if rawMax := strings.TrimSpace(q.Get("max-buckets")); rawMax != "" {
		parsed, err := strconv.Atoi(rawMax)
		if err != nil || parsed < 1 || parsed > maxAllowedBuckets {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
			return
		}
		maxBuckets = parsed
	}

	prefix := q.Get("prefix")
	startAfter := ""
	if rawToken := strings.TrimSpace(q.Get("continuation-token")); rawToken != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(rawToken)
		if err != nil || len(decoded) == 0 || len(decoded) > 256 {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, messageInvalidArgument)
			return
		}
		startAfter = string(decoded)
	}

	buckets, err := h.listBucketsForPrincipal(r, principal)
	if err != nil {
		h.logError("list buckets", err, "", "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}

	// Paginated ListBuckets orders lexicographically by bucket name per AWS S3.
	if q.Has("max-buckets") || q.Has("continuation-token") || prefix != "" {
		slices.SortFunc(buckets, func(a, b metadata.Bucket) int {
			return strings.Compare(a.Name, b.Name)
		})
	}

	filtered := make([]metadata.Bucket, 0, len(buckets))
	for _, b := range buckets {
		if prefix != "" && !strings.HasPrefix(b.Name, prefix) {
			continue
		}
		if startAfter != "" && b.Name <= startAfter {
			continue
		}
		filtered = append(filtered, b)
	}

	nextToken := ""
	if len(filtered) > maxBuckets {
		filtered = filtered[:maxBuckets]
		nextToken = base64.RawURLEncoding.EncodeToString([]byte(filtered[len(filtered)-1].Name))
	}

	result := listAllMyBucketsResult{
		Xmlns: "http://s3.amazonaws.com/doc/2006-03-01/",
		Owner: bucketListOwner{
			ID:          principal.UserID,
			DisplayName: principal.DisplayName,
		},
		Buckets:           bucketList{Buckets: make([]bucketListEntry, 0, len(filtered))},
		ContinuationToken: nextToken,
		Prefix:            prefix,
	}
	for _, bucket := range filtered {
		result.Buckets.Buckets = append(result.Buckets.Buckets, bucketListEntry{
			Name:         bucket.Name,
			CreationDate: bucket.CreatedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
		})
	}

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(result)
}

func (h *ObjectHandlers) listBucketsForPrincipal(r *http.Request, principal auth.Principal) ([]metadata.Bucket, error) {
	if principal.Role == iam.RoleAdmin {
		return h.Buckets.List(r.Context())
	}

	owned, err := h.Buckets.ListByOwner(r.Context(), principal.UserID)
	if err != nil {
		return nil, err
	}

	if h.Grants == nil {
		return owned, nil
	}

	grantedNames, err := h.Grants.ListBucketNamesWithActiveGrants(r.Context(), principal.UserID)
	if err != nil {
		return nil, err
	}
	if len(grantedNames) == 0 {
		return owned, nil
	}

	granted, err := h.Buckets.ListByNames(r.Context(), grantedNames)
	if err != nil {
		return nil, err
	}

	return mergeBucketsByName(owned, granted), nil
}

func mergeBucketsByName(owned, granted []metadata.Bucket) []metadata.Bucket {
	byName := make(map[string]metadata.Bucket, len(owned)+len(granted))
	for _, b := range owned {
		byName[b.Name] = b
	}
	for _, b := range granted {
		if _, exists := byName[b.Name]; !exists {
			byName[b.Name] = b
		}
	}

	merged := make([]metadata.Bucket, 0, len(byName))
	for _, b := range byName {
		merged = append(merged, b)
	}
	slices.SortFunc(merged, func(a, b metadata.Bucket) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return merged
}
