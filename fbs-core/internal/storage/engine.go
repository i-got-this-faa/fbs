package storage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultDataDir      = "./data"
	tempDirectory       = ".tmp"
	quarantineDirectory = ".quarantine"
	multipartDirectory  = tempDirectory + "/multipart"
)

// ReconcileOptions controls orphan handling during startup reconciliation.
type ReconcileOptions struct {
	AllowMassQuarantine bool
}

// ReconcileReport summarizes files moved to quarantine during reconciliation.
type ReconcileReport struct {
	Quarantined   int
	QuarantineDir string
}

type DiskEngine interface {
	Write(ctx context.Context, bucketName, key string, r io.Reader) (storagePath string, size int64, err error)
	Read(ctx context.Context, storagePath string) (io.ReadCloser, error)
	Open(ctx context.Context, storagePath string) (*os.File, error)
	Delete(ctx context.Context, storagePath string) error
	Reconcile(ctx context.Context, knownObjects func(bucketName string) ([]string, error), opts ReconcileOptions) (ReconcileReport, error)
	StoragePath(bucketName, key string) string
	WritePart(ctx context.Context, uploadID string, partNumber int, r io.Reader) (storagePath string, size int64, err error)
	AssembleParts(ctx context.Context, bucketName, key string, partPaths []string) (storagePath string, size int64, err error)
	DeleteUploadParts(ctx context.Context, uploadID string) error
	// ReconcileMultipartTmp removes orphaned multipart part directories that
	// have no corresponding active upload in the metadata store.
	ReconcileMultipartTmp(ctx context.Context, knownUploadIDs func() (map[string]struct{}, error)) error
}
type engine struct {
	dataDir string
	mounted func() (*os.Root, error)
}

func (e *engine) openRoot() (*os.Root, error) {
	if e.mounted != nil {
		return e.mounted()
	}
	return os.OpenRoot(e.dataDir)
}

func New(dataDir string) (*engine, error) {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		dataDir = defaultDataDir
	}
	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absDataDir, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(absDataDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.MkdirAll(tempDirectory, 0o755); err != nil {
		return nil, err
	}
	return &engine{dataDir: absDataDir}, nil
}
