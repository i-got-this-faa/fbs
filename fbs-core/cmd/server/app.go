package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/auth"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/config"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/management"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/objectops"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/publicread"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/s3crypto"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/setup"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

// app holds the wired handlers and the dependencies that run needs directly.
type app struct {
	objects          *s3.ObjectHandlers
	management       *management.Handlers
	setup            *setup.Handlers
	authChain        *auth.ChainAuthenticator
	bootstrap        metadata.BootstrapRepository
	multipartUploads metadata.MultipartUploadRepository
	driveTransfers   *s3.DriveTransfers
}

func newApp(cfg config.Config, db *sql.DB, store storage.DiskEngine, logger *slog.Logger) (*app, error) {
	var publicReadSigner *publicread.Signer
	if strings.TrimSpace(cfg.PublicReadSigningSecret) != "" {
		signer, err := publicread.NewSigner(cfg.PublicReadSigningSecret, nil)
		if err != nil {
			return nil, fmt.Errorf("initialize public read signer: %w", err)
		}
		publicReadSigner = signer
	}

	bucketRepo := metadata.NewBucketRepository(db)
	objectRepo := metadata.NewObjectRepository(db)
	var cache *metadata.MetadataCache
	if cfg.MetadataCacheSizeBytes > 0 {
		cache = metadata.NewMetadataCache(cfg.MetadataCacheSizeBytes)
		bucketRepo = metadata.NewCachedBucketRepository(bucketRepo, cache)
		objectRepo = metadata.NewCachedObjectRepository(objectRepo, cache)
	}
	userRepo := metadata.NewUserRepository(db)
	grantRepo := metadata.NewGrantRepository(db)
	activityRepo := metadata.NewActivityRepository(db)
	multipartRepo := metadata.NewMultipartUploadRepository(db)
	shareLinkRepo := metadata.NewShareLinkRepository(db)

	onlineTransitions := storage.HasDistinctTarget(store, "STANDARD", "STANDARD_IA")
	drive, err := configuredDrive(cfg)
	if err != nil {
		return nil, err
	}
	if drive != nil {
		store = &driveDisk{DiskEngine: store, drive: drive}
	}
	masterKey, err := s3crypto.LoadOrCreateMasterKey(cfg.EncryptionKey, cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("initialize encryption master key: %w", err)
	}
	sigv4UserRepo := metadata.NewSigV4UserRepository(db)
	app := &app{
		objects: &s3.ObjectHandlers{
			Lifecycle:              metadata.NewLifecycleRepository(db, cache),
			Versions:               metadata.NewVersionRepository(db, cache),
			OnlineTransitions:      onlineTransitions,
			Users:                  userRepo,
			SigV4Users:             sigv4UserRepo,
			DisableSigV2:           cfg.DisableSigV2,
			DefaultObjectOwnership: cfg.DefaultObjectOwnership,
			EncryptionKey:          masterKey,
			Buckets:                bucketRepo,
			Objects:           objectRepo,
			Activity:          activityRepo,
			Grants:            grantRepo,
			Authz:             s3.NewAuthzEvaluator(grantRepo),
			Storage:           store,
			Logger:            logger,
			S3CacheControl:    cfg.S3CacheControl,
			WriteTimeout:      cfg.WriteTimeout,
			PublicReadSigner:  publicReadSigner,
			MultipartUploads:  multipartRepo,
			ShareLinks:        shareLinkRepo,
		},
		management: &management.Handlers{
			Management:       metadata.NewManagementRepository(db),
			Buckets:          bucketRepo,
			Objects:          objectRepo,
			Activity:         activityRepo,
			Users:            userRepo,
			Grants:           grantRepo,
			Storage:          store,
			Config:           cfg,
			PublicReadSigner: publicReadSigner,
			Logger:           logger,
			ShareLinks:       shareLinkRepo,
		},
		setup: &setup.Handlers{
			Bootstrap: metadata.NewBootstrapRepository(db),
			Config:    cfg,
		},
		authChain:        newAuthChain(cfg.DevMode, cfg.DisableSigV2, userRepo, sigv4UserRepo),
		bootstrap:        metadata.NewBootstrapRepository(db),
		multipartUploads: multipartRepo,
	}
	storageWithArchive, err := configureArchive(context.Background(), app.objects, store, cfg.DataDir, cfg.DevMode)
	if err != nil {
		return nil, err
	}
	app.objects.Storage = storageWithArchive
	app.management.Storage = storageWithArchive
	if drive != nil {
		app.objects.Drive = drive
		app.driveTransfers = &s3.DriveTransfers{
			Bucket: cfg.GoogleDrive.Bucket, Client: drive,
			Uploads: metadata.NewDriveUploads(db, cache), Objects: app.objects,
		}
	}
	return app, nil
}

// newAuthChain builds the authenticator chain shared by the S3 and Management
// APIs. The dev authenticator, when enabled, runs first so it short-circuits.
func newAuthChain(devMode, disableSigV2 bool, users metadata.UserRepository, sigv4Users metadata.SigV4UserRepository) *auth.ChainAuthenticator {
	var authenticators []auth.Authenticator
	if devMode {
		authenticators = append(authenticators, &auth.DevAuthenticator{})
	}
	authenticators = append(authenticators,
		&auth.BearerAuthenticator{Repo: users},
		&auth.SigV4Authenticator{Repo: sigv4Users},
	)
	if !disableSigV2 {
		authenticators = append(authenticators, &auth.SigV2Authenticator{Repo: sigv4Users})
	}
	return &auth.ChainAuthenticator{Authenticators: authenticators}
}

// reconcileStorage quarantines backing files and removes multipart part
// directories that no metadata row references.
func reconcileStorage(ctx context.Context, store storage.DiskEngine, db *sql.DB, allowMassQuarantine bool, logger *slog.Logger) error {
	objects := metadata.NewObjectRepository(db)
	versions := metadata.NewVersionRepository(db, nil)
	report, err := store.Reconcile(ctx, func(bucketName string) ([]string, error) {
		bucketObjects, err := objectops.ListAllObjects(ctx, objects, bucketName)
		if err != nil {
			return nil, err
		}
		seen := make(map[string]struct{}, len(bucketObjects))
		paths := make([]string, 0, len(bucketObjects))
		for _, object := range bucketObjects {
			if object.StoragePath != "" && !strings.HasPrefix(object.StoragePath, metadata.DrivePathPrefix) {
				seen[object.StoragePath] = struct{}{}
				paths = append(paths, object.StoragePath)
			}
		}
		versionPaths, err := versions.ListAllStoragePaths(ctx, bucketName)
		if err != nil {
			return nil, err
		}
		for _, p := range versionPaths {
			if p == "" || strings.HasPrefix(p, metadata.DrivePathPrefix) {
				continue
			}
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				paths = append(paths, p)
			}
		}
		return paths, nil
	}, storage.ReconcileOptions{AllowMassQuarantine: allowMassQuarantine})
	if err != nil {
		return fmt.Errorf("reconcile storage engine: %w", err)
	}
	if report.Quarantined > 0 && logger != nil {
		logger.Warn("quarantined orphaned backing files during startup reconciliation", "count", report.Quarantined, "quarantine_dir", report.QuarantineDir)
	}

	uploads := metadata.NewMultipartUploadRepository(db)
	err = store.ReconcileMultipartTmp(ctx, func() (map[string]struct{}, error) {
		ids, err := uploads.ListAllUploadIDs(ctx)
		if err != nil {
			return nil, err
		}
		known := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			known[id] = struct{}{}
		}
		return known, nil
	})
	if err != nil {
		return fmt.Errorf("reconcile multipart tmp: %w", err)
	}
	return nil
}

func logFirstStartSetup(cfg config.Config, bootstrap metadata.BootstrapRepository, logger *slog.Logger) error {
	userCount, err := bootstrap.UserCount(context.Background())
	if err != nil {
		return fmt.Errorf("inspect first start setup state: %w", err)
	}
	if userCount == 0 {
		logger.Info("first start setup required", "setup_url", startupSetupURL(cfg))
	}
	return nil
}

func startupSetupURL(cfg config.Config) string {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/")
	if baseURL == "" {
		addr := strings.TrimSpace(cfg.HTTPAddr)
		if strings.HasPrefix(addr, ":") {
			addr = "127.0.0.1" + addr
		}
		baseURL = "http://" + addr
	}
	return baseURL + "/api/setup/status"
}
