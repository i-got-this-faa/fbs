package s3

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompatUnversionedDeleteWithNullVersionID(t *testing.T) {
	env := newObjectTestEnv(t)

	if rec := env.do(t, http.MethodPut, "/"+env.bucket+"/hello.txt", "payload", nil); rec.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Simulate ceph/s3-tests teardown: POST ?delete with <VersionId>null</VersionId>.
	body := `<Delete><Quiet>false</Quiet><Object><Key>hello.txt</Key><VersionId>null</VersionId></Object></Delete>`
	sum := sha256.Sum256([]byte(body))
	delRec := env.do(t, http.MethodPost, "/"+env.bucket+"?delete", body, map[string]string{
		"X-Amz-Content-SHA256": hex.EncodeToString(sum[:]),
	})
	if delRec.Code != http.StatusOK {
		t.Fatalf("DeleteObjects status=%d body=%s", delRec.Code, delRec.Body.String())
	}

	// Bucket must now be empty and deletable.
	if rmRec := env.do(t, http.MethodDelete, "/"+env.bucket, "", nil); rmRec.Code != http.StatusNoContent {
		t.Fatalf("DeleteBucket after VersionId=null delete: status=%d body=%s", rmRec.Code, rmRec.Body.String())
	}
}

func TestCompatRangeGetOmitsFullObjectChecksums(t *testing.T) {
	env := newObjectTestEnv(t)

	payload := strings.Repeat("abcdefghij", 10)
	c := crc32.ChecksumIEEE([]byte(payload))
	crcBytes := []byte{byte(c >> 24), byte(c >> 16), byte(c >> 8), byte(c)}
	crcB64 := base64.StdEncoding.EncodeToString(crcBytes)

	if rec := env.do(t, http.MethodPut, "/"+env.bucket+"/data.bin", payload, map[string]string{
		"x-amz-checksum-crc32": crcB64,
	}); rec.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Full GET with x-amz-checksum-mode: ENABLED returns the stored CRC32.
	fullRec := env.do(t, http.MethodGet, "/"+env.bucket+"/data.bin", "", map[string]string{
		"x-amz-checksum-mode": "ENABLED",
	})
	if fullRec.Code != http.StatusOK || fullRec.Header().Get("x-amz-checksum-crc32") != crcB64 {
		t.Fatalf("Full GET status=%d crc32=%q want %q", fullRec.Code, fullRec.Header().Get("x-amz-checksum-crc32"), crcB64)
	}

	// Range GET must omit full-object checksum headers so SDK validators do not
	// compare a partial slice against the full-object digest.
	rangeRec := env.do(t, http.MethodGet, "/"+env.bucket+"/data.bin", "", map[string]string{
		"Range":               "bytes=10-19",
		"x-amz-checksum-mode": "ENABLED",
	})
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("Range GET status=%d body=%s", rangeRec.Code, rangeRec.Body.String())
	}
	for _, hdr := range []string{
		"x-amz-checksum-crc32",
		"x-amz-checksum-crc32c",
		"x-amz-checksum-crc64nvme",
		"x-amz-checksum-sha1",
		"x-amz-checksum-sha256",
		"x-amz-checksum-type",
	} {
		if got := rangeRec.Header().Get(hdr); got != "" {
			t.Fatalf("Range GET unexpectedly returned %s=%q", hdr, got)
		}
	}
	if rangeRec.Body.String() != "abcdefghij" {
		t.Fatalf("Range GET body=%q", rangeRec.Body.String())
	}
}

func TestCompatVirtualHostAllowsConfiguredApexUnderLocalhost(t *testing.T) {
	var seenPath string
	mw := VirtualHostRouter([]string{"s3.localhost"}, "http://127.0.0.1:9000")
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))

	apexReq := httptest.NewRequest(http.MethodPut, "/mybucket/", nil)
	apexReq.Host = "s3.localhost:9000"
	apexRec := httptest.NewRecorder()
	handler.ServeHTTP(apexRec, apexReq)
	if apexRec.Code != http.StatusOK || seenPath != "/mybucket/" {
		t.Fatalf("apex host status=%d path=%q", apexRec.Code, seenPath)
	}

	subReq := httptest.NewRequest(http.MethodGet, "/dir/file.txt", nil)
	subReq.Host = "mybucket.s3.localhost:9000"
	subRec := httptest.NewRecorder()
	handler.ServeHTTP(subRec, subReq)
	if subRec.Code != http.StatusOK || seenPath != "/mybucket/dir/file.txt" {
		t.Fatalf("subdomain host status=%d path=%q", subRec.Code, seenPath)
	}

	otherReq := httptest.NewRequest(http.MethodGet, "/file.txt", nil)
	otherReq.Host = "unknown.localhost:9000"
	otherRec := httptest.NewRecorder()
	handler.ServeHTTP(otherRec, otherReq)
	if otherRec.Code != http.StatusBadRequest {
		t.Fatalf("unconfigured localhost subdomain status=%d want 400", otherRec.Code)
	}
}
