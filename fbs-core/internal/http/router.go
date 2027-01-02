package httpapi

import (
	"io"
	"log/slog"
	stdhttp "net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/config"
	appmiddleware "github.com/i-got-this-faa/fbs/fbs-core/internal/http/middleware"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/responses"
)

type statusResponse struct {
	Status string `json:"status"`
}

func NewRouter(cfg config.Config, logger *slog.Logger, registerExtras func(chi.Router)) stdhttp.Handler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	router := chi.NewRouter()
	router.Use(appmiddleware.Logging(logger))
	router.Use(appmiddleware.Recovery(logger))
	router.Use(cors.Handler(cors.Options{
		AllowedOrigins:   cfg.CORSAllowedOrigins,
		AllowedMethods:   []string{stdhttp.MethodGet, stdhttp.MethodHead, stdhttp.MethodPost, stdhttp.MethodPatch, stdhttp.MethodPut, stdhttp.MethodDelete, stdhttp.MethodOptions},
		AllowedHeaders: []string{
			"Accept", "Authorization", "Cache-Control", "Content-Disposition",
			"Content-Encoding", "Content-Language", "Content-Length", "Content-MD5",
			"Content-Type", "Expires", "If-Match", "If-None-Match", "Origin",
			"X-Amz-Acl", "X-Amz-Bucket-Object-Lock-Enabled", "X-Amz-Bypass-Governance-Retention",
			"X-Amz-Checksum-Algorithm", "X-Amz-Checksum-CRC32", "X-Amz-Checksum-CRC32C",
			"X-Amz-Checksum-CRC64NVME", "X-Amz-Checksum-Mode", "X-Amz-Checksum-SHA1",
			"X-Amz-Checksum-SHA256", "X-Amz-Confirm-Remove-Self-Bucket-Access",
			"X-Amz-Content-Sha256", "X-Amz-Copy-Source", "X-Amz-Date",
			"X-Amz-Grant-Full-Control", "X-Amz-Grant-Read", "X-Amz-Grant-Read-Acp",
			"X-Amz-Grant-Write", "X-Amz-Grant-Write-Acp", "X-Amz-Metadata-Directive",
			"X-Amz-Object-Lock-Legal-Hold", "X-Amz-Object-Lock-Mode",
			"X-Amz-Object-Lock-Retain-Until-Date", "X-Amz-Object-Ownership",
			"X-Amz-Security-Token", "X-Amz-Server-Side-Encryption",
			"X-Amz-Server-Side-Encryption-Customer-Algorithm",
			"X-Amz-Server-Side-Encryption-Customer-Key",
			"X-Amz-Server-Side-Encryption-Customer-Key-MD5",
			"X-Amz-Copy-Source-Server-Side-Encryption-Customer-Algorithm",
			"X-Amz-Copy-Source-Server-Side-Encryption-Customer-Key",
			"X-Amz-Copy-Source-Server-Side-Encryption-Customer-Key-MD5",
			"X-Amz-Storage-Class", "X-Amz-Tagging",
			"X-Amz-Tagging-Directive", "X-Requested-With",
		},
		ExposedHeaders: []string{
			"ETag", "x-amz-bucket-region", "Content-Disposition", "Content-Encoding",
			"Content-Language", "Cache-Control", "Expires", "Retry-After",
			"x-amz-storage-class", "x-amz-mp-parts-count", "x-amz-checksum-type",
			"x-amz-checksum-crc32", "x-amz-checksum-crc32c", "x-amz-checksum-crc64nvme",
			"x-amz-checksum-sha1", "x-amz-checksum-sha256", "x-amz-version-id",
			"x-amz-delete-marker", "x-amz-copy-source-version-id", "x-amz-tagging-count",
			"x-amz-object-lock-mode", "x-amz-object-lock-retain-until-date",
			"x-amz-object-lock-legal-hold", "x-amz-server-side-encryption",
			"x-amz-server-side-encryption-customer-algorithm",
			"x-amz-server-side-encryption-customer-key-md5",
			"x-amz-replication-status",
		},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	router.Get("/healthz", serveStatus("ok"))
	router.Get("/readyz", serveStatus("ready"))

	if registerExtras != nil {
		registerExtras(router)
	}

	return router
}

func serveStatus(status string) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
		writeJSON(w, stdhttp.StatusOK, statusResponse{Status: status})
	}
}

func writeJSON(w stdhttp.ResponseWriter, statusCode int, payload any) {
	responses.WriteJSON(w, statusCode, payload)
}
