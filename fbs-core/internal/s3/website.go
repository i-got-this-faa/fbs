package s3

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"strconv"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

type WebsiteConfigurationXML struct {
	XMLName               xml.Name                  `xml:"WebsiteConfiguration" json:"-"`
	Xmlns                 string                    `xml:"xmlns,attr,omitempty" json:"-"`
	IndexDocument         *WebsiteIndexDocument     `xml:"IndexDocument,omitempty" json:"index_document,omitempty"`
	ErrorDocument         *WebsiteErrorDocument     `xml:"ErrorDocument,omitempty" json:"error_document,omitempty"`
	RedirectAllRequestsTo *WebsiteRedirectAll       `xml:"RedirectAllRequestsTo,omitempty" json:"redirect_all,omitempty"`
	RoutingRules          *WebsiteRoutingRulesList  `xml:"RoutingRules,omitempty" json:"routing_rules,omitempty"`
}

type WebsiteIndexDocument struct {
	Suffix string `xml:"Suffix" json:"suffix"`
}

type WebsiteErrorDocument struct {
	Key string `xml:"Key" json:"key"`
}

type WebsiteRedirectAll struct {
	HostName string `xml:"HostName" json:"host_name"`
	Protocol string `xml:"Protocol,omitempty" json:"protocol,omitempty"`
}

type WebsiteRoutingRulesList struct {
	Rules []WebsiteRoutingRule `xml:"RoutingRule" json:"rules"`
}

type WebsiteRoutingRule struct {
	Condition *WebsiteRuleCondition `xml:"Condition,omitempty" json:"condition,omitempty"`
	Redirect  WebsiteRuleRedirect   `xml:"Redirect" json:"redirect"`
}

type WebsiteRuleCondition struct {
	KeyPrefixEquals             string `xml:"KeyPrefixEquals,omitempty" json:"key_prefix_equals,omitempty"`
	HttpErrorCodeReturnedEquals string `xml:"HttpErrorCodeReturnedEquals,omitempty" json:"http_error_code_returned_equals,omitempty"`
}

type WebsiteRuleRedirect struct {
	Protocol             string `xml:"Protocol,omitempty" json:"protocol,omitempty"`
	HostName             string `xml:"HostName,omitempty" json:"host_name,omitempty"`
	ReplaceKeyPrefixWith string `xml:"ReplaceKeyPrefixWith,omitempty" json:"replace_key_prefix_with,omitempty"`
	ReplaceKeyWith       string `xml:"ReplaceKeyWith,omitempty" json:"replace_key_with,omitempty"`
	HttpRedirectCode     string `xml:"HttpRedirectCode,omitempty" json:"http_redirect_code,omitempty"`
}

func parseBucketWebsite(bucket *metadata.Bucket) *WebsiteConfigurationXML {
	if bucket == nil || strings.TrimSpace(bucket.WebsiteJSON) == "" {
		return nil
	}
	var cfg WebsiteConfigurationXML
	if err := json.Unmarshal([]byte(bucket.WebsiteJSON), &cfg); err != nil {
		return nil
	}
	return &cfg
}

func (h *ObjectHandlers) GetBucketWebsite(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketWebsite, "", "")
	if !ok {
		return
	}
	cfg := parseBucketWebsite(bucket)
	if cfg == nil {
		WriteS3Error(w, r, http.StatusNotFound, codeNoSuchWebsiteConfig, "The specified bucket does not have a website configuration")
		return
	}
	cfg.Xmlns = "http://s3.amazonaws.com/doc/2006-03-01/"
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(cfg)
}

func (h *ObjectHandlers) PutBucketWebsite(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketWebsite, "", ""); !ok {
		return
	}
	raw, err := httpapi.ReadBody(w, r, 64<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var cfg WebsiteConfigurationXML
	if err := decodeXMLRequest(raw, &cfg); err != nil || cfg.XMLName.Local != "WebsiteConfiguration" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	if cfg.RedirectAllRequestsTo != nil {
		if strings.TrimSpace(cfg.RedirectAllRequestsTo.HostName) == "" || cfg.IndexDocument != nil || cfg.ErrorDocument != nil {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "RedirectAllRequestsTo requires HostName and cannot be combined with IndexDocument or ErrorDocument.")
			return
		}
	} else {
		if cfg.IndexDocument == nil || strings.TrimSpace(cfg.IndexDocument.Suffix) == "" || strings.Contains(cfg.IndexDocument.Suffix, "/") {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidArgument, "IndexDocument Suffix is required and must not contain '/'.")
			return
		}
	}

	encoded, err := json.Marshal(cfg)
	if err != nil {
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	if err := h.Buckets.UpdateWebsite(r.Context(), bucketName, string(encoded)); err != nil {
		h.logError("update bucket website", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *ObjectHandlers) DeleteBucketWebsite(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionDeleteBucketWebsite, "", ""); !ok {
		return
	}
	if err := h.Buckets.UpdateWebsite(r.Context(), bucketName, ""); err != nil {
		h.logError("delete bucket website", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// WebsiteRouter serves static website endpoints on configured website domains
// (e.g., "{bucket}.sites.example.com"), resolving index documents, error
// documents, and routing redirects while enforcing bucket read permissions.
func WebsiteRouter(websiteDomains []string, h *ObjectHandlers) func(http.Handler) http.Handler {
	normalized := make([]string, 0, len(websiteDomains))
	for _, d := range websiteDomains {
		if clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "."); clean != "" {
			normalized = append(normalized, clean)
		}
	}
	return func(next http.Handler) http.Handler {
		if len(normalized) == 0 || h == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := strings.ToLower(stripHostPort(r.Host))
			bucketName, matched := matchVirtualHostBucket(host, normalized)
			if !matched {
				next.ServeHTTP(w, r)
				return
			}
			h.serveWebsiteRequest(w, r, bucketName)
		})
	}
}

func (h *ObjectHandlers) serveWebsiteRequest(w http.ResponseWriter, r *http.Request, bucketName string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	bucket, err := h.Buckets.GetByName(r.Context(), bucketName)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cfg := parseBucketWebsite(bucket)
	if cfg == nil {
		http.NotFound(w, r)
		return
	}

	if cfg.RedirectAllRequestsTo != nil {
		proto := cfg.RedirectAllRequestsTo.Protocol
		if proto == "" {
			proto = "http"
			if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
				proto = "https"
			}
		}
		target := proto + "://" + cfg.RedirectAllRequestsTo.HostName + r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusMovedPermanently)
		return
	}

	key := strings.TrimPrefix(r.URL.Path, "/")
	if cfg.RoutingRules != nil {
		for _, rule := range cfg.RoutingRules.Rules {
			if rule.Condition != nil && rule.Condition.HttpErrorCodeReturnedEquals == "" &&
				rule.Condition.KeyPrefixEquals != "" && strings.HasPrefix(key, rule.Condition.KeyPrefixEquals) {
				writeWebsiteRedirect(w, r, key, rule)
				return
			}
		}
	}

	if key == "" || strings.HasSuffix(key, "/") {
		key += cfg.IndexDocument.Suffix
	}

	anonReq := r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Anonymous: true}))
	allowed, authErr := h.evaluateAccess(anonReq, iam.ActionGetObject, bucketName, key, "", bucket)
	if authErr != nil || !allowed {
		h.serveWebsiteErrorDoc(w, anonReq, bucket, cfg, http.StatusForbidden)
		return
	}

	obj, err := h.Objects.GetByKey(r.Context(), bucketName, key)
	if err != nil {
		if cfg.RoutingRules != nil {
			for _, rule := range cfg.RoutingRules.Rules {
				if rule.Condition != nil && rule.Condition.HttpErrorCodeReturnedEquals == "404" &&
					(rule.Condition.KeyPrefixEquals == "" || strings.HasPrefix(key, rule.Condition.KeyPrefixEquals)) {
					writeWebsiteRedirect(w, r, key, rule)
					return
				}
			}
		}
		h.serveWebsiteErrorDoc(w, anonReq, bucket, cfg, http.StatusNotFound)
		return
	}

	decKey, ok := h.resolveReadEncryptionKey(w, r, obj, false)
	if !ok {
		return
	}
	h.serveObjectWithKeyAndOverrides(w, anonReq, obj, decKey, h.S3CacheControl, responseHeaderOverrides{}, mapAuthenticatedStorageReadError)
}

func (h *ObjectHandlers) serveWebsiteErrorDoc(w http.ResponseWriter, r *http.Request, bucket *metadata.Bucket, cfg *WebsiteConfigurationXML, statusCode int) {
	if cfg.ErrorDocument != nil && cfg.ErrorDocument.Key != "" {
		if obj, err := h.Objects.GetByKey(r.Context(), bucket.Name, cfg.ErrorDocument.Key); err == nil {
			if allowed, _ := h.evaluateAccess(r, iam.ActionGetObject, bucket.Name, obj.Key, "", bucket); allowed {
				if decKey, ok := h.resolveReadEncryptionKey(w, r, obj, false); ok {
					if f, openErr := h.openDecryptedObject(r.Context(), obj, decKey); openErr == nil {
						defer f.Close()
						w.Header().Set("Content-Type", obj.ContentType)
						w.WriteHeader(statusCode)
						if r.Method != http.MethodHead {
							_, _ = http.ResponseWriter(w).Write(nil)
							_, _ = copyAll(w, f)
						}
						return
					}
				}
			}
		}
	}
	http.Error(w, http.StatusText(statusCode), statusCode)
}

func copyAll(w http.ResponseWriter, r interface{ Read([]byte) (int, error) }) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		n, err := r.Read(buf)
		if n > 0 {
			wn, wErr := w.Write(buf[:n])
			total += int64(wn)
			if wErr != nil {
				return total, wErr
			}
		}
		if err != nil {
			return total, nil
		}
	}
}

func writeWebsiteRedirect(w http.ResponseWriter, r *http.Request, key string, rule WebsiteRoutingRule) {
	code := http.StatusMovedPermanently
	if parsed, err := strconv.Atoi(strings.TrimSpace(rule.Redirect.HttpRedirectCode)); err == nil && parsed >= 300 && parsed < 400 {
		code = parsed
	}
	proto := rule.Redirect.Protocol
	if proto == "" {
		proto = "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			proto = "https"
		}
	}
	host := rule.Redirect.HostName
	if host == "" {
		host = r.Host
	}
	newKey := key
	if rule.Redirect.ReplaceKeyWith != "" {
		newKey = rule.Redirect.ReplaceKeyWith
	} else if rule.Condition != nil && rule.Redirect.ReplaceKeyPrefixWith != "" {
		newKey = rule.Redirect.ReplaceKeyPrefixWith + strings.TrimPrefix(key, rule.Condition.KeyPrefixEquals)
	}
	http.Redirect(w, r, proto+"://"+host+"/"+strings.TrimPrefix(newKey, "/"), code)
}
