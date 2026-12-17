package archive

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestGlacierWaitsForProvider(t *testing.T) {
	var mu sync.Mutex
	var requested bool
	var heads int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "POST":
			if !r.URL.Query().Has("restore") {
				t.Error("expected restore subresource")
			}
			requested = true
			w.WriteHeader(http.StatusAccepted)
		case "HEAD":
			if !requested {
				t.Error("HEAD before restore")
			}
			heads++
			w.Header().Set("x-amz-storage-class", "GLACIER")
			if heads == 1 {
				w.Header().Set("x-amz-restore", `ongoing-request="true"`)
			} else {
				w.Header().Set("x-amz-restore", `ongoing-request="false", expiry-date="Fri, 18 Dec 2026 00:00:00 GMT"`)
			}
		case "GET":
			if heads < 2 {
				t.Error("read before provider restored")
			}
			_, _ = w.Write([]byte("archive"))
		}
	}))
	defer server.Close()
	cfg := aws.Config{Region: "us-east-1", Credentials: aws.AnonymousCredentials{}}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) { o.BaseEndpoint = aws.String(server.URL); o.UsePathStyle = true })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	body, err := (Glacier{Bucket: "fixture", Client: client, Poll: time.Millisecond}).Retrieve(ctx, "object")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if data, err := io.ReadAll(body); err != nil || string(data) != "archive" {
		t.Fatal(string(data), err)
	}
}

func TestGlacierPutRequiresChecksumAcknowledgement(t *testing.T) {
	sum := sha256.Sum256([]byte("verified"))
	expected := base64.StdEncoding.EncodeToString(sum[:])
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || r.Header.Get("x-amz-storage-class") != "GLACIER" || r.Header.Get("x-amz-checksum-sha256") != expected || r.Header.Get("If-None-Match") != "*" {
			t.Error(r.Method, r.Header)
		}
		data, _ := io.ReadAll(r.Body)
		if string(data) != "verified" {
			t.Error(string(data))
		}
		if count == 0 {
			w.Header().Set("x-amz-checksum-sha256", expected)
		}
		count++
	}))
	defer server.Close()
	client := s3.NewFromConfig(aws.Config{Region: "us-east-1", Credentials: aws.AnonymousCredentials{}}, func(o *s3.Options) { o.BaseEndpoint = aws.String(server.URL); o.UsePathStyle = true })
	provider := Glacier{Bucket: "fixture", Client: client}
	if err := provider.Store(context.Background(), "first", strings.NewReader("verified"), 8); err != nil {
		t.Fatal(err)
	}
	if err := provider.Store(context.Background(), "second", strings.NewReader("verified"), 8); err == nil {
		t.Fatal("accepted missing provider acknowledgement")
	}
	if err := provider.Store(context.Background(), "third", strings.NewReader("short"), 8); err == nil {
		t.Fatal("accepted incomplete source")
	}
}

func TestLegacyArchiveUsesFullUploadChecksum(t *testing.T) {
	sum := sha256.Sum256([]byte("archive"))
	want := base64.StdEncoding.EncodeToString(sum[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/fixture/fbs-archive/legacy" || r.Header.Get("x-amz-checksum-mode") != "ENABLED" {
			t.Error(r.Method, r.URL.Path, r.Header)
		}
		w.Header().Set("x-amz-storage-class", "GLACIER")
		w.Header().Set("x-amz-checksum-sha256", want)
		w.Header().Set("x-amz-checksum-type", "FULL_OBJECT")
	}))
	defer server.Close()
	client := s3.NewFromConfig(aws.Config{Region: "us-east-1", Credentials: aws.AnonymousCredentials{}}, func(o *s3.Options) { o.BaseEndpoint = aws.String(server.URL); o.UsePathStyle = true })
	g := Glacier{Bucket: "fixture", Client: client}
	got, err := g.Checksum(t.Context(), "fbs-archive/legacy")
	if err != nil || got != want {
		t.Fatal(got, err)
	}
}
