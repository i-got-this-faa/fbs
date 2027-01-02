package s3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/config"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
)

func newAnonymousAwareRouter(env objectTestEnv) http.Handler {
	cfg := config.Default()
	base := httpapi.NewRouter(cfg, nil, func(r chi.Router) {
		r.Group(func(s3r chi.Router) {
			s3r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("X-Test-Anon") == "true" {
						next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Anonymous: true})))
						return
					}
					p, _ := (&auth.DevAuthenticator{}).Authenticate(r)
					next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
				})
			})
			RegisterBucketRoutes(s3r, env.handlers)
			RegisterObjectRoutes(s3r, env.handlers)
		})
	})
	return BucketCORSMiddleware(env.buckets, cfg.CORSAllowedOrigins)(base)
}

func TestBucketPolicyAnonymousReadAndPublicAccessBlock(t *testing.T) {
	env := newObjectTestEnv(t)
	router := newAnonymousAwareRouter(env)
	env.mustPut(t, "public/hello.txt", "world")
	env.mustPut(t, "private/secret.txt", "hidden")

	doReq := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Anonymous read denied by default.
	if r := doReq(http.MethodGet, "/"+env.bucket+"/public/hello.txt", "", map[string]string{"X-Test-Anon": "true"}); r.Code != http.StatusForbidden {
		t.Fatalf("anon default GET = %d, want 403", r.Code)
	}

	// Put public read policy on public/*.
	policy := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + env.bucket + `/public/*"}]}`
	if r := doReq(http.MethodPut, "/"+env.bucket+"?policy", policy, nil); r.Code != http.StatusNoContent {
		t.Fatalf("PUT policy = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodGet, "/"+env.bucket+"?policyStatus", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "<IsPublic>true</IsPublic>") {
		t.Fatalf("GET policyStatus = %d %s", r.Code, r.Body.String())
	}

	// Anonymous GET succeeds on public/* and fails on private/*.
	if r := doReq(http.MethodGet, "/"+env.bucket+"/public/hello.txt", "", map[string]string{"X-Test-Anon": "true"}); r.Code != http.StatusOK || r.Body.String() != "world" {
		t.Fatalf("anon public GET = %d %q", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodGet, "/"+env.bucket+"/private/secret.txt", "", map[string]string{"X-Test-Anon": "true"}); r.Code != http.StatusForbidden {
		t.Fatalf("anon private GET = %d, want 403", r.Code)
	}

	// Enable RestrictPublicBuckets + BlockPublicPolicy.
	pab := `<PublicAccessBlockConfiguration><BlockPublicAcls>true</BlockPublicAcls><IgnorePublicAcls>true</IgnorePublicAcls><BlockPublicPolicy>true</BlockPublicPolicy><RestrictPublicBuckets>true</RestrictPublicBuckets></PublicAccessBlockConfiguration>`
	if r := doReq(http.MethodPut, "/"+env.bucket+"?publicAccessBlock", pab, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT publicAccessBlock = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodGet, "/"+env.bucket+"/public/hello.txt", "", map[string]string{"X-Test-Anon": "true"}); r.Code != http.StatusForbidden {
		t.Fatalf("anon GET with RestrictPublicBuckets = %d, want 403", r.Code)
	}
	if r := doReq(http.MethodPut, "/"+env.bucket+"?policy", policy, nil); r.Code != http.StatusForbidden {
		t.Fatalf("PUT public policy with BlockPublicPolicy = %d, want 403", r.Code)
	}

	// Delete policy and confirm 404 NoSuchBucketPolicy.
	if r := doReq(http.MethodDelete, "/"+env.bucket+"?policy", "", nil); r.Code != http.StatusNoContent {
		t.Fatalf("DELETE policy = %d", r.Code)
	}
	if r := doReq(http.MethodGet, "/"+env.bucket+"?policy", "", nil); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "NoSuchBucketPolicy") {
		t.Fatalf("GET deleted policy = %d %s", r.Code, r.Body.String())
	}
}

func TestObjectOwnershipControlsAndACLs(t *testing.T) {
	env := newObjectTestEnv(t)
	router := newAnonymousAwareRouter(env)

	doReq := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Default BucketOwnerEnforced rejects public-read ACL with 400 AccessControlListNotSupported.
	if r := doReq(http.MethodPut, "/"+env.bucket+"/a.txt", "hi", map[string]string{"x-amz-acl": "public-read"}); r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "AccessControlListNotSupported") {
		t.Fatalf("PUT public-read under BucketOwnerEnforced = %d %s", r.Code, r.Body.String())
	}
	// GET bucket ACL still returns owner FULL_CONTROL.
	if r := doReq(http.MethodGet, "/"+env.bucket+"?acl", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "<Permission>FULL_CONTROL</Permission>") {
		t.Fatalf("GET bucket ACL = %d %s", r.Code, r.Body.String())
	}

	// Switch ownership to ObjectWriter; public-read object ACL now works and enables anonymous GET.
	own := `<OwnershipControls><Rule><ObjectOwnership>ObjectWriter</ObjectOwnership></Rule></OwnershipControls>`
	if r := doReq(http.MethodPut, "/"+env.bucket+"?ownershipControls", own, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT ownershipControls = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodPut, "/"+env.bucket+"/pub.txt", "public-bytes", map[string]string{"x-amz-acl": "public-read"}); r.Code != http.StatusOK {
		t.Fatalf("PUT public-read under ObjectWriter = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodGet, "/"+env.bucket+"/pub.txt", "", map[string]string{"X-Test-Anon": "true"}); r.Code != http.StatusOK || r.Body.String() != "public-bytes" {
		t.Fatalf("anon GET via object ACL = %d %q", r.Code, r.Body.String())
	}

	// Setting public-read bucket ACL prevents switching back to BucketOwnerEnforced.
	if r := doReq(http.MethodPut, "/"+env.bucket+"?acl", "", map[string]string{"x-amz-acl": "public-read"}); r.Code != http.StatusOK {
		t.Fatalf("PUT bucket ACL public-read = %d %s", r.Code, r.Body.String())
	}
	enforce := `<OwnershipControls><Rule><ObjectOwnership>BucketOwnerEnforced</ObjectOwnership></Rule></OwnershipControls>`
	if r := doReq(http.MethodPut, "/"+env.bucket+"?ownershipControls", enforce, nil); r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "InvalidBucketAclWithObjectOwnership") {
		t.Fatalf("enforce ownership with public bucket ACL = %d %s", r.Code, r.Body.String())
	}
}

func TestPerBucketCORS(t *testing.T) {
	env := newObjectTestEnv(t)
	router := newAnonymousAwareRouter(env)
	env.mustPut(t, "asset.js", "console.log(1)")

	doReq := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// No CORS config -> 404 on GET ?cors and 403 on unknown origin preflight.
	if r := doReq(http.MethodGet, "/"+env.bucket+"?cors", "", nil); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "NoSuchCORSConfiguration") {
		t.Fatalf("GET missing CORS = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodOptions, "/"+env.bucket+"/asset.js", "", map[string]string{
		"Origin":                        "https://app.example.com",
		"Access-Control-Request-Method": "GET",
	}); r.Code != http.StatusForbidden {
		t.Fatalf("OPTIONS without bucket CORS = %d, want 403", r.Code)
	}

	// Configure bucket CORS allowing https://*.example.com GET/PUT.
	corsXML := `<CORSConfiguration><CORSRule><AllowedOrigin>https://*.example.com</AllowedOrigin><AllowedMethod>GET</AllowedMethod><AllowedMethod>PUT</AllowedMethod><AllowedHeader>*</AllowedHeader><ExposeHeader>ETag</ExposeHeader><MaxAgeSeconds>600</MaxAgeSeconds></CORSRule></CORSConfiguration>`
	if r := doReq(http.MethodPut, "/"+env.bucket+"?cors", corsXML, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT CORS = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodGet, "/"+env.bucket+"?cors", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "https://*.example.com") {
		t.Fatalf("GET CORS = %d %s", r.Code, r.Body.String())
	}

	// Preflight succeeds with expected headers.
	pre := doReq(http.MethodOptions, "/"+env.bucket+"/asset.js", "", map[string]string{
		"Origin":                         "https://app.example.com",
		"Access-Control-Request-Method":  "PUT",
		"Access-Control-Request-Headers": "x-amz-meta-test, content-type",
	})
	if pre.Code != http.StatusOK || pre.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" || pre.Header().Get("Access-Control-Max-Age") != "600" {
		t.Fatalf("OPTIONS matched CORS = %d headers=%v", pre.Code, pre.Header())
	}

	// Disallowed method rejected.
	badMethod := doReq(http.MethodOptions, "/"+env.bucket+"/asset.js", "", map[string]string{
		"Origin":                        "https://app.example.com",
		"Access-Control-Request-Method": "DELETE",
	})
	if badMethod.Code != http.StatusForbidden {
		t.Fatalf("OPTIONS disallowed method = %d, want 403", badMethod.Code)
	}

	// Actual GET carries Access-Control-Allow-Origin and Expose-Headers.
	getResp := doReq(http.MethodGet, "/"+env.bucket+"/asset.js", "", map[string]string{
		"Origin": "https://app.example.com",
	})
	if getResp.Code != http.StatusOK || getResp.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("GET with bucket CORS = %d headers=%v", getResp.Code, getResp.Header())
	}

	// Delete CORS config.
	if r := doReq(http.MethodDelete, "/"+env.bucket+"?cors", "", nil); r.Code != http.StatusNoContent {
		t.Fatalf("DELETE CORS = %d", r.Code)
	}
	if _, err := env.buckets.GetByName(context.Background(), env.bucket); err != nil {
		t.Fatal(err)
	}
}
