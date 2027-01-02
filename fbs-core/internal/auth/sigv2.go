package auth

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

// sigV2Subresources lists query parameters included in the S3 SigV2
// CanonicalizedResource string per the AWS S3 REST authentication spec.
var sigV2Subresources = map[string]bool{
	"accelerate":                   true,
	"acl":                          true,
	"analytics":                    true,
	"attributes":                   true,
	"cors":                         true,
	"delete":                       true,
	"encryption":                   true,
	"intelligent-tiering":          true,
	"inventory":                    true,
	"legal-hold":                   true,
	"lifecycle":                    true,
	"location":                     true,
	"logging":                      true,
	"metrics":                      true,
	"notification":                 true,
	"object-lock":                  true,
	"ownershipControls":            true,
	"partNumber":                   true,
	"policy":                       true,
	"policyStatus":                 true,
	"publicAccessBlock":            true,
	"replication":                  true,
	"requestPayment":               true,
	"response-cache-control":       true,
	"response-content-disposition": true,
	"response-content-encoding":    true,
	"response-content-language":    true,
	"response-content-type":        true,
	"response-expires":             true,
	"restore":                      true,
	"retention":                    true,
	"select":                       true,
	"tagging":                      true,
	"torrent":                      true,
	"uploadId":                     true,
	"uploads":                      true,
	"versionId":                    true,
	"versioning":                   true,
	"versions":                     true,
	"website":                      true,
}

// SigV2Authenticator validates AWS Signature Version 2 header and query-string
// presigned requests for S3 clients such as default boto3 presigned URLs.
type SigV2Authenticator struct {
	Repo metadata.SigV4UserRepository
	Now  func() time.Time
}

func (s *SigV2Authenticator) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func (s *SigV2Authenticator) Authenticate(r *http.Request) (Principal, error) {
	if authHeader := r.Header.Get("Authorization"); authHeader != "" {
		if strings.HasPrefix(authHeader, "AWS ") {
			return s.authenticateHeader(r, authHeader)
		}
		return Principal{}, ErrNotApplicable
	}

	q := r.URL.Query()
	if q.Get("AWSAccessKeyId") != "" && q.Get("Signature") != "" {
		return s.authenticateQuery(r)
	}
	return Principal{}, ErrNotApplicable
}

func (s *SigV2Authenticator) authenticateHeader(r *http.Request, authHeader string) (Principal, error) {
	creds := strings.TrimSpace(strings.TrimPrefix(authHeader, "AWS "))
	accessKeyID, signature, ok := strings.Cut(creds, ":")
	if !ok || accessKeyID == "" || signature == "" {
		return Principal{}, ErrMalformedToken
	}

	dateStr := r.Header.Get("Date")
	amzDate := r.Header.Get("X-Amz-Date")
	timestampStr := amzDate
	if timestampStr == "" {
		timestampStr = dateStr
	}
	if timestampStr == "" {
		return Principal{}, ErrMalformedToken
	}
	ts, err := parseSigV2Timestamp(timestampStr)
	if err != nil {
		return Principal{}, ErrMalformedToken
	}
	diff := s.now().Sub(ts)
	if diff < 0 {
		diff = -diff
	}
	if diff > maxClockSkew {
		return Principal{}, ErrInvalidCredentials
	}

	user, err := s.Repo.GetBySigV4AccessKeyID(r.Context(), accessKeyID)
	if err != nil {
		if errors.Is(err, metadata.ErrUserNotFound) {
			return Principal{}, ErrInvalidCredentials
		}
		return Principal{}, internalError(err)
	}
	if !user.IsActive {
		return Principal{}, ErrInactiveUser
	}

	// Per AWS S3 SigV2: if x-amz-date is present, Date line in StringToSign is empty.
	signDate := dateStr
	if amzDate != "" {
		signDate = ""
	}
	stringToSign := buildSigV2StringToSign(r, signDate)
	expected := computeSigV2(user.SigV4SecretKey, stringToSign)
	if !hmac.Equal([]byte(signature), []byte(expected)) {
		return Principal{}, ErrInvalidCredentials
	}

	return Principal{
		UserID:      user.ID,
		DisplayName: user.DisplayName,
		AccessKeyID: user.SigV4AccessKeyID,
		Role:        user.Role,
	}, nil
}

func (s *SigV2Authenticator) authenticateQuery(r *http.Request) (Principal, error) {
	q := r.URL.Query()
	accessKeyID := q.Get("AWSAccessKeyId")
	expiresStr := q.Get("Expires")
	signature := q.Get("Signature")
	if accessKeyID == "" || expiresStr == "" || signature == "" {
		return Principal{}, ErrMalformedToken
	}
	expiresUnix, err := strconv.ParseInt(expiresStr, 10, 64)
	if err != nil || expiresUnix <= 0 {
		return Principal{}, ErrMalformedToken
	}
	if s.now().Unix() > expiresUnix {
		return Principal{}, ErrInvalidCredentials
	}

	user, err := s.Repo.GetBySigV4AccessKeyID(r.Context(), accessKeyID)
	if err != nil {
		if errors.Is(err, metadata.ErrUserNotFound) {
			return Principal{}, ErrInvalidCredentials
		}
		return Principal{}, internalError(err)
	}
	if !user.IsActive {
		return Principal{}, ErrInactiveUser
	}

	stringToSign := buildSigV2StringToSign(r, expiresStr)
	expected := computeSigV2(user.SigV4SecretKey, stringToSign)
	if !hmac.Equal([]byte(signature), []byte(expected)) {
		return Principal{}, ErrInvalidCredentials
	}

	return Principal{
		UserID:      user.ID,
		DisplayName: user.DisplayName,
		AccessKeyID: user.SigV4AccessKeyID,
		Role:        user.Role,
	}, nil
}

func buildSigV2StringToSign(r *http.Request, dateOrExpires string) string {
	contentMD5 := r.Header.Get("Content-MD5")
	contentType := r.Header.Get("Content-Type")
	amzHeaders := canonicalizeSigV2AmzHeaders(r.Header)
	resource := canonicalizeSigV2Resource(r)
	return r.Method + "\n" + contentMD5 + "\n" + contentType + "\n" + dateOrExpires + "\n" + amzHeaders + resource
}

func canonicalizeSigV2AmzHeaders(header http.Header) string {
	grouped := make(map[string][]string)
	for name, vals := range header {
		lower := strings.ToLower(name)
		if !strings.HasPrefix(lower, "x-amz-") {
			continue
		}
		for _, v := range vals {
			grouped[lower] = append(grouped[lower], collapseWhitespace(v))
		}
	}
	if len(grouped) == 0 {
		return ""
	}
	keys := make([]string, 0, len(grouped))
	for k := range grouped {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(':')
		b.WriteString(strings.Join(grouped[k], ","))
		b.WriteByte('\n')
	}
	return b.String()
}

func canonicalizeSigV2Resource(r *http.Request) string {
	var path string
	if vbucket, ok := VirtualBucketFromContext(r.Context()); ok && vbucket != "" {
		orig := requestCanonicalURI(r)
		if !strings.HasPrefix(orig, "/") {
			orig = "/" + orig
		}
		path = "/" + vbucket + orig
	} else {
		path = requestCanonicalURI(r)
	}

	q := r.URL.Query()
	var keys []string
	for k := range q {
		if sigV2Subresources[k] {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return path
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		vals := q[k]
		if len(vals) == 0 || vals[0] == "" {
			parts = append(parts, k)
		} else {
			parts = append(parts, k+"="+vals[0])
		}
	}
	return path + "?" + strings.Join(parts, "&")
}

func computeSigV2(secretKey, stringToSign string) string {
	mac := hmac.New(sha1.New, []byte(secretKey))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// VerifySigV2PostPolicy checks a SigV2 browser POST policy signature.
func VerifySigV2PostPolicy(secretKey, base64Policy, signature string) bool {
	expected := computeSigV2(secretKey, base64Policy)
	return hmac.Equal([]byte(signature), []byte(expected))
}

func parseSigV2Timestamp(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC1123, time.RFC1123Z, time.RFC850, time.ANSIC, "20060102T150405Z"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("unrecognized sigv2 date")
}
