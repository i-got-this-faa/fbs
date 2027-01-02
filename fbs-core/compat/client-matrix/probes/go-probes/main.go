package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/minio/minio-go/v7"
	miniocreds "github.com/minio/minio-go/v7/pkg/credentials"
)

func httpClientWithCA(caPath string) (*http.Client, error) {
	pemData, err := os.ReadFile(caPath)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemData) {
		return nil, fmt.Errorf("failed to parse CA cert %s", caPath)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{Transport: tr}, nil
}

func runAwsGoV2(ctx context.Context, label, endpoint, ak, sk string, usePathStyle bool, hc *http.Client) error {
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion("us-east-1"),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(ak, sk, "")),
		awsconfig.WithHTTPClient(hc),
	)
	if err != nil {
		return fmt.Errorf("aws-go-v2 %s config: %w", label, err)
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = usePathStyle
	})

	bucket := "cm-gov2-" + label
	payload := []byte("hello from aws-sdk-go-v2 " + label + " " + strings.Repeat("g", 4096))

	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &bucket}); err != nil {
		return fmt.Errorf("aws-go-v2 %s CreateBucket: %w", label, err)
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      &bucket,
		Key:         aws.String("dir/object.txt"),
		Body:        bytes.NewReader(payload),
		ContentType: aws.String("text/plain"),
	}); err != nil {
		return fmt.Errorf("aws-go-v2 %s PutObject: %w", label, err)
	}
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &bucket, Key: aws.String("dir/object.txt")})
	if err != nil {
		return fmt.Errorf("aws-go-v2 %s HeadObject: %w", label, err)
	}
	if head.ContentLength == nil || *head.ContentLength != int64(len(payload)) {
		return fmt.Errorf("aws-go-v2 %s HeadObject length mismatch", label)
	}
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: &bucket, Key: aws.String("dir/object.txt")})
	if err != nil {
		return fmt.Errorf("aws-go-v2 %s GetObject: %w", label, err)
	}
	body, err := io.ReadAll(got.Body)
	got.Body.Close()
	if err != nil || !bytes.Equal(body, payload) {
		return fmt.Errorf("aws-go-v2 %s GetObject body mismatch: %v", label, err)
	}
	if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &bucket, Key: aws.String("dir/object.txt")}); err != nil {
		return fmt.Errorf("aws-go-v2 %s DeleteObject: %w", label, err)
	}
	if _, err := client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &bucket}); err != nil {
		return fmt.Errorf("aws-go-v2 %s DeleteBucket: %w", label, err)
	}
	return nil
}

func runMinioGo(ctx context.Context, label, endpoint, ak, sk string, lookup minio.BucketLookupType, hc *http.Client) error {
	secure := strings.HasPrefix(endpoint, "https://")
	hostPort := strings.TrimPrefix(strings.TrimPrefix(endpoint, "https://"), "http://")
	mc, err := minio.New(hostPort, &minio.Options{
		Creds:        miniocreds.NewStaticV4(ak, sk, ""),
		Secure:       secure,
		Region:       "us-east-1",
		BucketLookup: lookup,
		Transport:    hc.Transport,
	})
	if err != nil {
		return fmt.Errorf("minio-go %s init: %w", label, err)
	}

	bucket := "cm-miniogo-" + label
	payload := []byte("hello from minio-go " + label + " " + strings.Repeat("m", 4096))

	if err := mc.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		return fmt.Errorf("minio-go %s MakeBucket: %w", label, err)
	}
	exists, err := mc.BucketExists(ctx, bucket)
	if err != nil || !exists {
		return fmt.Errorf("minio-go %s BucketExists: exists=%v err=%v", label, exists, err)
	}
	if _, err := mc.PutObject(ctx, bucket, "dir/item.bin", bytes.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{ContentType: "application/octet-stream"}); err != nil {
		return fmt.Errorf("minio-go %s PutObject: %w", label, err)
	}
	info, err := mc.StatObject(ctx, bucket, "dir/item.bin", minio.StatObjectOptions{})
	if err != nil || info.Size != int64(len(payload)) {
		return fmt.Errorf("minio-go %s StatObject: size=%d err=%v", label, info.Size, err)
	}
	obj, err := mc.GetObject(ctx, bucket, "dir/item.bin", minio.GetObjectOptions{})
	if err != nil {
		return fmt.Errorf("minio-go %s GetObject: %w", label, err)
	}
	body, err := io.ReadAll(obj)
	obj.Close()
	if err != nil || !bytes.Equal(body, payload) {
		return fmt.Errorf("minio-go %s GetObject body mismatch: %v", label, err)
	}
	if err := mc.RemoveObject(ctx, bucket, "dir/item.bin", minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("minio-go %s RemoveObject: %w", label, err)
	}
	if err := mc.RemoveBucket(ctx, bucket); err != nil {
		return fmt.Errorf("minio-go %s RemoveBucket: %w", label, err)
	}
	return nil
}

func main() {
	ctx := context.Background()
	httpEP := os.Getenv("CM_HTTP_ENDPOINT")
	httpsEP := os.Getenv("CM_HTTPS_ENDPOINT")
	httpVHEP := os.Getenv("CM_HTTP_VHOST_ENDPOINT")
	httpsVHEP := os.Getenv("CM_HTTPS_VHOST_ENDPOINT")
	ak := os.Getenv("CM_ACCESS_KEY")
	sk := os.Getenv("CM_SECRET_KEY")
	caCert := os.Getenv("CM_CA_CERT")
	which := os.Getenv("CM_GO_PROBE")

	hc, err := httpClientWithCA(caCert)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	if which == "" || which == "aws-go-v2" {
		for _, tc := range []struct {
			label string
			ep    string
			path  bool
		}{
			{"http-path", httpEP, true},
			{"https-path", httpsEP, true},
			{"http-vhost", httpVHEP, false},
			{"https-vhost", httpsVHEP, false},
		} {
			if err := runAwsGoV2(ctx, tc.label, tc.ep, ak, sk, tc.path, hc); err != nil {
				fmt.Fprintf(os.Stderr, "FAIL: %v\n", err)
				os.Exit(1)
			}
		}
		fmt.Println("aws-sdk-go-v2: PASS (http/https x path/vhost)")
	}

	if which == "" || which == "minio-go" {
		for _, tc := range []struct {
			label  string
			ep     string
			lookup minio.BucketLookupType
		}{
			{"http-path", httpEP, minio.BucketLookupPath},
			{"https-path", httpsEP, minio.BucketLookupPath},
			{"http-vhost", httpVHEP, minio.BucketLookupDNS},
			{"https-vhost", httpsVHEP, minio.BucketLookupDNS},
		} {
			if err := runMinioGo(ctx, tc.label, tc.ep, ak, sk, tc.lookup, hc); err != nil {
				fmt.Fprintf(os.Stderr, "FAIL: %v\n", err)
				os.Exit(1)
			}
		}
		fmt.Println("minio-go: PASS (http/https x path/vhost)")
	}
}
