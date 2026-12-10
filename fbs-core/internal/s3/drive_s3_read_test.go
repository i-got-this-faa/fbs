package s3

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

type driveOpenFunc func(context.Context, string, int64, string) (io.ReadSeekCloser, error)

func (f driveOpenFunc) Open(ctx context.Context, id string, size int64, md5 string) (io.ReadSeekCloser, error) {
	return f(ctx, id, size, md5)
}

type driveTestReadCloser struct{ *strings.Reader }

func (driveTestReadCloser) Close() error { return nil }

func TestDriveBackedObjectKeepsS3RangeAndCopyBehavior(t *testing.T) {
	env := newDriveTestEnv(t)
	const content = "a binary object on Drive"
	const objectKey = "same-s3-key"
	id := env.start(t, objectKey, int64(len(content)))
	env.provider.finish(id, int64(len(content)))
	env.request(t, env.ownerToken, http.MethodPost, driveUploadPath+"/"+id+"/complete", "", http.StatusNoContent)
	env.transfers.Objects.Drive = driveOpenFunc(func(_ context.Context, gotID string, size int64, md5 string) (io.ReadSeekCloser, error) {
		if gotID != id || size != int64(len(content)) || md5 != driveMD5 {
			t.Fatal("S3 resolved the wrong Drive backing object")
		}
		return driveTestReadCloser{strings.NewReader(content)}, nil
	})

	source := "/" + driveBucket + "/" + objectKey
	head := env.request(t, env.ownerToken, http.MethodHead, source, "", http.StatusOK)
	if got := head.Header().Get("ETag"); got != quoteETag(driveMD5) || head.Body.Len() != 0 {
		t.Fatalf("unexpected S3 HEAD response: ETag=%s, body length=%d", got, head.Body.Len())
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, source, nil)
	req.Header.Set("Range", "bytes=2-7")
	auth.SignRequest(req, env.ownerSigV4.AccessKeyID, env.ownerSigV4.SecretKey, "us-east-1", "s3",
		[]string{"host", "range", "x-amz-date"}, "")
	res := httptest.NewRecorder()
	env.router.ServeHTTP(res, req)
	if res.Code != http.StatusPartialContent || res.Body.String() != content[2:8] {
		t.Fatalf("unexpected S3 range response: HTTP %d, %q", res.Code, res.Body.String())
	}

	req = httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/"+localBucket+"/copied", nil)
	req.Header.Set("x-amz-copy-source", source)
	auth.SignRequest(req, env.ownerSigV4.AccessKeyID, env.ownerSigV4.SecretKey, "us-east-1", "s3",
		[]string{"host", "x-amz-copy-source", "x-amz-date"}, "")
	res = httptest.NewRecorder()
	env.router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("S3 CopyObject from Drive failed: HTTP %d, %q", res.Code, res.Body.String())
	}
	copied, err := env.objects.GetByKey(t.Context(), localBucket, "copied")
	if err != nil || strings.HasPrefix(copied.StoragePath, metadata.DrivePathPrefix) {
		t.Fatalf("S3 copy did not create a local object: %v", err)
	}
	download := env.request(t, env.ownerToken, http.MethodGet, "/"+localBucket+"/copied", "", http.StatusOK)
	if download.Body.String() != content {
		t.Fatal("S3 copy did not preserve Drive bytes")
	}
}
