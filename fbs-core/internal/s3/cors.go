package s3

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"strconv"
	"strings"

	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

type CORSConfigurationXML struct {
	XMLName xml.Name      `xml:"CORSConfiguration" json:"-"`
	Xmlns   string        `xml:"xmlns,attr,omitempty" json:"-"`
	Rules   []CORSRuleXML `xml:"CORSRule" json:"rules"`
}

type CORSRuleXML struct {
	ID             string   `xml:"ID,omitempty" json:"id,omitempty"`
	AllowedOrigins []string `xml:"AllowedOrigin" json:"allowed_origins"`
	AllowedMethods []string `xml:"AllowedMethod" json:"allowed_methods"`
	AllowedHeaders []string `xml:"AllowedHeader,omitempty" json:"allowed_headers,omitempty"`
	ExposeHeaders  []string `xml:"ExposeHeader,omitempty" json:"expose_headers,omitempty"`
	MaxAgeSeconds  int      `xml:"MaxAgeSeconds,omitempty" json:"max_age_seconds,omitempty"`
}

func parseBucketCORS(bucket *metadata.Bucket) *CORSConfigurationXML {
	if bucket == nil || strings.TrimSpace(bucket.CORSJSON) == "" {
		return nil
	}
	var cfg CORSConfigurationXML
	if err := json.Unmarshal([]byte(bucket.CORSJSON), &cfg); err != nil {
		return nil
	}
	return &cfg
}

func validateCORSConfig(cfg *CORSConfigurationXML) bool {
	if len(cfg.Rules) == 0 || len(cfg.Rules) > 100 {
		return false
	}
	validMethods := map[string]bool{"GET": true, "PUT": true, "HEAD": true, "POST": true, "DELETE": true}
	for _, rule := range cfg.Rules {
		if len(rule.AllowedOrigins) == 0 || len(rule.AllowedMethods) == 0 {
			return false
		}
		for _, o := range rule.AllowedOrigins {
			if strings.Count(o, "*") > 1 {
				return false
			}
		}
		for _, m := range rule.AllowedMethods {
			if !validMethods[strings.ToUpper(strings.TrimSpace(m))] {
				return false
			}
		}
		for _, h := range rule.AllowedHeaders {
			if strings.Count(h, "*") > 1 {
				return false
			}
		}
	}
	return true
}

func (h *ObjectHandlers) GetBucketCORS(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketCORS, "", "")
	if !ok {
		return
	}
	cfg := parseBucketCORS(bucket)
	if cfg == nil || len(cfg.Rules) == 0 {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchCORSConfiguration, "The CORS configuration does not exist")
		return
	}
	cfg.Xmlns = "http://s3.amazonaws.com/doc/2006-03-01/"
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(cfg)
}

func (h *ObjectHandlers) PutBucketCORS(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketCORS, "", ""); !ok {
		return
	}
	raw, err := httpapi.ReadBody(w, r, 64<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var cfg CORSConfigurationXML
	if err := decodeXMLRequest(raw, &cfg); err != nil || cfg.XMLName.Local != "CORSConfiguration" || !validateCORSConfig(&cfg) {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if err := h.Buckets.UpdateCORS(r.Context(), bucketName, string(encoded)); err != nil {
		h.logError("update bucket cors", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) DeleteBucketCORS(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketCORS, "", ""); !ok {
		return
	}
	if err := h.Buckets.UpdateCORS(r.Context(), bucketName, ""); err != nil {
		h.logError("delete bucket cors", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// BucketCORSMiddleware evaluates per-bucket S3 CORS rules on bucket and object
// requests while letting configured global dashboard origins fall through to
// the server-wide CORS middleware.
func BucketCORSMiddleware(buckets metadata.BucketRepository, globalOrigins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if buckets == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			bucketName, ok := extractS3BucketFromPath(r.URL.Path)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			if origin == "" {
				if r.Method == http.MethodOptions {
					WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Insufficient information. Origin request header needed.")
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			bucket, err := buckets.GetByName(r.Context(), bucketName)
			if err != nil {
				if r.Method == http.MethodOptions && !matchesGlobalOrigin(origin, globalOrigins) {
					if r.Header.Get("Access-Control-Request-Method") == "" {
						WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Insufficient information. Access-Control-Request-Method header needed.")
						return
					}
					WriteS3Error(w, r, http.StatusForbidden, codeAccessForbidden, "CORSResponse: This CORS request is not allowed.")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			cfg := parseBucketCORS(bucket)
			if r.Method == http.MethodOptions {
				reqMethod := strings.ToUpper(strings.TrimSpace(r.Header.Get("Access-Control-Request-Method")))
				if reqMethod == "" {
					if matchesGlobalOrigin(origin, globalOrigins) {
						next.ServeHTTP(w, r)
						return
					}
					WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Insufficient information. Access-Control-Request-Method header needed.")
					return
				}
				reqHeaders := parseCSVHeaders(r.Header.Get("Access-Control-Request-Headers"))
				if rule, matched := matchCORSRule(cfg, origin, reqMethod, reqHeaders); matched {
					applyBucketCORSHeaders(w, origin, rule, reqHeaders)
					w.WriteHeader(http.StatusOK)
					return
				}
				if matchesGlobalOrigin(origin, globalOrigins) {
					next.ServeHTTP(w, r)
					return
				}
				WriteS3Error(w, r, http.StatusForbidden, codeAccessForbidden, "CORSResponse: This CORS request is not allowed.")
				return
			}

			if rule, matched := matchCORSRule(cfg, origin, r.Method, nil); matched {
				applyBucketCORSHeaders(w, origin, rule, nil)
				// Bypass downstream global CORS overwrite on matching bucket rule by
				// hiding Origin only if origin is not already allowed globally.
				if !matchesGlobalOrigin(origin, globalOrigins) {
					cloned := r.Clone(r.Context())
					cloned.Header = r.Header.Clone()
					cloned.Header.Del("Origin")
					next.ServeHTTP(w, cloned)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func extractS3BucketFromPath(p string) (string, bool) {
	trimmed := strings.TrimPrefix(p, "/")
	if trimmed == "" {
		return "", false
	}
	seg, _, _ := strings.Cut(trimmed, "/")
	switch seg {
	case "", "api", "healthz", "readyz", "public", "s", "_health":
		return "", false
	default:
		return seg, true
	}
}

func matchesGlobalOrigin(origin string, globalOrigins []string) bool {
	for _, g := range globalOrigins {
		if g == "*" || strings.EqualFold(strings.TrimSpace(g), origin) {
			return true
		}
	}
	return false
}

func parseCSVHeaders(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if h := strings.TrimSpace(part); h != "" {
			out = append(out, h)
		}
	}
	return out
}

func matchCORSRule(cfg *CORSConfigurationXML, origin, method string, reqHeaders []string) (CORSRuleXML, bool) {
	if cfg == nil {
		return CORSRuleXML{}, false
	}
	for _, rule := range cfg.Rules {
		if !corsOriginMatches(rule.AllowedOrigins, origin) {
			continue
		}
		if !corsMethodMatches(rule.AllowedMethods, method) {
			continue
		}
		if !corsHeadersMatch(rule.AllowedHeaders, reqHeaders) {
			continue
		}
		return rule, true
	}
	return CORSRuleXML{}, false
}

func corsOriginMatches(allowed []string, origin string) bool {
	for _, pat := range allowed {
		if pat == "*" || corsWildcardMatch(pat, origin, false) {
			return true
		}
	}
	return false
}

func corsMethodMatches(allowed []string, method string) bool {
	for _, m := range allowed {
		if strings.EqualFold(strings.TrimSpace(m), method) {
			return true
		}
	}
	return false
}

func corsHeadersMatch(allowed []string, requested []string) bool {
	for _, req := range requested {
		ok := false
		for _, pat := range allowed {
			if pat == "*" || corsWildcardMatch(pat, req, true) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func corsWildcardMatch(pattern, value string, ignoreCase bool) bool {
	if ignoreCase {
		pattern = strings.ToLower(pattern)
		value = strings.ToLower(value)
	}
	before, after, hasStar := strings.Cut(pattern, "*")
	if !hasStar {
		return pattern == value
	}
	return len(value) >= len(before)+len(after) && strings.HasPrefix(value, before) && strings.HasSuffix(value, after)
}

func applyBucketCORSHeaders(w http.ResponseWriter, origin string, rule CORSRuleXML, reqHeaders []string) {
	allowOrigin := origin
	if len(rule.AllowedOrigins) == 1 && rule.AllowedOrigins[0] == "*" {
		allowOrigin = "*"
	}
	w.Header().Set("Access-Control-Allow-Origin", allowOrigin)
	w.Header().Set("Access-Control-Allow-Methods", strings.Join(rule.AllowedMethods, ", "))
	if len(reqHeaders) > 0 {
		w.Header().Set("Access-Control-Allow-Headers", strings.Join(reqHeaders, ", "))
	} else if len(rule.AllowedHeaders) > 0 {
		w.Header().Set("Access-Control-Allow-Headers", strings.Join(rule.AllowedHeaders, ", "))
	}
	if len(rule.ExposeHeaders) > 0 {
		w.Header().Set("Access-Control-Expose-Headers", strings.Join(rule.ExposeHeaders, ", "))
	}
	if rule.MaxAgeSeconds > 0 {
		w.Header().Set("Access-Control-Max-Age", strconv.Itoa(rule.MaxAgeSeconds))
	}
	w.Header().Add("Vary", "Origin")
	w.Header().Add("Vary", "Access-Control-Request-Headers")
	w.Header().Add("Vary", "Access-Control-Request-Method")
}
