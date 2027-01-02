package s3

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// RejectUnconfiguredVirtualHost rejects requests addressed to a virtual-hosted
// bucket subdomain when virtual-hosted routing is not configured. Without this
// guard, a request like Host: mybucket.localhost with path /photos/cat.jpg
// would be parsed as bucket "photos" and key "cat.jpg".
func RejectUnconfiguredVirtualHost(publicBaseURL string) func(http.Handler) http.Handler {
	baseHost := extractHostname(publicBaseURL)
	if net.ParseIP(baseHost) != nil {
		baseHost = ""
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqHost := strings.ToLower(stripHostPort(r.Host))
			if isUnconfiguredVirtualHost(reqHost, baseHost) {
				WriteS3Error(w, r, http.StatusBadRequest, codeInvalidRequest, "Virtual-hosted style addressing is not configured; use path-style addressing.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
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
