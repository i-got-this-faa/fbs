package s3

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
)

func TestStorageClassOnWire(t *testing.T) {
	env := newSigV4S3TestEnv(t)
	path := "/" + env.bucket + "/tiered"
	do := func(method, path, class string, status int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(""))
		req.Host = "localhost:9000"
		if class != "" {
			req.Header.Set(storageClassHeader, class)
			auth.SignRequest(req, env.sigv4.AccessKeyID, env.sigv4.SecretKey, "us-east-1", "s3", []string{"host", "x-amz-date", storageClassHeader}, auth.EmptyStringHash)
		} else {
			auth.PresignRequest(req, env.sigv4.AccessKeyID, env.sigv4.SecretKey, "us-east-1", "s3", time.Hour, time.Now().UTC())
		}
		rr := httptest.NewRecorder()
		env.router.ServeHTTP(rr, req)
		if rr.Code != status {
			t.Fatalf("%s %s: status %d, body %s", method, path, rr.Code, rr.Body.String())
		}
		return rr
	}
	for _, tc := range []struct{ query, header, want string }{{"", "STANDARD_IA", "STANDARD_IA"}, {"?x-amz-storage-class=STANDARD_IA", "", "STANDARD_IA"}, {"", "", "STANDARD"}} {
		do("PUT", path+tc.query, tc.header, 200)
		for _, method := range []string{"HEAD", "GET"} {
			got := do(method, path, "", 200).Header().Get(storageClassHeader)
			want := tc.want
			if want == "STANDARD" {
				want = ""
			}
			if got != want {
				t.Fatalf("%s class %q, want %q", method, got, want)
			}
		}
		for _, q := range []string{"?list-type=2", "?delimiter=/"} {
			rr := do("GET", "/"+env.bucket+q, "", 200)
			if !strings.Contains(rr.Body.String(), "<StorageClass>"+tc.want+"</StorageClass>") {
				t.Fatalf("list: %s", rr.Body.String())
			}
		}
	}
	if rr := do("PUT", path+"?x-amz-storage-class=GLACIER", "", 400); !strings.Contains(rr.Body.String(), "InvalidStorageClass") {
		t.Fatalf("error: %s", rr.Body.String())
	}
}
