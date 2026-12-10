package s3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/gdrive"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

const (
	driveUploadPath = "/api/management/drive/uploads"
	driveBucket     = "drive-bucket"
	localBucket     = "local-bucket"
	driveMD5        = "e8dc4081b13434b45189a720b77b6818"
)

type startedDriveUpload struct {
	ID, Name, ContentType, Origin string
	Size                          int64
}

type testDriveProvider struct {
	files   map[string]gdrive.File
	started []startedDriveUpload
	deleted []string
	nextID  int
}

func (p *testDriveProvider) NewFileID(context.Context) (string, error) {
	p.nextID++
	return fmt.Sprintf("file_%d", p.nextID), nil
}

func (p *testDriveProvider) StartUpload(_ context.Context, id, name, contentType string, size int64, origin string) (string, error) {
	p.started = append(p.started, startedDriveUpload{ID: id, Name: name, ContentType: contentType, Origin: origin, Size: size})
	return "https://www.googleapis.com/upload/drive/v3/files?upload_id=" + id, nil
}

func (p *testDriveProvider) GetFile(_ context.Context, id string) (gdrive.File, error) {
	file, ok := p.files[id]
	if !ok {
		return gdrive.File{}, gdrive.ErrNotFound
	}
	return file, nil
}

func (p *testDriveProvider) Delete(_ context.Context, id string) error {
	p.deleted = append(p.deleted, id)
	delete(p.files, id)
	return nil
}

func (p *testDriveProvider) finish(id string, size int64) {
	p.files[id] = gdrive.File{ID: id, Size: size, MD5: driveMD5, DownloadURL: "https://drive.google.com/uc?id=" + id}
}

type driveTestEnv struct {
	router      http.Handler
	transfers   *DriveTransfers
	provider    *testDriveProvider
	objects     metadata.ObjectRepository
	ownerToken  string
	ownerSigV4  auth.SigV4Credentials
	otherToken  string
	memberToken string
	memberID    string
	ownerID     string
	now         time.Time
}

func newDriveTestEnv(t *testing.T) *driveTestEnv {
	t.Helper()
	ctx := t.Context()
	db, err := metadata.Open(filepath.Join(t.TempDir(), "drive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	disk, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	users := metadata.NewUserRepository(db)
	ownerBearer, ownerSigV4, owner, err := auth.CreateBearerToken(ctx, users, "Drive owner", "admin")
	if err != nil {
		t.Fatal(err)
	}
	otherBearer, _, _, err := auth.CreateBearerToken(ctx, users, "Another admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	memberBearer, _, member, err := auth.CreateBearerToken(ctx, users, "Drive member", "member")
	if err != nil {
		t.Fatal(err)
	}
	buckets := metadata.NewBucketRepository(db)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, name := range []string{driveBucket, localBucket} {
		if err := buckets.Create(ctx, &metadata.Bucket{Name: name, OwnerID: owner.ID, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	cache := metadata.NewMetadataCache(1024 * 1024)
	env := &driveTestEnv{
		provider:    &testDriveProvider{files: make(map[string]gdrive.File)},
		objects:     metadata.NewCachedObjectRepository(metadata.NewObjectRepository(db), cache),
		ownerToken:  ownerBearer.RawToken,
		ownerSigV4:  ownerSigV4,
		otherToken:  otherBearer.RawToken,
		memberToken: memberBearer.RawToken,
		memberID:    member.ID,
		ownerID:     owner.ID,
		now:         now,
	}
	grants := metadata.NewGrantRepository(db)
	objects := &ObjectHandlers{
		Buckets: buckets, Users: users, Objects: env.objects, Grants: grants,
		Authz: NewAuthzEvaluator(grants), Storage: disk, Now: func() time.Time { return env.now },
		NewID: newSequentialID(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	env.transfers = &DriveTransfers{Bucket: driveBucket, Client: env.provider, Uploads: metadata.NewDriveUploads(db, cache), Objects: objects}
	router := chi.NewRouter()
	chain := &auth.ChainAuthenticator{Authenticators: []auth.Authenticator{
		&auth.BearerAuthenticator{Repo: users},
		&auth.SigV4Authenticator{Repo: metadata.NewSigV4UserRepository(db)},
	}}
	router.Use(auth.RequireAuthentication(chain, func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
	}))
	router.Route("/api/management", env.transfers.RegisterRoutes)
	RegisterObjectRoutes(router, objects)
	env.router = router
	return env
}

func (env *driveTestEnv) request(t *testing.T, bearer, method, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://fbs.example")
	res := httptest.NewRecorder()
	env.router.ServeHTTP(res, req)
	if res.Code != status {
		t.Fatalf("%s %s = HTTP %d, want %d: %s", method, path, res.Code, status, res.Body.String())
	}
	return res
}

func (env *driveTestEnv) start(t *testing.T, key string, size int64) string {
	t.Helper()
	body, err := json.Marshal(driveUploadRequest{Bucket: driveBucket, Key: key, Size: &size, ContentType: "video/mp4"})
	if err != nil {
		t.Fatal(err)
	}
	response := env.request(t, env.ownerToken, http.MethodPost, driveUploadPath, string(body), http.StatusOK)
	var session struct {
		ID  string `json:"upload_id"`
		URL string `json:"upload_url"`
	}
	if err := json.NewDecoder(response.Body).Decode(&session); err != nil || session.ID == "" || !strings.HasSuffix(session.URL, "upload_id="+session.ID) {
		t.Fatalf("start did not return a resumable session: %v", err)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("upload session URL response is cacheable")
	}
	if got := env.provider.started[len(env.provider.started)-1]; got != (startedDriveUpload{ID: session.ID, Name: key, ContentType: "video/mp4", Origin: "https://fbs.example", Size: size}) {
		t.Fatalf("incorrect upload initiation metadata: %+v", got)
	}
	return session.ID
}

func TestDriveTransferPublishesOnlyVerifiedObjectAndIsIdempotent(t *testing.T) {
	env := newDriveTestEnv(t)
	key := "footage/clip.mp4"
	id := env.start(t, key, 8)
	complete := driveUploadPath + "/" + id + "/complete"
	objectURL := "/" + driveBucket + "/" + key
	env.request(t, env.ownerToken, http.MethodGet, objectURL, "", http.StatusNotFound)
	env.request(t, env.ownerToken, http.MethodPost, complete, "", http.StatusConflict)
	env.provider.finish(id, 7)
	env.request(t, env.ownerToken, http.MethodPost, complete, "", http.StatusConflict)
	env.request(t, env.ownerToken, http.MethodGet, objectURL, "", http.StatusNotFound)
	env.provider.finish(id, 8)
	env.request(t, env.ownerToken, http.MethodPost, complete, "", http.StatusNoContent)
	object, err := env.objects.GetByKey(t.Context(), driveBucket, key)
	if err != nil || object.StoragePath != metadata.DrivePathPrefix+id || object.Size != 8 || object.ETag != driveMD5 || object.ContentType != "video/mp4" {
		t.Fatalf("incorrect object metadata: %+v, err=%v", object, err)
	}
	direct := env.request(t, env.ownerToken, http.MethodGet, "/api/management/drive/download?bucket="+driveBucket+"&key="+key, "", http.StatusOK)
	var download struct {
		URL string `json:"download_url"`
	}
	if err := json.NewDecoder(direct.Body).Decode(&download); err != nil || download.URL != env.provider.files[id].DownloadURL || direct.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("incorrect direct download link response: %+v, err=%v", download, err)
	}
	// Retrying a lost completion response should not require a second provider read.
	delete(env.provider.files, id)
	env.request(t, env.ownerToken, http.MethodPost, complete, "", http.StatusNoContent)
	current, err := env.objects.GetByKey(t.Context(), driveBucket, key)
	if err != nil || current.ID != object.ID || len(env.provider.started) != 1 {
		t.Fatalf("repeated completion changed the object: %+v, err=%v", current, err)
	}
}

func TestDriveTransferCannotReplaceAConcurrentLocalPut(t *testing.T) {
	env := newDriveTestEnv(t)
	key := "same-key"
	id := env.start(t, key, 8)
	objectURL := "/" + driveBucket + "/" + key
	env.request(t, env.ownerToken, http.MethodPut, objectURL, "existing S3 upload", http.StatusOK)
	env.provider.finish(id, 8)
	env.request(t, env.ownerToken, http.MethodPost, driveUploadPath+"/"+id+"/complete", "", http.StatusConflict)
	res := env.request(t, env.ownerToken, http.MethodGet, objectURL, "", http.StatusOK)
	if res.Body.String() != "existing S3 upload" {
		t.Fatalf("competing S3 object changed: %q", res.Body.String())
	}
	env.request(t, env.ownerToken, http.MethodGet, "/api/management/drive/download?bucket="+driveBucket+"&key="+key, "", http.StatusNoContent)
}

func TestDriveTransferCanReplaceVersionObservedAtStart(t *testing.T) {
	env := newDriveTestEnv(t)
	key := "existing-key"
	objectURL := "/" + driveBucket + "/" + key
	env.request(t, env.ownerToken, http.MethodPut, objectURL, "old bytes", http.StatusOK)
	id := env.start(t, key, 8)
	old := env.request(t, env.ownerToken, http.MethodGet, objectURL, "", http.StatusOK)
	if old.Body.String() != "old bytes" {
		t.Fatal("starting a Drive upload altered the original S3 object")
	}
	env.provider.finish(id, 8)
	env.request(t, env.ownerToken, http.MethodPost, driveUploadPath+"/"+id+"/complete", "", http.StatusNoContent)
	object, err := env.objects.GetByKey(t.Context(), driveBucket, key)
	if err != nil || object.StoragePath != metadata.DrivePathPrefix+id {
		t.Fatalf("Drive replacement was not published: %+v, %v", object, err)
	}
}

func TestDriveTransferEnforcesOwnershipAbortAndOptIn(t *testing.T) {
	env := newDriveTestEnv(t)
	env.request(t, "", http.MethodPost, driveUploadPath, `{}`, http.StatusUnauthorized)
	env.request(t, env.ownerToken, http.MethodPost, driveUploadPath, `{"bucket":"local-bucket","key":"local-file","size":8}`, http.StatusNoContent)
	if env.provider.nextID != 0 {
		t.Fatal("unconfigured bucket allocated a Drive file")
	}
	id := env.start(t, "abandoned", 8)
	env.provider.finish(id, 8)
	upload := driveUploadPath + "/" + id
	env.request(t, env.otherToken, http.MethodPost, upload+"/complete", "", http.StatusNotFound)
	env.request(t, env.otherToken, http.MethodDelete, upload, "", http.StatusNotFound)
	env.request(t, env.ownerToken, http.MethodDelete, upload, "", http.StatusNoContent)
	env.request(t, env.ownerToken, http.MethodPost, upload+"/complete", "", http.StatusConflict)
	env.request(t, env.ownerToken, http.MethodGet, "/"+driveBucket+"/abandoned", "", http.StatusNotFound)
}

func TestDriveCleanupKeepsPublishedObjectAndCollectsExpiredUploads(t *testing.T) {
	env := newDriveTestEnv(t)
	active := env.start(t, "active", 8)
	completed := env.start(t, "committed", 8)
	for _, id := range []string{active, completed} {
		env.provider.finish(id, 8)
	}
	env.request(t, env.ownerToken, http.MethodPost, driveUploadPath+"/"+completed+"/complete", "", http.StatusNoContent)
	env.transfers.collect(t.Context(), env.transfers.Objects.Logger)
	if len(env.provider.deleted) != 0 {
		t.Fatal("cleanup deleted a file with an active session or published reference")
	}
	env.now = env.now.Add(driveUploadTTL + time.Minute)
	env.transfers.collect(t.Context(), env.transfers.Objects.Logger)
	if !slices.Equal(env.provider.deleted, []string{active}) {
		t.Fatalf("cleanup deleted %v, want only expired unpublished file %s", env.provider.deleted, active)
	}
	if _, err := env.transfers.Uploads.Get(t.Context(), active, env.ownerID); !errors.Is(err, metadata.ErrDriveUploadNotFound) {
		t.Fatalf("expired upload reservation remains after cleanup: %v", err)
	}
	if _, err := env.objects.GetByKey(t.Context(), driveBucket, "committed"); err != nil {
		t.Fatalf("cleanup removed published metadata: %v", err)
	}
}

func TestDriveCleanupClaimClosesReservationBeforeDeletion(t *testing.T) {
	env := newDriveTestEnv(t)
	id := env.start(t, "claim", 8)
	repo := env.transfers.Uploads
	upload, err := repo.Get(t.Context(), id, env.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := repo.ClaimCollectable(t.Context(), upload.ExpiresAt, 100)
	if err != nil || !slices.Equal(ids, []string{id}) {
		t.Fatalf("unexpected cleanup claim: %v, %v", ids, err)
	}
	published, err := repo.Complete(t.Context(), upload, &metadata.Object{}, upload.ExpiresAt.Add(-time.Second))
	if published || !errors.Is(err, metadata.ErrDriveUploadClosed) {
		t.Fatalf("stale completion not rejected after claim: %v, %v", published, err)
	}
	ids, err = repo.ClaimCollectable(t.Context(), upload.ExpiresAt, 100)
	if err != nil || !slices.Equal(ids, []string{id}) {
		t.Fatalf("failed deletions must remain retryable: %v, %v", ids, err)
	}
}

func TestDriveUploadStartLimiterRejectsBeforeProviderCalls(t *testing.T) {
	env := newDriveTestEnv(t)
	for i := 0; i < driveStartsPerMinute; i++ {
		env.start(t, "queued", 8)
	}
	res := env.request(t, env.ownerToken, http.MethodPost, driveUploadPath,
		`{"bucket":"drive-bucket","key":"queued","size":8}`, http.StatusTooManyRequests)
	if res.Header().Get("Retry-After") == "" || env.provider.nextID != driveStartsPerMinute {
		t.Fatal("rate-limited request reached Drive or lacked retry guidance")
	}
	env.now = env.now.Add(time.Minute)
	env.start(t, "queued", 8)
}

func TestDriveTransferRespectsMemberPrefixGrants(t *testing.T) {
	env := newDriveTestEnv(t)
	for _, action := range []iam.Action{iam.ActionGetObject, iam.ActionPutObject} {
		err := env.transfers.Objects.Grants.Create(t.Context(), &metadata.Grant{
			ID: string(action), BucketName: driveBucket, GranteeUserID: env.memberID,
			Action: action, KeyPrefix: "allowed/", IsActive: true, CreatedAt: env.now, UpdatedAt: env.now,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	id := env.start(t, "outside/clip.mp4", 8)
	env.provider.finish(id, 8)
	env.request(t, env.ownerToken, http.MethodPost, driveUploadPath+"/"+id+"/complete", "", http.StatusNoContent)
	env.request(t, env.memberToken, http.MethodGet, "/api/management/drive/download?bucket="+driveBucket+"&key=outside/clip.mp4", "", http.StatusForbidden)
	env.request(t, env.memberToken, http.MethodPost, driveUploadPath,
		`{"bucket":"drive-bucket","key":"outside/clip.mp4","size":8}`, http.StatusForbidden)

	res := env.request(t, env.memberToken, http.MethodPost, driveUploadPath,
		`{"bucket":"drive-bucket","key":"allowed/clip.mp4","size":8}`, http.StatusOK)
	var session struct {
		ID string `json:"upload_id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&session); err != nil || session.ID == "" {
		t.Fatalf("invalid session: %v", err)
	}
	env.provider.finish(session.ID, 8)
	if err := env.transfers.Objects.Grants.Delete(t.Context(), string(iam.ActionPutObject)); err != nil {
		t.Fatal(err)
	}
	env.request(t, env.memberToken, http.MethodPost, driveUploadPath+"/"+session.ID+"/complete", "", http.StatusForbidden)
}
