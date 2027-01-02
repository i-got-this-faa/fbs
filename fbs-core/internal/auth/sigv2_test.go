package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
)

type stubSigV2Repo struct {
	user *metadata.User
}

func (s *stubSigV2Repo) GetBySigV4AccessKeyID(_ context.Context, key string) (*metadata.User, error) {
	if s.user != nil && s.user.SigV4AccessKeyID == key {
		return s.user, nil
	}
	return nil, metadata.ErrUserNotFound
}

func TestSigV2HeaderAndQueryAuthentication(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	user := &metadata.User{
		ID:               "u1",
		DisplayName:      "Tester",
		SigV4AccessKeyID: "AKIAV2TEST",
		SigV4SecretKey:   "super-secret-v2-key",
		Role:             iam.RoleAdmin,
		IsActive:         true,
	}
	authz := &SigV2Authenticator{
		Repo: &stubSigV2Repo{user: user},
		Now:  func() time.Time { return now },
	}

	// Header auth
	req := httptest.NewRequest(http.MethodGet, "/mybucket/hello.txt?response-content-type=text/plain", nil)
	req.Header.Set("Date", now.Format(time.RFC1123))
	sts := buildSigV2StringToSign(req, req.Header.Get("Date"))
	sig := computeSigV2(user.SigV4SecretKey, sts)
	req.Header.Set("Authorization", "AWS "+user.SigV4AccessKeyID+":"+sig)

	principal, err := authz.Authenticate(req)
	if err != nil {
		t.Fatalf("SigV2 header Authenticate() error = %v", err)
	}
	if principal.UserID != user.ID {
		t.Fatalf("UserID = %q, want %q", principal.UserID, user.ID)
	}

	// Query presigned URL
	exp := strconv.FormatInt(now.Add(5*time.Minute).Unix(), 10)
	qReq := httptest.NewRequest(http.MethodGet, "/mybucket/hello.txt", nil)
	qSTS := buildSigV2StringToSign(qReq, exp)
	qSig := computeSigV2(user.SigV4SecretKey, qSTS)
	q := url.Values{
		"AWSAccessKeyId": {user.SigV4AccessKeyID},
		"Expires":        {exp},
		"Signature":      {qSig},
	}
	qReq.URL.RawQuery = q.Encode()

	principal, err = authz.Authenticate(qReq)
	if err != nil {
		t.Fatalf("SigV2 query Authenticate() error = %v", err)
	}
	if principal.UserID != user.ID {
		t.Fatalf("query UserID = %q, want %q", principal.UserID, user.ID)
	}

	// Expired query presigned URL must fail
	past := strconv.FormatInt(now.Add(-1*time.Minute).Unix(), 10)
	q.Set("Expires", past)
	q.Set("Signature", computeSigV2(user.SigV4SecretKey, buildSigV2StringToSign(httptest.NewRequest(http.MethodGet, "/mybucket/hello.txt", nil), past)))
	qReq.URL.RawQuery = q.Encode()
	if _, err := authz.Authenticate(qReq); err == nil {
		t.Fatal("expected expired SigV2 query URL to fail")
	}
}
