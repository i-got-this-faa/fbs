package s3

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/gdrive"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/responses"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

// The client can resume for one week. The extra hour covers initiation and
// in-flight requests before the backing file is eligible for collection.
const driveUploadTTL = 7*24*time.Hour + time.Hour

// One Drive credential serves the instance. Bound initiation before any Drive calls.
const driveStartsPerMinute = 30

type DriveTransfers struct {
	Bucket  string
	Client  driveTransferProvider
	Uploads *metadata.DriveUploads
	Objects *ObjectHandlers

	startMu     sync.Mutex
	startWindow time.Time
	startCount  int
}

func (d *DriveTransfers) allowStart(now time.Time) bool {
	d.startMu.Lock()
	defer d.startMu.Unlock()
	if d.startWindow.IsZero() || now.Sub(d.startWindow) >= time.Minute {
		d.startWindow, d.startCount = now, 0
	}
	if d.startCount >= driveStartsPerMinute {
		return false
	}
	d.startCount++
	return true
}

type driveTransferProvider interface {
	NewFileID(context.Context) (string, error)
	StartUpload(context.Context, string, string, string, int64, string) (string, error)
	GetFile(context.Context, string) (gdrive.File, error)
	Delete(context.Context, string) error
}

func (d *DriveTransfers) RegisterRoutes(r chi.Router) {
	r.Route("/drive", func(r chi.Router) {
		r.Use(d.requireBearer)
		r.Post("/uploads", d.start)
		r.Post("/uploads/{uploadID}/complete", d.complete)
		r.Delete("/uploads/{uploadID}", d.abort)
		r.Get("/download", d.download)
	})
}

func (d *DriveTransfers) requireBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || principal.UserID == "" || principal.DevMode || !strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer ") {
			writeDriveError(w, http.StatusForbidden, "Google Drive transfers require an FBS bearer token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type driveUploadRequest struct {
	Bucket      string `json:"bucket"`
	Key         string `json:"key"`
	Size        *int64 `json:"size"`
	ContentType string `json:"content_type"`
}

func (d *DriveTransfers) start(w http.ResponseWriter, r *http.Request) {
	var req driveUploadRequest
	if err := httpapi.DecodeJSONBody(w, r, &req, httpapi.JSONBodyOptions{RejectUnknownFields: true}); err != nil {
		writeDriveError(w, http.StatusBadRequest, "Invalid Drive upload request")
		return
	}
	if d.Bucket == "" || req.Bucket != d.Bucket {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if storage.ValidateKey(req.Key) != nil || req.Size == nil || *req.Size < 0 {
		writeDriveError(w, http.StatusBadRequest, "A valid object key and file size are required")
		return
	}
	contentType := req.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	baseType, _, err := mime.ParseMediaType(contentType)
	if err != nil || strings.HasPrefix(baseType, "application/vnd.google-apps.") {
		writeDriveError(w, http.StatusBadRequest, "Drive uploads require a binary file content type")
		return
	}
	ctx := r.Context()
	bucket, err := d.Objects.Buckets.GetByName(ctx, req.Bucket)
	if errors.Is(err, metadata.ErrBucketNotFound) {
		writeDriveError(w, http.StatusConflict, "The configured Drive bucket does not exist")
		return
	}
	if err != nil {
		d.fail(w, "load Drive upload bucket", err, req.Bucket, req.Key)
		return
	}
	if !d.Objects.authorize(w, r, iam.ActionPutObject, req.Bucket, req.Key, "", bucket) {
		return
	}
	existing, err := d.Objects.Objects.GetByKey(ctx, req.Bucket, req.Key)
	if err != nil && !errors.Is(err, metadata.ErrObjectNotFound) {
		d.fail(w, "look up upload destination", err, req.Bucket, req.Key)
		return
	}
	if !d.allowStart(d.Objects.now()) {
		w.Header().Set("Retry-After", "60")
		writeDriveError(w, http.StatusTooManyRequests, "Too many Drive upload starts. Try again in a minute.")
		return
	}
	id, err := d.Client.NewFileID(ctx)
	if err != nil {
		d.fail(w, "allocate Drive file ID", err, req.Bucket, req.Key)
		return
	}
	principal, _ := auth.PrincipalFromContext(ctx)
	upload := metadata.DriveUpload{
		ID: id, Bucket: req.Bucket, Key: req.Key, UserID: principal.UserID,
		BucketSince: bucket.CreatedAt, Size: *req.Size, ContentType: contentType,
		ExpiresAt: d.Objects.now().Add(driveUploadTTL),
	}
	if existing != nil {
		upload.ExpectedPath = existing.StoragePath
	}
	if err := d.Uploads.Reserve(ctx, upload); err != nil {
		d.fail(w, "reserve Drive upload", err, req.Bucket, req.Key)
		return
	}
	session, err := d.Client.StartUpload(ctx, id, req.Key, contentType, *req.Size, r.Header.Get("Origin"))
	if err != nil {
		d.fail(w, "start Drive upload", err, req.Bucket, req.Key)
		return
	}
	responses.WriteJSON(w, http.StatusOK, map[string]string{"upload_id": id, "upload_url": session}, responses.WithNoStore)
}

func (d *DriveTransfers) complete(w http.ResponseWriter, r *http.Request) {
	if err := httpapi.DecodeJSONBody(w, r, &struct{}{}, httpapi.JSONBodyOptions{AllowEmpty: true, RejectUnknownFields: true}); err != nil {
		writeDriveError(w, http.StatusBadRequest, "Invalid Drive completion request")
		return
	}
	upload, ok := d.loadUpload(w, r)
	if !ok {
		return
	}
	if !d.Objects.ensureBucketAction(w, r, upload.Bucket, iam.ActionPutObject, upload.Key, "") {
		return
	}
	if upload.State == metadata.DriveUploadCompleted {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if upload.State != metadata.DriveUploadPending || !d.Objects.now().Before(upload.ExpiresAt) {
		writeDriveError(w, http.StatusConflict, "This Drive upload is no longer active")
		return
	}
	file, err := d.Client.GetFile(r.Context(), upload.ID)
	if errors.Is(err, gdrive.ErrNotFound) {
		writeDriveError(w, http.StatusConflict, "Drive has not finished this upload")
		return
	}
	if err != nil {
		d.fail(w, "verify Drive upload", err, upload.Bucket, upload.Key)
		return
	}
	md5, md5Err := hex.DecodeString(file.MD5)
	sha, shaErr := hex.DecodeString(file.SHA256)
	if file.ID != upload.ID || file.Size != upload.Size || md5Err != nil || len(md5) != 16 ||
		(file.SHA256 != "" && (shaErr != nil || len(sha) != 32)) {
		writeDriveError(w, http.StatusConflict, "Drive returned unexpected file metadata")
		return
	}
	now := d.Objects.now()
	obj := &metadata.Object{
		ID: d.Objects.newID(), BucketName: upload.Bucket, Key: upload.Key, Size: file.Size,
		ContentType: upload.ContentType, ETag: strings.ToLower(file.MD5), StoragePath: metadata.DrivePathPrefix + file.ID,
		ChecksumSHA256: base64.StdEncoding.EncodeToString(sha), CreatedAt: now, UpdatedAt: now,
	}
	published, err := d.Uploads.Complete(r.Context(), upload, obj, now)
	switch {
	case errors.Is(err, metadata.ErrPreconditionFailed):
		writeDriveError(w, http.StatusConflict, "The destination object changed while uploading")
	case errors.Is(err, metadata.ErrDriveUploadClosed), errors.Is(err, metadata.ErrDriveUploadNotFound):
		writeDriveError(w, http.StatusConflict, "This Drive upload is no longer active")
	case err != nil:
		d.fail(w, "publish Drive object", err, upload.Bucket, upload.Key)
	default:
		if published {
			d.Objects.recordActivity(r, metadata.ActivityPutObject, upload.Bucket, upload.Key, obj.Size, obj.ETag)
			if upload.ExpectedPath != "" {
				d.Objects.deleteStoredFile(upload.ExpectedPath, "delete replaced file after Drive upload", upload.Bucket, upload.Key)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (d *DriveTransfers) abort(w http.ResponseWriter, r *http.Request) {
	upload, ok := d.loadUpload(w, r)
	if !ok {
		return
	}
	if err := d.Uploads.Abort(r.Context(), upload); err != nil {
		d.fail(w, "abandon Drive upload", err, upload.Bucket, upload.Key)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *DriveTransfers) loadUpload(w http.ResponseWriter, r *http.Request) (metadata.DriveUpload, bool) {
	principal, _ := auth.PrincipalFromContext(r.Context())
	id := chi.URLParam(r, "uploadID")
	if !gdrive.IsFileID(id) {
		writeDriveError(w, http.StatusNotFound, "Drive upload not found")
		return metadata.DriveUpload{}, false
	}
	upload, err := d.Uploads.Get(r.Context(), id, principal.UserID)
	if errors.Is(err, metadata.ErrDriveUploadNotFound) {
		writeDriveError(w, http.StatusNotFound, "Drive upload not found")
		return metadata.DriveUpload{}, false
	}
	if err != nil {
		d.fail(w, "load Drive upload", err, "", "")
		return metadata.DriveUpload{}, false
	}
	return upload, true
}

func (d *DriveTransfers) download(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	obj, ok := d.Objects.loadObjectForRead(w, r, q.Get("bucket"), q.Get("key"))
	if !ok {
		return
	}
	id, ok := strings.CutPrefix(obj.StoragePath, metadata.DrivePathPrefix)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	file, err := d.Client.GetFile(r.Context(), id)
	if err != nil {
		d.fail(w, "load Drive download link", err, obj.BucketName, obj.Key)
		return
	}
	if file.ID != id || file.Size != obj.Size || !strings.EqualFold(file.MD5, obj.ETag) || file.DownloadURL == "" {
		writeDriveError(w, http.StatusConflict, "Drive cannot provide a download link for this object")
		return
	}
	responses.WriteJSON(w, http.StatusOK, map[string]string{"download_url": file.DownloadURL}, responses.WithNoStore)
}

func (d *DriveTransfers) Cleanup(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		d.collect(ctx, logger)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *DriveTransfers) collect(ctx context.Context, logger *slog.Logger) {
	ids, err := d.Uploads.ClaimCollectable(ctx, d.Objects.now(), 100)
	if err != nil {
		logger.Error("list abandoned Drive uploads", "error", err)
		return
	}
	for _, id := range ids {
		if err := d.Client.Delete(ctx, id); err != nil {
			logger.Error("delete unreferenced Drive file", "error", err)
			continue
		}
		if err := d.Uploads.Forget(ctx, id); err != nil {
			logger.Error("forget unreferenced Drive file", "error", err)
		}
	}
}

func (d *DriveTransfers) fail(w http.ResponseWriter, operation string, err error, bucket, key string) {
	d.Objects.logError(operation, err, bucket, key, "")
	writeDriveError(w, http.StatusBadGateway, "Drive transfer could not be completed. Try again.")
}

func writeDriveError(w http.ResponseWriter, status int, message string) {
	responses.WriteJSON(w, status, map[string]map[string]string{"error": {"message": message}}, responses.WithNoStore)
}
