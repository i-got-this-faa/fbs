package s3

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testSSECHeaders(rawKey []byte, copySource bool) map[string]string {
	sum := md5.Sum(rawKey)
	prefix := "x-amz-server-side-encryption-customer-"
	if copySource {
		prefix = "x-amz-copy-source-server-side-encryption-customer-"
	}
	return map[string]string{
		prefix + "algorithm": "AES256",
		prefix + "key":       base64.StdEncoding.EncodeToString(rawKey),
		prefix + "key-md5":   base64.StdEncoding.EncodeToString(sum[:]),
	}
}

func TestSSES3DefaultBucketEncryptionAndRangeReads(t *testing.T) {
	env := newObjectTestEnv(t)

	// Bucket encryption starts as 404.
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"?encryption", "", nil); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "ServerSideEncryptionConfigurationNotFoundError") {
		t.Fatalf("GET initial encryption = %d %s", r.Code, r.Body.String())
	}

	// Enable default AES256 bucket encryption.
	encXML := `<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>`
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?encryption", encXML, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT encryption = %d %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"?encryption", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "<SSEAlgorithm>AES256</SSEAlgorithm>") {
		t.Fatalf("GET encryption = %d %s", r.Code, r.Body.String())
	}

	// PUT without explicit SSE header inherits AES256.
	plain := strings.Repeat("SECRET-BLOCK-1234", 5000) // > 64 KiB chunk boundary
	putResp := env.do(t, http.MethodPut, "/"+env.bucket+"/secret.txt", plain, nil)
	if putResp.Code != http.StatusOK || putResp.Header().Get("x-amz-server-side-encryption") != "AES256" {
		t.Fatalf("PUT default SSE-S3 = %d headers=%v", putResp.Code, putResp.Header())
	}

	// Verify on-disk bytes are encrypted and do not contain plaintext.
	obj, err := env.objects.GetByKey(context.Background(), env.bucket, "secret.txt")
	if err != nil {
		t.Fatal(err)
	}
	diskBytes, err := os.ReadFile(filepath.Join(env.dataDir, obj.StoragePath))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(diskBytes, []byte("SECRET-BLOCK-1234")) {
		t.Fatal("on-disk SSE-S3 file contains plaintext")
	}

	// Full GET and cross-chunk Range GET return exact plaintext.
	getResp := env.do(t, http.MethodGet, "/"+env.bucket+"/secret.txt", "", nil)
	if getResp.Code != http.StatusOK || getResp.Body.String() != plain || getResp.Header().Get("x-amz-server-side-encryption") != "AES256" {
		t.Fatalf("GET SSE-S3 = %d len=%d hdr=%q", getResp.Code, getResp.Body.Len(), getResp.Header().Get("x-amz-server-side-encryption"))
	}
	rangeResp := env.do(t, http.MethodGet, "/"+env.bucket+"/secret.txt", "", map[string]string{
		"Range": "bytes=65530-65549",
	})
	if rangeResp.Code != http.StatusPartialContent || rangeResp.Body.String() != plain[65530:65550] {
		t.Fatalf("Range GET SSE-S3 = %d body=%q want=%q", rangeResp.Code, rangeResp.Body.String(), plain[65530:65550])
	}

	// Delete default encryption.
	if r := env.do(t, http.MethodDelete, "/"+env.bucket+"?encryption", "", nil); r.Code != http.StatusNoContent {
		t.Fatalf("DELETE encryption = %d", r.Code)
	}
}

func TestSSECObjectMultipartAndCopy(t *testing.T) {
	env := newObjectTestEnv(t)
	key1 := []byte("11111111111111111111111111111111")
	key2 := []byte("22222222222222222222222222222222")

	// PUT with SSE-C.
	putResp := env.do(t, http.MethodPut, "/"+env.bucket+"/cust.bin", "customer-secret-data", testSSECHeaders(key1, false))
	if putResp.Code != http.StatusOK || putResp.Header().Get("x-amz-server-side-encryption-customer-algorithm") != "AES256" {
		t.Fatalf("PUT SSE-C = %d headers=%v body=%s", putResp.Code, putResp.Header(), putResp.Body.String())
	}

	// GET without SSE-C fails with 400; wrong key fails with 403; right key succeeds.
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"/cust.bin", "", nil); r.Code != http.StatusBadRequest {
		t.Fatalf("GET SSE-C without key = %d, want 400", r.Code)
	}
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"/cust.bin", "", testSSECHeaders(key2, false)); r.Code != http.StatusForbidden {
		t.Fatalf("GET SSE-C wrong key = %d, want 403", r.Code)
	}
	okGet := env.do(t, http.MethodGet, "/"+env.bucket+"/cust.bin", "", testSSECHeaders(key1, false))
	if okGet.Code != http.StatusOK || okGet.Body.String() != "customer-secret-data" {
		t.Fatalf("GET SSE-C right key = %d %q", okGet.Code, okGet.Body.String())
	}

	// Copy SSE-C source to SSE-S3 destination.
	copyHeaders := testSSECHeaders(key1, true)
	copyHeaders["x-amz-copy-source"] = "/" + env.bucket + "/cust.bin"
	copyHeaders["x-amz-server-side-encryption"] = "AES256"
	cp := env.do(t, http.MethodPut, "/"+env.bucket+"/reencrypted.bin", "", copyHeaders)
	if cp.Code != http.StatusOK || cp.Header().Get("x-amz-server-side-encryption") != "AES256" {
		t.Fatalf("Copy SSE-C -> SSE-S3 = %d %s", cp.Code, cp.Body.String())
	}
	if got := env.do(t, http.MethodGet, "/"+env.bucket+"/reencrypted.bin", "", nil); got.Code != http.StatusOK || got.Body.String() != "customer-secret-data" {
		t.Fatalf("GET reencrypted = %d %q", got.Code, got.Body.String())
	}

	// SSE-C Multipart upload & read across parts.
	initResp := env.do(t, http.MethodPost, "/"+env.bucket+"/mp-ssec.bin?uploads", "", testSSECHeaders(key1, false))
	if initResp.Code != http.StatusOK {
		t.Fatalf("init SSE-C multipart = %d %s", initResp.Code, initResp.Body.String())
	}
	var initRes InitiateMultipartUploadResult
	_ = xml.Unmarshal(initResp.Body.Bytes(), &initRes)

	p1 := env.do(t, http.MethodPut, "/"+env.bucket+"/mp-ssec.bin?partNumber=1&uploadId="+initRes.UploadID, "part-one-", testSSECHeaders(key1, false))
	p2 := env.do(t, http.MethodPut, "/"+env.bucket+"/mp-ssec.bin?partNumber=2&uploadId="+initRes.UploadID, "part-two!", testSSECHeaders(key1, false))
	if p1.Code != http.StatusOK || p2.Code != http.StatusOK {
		t.Fatalf("upload SSE-C parts: p1=%d p2=%d", p1.Code, p2.Code)
	}
	completeBody := `<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>` + p1.Header().Get("ETag") + `</ETag></Part><Part><PartNumber>2</PartNumber><ETag>` + p2.Header().Get("ETag") + `</ETag></Part></CompleteMultipartUpload>`
	comp := env.do(t, http.MethodPost, "/"+env.bucket+"/mp-ssec.bin?uploadId="+initRes.UploadID, completeBody, nil)
	if comp.Code != http.StatusOK {
		t.Fatalf("complete SSE-C multipart = %d %s", comp.Code, comp.Body.String())
	}
	gotMP := env.do(t, http.MethodGet, "/"+env.bucket+"/mp-ssec.bin", "", testSSECHeaders(key1, false))
	if gotMP.Code != http.StatusOK || gotMP.Body.String() != "part-one-part-two!" {
		t.Fatalf("GET SSE-C multipart = %d %q", gotMP.Code, gotMP.Body.String())
	}
}

func TestBucketNotificationsWebhookDelivery(t *testing.T) {
	env := newObjectTestEnv(t)

	var mu sync.Mutex
	var received []s3EventPayload
	done := make(chan struct{}, 1)
	hookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload s3EventPayload
		if err := json.Unmarshal(body, &payload); err == nil {
			mu.Lock()
			received = append(received, payload)
			mu.Unlock()
			select {
			case done <- struct{}{}:
			default:
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer hookServer.Close()
	env.handlers.WebhookClient = hookServer.Client()

	notifXML := `<NotificationConfiguration><TopicConfiguration><Id>uploads</Id><Topic>` + hookServer.URL + `</Topic><Event>s3:ObjectCreated:*</Event><Filter><S3Key><FilterRule><Name>prefix</Name><Value>incoming/</Value></FilterRule><FilterRule><Name>suffix</Name><Value>.json</Value></FilterRule></S3Key></Filter></TopicConfiguration></NotificationConfiguration>`
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?notification", notifXML, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT notification = %d %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodGet, "/"+env.bucket+"?notification", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), hookServer.URL) {
		t.Fatalf("GET notification = %d %s", r.Code, r.Body.String())
	}

	env.mustPut(t, "other/ignore.txt", "no")
	env.mustPut(t, "incoming/event.json", `{"ok":true}`)

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for webhook delivery")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 1 || len(received[0].Records) != 1 || received[0].Records[0].S3.Object.Key != "incoming%2Fevent.json" {
		t.Fatalf("unexpected webhook payloads: %+v", received)
	}
}

func TestStaticWebsiteHostingAccessLoggingAndReplication(t *testing.T) {
	env := newObjectTestEnv(t)
	env.handlers.SyncReplication = true

	// 1. Static website hosting with public read policy.
	policy := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::` + env.bucket + `/*"}]}`
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?policy", policy, nil); r.Code != http.StatusNoContent {
		t.Fatalf("PUT policy = %d", r.Code)
	}
	env.mustPut(t, "index.html", "<h1>Home</h1>")
	env.mustPut(t, "404.html", "<h1>Missing</h1>")
	webXML := `<WebsiteConfiguration><IndexDocument><Suffix>index.html</Suffix></IndexDocument><ErrorDocument><Key>404.html</Key></ErrorDocument></WebsiteConfiguration>`
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?website", webXML, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT website = %d %s", r.Code, r.Body.String())
	}
	webHandler := WebsiteRouter([]string{"sites.example.com"}, env.handlers)(env.router)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = env.bucket + ".sites.example.com"
	rec := httptest.NewRecorder()
	webHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "<h1>Home</h1>" {
		t.Fatalf("website index = %d %q", rec.Code, rec.Body.String())
	}
	missReq := httptest.NewRequest(http.MethodGet, "/missing.html", nil)
	missReq.Host = env.bucket + ".sites.example.com"
	missRec := httptest.NewRecorder()
	webHandler.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound || missRec.Body.String() != "<h1>Missing</h1>" {
		t.Fatalf("website 404 = %d %q", missRec.Code, missRec.Body.String())
	}

	// 2. Server access logging.
	if r := env.do(t, http.MethodPut, "/audit-logs", "", nil); r.Code != http.StatusOK {
		t.Fatalf("create audit-logs bucket = %d", r.Code)
	}
	logXML := `<BucketLoggingStatus><LoggingEnabled><TargetBucket>audit-logs</TargetBucket><TargetPrefix>access/</TargetPrefix></LoggingEnabled></BucketLoggingStatus>`
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?logging", logXML, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT logging = %d %s", r.Code, r.Body.String())
	}
	loggedRouter := AccessLogMiddleware(env.handlers)(env.router)
	logReq := httptest.NewRequest(http.MethodGet, "/"+env.bucket+"/index.html", nil)
	loggedRouter.ServeHTTP(httptest.NewRecorder(), logReq)
	if err := env.handlers.FlushAccessLogs(context.Background()); err != nil {
		t.Fatalf("FlushAccessLogs: %v", err)
	}
	logObjs, _, err := env.objects.List(context.Background(), "audit-logs", "access/", "", 10)
	if err != nil || len(logObjs) != 1 {
		t.Fatalf("expected 1 access log object in audit-logs/access/, got %d (err=%v)", len(logObjs), err)
	}

	// 3. Bucket replication between two versioned buckets.
	if r := env.do(t, http.MethodPut, "/replica-dest", "", nil); r.Code != http.StatusOK {
		t.Fatalf("create replica-dest = %d", r.Code)
	}
	for _, b := range []string{env.bucket, "replica-dest"} {
		if r := env.do(t, http.MethodPut, "/"+b+"?versioning", `<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`, nil); r.Code != http.StatusOK {
			t.Fatalf("enable versioning on %s = %d", b, r.Code)
		}
	}
	repXML := `<ReplicationConfiguration><Role>arn:aws:iam::local:role/repl</Role><Rule><ID>r1</ID><Status>Enabled</Status><Filter><Prefix>docs/</Prefix></Filter><Destination><Bucket>arn:aws:s3:::replica-dest</Bucket></Destination></Rule></ReplicationConfiguration>`
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"?replication", repXML, nil); r.Code != http.StatusOK {
		t.Fatalf("PUT replication = %d %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodPut, "/"+env.bucket+"/docs/spec.md", "replicated-body", nil); r.Code != http.StatusOK {
		t.Fatalf("PUT replicated object = %d", r.Code)
	}
	srcHead := env.do(t, http.MethodHead, "/"+env.bucket+"/docs/spec.md", "", nil)
	if srcHead.Header().Get("x-amz-replication-status") != "COMPLETED" {
		t.Fatalf("source replication status = %q, want COMPLETED", srcHead.Header().Get("x-amz-replication-status"))
	}
	dstGet := env.do(t, http.MethodGet, "/replica-dest/docs/spec.md", "", nil)
	if dstGet.Code != http.StatusOK || dstGet.Body.String() != "replicated-body" || dstGet.Header().Get("x-amz-replication-status") != "REPLICA" {
		t.Fatalf("replica GET = %d body=%q status=%q", dstGet.Code, dstGet.Body.String(), dstGet.Header().Get("x-amz-replication-status"))
	}
}
