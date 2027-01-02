package config

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
)

const (
	defaultHTTPAddr                 = "127.0.0.1:9000"
	defaultDBPath                   = "./fbs.db"
	defaultDataDir                  = "./data"
	defaultMetadataCache            = int64(512 * 1024 * 1024)
	defaultS3CacheControl           = "private, max-age=0, must-revalidate"
	defaultPublicReadTTL            = time.Hour
	defaultPublicReadMaxTTL         = 24 * time.Hour
	defaultReadTimeout              = 15 * time.Second
	defaultWriteTimeout             = 30 * time.Second
	defaultIdleTimeout              = 60 * time.Second
	defaultShutdownTimeout          = 10 * time.Second
	defaultMultipartTTL             = 24 * time.Hour
	defaultMultipartCleanupInterval = 1 * time.Hour
)

var defaultCORSAllowedOrigins = []string{
	"http://localhost:3000",
	"http://127.0.0.1:3000",
	"http://localhost:5173",
	"http://127.0.0.1:5173",
	"http://localhost:9001",
	"http://127.0.0.1:9001",
}

type Config struct {
	NASConfig                string
	HTTPAddr                 string
	WebAddr                  string
	WebDir                   string
	DBPath                   string
	DataDir                  string
	DevMode                  bool
	AllowOrphanQuarantine    bool
	DisableSigV2             bool
	DefaultObjectOwnership   string
	S3Domains                []string
	S3WebsiteDomains         []string
	EncryptionKey            string
	PublicBaseURL            string
	MetadataCacheSizeBytes   int64
	S3CacheControl           string
	PublicReadSigningSecret  string
	PublicReadDefaultTTL     time.Duration
	PublicReadMaxTTL         time.Duration
	CORSAllowedOrigins       []string
	ReadTimeout              time.Duration
	WriteTimeout             time.Duration
	IdleTimeout              time.Duration
	ShutdownTimeout          time.Duration
	MultipartTTL             time.Duration
	MultipartCleanupInterval time.Duration
	GoogleDrive              GoogleDrive
}

type GoogleDrive struct {
	Bucket       string
	FolderID     string
	ClientID     string
	ClientSecret string
	RefreshToken string
}

func Default() Config {
	return Config{
		HTTPAddr:                 defaultHTTPAddr,
		DBPath:                   defaultDBPath,
		DataDir:                  defaultDataDir,
		DefaultObjectOwnership:   "BucketOwnerEnforced",
		MetadataCacheSizeBytes:   defaultMetadataCache,
		S3CacheControl:           defaultS3CacheControl,
		PublicReadDefaultTTL:     defaultPublicReadTTL,
		PublicReadMaxTTL:         defaultPublicReadMaxTTL,
		CORSAllowedOrigins:       append([]string(nil), defaultCORSAllowedOrigins...),
		ReadTimeout:              defaultReadTimeout,
		WriteTimeout:             defaultWriteTimeout,
		IdleTimeout:              defaultIdleTimeout,
		ShutdownTimeout:          defaultShutdownTimeout,
		MultipartTTL:             defaultMultipartTTL,
		MultipartCleanupInterval: defaultMultipartCleanupInterval,
	}
}

func Load() (Config, error) {
	defaults := Default()

	readTimeout, err := durationFromEnv("FBS_READ_TIMEOUT", defaults.ReadTimeout)
	if err != nil {
		return Config{}, err
	}

	writeTimeout, err := durationFromEnv("FBS_WRITE_TIMEOUT", defaults.WriteTimeout)
	if err != nil {
		return Config{}, err
	}

	idleTimeout, err := durationFromEnv("FBS_IDLE_TIMEOUT", defaults.IdleTimeout)
	if err != nil {
		return Config{}, err
	}

	shutdownTimeout, err := durationFromEnv("FBS_SHUTDOWN_TIMEOUT", defaults.ShutdownTimeout)
	if err != nil {
		return Config{}, err
	}

	metadataCacheSize, err := byteSizeFromEnv("FBS_METADATA_CACHE_SIZE", defaults.MetadataCacheSizeBytes)
	if err != nil {
		return Config{}, err
	}

	multipartTTL, err := durationFromEnv("FBS_MULTIPART_TTL", defaults.MultipartTTL)
	if err != nil {
		return Config{}, err
	}

	publicReadDefaultTTL, err := durationFromEnv("FBS_PUBLIC_READ_DEFAULT_TTL", defaults.PublicReadDefaultTTL)
	if err != nil {
		return Config{}, err
	}

	publicReadMaxTTL, err := durationFromEnv("FBS_PUBLIC_READ_MAX_TTL", defaults.PublicReadMaxTTL)
	if err != nil {
		return Config{}, err
	}

	multipartCleanupInterval, err := durationFromEnv("FBS_MULTIPART_CLEANUP_INTERVAL", defaults.MultipartCleanupInterval)
	if err != nil {
		return Config{}, err
	}

	flagSet := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	httpAddr := flagSet.String("http-addr", envOrDefault("FBS_HTTP_ADDR", defaults.HTTPAddr), "HTTP listen address")
	webAddr := flagSet.String("web-addr", envOrDefault("FBS_WEB_ADDR", defaults.WebAddr), "Optional listen address for the web dashboard console")
	webDir := flagSet.String("web-dir", envOrDefault("FBS_WEB_DIR", defaults.WebDir), "Optional directory of static web dashboard files")
	dbPath := flagSet.String("db-path", envOrDefault("FBS_DB_PATH", defaults.DBPath), "SQLite database path")
	dataDir := flagSet.String("data-dir", envOrDefault("FBS_DATA_DIR", defaults.DataDir), "Data root directory")
	devMode, err := boolFromEnvStrict("FBS_DEV", defaults.DevMode)
	if err != nil {
		return Config{}, err
	}
	devModeFlag := flagSet.Bool("dev", devMode, "Development mode (bypasses authentication)")
	allowOrphanQuarantine, err := boolFromEnvStrict("FBS_ALLOW_ORPHAN_QUARANTINE", defaults.AllowOrphanQuarantine)
	if err != nil {
		return Config{}, err
	}
	allowOrphanQuarantineFlag := flagSet.Bool("allow-orphan-quarantine", allowOrphanQuarantine, "Allow startup reconciliation to quarantine a large share of orphaned backing files")
	disableSigV2, err := boolFromEnvStrict("FBS_DISABLE_SIGV2", defaults.DisableSigV2)
	if err != nil {
		return Config{}, err
	}
	disableSigV2Flag := flagSet.Bool("disable-sigv2", disableSigV2, "Disable AWS Signature Version 2 authentication (SigV4 and Bearer only)")
	defaultObjectOwnership := flagSet.String("default-object-ownership", envOrDefault("FBS_DEFAULT_OBJECT_OWNERSHIP", defaults.DefaultObjectOwnership), "Default S3 Object Ownership for new buckets (BucketOwnerEnforced, BucketOwnerPreferred, or ObjectWriter)")
	s3Domain := flagSet.String("s3-domain", envOrDefault("FBS_S3_DOMAIN", ""), "Comma-separated base domains for virtual-hosted S3 bucket addressing")
	s3WebsiteDomain := flagSet.String("s3-website-domain", envOrDefault("FBS_S3_WEBSITE_DOMAIN", ""), "Comma-separated base domains for S3 static website hosting endpoints")
	encryptionKey := flagSet.String("encryption-key", envRawOrDefault("FBS_ENCRYPTION_KEY", ""), "32-byte hex or base64 master key for SSE-S3 encryption")
	publicBaseURL := flagSet.String("public-base-url", envOrDefault("FBS_PUBLIC_BASE_URL", defaults.PublicBaseURL), "Public base URL for ingress deployments")
	metadataCacheSizeFlag := flagSet.String("metadata-cache-size", strconv.FormatInt(metadataCacheSize, 10), "Metadata cache byte budget")
	s3CacheControl := flagSet.String("s3-cache-control", envRawOrDefault("FBS_S3_CACHE_CONTROL", defaults.S3CacheControl), "Cache-Control for authenticated S3 object reads")
	publicReadSigningSecret := flagSet.String("public-read-signing-secret", envRawOrDefault("FBS_PUBLIC_READ_SIGNING_SECRET", defaults.PublicReadSigningSecret), "Secret for signed public read URLs")
	corsAllowedOrigins := flagSet.String(
		"cors-allowed-origins",
		envOrDefault("FBS_CORS_ALLOWED_ORIGINS", strings.Join(defaults.CORSAllowedOrigins, ",")),
		"Comma-separated list of allowed CORS origins",
	)
	flagSet.DurationVar(&publicReadDefaultTTL, "public-read-default-ttl", publicReadDefaultTTL, "Default TTL for signed public read URLs")
	flagSet.DurationVar(&publicReadMaxTTL, "public-read-max-ttl", publicReadMaxTTL, "Maximum TTL for signed public read URLs")
	flagSet.DurationVar(&readTimeout, "read-timeout", readTimeout, "HTTP read timeout")
	flagSet.DurationVar(&writeTimeout, "write-timeout", writeTimeout, "HTTP write timeout")
	flagSet.DurationVar(&idleTimeout, "idle-timeout", idleTimeout, "HTTP idle timeout")
	flagSet.DurationVar(&shutdownTimeout, "shutdown-timeout", shutdownTimeout, "HTTP shutdown timeout")
	flagSet.DurationVar(&multipartTTL, "multipart-ttl", multipartTTL, "Multipart upload TTL before stale cleanup")
	flagSet.DurationVar(&multipartCleanupInterval, "multipart-cleanup-interval", multipartCleanupInterval, "Interval between stale multipart upload cleanups")

	if err := flagSet.Parse(os.Args[1:]); err != nil {
		return Config{}, err
	}

	parsedMetadataCacheSize, err := parseByteSize(*metadataCacheSizeFlag)
	if err != nil {
		return Config{}, fmt.Errorf("parse metadata cache size: %w", err)
	}

	cfg := Config{
		NASConfig:                os.Getenv("FBS_NAS_CONFIG"),
		HTTPAddr:                 strings.TrimSpace(*httpAddr),
		WebAddr:                  strings.TrimSpace(*webAddr),
		WebDir:                   strings.TrimSpace(*webDir),
		DBPath:                   strings.TrimSpace(*dbPath),
		DataDir:                  strings.TrimSpace(*dataDir),
		DevMode:                  *devModeFlag,
		AllowOrphanQuarantine:    *allowOrphanQuarantineFlag,
		DisableSigV2:             *disableSigV2Flag,
		DefaultObjectOwnership:   strings.TrimSpace(*defaultObjectOwnership),
		S3Domains:                normalizeDomains(*s3Domain),
		S3WebsiteDomains:         normalizeDomains(*s3WebsiteDomain),
		EncryptionKey:            strings.TrimSpace(*encryptionKey),
		PublicBaseURL:            strings.TrimSpace(*publicBaseURL),
		MetadataCacheSizeBytes:   parsedMetadataCacheSize,
		S3CacheControl:           strings.TrimSpace(*s3CacheControl),
		PublicReadSigningSecret:  strings.TrimSpace(*publicReadSigningSecret),
		PublicReadDefaultTTL:     publicReadDefaultTTL,
		PublicReadMaxTTL:         publicReadMaxTTL,
		CORSAllowedOrigins:       splitCSV(*corsAllowedOrigins),
		ReadTimeout:              readTimeout,
		WriteTimeout:             writeTimeout,
		IdleTimeout:              idleTimeout,
		ShutdownTimeout:          shutdownTimeout,
		MultipartTTL:             multipartTTL,
		MultipartCleanupInterval: multipartCleanupInterval,
		GoogleDrive: GoogleDrive{
			Bucket:       strings.TrimSpace(os.Getenv("FBS_GOOGLE_DRIVE_BUCKET")),
			FolderID:     strings.TrimSpace(os.Getenv("FBS_GOOGLE_DRIVE_FOLDER_ID")),
			ClientID:     strings.TrimSpace(os.Getenv("FBS_GOOGLE_DRIVE_CLIENT_ID")),
			ClientSecret: strings.TrimSpace(os.Getenv("FBS_GOOGLE_DRIVE_CLIENT_SECRET")),
			RefreshToken: strings.TrimSpace(os.Getenv("FBS_GOOGLE_DRIVE_REFRESH_TOKEN")),
		},
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func (c Config) Validate() error {
	if c.HTTPAddr == "" {
		return fmt.Errorf("http address is required")
	}

	if (c.WebAddr == "") != (c.WebDir == "") {
		return fmt.Errorf("web address and web directory must both be set together")
	}
	if c.WebAddr != "" && c.WebAddr == c.HTTPAddr {
		return fmt.Errorf("web address must differ from http address")
	}

	if c.DBPath == "" {
		return fmt.Errorf("database path is required")
	}

	if c.DataDir == "" {
		return fmt.Errorf("data directory is required")
	}

	switch c.DefaultObjectOwnership {
	case "", "BucketOwnerEnforced", "BucketOwnerPreferred", "ObjectWriter":
	default:
		return fmt.Errorf("invalid default object ownership %q", c.DefaultObjectOwnership)
	}

	if c.MetadataCacheSizeBytes < 0 {
		return fmt.Errorf("metadata cache size must be greater than or equal to zero")
	}

	if c.PublicBaseURL != "" {
		if _, err := url.ParseRequestURI(c.PublicBaseURL); err != nil {
			return fmt.Errorf("invalid public base URL: %w", err)
		}
	}

	if strings.TrimSpace(c.PublicReadSigningSecret) != "" && len([]byte(strings.TrimSpace(c.PublicReadSigningSecret))) < 32 {
		return fmt.Errorf("public read signing secret must be at least 32 bytes")
	}

	if c.PublicReadDefaultTTL <= 0 || c.PublicReadMaxTTL <= 0 {
		return fmt.Errorf("public read TTLs must be greater than zero")
	}
	if c.PublicReadDefaultTTL > c.PublicReadMaxTTL {
		return fmt.Errorf("public read default TTL must not exceed max TTL")
	}

	if len(c.CORSAllowedOrigins) == 0 {
		return fmt.Errorf("at least one CORS allowed origin is required")
	}

	if c.ReadTimeout <= 0 || c.WriteTimeout <= 0 || c.IdleTimeout <= 0 || c.ShutdownTimeout <= 0 {
		return fmt.Errorf("timeouts must be greater than zero")
	}

	if c.MultipartTTL <= 0 {
		return fmt.Errorf("multipart TTL must be greater than zero")
	}

	if c.MultipartCleanupInterval <= 0 {
		return fmt.Errorf("multipart cleanup interval must be greater than zero")
	}
	const minCleanupInterval = 1 * time.Minute
	if c.MultipartCleanupInterval < minCleanupInterval {
		return fmt.Errorf("multipart cleanup interval must be at least %s", minCleanupInterval)
	}

	if c.DevMode {
		if err := auth.ValidateDevMode(c.HTTPAddr, c.DevMode); err != nil {
			return err
		}
	}

	return nil
}

func envRawOrDefault(key, fallback string) string {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	return value
}

func envOrDefault(key, fallback string) string {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}

	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback
	}

	return trimmed
}

func durationFromEnv(key string, fallback time.Duration) (time.Duration, error) {
	value, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}

	duration, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}

	return duration, nil
}

func byteSizeFromEnv(key string, fallback int64) (int64, error) {
	value, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(value) == "" {
		return fallback, nil
	}

	size, err := parseByteSize(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}

	return size, nil
}

func parseByteSize(value string) (int64, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, fmt.Errorf("byte size is required")
	}

	units := map[string]int64{
		"KiB": 1024,
		"MiB": 1024 * 1024,
		"GiB": 1024 * 1024 * 1024,
		"KB":  1000,
		"MB":  1000 * 1000,
		"GB":  1000 * 1000 * 1000,
	}

	multiplier := int64(1)
	number := trimmed
	for suffix, unitMultiplier := range units {
		if strings.HasSuffix(trimmed, suffix) {
			multiplier = unitMultiplier
			number = strings.TrimSpace(strings.TrimSuffix(trimmed, suffix))
			break
		}
	}
	if number == "" {
		return 0, fmt.Errorf("missing byte size value")
	}

	size, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return 0, err
	}
	if size < 0 {
		return 0, fmt.Errorf("byte size must be greater than or equal to zero")
	}
	if size > (1<<63-1)/multiplier {
		return 0, fmt.Errorf("byte size overflows int64")
	}

	return size * multiplier, nil
}

func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	cleaned := make([]string, 0, len(parts))

	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		cleaned = append(cleaned, trimmed)
	}

	return cleaned
}

func normalizeDomains(value string) []string {
	raw := splitCSV(value)
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, domain := range raw {
		d := strings.ToLower(strings.Trim(strings.TrimSpace(domain), "."))
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}

func boolFromEnvStrict(key string, fallback bool) (bool, error) {
	value, ok := os.LookupEnv(key)
	if !ok {
		return fallback, nil
	}

	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback, nil
	}

	b, err := strconv.ParseBool(trimmed)
	if err != nil {
		return false, fmt.Errorf("invalid value for %s: %q", key, value)
	}

	return b, nil
}
