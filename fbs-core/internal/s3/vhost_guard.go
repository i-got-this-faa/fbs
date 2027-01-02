package s3

import (
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
)

// VirtualHostRouter rewrites virtual-hosted S3 requests matching a configured
// s3Domains suffix into path-style routes while preserving the original
// canonical URI and bucket name in context for SigV4 and SigV2 verification.
// When no matching s3Domain is configured, ambiguous virtual-hosted subdomains
// (*.localhost or *.<publicBaseHost>) are rejected with 400 InvalidRequest.
func VirtualHostRouter(s3Domains []string, publicBaseURL string) func(http.Handler) http.Handler {
	domains := make([]string, 0, len(s3Domains))
	for _, d := range s3Domains {
		clean := strings.ToLower(strings.Trim(strings.TrimSpace(d), "."))
		if clean != "" {
			domains = append(domains, clean)
		}
	}
	// Match longest configured base domain first.
	slices.SortFunc(domains, func(a, b string) int {
		return len(b) - len(a)
	})

	baseHost := extractHostname(publicBaseURL)
	if net.ParseIP(baseHost) != nil {
		baseHost = ""
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqHost := strings.ToLower(stripHostPort(r.Host))
			if bucket, matched := matchVirtualHostBucket(reqHost, domains); matched {
				origEscaped := r.URL.EscapedPath()
				if origEscaped == "" {
					origEscaped = "/"
				}
				ctx := auth.WithCanonicalURI(r.Context(), origEscaped)
				ctx = auth.WithVirtualBucket(ctx, bucket)

				cloned := r.Clone(ctx)
				origPath := cloned.URL.Path
				if origPath == "" || origPath == "/" {
					cloned.URL.Path = "/" + bucket
					cloned.URL.RawPath = ""
				} else {
					if !strings.HasPrefix(origPath, "/") {
						origPath = "/" + origPath
					}
					cloned.URL.Path = "/" + bucket + origPath
					if cloned.URL.RawPath != "" {
						raw := cloned.URL.RawPath
						if !strings.HasPrefix(raw, "/") {
							raw = "/" + raw
						}
						cloned.URL.RawPath = "/" + url.PathEscape(bucket) + raw
					}
				}
				next.ServeHTTP(w, cloned)
				return
			}

			if !slices.Contains(domains, reqHost) && isUnconfiguredVirtualHost(reqHost, baseHost) {
				WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Virtual-hosted style addressing is not configured; use path-style addressing or set --s3-domain.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func matchVirtualHostBucket(reqHost string, domains []string) (string, bool) {
	if reqHost == "" || len(domains) == 0 {
		return "", false
	}
	for _, domain := range domains {
		suffix := "." + domain
		if strings.HasSuffix(reqHost, suffix) && len(reqHost) > len(suffix) {
			bucket := strings.TrimSuffix(reqHost, suffix)
			if bucket != "" {
				return bucket, true
			}
		}
	}
	return "", false
}

func isUnconfiguredVirtualHost(reqHost, baseHost string) bool {
	if reqHost == "" {
		return false
	}
	if strings.HasSuffix(reqHost, ".localhost") && len(reqHost) > len(".localhost") {
		return true
	}
	if baseHost != "" && strings.HasSuffix(reqHost, "."+baseHost) && len(reqHost) > len(baseHost)+1 {
		return true
	}
	return false
}

func extractHostname(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func stripHostPort(hostport string) string {
	trimmed := strings.TrimSpace(hostport)
	if trimmed == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(trimmed, "[]")
}
