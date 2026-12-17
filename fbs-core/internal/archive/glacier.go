package archive

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

type Glacier struct {
	StageDir string
	Bucket   string
	Client   *s3.Client
	Poll     time.Duration
}

// Retrieve submits a Standard retrieval to the upstream archive. It does not
// accept bytes until upstream confirms restoration; FBS owns the user-facing expiry.
func (g Glacier) Retrieve(ctx context.Context, key string) (io.ReadCloser, error) {
	b, k := aws.String(g.Bucket), aws.String(key)
	period := g.Poll
	if period <= 0 {
		period = time.Minute
	}
	_, err := g.Client.RestoreObject(ctx, &s3.RestoreObjectInput{Bucket: b, Key: k, RestoreRequest: &types.RestoreRequest{Days: aws.Int32(1), GlacierJobParameters: &types.GlacierJobParameters{Tier: types.TierStandard}}})
	if err != nil {
		var api smithy.APIError
		if !errors.As(err, &api) || api.ErrorCode() != "RestoreAlreadyInProgress" {
			return nil, err
		}
	}
	for {
		head, err := g.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: b, Key: k})
		if err != nil {
			return nil, err
		}
		if head.StorageClass != types.StorageClassGlacier {
			return nil, errors.New("archive provider returned an object outside Glacier Flexible Retrieval")
		}
		if strings.Contains(aws.ToString(head.Restore), `ongoing-request="false"`) {
			result, err := g.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: b, Key: k})
			if err != nil {
				return nil, err
			}
			return result.Body, nil
		}
		timer := time.NewTimer(period)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// Store verifies the complete SHA-256 at upload because Glacier bytes cannot
// be opened for an immediate read-after-write comparison.
func (g Glacier) Store(ctx context.Context, key string, src io.Reader, size int64) error {
	if size < 0 || size > 5_000_000_000 {
		return errors.New("archive size exceeds single PUT limit")
	}
	if g.StageDir != "" {
		if err := os.MkdirAll(g.StageDir, 0700); err != nil {
			return err
		}
	}
	f, err := os.CreateTemp(g.StageDir, "fbs-glacier-stage-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, digest), io.LimitReader(src, size+1))
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("archive source size changed: got %d, want %d", n, size)
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	checksum := base64.StdEncoding.EncodeToString(digest.Sum(nil))
	if expected := KeyChecksum(key); expected != "" && expected != checksum {
		return errors.New("archive source changed after checksum was recorded")
	}
	result, err := g.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(g.Bucket), Key: aws.String(key), Body: f,
		ContentLength: aws.Int64(size), ChecksumSHA256: aws.String(checksum), StorageClass: types.StorageClassGlacier, IfNoneMatch: aws.String("*"),
	})
	if err != nil {
		return err
	}
	if aws.ToString(result.ChecksumSHA256) != checksum {
		return errors.New("archive provider did not acknowledge the expected SHA-256")
	}
	return nil
}
func (g Glacier) Delete(ctx context.Context, key string) error {
	_, err := g.Client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(g.Bucket), Key: aws.String(key)})
	return err
}

const locationPrefix = "@glacier/"

func Location(key string) string     { return locationPrefix + key }
func Key(path string) (string, bool) { return strings.CutPrefix(path, locationPrefix) }
func IsLocation(path string) bool    { _, ok := Key(path); return ok }

// KeyChecksum returns the full-object SHA-256 bound to an immutable archive key.
func KeyChecksum(key string) string {
	_, suffix, ok := strings.Cut(key, "/")
	if !ok {
		return ""
	}
	_, digest, ok := strings.Cut(suffix, "/")
	if !ok || len(digest) != sha256.Size*2 {
		return ""
	}
	raw, err := hex.DecodeString(digest)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// Checksum reads the stored full-object upload checksum for legacy locations
// created before checksums were encoded in archive keys.
func (g Glacier) Checksum(ctx context.Context, key string) (string, error) {
	out, err := g.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(g.Bucket), Key: aws.String(key), ChecksumMode: types.ChecksumModeEnabled})
	if err != nil {
		return "", err
	}
	value := aws.ToString(out.ChecksumSHA256)
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(data) != sha256.Size || out.StorageClass != types.StorageClassGlacier || (out.ChecksumType != "" && out.ChecksumType != "FULL_OBJECT") {
		return "", errors.New("legacy archive full-object SHA-256 is unavailable")
	}
	return value, nil
}
