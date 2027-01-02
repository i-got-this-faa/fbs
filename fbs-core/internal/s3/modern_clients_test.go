package s3

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

func TestAWSChunkedUnsignedTrailerAndContentEncoding(t *testing.T) {
	env := newObjectTestEnv(t)
	payload := []byte("hello aws-chunked world with gzip")
	crc := crc32.ChecksumIEEE(payload)
	crcBytes := make([]byte, 4)
	binary.BigEndian.PutUint32(crcBytes, crc)
	crcB64 := base64.StdEncoding.EncodeToString(crcBytes)

	body := fmt.Sprintf("%x\r\n%s\r\n0\r\nx-amz-checksum-crc32:%s\r\n\r\n", len(payload), payload, crcB64)
	resp := env.do(t, http.MethodPut, "/"+env.bucket+"/chunked.gz", body, map[string]string{
		"Content-Encoding":             "aws-chunked, gzip",
		"Content-Disposition":          `inline; filename="chunked.gz"`,
		"Content-Language":             "en-US",
		"Cache-Control":                "public, max-age=14400",
		"Expires":                      "Wed, 21 Oct 2030 07:28:00 GMT",
		"X-Amz-Content-SHA256":         streamingUnsignedTrailer,
		"x-amz-decoded-content-length": strconv.Itoa(len(payload)),
		"x-amz-trailer":                "x-amz-checksum-crc32",
	})
	if resp.Code != http.StatusOK {
		t.Fatalf("PUT aws-chunked status = %d body = %s", resp.Code, resp.Body.String())
	}
	if resp.Header().Get("x-amz-checksum-crc32") != crcB64 {
		t.Fatalf("PUT echo crc32 = %q, want %q", resp.Header().Get("x-amz-checksum-crc32"), crcB64)
	}

	getResp := env.do(t, http.MethodGet, "/"+env.bucket+"/chunked.gz", "", map[string]string{
		"x-amz-checksum-mode": "ENABLED",
	})
	if getResp.Code != http.StatusOK {
		t.Fatalf("GET status = %d", getResp.Code)
	}
	if getResp.Body.String() != string(payload) {
		t.Fatalf("GET body = %q, want %q", getResp.Body.String(), string(payload))
	}
	if getResp.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", getResp.Header().Get("Content-Encoding"))
	}
	if getResp.Header().Get("Cache-Control") != "public, max-age=14400" {
		t.Fatalf("Cache-Control = %q, want public, max-age=14400", getResp.Header().Get("Cache-Control"))
	}
	if getResp.Header().Get("Content-Language") != "en-US" {
		t.Fatalf("Content-Language = %q, want en-US", getResp.Header().Get("Content-Language"))
	}
	if getResp.Header().Get("Content-Disposition") != `inline; filename="chunked.gz"` {
		t.Fatalf("Content-Disposition = %q", getResp.Header().Get("Content-Disposition"))
	}
	if getResp.Header().Get("Expires") != "Wed, 21 Oct 2030 07:28:00 GMT" {
		t.Fatalf("Expires = %q", getResp.Header().Get("Expires"))
	}
	if getResp.Header().Get("x-amz-checksum-crc32") != crcB64 {
		t.Fatalf("GET checksum crc32 = %q, want %q", getResp.Header().Get("x-amz-checksum-crc32"), crcB64)
	}

	// Response query overrides must override stored headers.
	over := env.do(t, http.MethodGet, "/"+env.bucket+"/chunked.gz?response-content-type=text/csv&response-cache-control=no-cache&response-content-language=fr&response-content-encoding=identity&response-expires=Thu,%2001%20Jan%202032%2000:00:00%20GMT", "", nil)
	if over.Code != http.StatusOK {
		t.Fatalf("GET overrides status = %d body=%s", over.Code, over.Body.String())
	}
	if over.Header().Get("Content-Type") != "text/csv" ||
		over.Header().Get("Cache-Control") != "no-cache" ||
		over.Header().Get("Content-Language") != "fr" ||
		over.Header().Get("Content-Encoding") != "identity" {
		t.Fatalf("unexpected override headers: %+v", over.Header())
	}

	// Bad trailer checksum must reject with 400 BadDigest.
	badBody := fmt.Sprintf("%x\r\n%s\r\n0\r\nx-amz-checksum-crc32:AAAAAA==\r\n\r\n", len(payload), payload)
	badResp := env.do(t, http.MethodPut, "/"+env.bucket+"/bad.bin", badBody, map[string]string{
		"X-Amz-Content-SHA256":         streamingUnsignedTrailer,
		"x-amz-decoded-content-length": strconv.Itoa(len(payload)),
		"x-amz-trailer":                "x-amz-checksum-crc32",
	})
	if badResp.Code != http.StatusBadRequest {
		t.Fatalf("bad trailer status = %d, want 400", badResp.Code)
	}
}

func TestAWSChunkedSignedPayloadAndTrailer(t *testing.T) {
	env := newObjectTestEnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	amzDate := now.Format("20060102T150405Z")
	dateStr := now.Format("20060102")
	scope := dateStr + "/us-east-1/s3/aws4_request"

	user := &metadata.User{
		ID:               env.userID,
		DisplayName:      "Admin",
		SigV4AccessKeyID: "AKIACHUNK1",
		SigV4SecretKey:   "chunk-secret",
		Role:             iam.RoleAdmin,
		IsActive:         true,
	}
	v4 := &auth.SigV4Authenticator{
		Repo: &testSigV4Lookup{user: user},
		Now:  func() time.Time { return now },
	}
	r := chi.NewRouter()
	r.Use(auth.RequireAuthentication(v4, func(w http.ResponseWriter, r *http.Request, _ error) {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
	}))
	RegisterObjectRoutes(r, env.handlers)

	chunk := []byte("signed-streaming-bytes")
	// Sign the initial HTTP request with SigV4 to obtain the real seed signature.
	initReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:9000/"+env.bucket+"/signed-chunk.txt", nil)
	initReq.Host = "127.0.0.1:9000"
	initReq.Header.Set("x-amz-decoded-content-length", strconv.Itoa(len(chunk)))
	initReq.Header.Set("x-amz-trailer", "x-amz-checksum-sha256")
	auth.SignRequestAt(initReq, user.SigV4AccessKeyID, user.SigV4SecretKey, "us-east-1", "s3",
		[]string{"host", "x-amz-content-sha256", "x-amz-date", "x-amz-decoded-content-length", "x-amz-trailer"},
		streamingSignedTrailer, now)
	_, seedSig, _ := strings.Cut(initReq.Header.Get("Authorization"), "Signature=")

	hmac256 := func(key []byte, data string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(data))
		return m.Sum(nil)
	}
	signingKey := hmac256(hmac256(hmac256(hmac256([]byte("AWS4"+user.SigV4SecretKey), dateStr), "us-east-1"), "s3"), "aws4_request")

	cHash := sha256.Sum256(chunk)
	sig1 := computeHMACSHA256Hex(signingKey, strings.Join([]string{
		"AWS4-HMAC-SHA256-PAYLOAD", amzDate, scope, seedSig, auth.EmptyStringHash, hex.EncodeToString(cHash[:]),
	}, "\n"))
	sig0 := computeHMACSHA256Hex(signingKey, strings.Join([]string{
		"AWS4-HMAC-SHA256-PAYLOAD", amzDate, scope, sig1, auth.EmptyStringHash, auth.EmptyStringHash,
	}, "\n"))

	sum256 := sha256.Sum256(chunk)
	sum256B64 := base64.StdEncoding.EncodeToString(sum256[:])
	trailerCanon := "x-amz-checksum-sha256:" + sum256B64 + "\n"
	trailerCanonHash := sha256.Sum256([]byte(trailerCanon))
	trailerSig := computeHMACSHA256Hex(signingKey, strings.Join([]string{
		"AWS4-HMAC-SHA256-TRAILER", amzDate, scope, sig0, hex.EncodeToString(trailerCanonHash[:]),
	}, "\n"))

	streamBody := fmt.Sprintf("%x;chunk-signature=%s\r\n%s\r\n0;chunk-signature=%s\r\nx-amz-checksum-sha256:%s\r\nx-amz-trailer-signature:%s\r\n\r\n",
		len(chunk), sig1, chunk, sig0, sum256B64, trailerSig)

	req := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:9000/"+env.bucket+"/signed-chunk.txt", strings.NewReader(streamBody))
	req.Host = "127.0.0.1:9000"
	req.Header = initReq.Header.Clone()

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("signed aws-chunked status = %d body = %s", rec.Code, rec.Body.String())
	}

	got := env.do(t, http.MethodGet, "/"+env.bucket+"/signed-chunk.txt", "", nil)
	if got.Code != http.StatusOK || got.Body.String() != string(chunk) {
		t.Fatalf("GET signed chunked = %d %q", got.Code, got.Body.String())
	}
}

func TestTrailingSlashBucketOperations(t *testing.T) {
	env := newObjectTestEnv(t)

	if r := env.do(t, http.MethodPut, "/slash-bucket/", "", nil); r.Code != http.StatusOK {
		t.Fatalf("PUT /slash-bucket/ status = %d body = %s", r.Code, r.Body.String())
	}
	if r := env.do(t, http.MethodHead, "/slash-bucket/", "", nil); r.Code != http.StatusOK {
		t.Fatalf("HEAD /slash-bucket/ status = %d", r.Code)
	}
	if r := env.do(t, http.MethodGet, "/slash-bucket/?list-type=2", "", nil); r.Code != http.StatusOK {
		t.Fatalf("GET /slash-bucket/ status = %d", r.Code)
	}
	// Object key ending with slash must still work as an object.
	if r := env.do(t, http.MethodPut, "/slash-bucket/folder/", "", nil); r.Code != http.StatusOK {
		t.Fatalf("PUT /slash-bucket/folder/ status = %d", r.Code)
	}
	if r := env.do(t, http.MethodDelete, "/slash-bucket/folder/", "", nil); r.Code != http.StatusNoContent {
		t.Fatalf("DELETE /slash-bucket/folder/ status = %d", r.Code)
	}
	if r := env.do(t, http.MethodDelete, "/slash-bucket/", "", nil); r.Code != http.StatusNoContent {
		t.Fatalf("DELETE /slash-bucket/ status = %d body = %s", r.Code, r.Body.String())
	}
}

func TestVirtualHostRoutingWithSigV4(t *testing.T) {
	env := newObjectTestEnv(t)
	user := &metadata.User{
		ID:               env.userID,
		DisplayName:      "Admin",
		AccessKeyID:      "fbs_vh",
		SecretHash:       "h",
		SigV4AccessKeyID: "AKIAVHOST1",
		SigV4SecretKey:   "vhost-secret-key",
		Role:             iam.RoleAdmin,
		IsActive:         true,
	}
	sigRepo := &testSigV4Lookup{user: user}
	v4 := &auth.SigV4Authenticator{Repo: sigRepo}

	r := chi.NewRouter()
	r.Use(auth.RequireAuthentication(v4, func(w http.ResponseWriter, r *http.Request, _ error) {
		WriteS3Error(w, r, http.StatusForbidden, codeAccessDenied, messageAccessDenied)
	}))
	RegisterBucketRoutes(r, env.handlers)
	RegisterObjectRoutes(r, env.handlers)
	wrapped := VirtualHostRouter([]string{"fbs.jr4.in"}, "https://fbs.jr4.in")(r)

	req := httptest.NewRequest(http.MethodPut, "/photos/cat.jpg", strings.NewReader("meow"))
	req.Host = env.bucket + ".fbs.jr4.in"
	sum := sha256.Sum256([]byte("meow"))
	auth.SignRequest(req, user.SigV4AccessKeyID, user.SigV4SecretKey, "us-east-1", "s3", []string{"host", "x-amz-content-sha256", "x-amz-date"}, hex.EncodeToString(sum[:]))

	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("vhost PUT status = %d body = %s", rec.Code, rec.Body.String())
	}

	got := env.do(t, http.MethodGet, "/"+env.bucket+"/photos/cat.jpg", "", nil)
	if got.Code != http.StatusOK || got.Body.String() != "meow" {
		t.Fatalf("GET after vhost PUT = %d %q", got.Code, got.Body.String())
	}
}

type testSigV4Lookup struct {
	user *metadata.User
}

func (s *testSigV4Lookup) GetBySigV4AccessKeyID(_ context.Context, key string) (*metadata.User, error) {
	if s.user != nil && s.user.SigV4AccessKeyID == key {
		return s.user, nil
	}
	return nil, metadata.ErrUserNotFound
}

func TestMultipartPartNumberReadAttributesAndIdempotentComplete(t *testing.T) {
	env := newObjectTestEnv(t)
	env.handlers.MinPartSize = 4

	initResp := env.do(t, http.MethodPost, "/"+env.bucket+"/mp.bin?uploads", "", map[string]string{
		"Content-Type":  "application/octet-stream",
		"Cache-Control": "public, max-age=60",
	})
	if initResp.Code != http.StatusOK {
		t.Fatalf("init status = %d", initResp.Code)
	}
	var initRes InitiateMultipartUploadResult
	if err := xml.Unmarshal(initResp.Body.Bytes(), &initRes); err != nil {
		t.Fatal(err)
	}

	p1Data := "AAAA1111"
	p2Data := "BBBB22"
	p1 := env.do(t, http.MethodPut, "/"+env.bucket+"/mp.bin?partNumber=1&uploadId="+initRes.UploadID, p1Data, nil)
	p2 := env.do(t, http.MethodPut, "/"+env.bucket+"/mp.bin?partNumber=2&uploadId="+initRes.UploadID, p2Data, nil)
	if p1.Code != http.StatusOK || p2.Code != http.StatusOK {
		t.Fatalf("part uploads failed: %d %d", p1.Code, p2.Code)
	}

	completeBody := fmt.Sprintf(`<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>%s</ETag></Part><Part><PartNumber>2</PartNumber><ETag>%s</ETag></Part></CompleteMultipartUpload>`,
		p1.Header().Get("ETag"), p2.Header().Get("ETag"))
	c1 := env.do(t, http.MethodPost, "/"+env.bucket+"/mp.bin?uploadId="+initRes.UploadID, completeBody, nil)
	if c1.Code != http.StatusOK {
		t.Fatalf("complete1 status = %d body = %s", c1.Code, c1.Body.String())
	}
	// Repeat CompleteMultipartUpload with same parts must succeed idempotently.
	c2 := env.do(t, http.MethodPost, "/"+env.bucket+"/mp.bin?uploadId="+initRes.UploadID, completeBody, nil)
	if c2.Code != http.StatusOK {
		t.Fatalf("complete2 idempotent status = %d body = %s", c2.Code, c2.Body.String())
	}

	// Read part 2 directly via ?partNumber=2.
	part2Resp := env.do(t, http.MethodGet, "/"+env.bucket+"/mp.bin?partNumber=2", "", nil)
	if part2Resp.Code != http.StatusPartialContent || part2Resp.Body.String() != p2Data {
		t.Fatalf("partNumber=2 status=%d body=%q, want 206 %q", part2Resp.Code, part2Resp.Body.String(), p2Data)
	}
	if part2Resp.Header().Get("Content-Range") != "bytes 8-13/14" {
		t.Fatalf("Content-Range = %q, want bytes 8-13/14", part2Resp.Header().Get("Content-Range"))
	}

	// GetObjectAttributes must return ObjectParts with parts list.
	attrResp := env.do(t, http.MethodGet, "/"+env.bucket+"/mp.bin?attributes", "", map[string]string{
		"x-amz-object-attributes": "ETag,ObjectParts,ObjectSize",
	})
	if attrResp.Code != http.StatusOK {
		t.Fatalf("GetObjectAttributes status = %d body = %s", attrResp.Code, attrResp.Body.String())
	}
	var attrs GetObjectAttributesResult
	if err := xml.Unmarshal(attrResp.Body.Bytes(), &attrs); err != nil {
		t.Fatal(err)
	}
	if attrs.ObjectParts == nil || attrs.ObjectParts.PartsCount != 2 || len(attrs.ObjectParts.Parts) != 2 {
		t.Fatalf("ObjectParts = %+v, want 2 parts", attrs.ObjectParts)
	}
}

func TestListBucketsPaginationFetchOwnerAndRangeOnEmpty(t *testing.T) {
	env := newObjectTestEnv(t)
	for _, name := range []string{"alpha-b", "beta-b", "gamma-b"} {
		if r := env.do(t, http.MethodPut, "/"+name, "", nil); r.Code != http.StatusOK {
			t.Fatalf("create %s: %d", name, r.Code)
		}
	}
	p1 := env.do(t, http.MethodGet, "/?max-buckets=2&prefix=", "", nil)
	if p1.Code != http.StatusOK {
		t.Fatalf("ListBuckets p1 = %d", p1.Code)
	}
	var res1 listAllMyBucketsResult
	if err := xml.Unmarshal(p1.Body.Bytes(), &res1); err != nil {
		t.Fatal(err)
	}
	if len(res1.Buckets.Buckets) != 2 || res1.ContinuationToken == "" {
		t.Fatalf("ListBuckets p1 = %+v, want 2 buckets + token", res1)
	}
	p2 := env.do(t, http.MethodGet, "/?max-buckets=2&continuation-token="+res1.ContinuationToken, "", nil)
	var res2 listAllMyBucketsResult
	if err := xml.Unmarshal(p2.Body.Bytes(), &res2); err != nil {
		t.Fatal(err)
	}
	if len(res2.Buckets.Buckets) < 1 {
		t.Fatalf("ListBuckets p2 empty: %+v", res2)
	}

	// Empty object range request must return 416 InvalidRange XML.
	env.mustPut(t, "empty.bin", "")
	rng := env.do(t, http.MethodGet, "/"+env.bucket+"/empty.bin", "", map[string]string{"Range": "bytes=0-10"})
	if rng.Code != http.StatusRequestedRangeNotSatisfiable || !strings.Contains(rng.Body.String(), "InvalidRange") {
		t.Fatalf("empty range = %d %s, want 416 InvalidRange", rng.Code, rng.Body.String())
	}

	// ListObjectsV2 with fetch-owner=true must include <Owner>.
	listV2 := env.do(t, http.MethodGet, "/"+env.bucket+"?list-type=2&fetch-owner=true", "", nil)
	if listV2.Code != http.StatusOK || !strings.Contains(listV2.Body.String(), "<Owner>") {
		t.Fatalf("fetch-owner response missing Owner: %d %s", listV2.Code, listV2.Body.String())
	}

	// CopyObject onto itself without REPLACE must return 400.
	selfCopy := env.do(t, http.MethodPut, "/"+env.bucket+"/empty.bin", "", map[string]string{
		"x-amz-copy-source": "/" + env.bucket + "/empty.bin",
	})
	if selfCopy.Code != http.StatusBadRequest {
		t.Fatalf("self copy without REPLACE status = %d, want 400", selfCopy.Code)
	}
}

func TestPresignedPostObjectUpload(t *testing.T) {
	env := newObjectTestEnv(t)
	user := &metadata.User{
		ID:               env.userID,
		DisplayName:      "Admin",
		SigV4AccessKeyID: "AKIAPOST1",
		SigV4SecretKey:   "post-secret-key",
		Role:             iam.RoleAdmin,
		IsActive:         true,
	}
	env.handlers.SigV4Users = &testSigV4Lookup{user: user}

	now := time.Now().UTC()
	date := now.Format("20060102")
	amzDate := now.Format("20060102T150405Z")
	cred := user.SigV4AccessKeyID + "/" + date + "/us-east-1/s3/aws4_request"
	policyJSON := fmt.Sprintf(`{"expiration":%q,"conditions":[{"bucket":%q},["starts-with","$key","uploads/"],["content-length-range",1,1024],{"x-amz-algorithm":"AWS4-HMAC-SHA256"},{"x-amz-credential":%q},{"x-amz-date":%q},{"success_action_status":"201"}]}`,
		now.Add(10*time.Minute).Format(time.RFC3339), env.bucket, cred, amzDate)
	policyB64 := base64.StdEncoding.EncodeToString([]byte(policyJSON))

	hmac256 := func(key []byte, data string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(data))
		return m.Sum(nil)
	}
	kSigning := hmac256(hmac256(hmac256(hmac256([]byte("AWS4"+user.SigV4SecretKey), date), "us-east-1"), "s3"), "aws4_request")
	sig := hex.EncodeToString(hmac256(kSigning, policyB64))

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("key", "uploads/${filename}")
	_ = mw.WriteField("policy", policyB64)
	_ = mw.WriteField("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	_ = mw.WriteField("X-Amz-Credential", cred)
	_ = mw.WriteField("X-Amz-Date", amzDate)
	_ = mw.WriteField("X-Amz-Signature", sig)
	_ = mw.WriteField("success_action_status", "201")
	fw, _ := mw.CreateFormFile("file", "note.txt")
	_, _ = fw.Write([]byte("hello post"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/"+env.bucket, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST upload status = %d body = %s", rec.Code, rec.Body.String())
	}

	got := env.do(t, http.MethodGet, "/"+env.bucket+"/uploads/note.txt", "", nil)
	if got.Code != http.StatusOK || got.Body.String() != "hello post" {
		t.Fatalf("GET after POST upload = %d %q", got.Code, got.Body.String())
	}
}
