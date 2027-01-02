package s3

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/iam"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

type BucketLoggingStatusXML struct {
	XMLName        xml.Name           `xml:"BucketLoggingStatus" json:"-"`
	Xmlns          string             `xml:"xmlns,attr,omitempty" json:"-"`
	LoggingEnabled *LoggingEnabledXML `xml:"LoggingEnabled,omitempty" json:"logging_enabled,omitempty"`
}

type LoggingEnabledXML struct {
	TargetBucket string `xml:"TargetBucket" json:"target_bucket"`
	TargetPrefix string `xml:"TargetPrefix" json:"target_prefix"`
}

func parseBucketLogging(bucket *metadata.Bucket) *BucketLoggingStatusXML {
	if bucket == nil || strings.TrimSpace(bucket.LoggingJSON) == "" {
		return nil
	}
	var cfg BucketLoggingStatusXML
	if err := json.Unmarshal([]byte(bucket.LoggingJSON), &cfg); err != nil {
		return nil
	}
	return &cfg
}

func (h *ObjectHandlers) GetBucketLogging(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	bucket, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionGetBucketLogging, "", "")
	if !ok {
		return
	}
	cfg := parseBucketLogging(bucket)
	if cfg == nil {
		cfg = &BucketLoggingStatusXML{}
	}
	cfg.Xmlns = "http://s3.amazonaws.com/doc/2006-03-01/"
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_ = xml.NewEncoder(w).Encode(cfg)
}

func (h *ObjectHandlers) PutBucketLogging(w http.ResponseWriter, r *http.Request) {
	bucketName := chiBucketParam(r)
	if _, ok := h.loadBucketForAction(w, r, bucketName, iam.ActionPutBucketLogging, "", ""); !ok {
		return
	}
	raw, err := httpapi.ReadBody(w, r, 16<<10)
	if err != nil {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}
	var cfg BucketLoggingStatusXML
	if err := decodeXMLRequest(raw, &cfg); err != nil || cfg.XMLName.Local != "BucketLoggingStatus" {
		WriteS3Error(w, r, http.StatusBadRequest, codeMalformedXML, messageMalformedXML)
		return
	}

	var encoded string
	if cfg.LoggingEnabled != nil {
		targetBucket := strings.TrimSpace(cfg.LoggingEnabled.TargetBucket)
		if targetBucket == "" {
			WriteS3Error(w, r, http.StatusBadRequest, codeInvalidTargetBucketForLogging, "TargetBucket is required.")
			return
		}
		if _, err := h.Buckets.GetByName(r.Context(), targetBucket); err != nil {
			if errors.Is(err, metadata.ErrBucketNotFound) {
				WriteS3Error(w, r, http.StatusBadRequest, codeInvalidTargetBucketForLogging, "The target bucket for logging does not exist.")
				return
			}
			h.logError("check logging target bucket", err, targetBucket, "", "")
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
		b, err := json.Marshal(cfg)
		if err != nil {
			WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
			return
		}
		encoded = string(b)
	}

	if err := h.Buckets.UpdateLogging(r.Context(), bucketName, encoded); err != nil {
		h.logError("update bucket logging", err, bucketName, "", "")
		WriteS3Error(w, r, http.StatusInternalServerError, codeInternalError, messageInternalError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (s *statusCaptureWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusCaptureWriter) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(p)
	s.bytes += int64(n)
	return n, err
}

func (s *statusCaptureWriter) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

type bufferedAccessLog struct {
	targetBucket string
	targetPrefix string
	line         string
}

// AccessLogMiddleware captures S3 requests against buckets with server access
// logging enabled and buffers S3-format access log lines for delivery.
func AccessLogMiddleware(h *ObjectHandlers) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if h == nil || h.Buckets == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			bucketName, ok := extractS3BucketFromPath(r.URL.Path)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			start := h.now()
			capture := &statusCaptureWriter{ResponseWriter: w}
			next.ServeHTTP(capture, r)

			bucket, err := h.Buckets.GetByName(r.Context(), bucketName)
			if err != nil || strings.TrimSpace(bucket.LoggingJSON) == "" {
				return
			}
			cfg := parseBucketLogging(bucket)
			if cfg == nil || cfg.LoggingEnabled == nil || cfg.LoggingEnabled.TargetBucket == "" {
				return
			}

			status := capture.status
			if status == 0 {
				status = http.StatusOK
			}
			requester := "-"
			if p, ok := auth.PrincipalFromContext(r.Context()); ok && !p.Anonymous && p.UserID != "" {
				requester = p.UserID
			}
			_, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
			if key == "" {
				key = "-"
			}
			elapsedMs := max(int64(0), h.now().Sub(start).Milliseconds())
			line := fmt.Sprintf("%s %s [%s] %s %s - REST.%s.OBJECT %s \"%s %s %s\" %d - %d - %d - \"%s\" \"%s\" -\n",
				bucket.OwnerID,
				bucket.Name,
				start.UTC().Format("02/Jan/2006:15:04:05 +0000"),
				r.RemoteAddr,
				requester,
				r.Method,
				key,
				r.Method,
				r.URL.RequestURI(),
				r.Proto,
				status,
				capture.bytes,
				elapsedMs,
				r.Header.Get("Referer"),
				r.UserAgent(),
			)

			h.accessLogMu.Lock()
			h.accessLogBuf = append(h.accessLogBuf, bufferedAccessLog{
				targetBucket: cfg.LoggingEnabled.TargetBucket,
				targetPrefix: cfg.LoggingEnabled.TargetPrefix,
				line:         line,
			})
			h.accessLogMu.Unlock()
		})
	}
}

// FlushAccessLogs writes buffered S3 access log lines into each configured
// target bucket without triggering further access logging.
func (h *ObjectHandlers) FlushAccessLogs(ctx context.Context) error {
	h.accessLogMu.Lock()
	if len(h.accessLogBuf) == 0 {
		h.accessLogMu.Unlock()
		return nil
	}
	pending := h.accessLogBuf
	h.accessLogBuf = nil
	h.accessLogMu.Unlock()

	type destKey struct {
		bucket string
		prefix string
	}
	grouped := make(map[destKey]*strings.Builder)
	for _, entry := range pending {
		k := destKey{bucket: entry.targetBucket, prefix: entry.targetPrefix}
		b := grouped[k]
		if b == nil {
			b = &strings.Builder{}
			grouped[k] = b
		}
		b.WriteString(entry.line)
	}

	var firstErr error
	now := h.now()
	for dest, buf := range grouped {
		targetBucket, err := h.Buckets.GetByName(ctx, dest.bucket)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		data := []byte(buf.String())
		key := fmt.Sprintf("%s%s-%s", dest.prefix, now.Format("2006-01-02-15-04-05"), h.newID())
		storagePath, size, err := storage.WriteForClass(ctx, h.Storage, metadata.StorageClassStandard, dest.bucket, key, bytes.NewReader(data))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		sum := md5.Sum(data)
		obj := &metadata.Object{
			ID:           h.newID(),
			BucketName:   dest.bucket,
			Key:          key,
			Size:         size,
			ETag:         hex.EncodeToString(sum[:]),
			ContentType:  "text/plain",
			StoragePath:  storagePath,
			StorageClass: metadata.StorageClassStandard,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if h.Versions != nil && targetBucket.VersioningStatus != "" {
			_, err = h.Versions.PutVersion(ctx, targetBucket, obj, "", "")
		} else {
			_, err = h.Objects.Replace(ctx, obj, "", "")
		}
		if err != nil {
			h.deleteStoredFile(storagePath, "discard failed access log object", dest.bucket, key)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// RunAccessLogFlusher flushes buffered bucket access logs periodically until ctx is cancelled.
func (h *ObjectHandlers) RunAccessLogFlusher(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = h.FlushAccessLogs(context.Background())
			return
		case <-ticker.C:
			_ = h.FlushAccessLogs(ctx)
		}
	}
}
