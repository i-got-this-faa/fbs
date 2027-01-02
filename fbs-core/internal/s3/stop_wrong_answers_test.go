package s3

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnsupportedObjectSubresourcesDoNotMutateData(t *testing.T) {
	env := newObjectTestEnv(t)
	env.mustPut(t, "keep.txt", "original-bytes")

	for _, sub := range []string{"tagging", "acl", "retention", "legal-hold", "torrent", "select", "versionId=v1"} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPost, http.MethodDelete} {
			resp := env.do(t, method, "/"+env.bucket+"/keep.txt?"+sub, "<Tagging/>", nil)
			if resp.Code != http.StatusNotImplemented {
				t.Fatalf("%s ?%s status = %d, want 501 (body=%s)", method, sub, resp.Code, resp.Body.String())
			}
		}
	}

	got := env.do(t, http.MethodGet, "/"+env.bucket+"/keep.txt", "", nil)
	if got.Code != http.StatusOK || got.Body.String() != "original-bytes" {
		t.Fatalf("object changed after unsupported subresource calls: status=%d body=%q", got.Code, got.Body.String())
	}
}

func TestUnsupportedBucketSubresourcesReturn501AndKeepBucket(t *testing.T) {
	env := newObjectTestEnv(t)

	for _, sub := range []string{
		"encryption", "versioning", "object-lock", "tagging", "website",
		"notification", "replication", "logging", "publicAccessBlock",
		"ownershipControls", "policyStatus", "accelerate", "requestPayment",
		"analytics", "metrics", "inventory", "intelligent-tiering",
		"acl", "cors", "policy",
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPost, http.MethodDelete} {
			resp := env.do(t, method, "/"+env.bucket+"?"+sub, "<Config/>", nil)
			if resp.Code != http.StatusNotImplemented {
				t.Fatalf("%s bucket ?%s status = %d, want 501 (body=%s)", method, sub, resp.Code, resp.Body.String())
			}
		}
	}

	head := env.do(t, http.MethodHead, "/"+env.bucket, "", nil)
	if head.Code != http.StatusOK {
		t.Fatalf("bucket disappeared after unsupported subresource calls: status=%d", head.Code)
	}
}

func TestUnsupportedWriteAndReadHeadersReturn501(t *testing.T) {
	env := newObjectTestEnv(t)
	env.mustPut(t, "plain.txt", "secret-plain")

	cases := []struct {
		name    string
		method  string
		path    string
		headers map[string]string
	}{
		{"put sse-s3", http.MethodPut, "/" + env.bucket + "/sse.txt", map[string]string{"x-amz-server-side-encryption": "AES256"}},
		{"put sse-c", http.MethodPut, "/" + env.bucket + "/ssec.txt", map[string]string{"x-amz-server-side-encryption-customer-algorithm": "AES256"}},
		{"put public-read acl", http.MethodPut, "/" + env.bucket + "/pub.txt", map[string]string{"x-amz-acl": "public-read"}},
		{"put tagging header", http.MethodPut, "/" + env.bucket + "/tag.txt", map[string]string{"x-amz-tagging": "env=prod"}},
		{"put object lock mode", http.MethodPut, "/" + env.bucket + "/lock.txt", map[string]string{"x-amz-object-lock-mode": "GOVERNANCE"}},
		{"create bucket object lock", http.MethodPut, "/locked-bucket", map[string]string{"x-amz-bucket-object-lock-enabled": "true"}},
		{"get with sse-c", http.MethodGet, "/" + env.bucket + "/plain.txt", map[string]string{"x-amz-server-side-encryption-customer-algorithm": "AES256"}},
		{"head with sse-c", http.MethodHead, "/" + env.bucket + "/plain.txt", map[string]string{"x-amz-server-side-encryption-customer-algorithm": "AES256"}},
		{"delete with lock bypass", http.MethodDelete, "/" + env.bucket + "/plain.txt", map[string]string{"x-amz-bypass-governance-retention": "true"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := env.do(t, tc.method, tc.path, "payload", tc.headers)
			if resp.Code != http.StatusNotImplemented {
				t.Fatalf("status = %d, want 501 (body=%s)", resp.Code, resp.Body.String())
			}
		})
	}

	// Private ACL remains allowed because it matches default ownership.
	privatePut := env.do(t, http.MethodPut, "/"+env.bucket+"/priv.txt", "ok", map[string]string{"x-amz-acl": "private"})
	if privatePut.Code != http.StatusOK {
		t.Fatalf("PUT with x-amz-acl: private status = %d, want 200", privatePut.Code)
	}
}

func TestConditionalDeleteObjectIfMatch(t *testing.T) {
	env := newObjectTestEnv(t)
	putResp := env.do(t, http.MethodPut, "/"+env.bucket+"/cond.txt", "v1", nil)
	if putResp.Code != http.StatusOK {
		t.Fatalf("PUT status = %d", putResp.Code)
	}
	etag := putResp.Header().Get("ETag")

	// Wrong ETag must fail with 412 and keep the object.
	wrong := env.do(t, http.MethodDelete, "/"+env.bucket+"/cond.txt", "", map[string]string{"If-Match": `"00000000000000000000000000000000"`})
	if wrong.Code != http.StatusPreconditionFailed {
		t.Fatalf("DELETE wrong If-Match status = %d, want 412", wrong.Code)
	}
	stillThere := env.do(t, http.MethodGet, "/"+env.bucket+"/cond.txt", "", nil)
	if stillThere.Code != http.StatusOK || stillThere.Body.String() != "v1" {
		t.Fatalf("object deleted despite wrong If-Match: status=%d", stillThere.Code)
	}

	// Missing object with If-Match must return 404 NoSuchKey.
	missing := env.do(t, http.MethodDelete, "/"+env.bucket+"/nope.txt", "", map[string]string{"If-Match": etag})
	if missing.Code != http.StatusNotFound {
		t.Fatalf("DELETE missing with If-Match status = %d, want 404", missing.Code)
	}

	// Matching ETag must delete.
	okDel := env.do(t, http.MethodDelete, "/"+env.bucket+"/cond.txt", "", map[string]string{"If-Match": etag})
	if okDel.Code != http.StatusNoContent {
		t.Fatalf("DELETE matching If-Match status = %d, want 204", okDel.Code)
	}
	gone := env.do(t, http.MethodGet, "/"+env.bucket+"/cond.txt", "", nil)
	if gone.Code != http.StatusNotFound {
		t.Fatalf("object still present after matching DELETE: status=%d", gone.Code)
	}
}

func TestConditionalDeleteObjectsBatchETag(t *testing.T) {
	env := newObjectTestEnv(t)
	putResp := env.do(t, http.MethodPut, "/"+env.bucket+"/keep.txt", "keep", nil)
	goodResp := env.do(t, http.MethodPut, "/"+env.bucket+"/drop.txt", "drop", nil)
	goodETag := strings.Trim(goodResp.Header().Get("ETag"), `"`)

	body := `<Delete><Object><Key>keep.txt</Key><ETag>"wrong"</ETag></Object><Object><Key>drop.txt</Key><ETag>"` + goodETag + `"</ETag></Object></Delete>`
	sum := md5.Sum([]byte(body))
	resp := env.do(t, http.MethodPost, "/"+env.bucket+"?delete", body, map[string]string{
		"Content-MD5": base64.StdEncoding.EncodeToString(sum[:]),
	})
	if resp.Code != http.StatusOK || putResp.Code != http.StatusOK {
		t.Fatalf("batch delete status=%d body=%s", resp.Code, resp.Body.String())
	}
	var parsed deleteObjectsResult
	if err := xml.Unmarshal(resp.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Deleted) != 1 || parsed.Deleted[0].Key != "drop.txt" {
		t.Fatalf("Deleted = %+v, want [drop.txt]", parsed.Deleted)
	}
	if len(parsed.Errors) != 1 || parsed.Errors[0].Key != "keep.txt" || parsed.Errors[0].Code != codePreconditionFailed {
		t.Fatalf("Errors = %+v, want keep.txt PreconditionFailed", parsed.Errors)
	}
	if env.do(t, http.MethodGet, "/"+env.bucket+"/keep.txt", "", nil).Code != http.StatusOK {
		t.Fatal("keep.txt was deleted despite ETag mismatch")
	}
}

func TestListObjectsV1DelimiterNextMarkerIsCommonPrefix(t *testing.T) {
	env := newObjectTestEnv(t)
	for _, key := range []string{"asdf", "boo/bar", "boo/baz/xyzzy", "cquux/thud", "cquux/bla"} {
		env.mustPut(t, key, "x")
	}

	page1Resp := env.do(t, http.MethodGet, "/"+env.bucket+"?delimiter=/&max-keys=1", "", nil)
	if page1Resp.Code != http.StatusOK {
		t.Fatalf("page1 status=%d", page1Resp.Code)
	}
	var page1 listBucketV1Result
	if err := xml.Unmarshal(page1Resp.Body.Bytes(), &page1); err != nil {
		t.Fatal(err)
	}
	if page1.NextMarker != "asdf" || !page1.IsTruncated {
		t.Fatalf("page1 NextMarker=%q truncated=%v, want asdf/true", page1.NextMarker, page1.IsTruncated)
	}

	page2Resp := env.do(t, http.MethodGet, "/"+env.bucket+"?delimiter=/&max-keys=1&marker="+page1.NextMarker, "", nil)
	var page2 listBucketV1Result
	if err := xml.Unmarshal(page2Resp.Body.Bytes(), &page2); err != nil {
		t.Fatal(err)
	}
	if len(page2.CommonPrefixes) != 1 || page2.CommonPrefixes[0].Prefix != "boo/" {
		t.Fatalf("page2 CommonPrefixes=%+v, want [boo/]", page2.CommonPrefixes)
	}
	if page2.NextMarker != "boo/" || !page2.IsTruncated {
		t.Fatalf("page2 NextMarker=%q truncated=%v, want boo//true", page2.NextMarker, page2.IsTruncated)
	}

	page3Resp := env.do(t, http.MethodGet, "/"+env.bucket+"?delimiter=/&max-keys=1&marker="+page2.NextMarker, "", nil)
	var page3 listBucketV1Result
	if err := xml.Unmarshal(page3Resp.Body.Bytes(), &page3); err != nil {
		t.Fatal(err)
	}
	if len(page3.CommonPrefixes) != 1 || page3.CommonPrefixes[0].Prefix != "cquux/" || page3.IsTruncated {
		t.Fatalf("page3 CommonPrefixes=%+v truncated=%v, want [cquux/]/false", page3.CommonPrefixes, page3.IsTruncated)
	}
}

func TestRejectUnconfiguredVirtualHostMiddleware(t *testing.T) {
	mw := RejectUnconfiguredVirtualHost("https://fbs.jr4.in")
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	cases := []struct {
		host string
		want int
	}{
		{"127.0.0.1:9000", http.StatusOK},
		{"localhost:9000", http.StatusOK},
		{"fbs.jr4.in", http.StatusOK},
		{"probe-http.localhost:19079", http.StatusBadRequest},
		{"mybucket.fbs.jr4.in", http.StatusBadRequest},
		{"mybucket.fbs.jr4.in:443", http.StatusBadRequest},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPut, "/photos/cat.jpg", nil)
		req.Host = tc.host
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("Host %q: status = %d, want %d", tc.host, rec.Code, tc.want)
		}
	}
}
