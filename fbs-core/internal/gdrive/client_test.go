package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

const testMD5 = "e8dc4081b13434b45189a720b77b6818"

type transportFunc func(*http.Request) (*http.Response, error)

func (transport transportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func testClient(t *testing.T, handler transportFunc) *Client {
	t.Helper()
	client, err := New(Config{ClientID: "test-client", ClientSecret: "test-secret", RefreshToken: "test-refresh", FolderID: "folder_1"})
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = handler
	return client
}

func response(code int, body string, header http.Header) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Header: header}
}

func verifyRefresh(t *testing.T, req *http.Request) *http.Response {
	t.Helper()
	if req.URL.String() != tokenEndpoint || req.Method != http.MethodPost || req.Header.Get("Authorization") != "" {
		t.Fatalf("unexpected token request: %s %s", req.Method, req.URL.Host)
	}
	if err := req.ParseForm(); err != nil {
		t.Fatal(err)
	}
	if req.PostForm.Get("grant_type") != "refresh_token" || req.PostForm.Get("refresh_token") != "test-refresh" {
		t.Fatal("missing expected OAuth refresh form fields")
	}
	return response(http.StatusOK, `{"access_token":"test-access","expires_in":3600}`, nil)
}

func TestDriveUploadInitiationKeepsMediaOffServer(t *testing.T) {
	const uploadURL = "https://www.googleapis.com/upload/drive/v3/files?uploadType=resumable&upload_id=session_1"
	requests := 0
	client := testClient(t, func(req *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return verifyRefresh(t, req), nil
		}
		if req.Header.Get("Authorization") != "Bearer test-access" {
			t.Fatal("missing access token on Google Drive request")
		}
		switch requests {
		case 2:
			if req.Method != http.MethodGet || !strings.HasSuffix(req.URL.Path, "/generateIds") {
				t.Fatalf("expected pre-generated file ID, got %s %s", req.Method, req.URL.Path)
			}
			return response(http.StatusOK, `{"ids":["file_1"]}`, nil), nil
		case 3:
			if req.URL.Query().Get("ignoreDefaultVisibility") != "true" {
				t.Fatal("Drive file creation must opt out of domain-default file visibility")
			}
			if req.Method != http.MethodPost || req.URL.String() != uploadAPI || req.Header.Get("Origin") != "https://fbs.example" || req.Header.Get("X-Upload-Content-Length") != "1234" || req.Header.Get("X-Upload-Content-Type") != "video/mp4" {
				t.Fatal("invalid resumable initiation request")
			}
			var metadata struct {
				ID      string   `json:"id"`
				Name    string   `json:"name"`
				Parents []string `json:"parents"`
			}
			decoder := json.NewDecoder(req.Body)
			if err := decoder.Decode(&metadata); err != nil || metadata.ID != "file_1" || metadata.Name != "sample.mp4" || len(metadata.Parents) != 1 || metadata.Parents[0] != "folder_1" {
				t.Fatal("upload initiation did not bind the Drive file, name and parent")
			}
			if err := decoder.Decode(&struct{}{}); err != io.EOF {
				t.Fatal("unexpected payload after upload initiation metadata")
			}
			return response(http.StatusOK, "", http.Header{"Location": {uploadURL}}), nil
		default:
			t.Fatalf("unexpected upstream request %s %s", req.Method, req.URL.Path)
			return nil, errors.New("unexpected request")
		}
	})
	id, err := client.NewFileID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	location, err := client.StartUpload(t.Context(), id, "sample.mp4", "video/mp4", 1234, "https://fbs.example")
	if err != nil || location != uploadURL || requests != 3 {
		t.Fatalf("StartUpload did not return the expected session URI, err=%v requests=%d", err, requests)
	}
}

func TestDriveRejectsSessionRedirectOutsideGoogle(t *testing.T) {
	client := testClient(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == tokenEndpoint {
			return verifyRefresh(t, req), nil
		}
		return response(http.StatusOK, "", http.Header{"Location": {"https://www.googleapis.com.attacker.example/upload/drive/v3/files?upload_id=private"}}), nil
	})
	if _, err := client.StartUpload(t.Context(), "file_1", "clip.mp4", "video/mp4", 128, ""); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("untrusted upload URL was accepted or leaked in the error")
	}
}

func TestDriveSeekableReaderChecksMetadataAndStreamsRanges(t *testing.T) {
	ranges := []string{}
	client := testClient(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == tokenEndpoint {
			return verifyRefresh(t, req), nil
		}
		if req.URL.Query().Get("alt") != "media" {
			return response(http.StatusOK, `{"id":"file_1","size":"8","md5Checksum":"`+testMD5+`","headRevisionId":"revision_1","parents":["folder_1"],"mimeType":"video/mp4","webContentLink":"https://drive.google.com/uc?id=file_1"}`, nil), nil
		}
		if req.URL.Path != "/drive/v3/files/file_1/revisions/revision_1" {
			t.Fatalf("media request was not pinned to the verified revision: %s", req.URL.Path)
		}
		rangeHeader := req.Header.Get("Range")
		ranges = append(ranges, rangeHeader)
		if rangeHeader == "" {
			return response(http.StatusOK, "abcdefgh", nil), nil
		}
		start, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rangeHeader, "bytes="), "-"))
		if err != nil || start != 3 {
			t.Fatalf("unexpected range %q", rangeHeader)
		}
		return response(http.StatusPartialContent, "defgh", http.Header{"Content-Range": {"bytes 3-7/8"}}), nil
	})
	if _, err := client.Open(t.Context(), "file_1", 8, "different MD5"); err == nil {
		t.Fatal("same-size file modified outside FBS was accepted")
	}
	stream, err := client.Open(t.Context(), "file_1", 8, testMD5)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := stream.Seek(0, io.SeekEnd); err != nil || len(ranges) != 0 {
		t.Fatal("seeking should not transfer media before reading")
	}
	if _, err := stream.Seek(3, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"de", "fg", "h"} {
		buf := make([]byte, len(want))
		if _, err := io.ReadFull(stream, buf); err != nil || string(buf) != want {
			t.Fatalf("read %q, want %q, err=%v", buf, want, err)
		}
	}
	if len(ranges) != 1 || ranges[0] != "bytes=3-" {
		t.Fatalf("expected one media request for consecutive reads, got %v", ranges)
	}
}

func TestDriveDeleteDoesNotDeleteFileOutsideConfiguredFolder(t *testing.T) {
	client := testClient(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == tokenEndpoint {
			return verifyRefresh(t, req), nil
		}
		if req.Method != http.MethodGet {
			t.Fatalf("unexpected operation for a file moved outside the managed folder: %s", req.Method)
		}
		return response(http.StatusOK, `{"id":"file_1","size":"8","md5Checksum":"`+testMD5+`","parents":["other_folder"]}`, nil), nil
	})
	if err := client.Delete(context.Background(), "file_1"); err != nil {
		t.Fatal(err)
	}
}
