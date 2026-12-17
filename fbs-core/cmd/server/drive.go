package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/config"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/gdrive"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/metadata"
	"github.com/i-got-this-faa/fbs/fbs-core/internal/storage"
)

func configuredDrive(cfg config.Config) (*gdrive.Client, error) {
	if cfg.GoogleDrive == (config.GoogleDrive{}) {
		return nil, nil
	}
	if cfg.DevMode {
		return nil, fmt.Errorf("disable FBS_DEV to use authenticated Google Drive storage")
	}
	settings := cfg.GoogleDrive
	return gdrive.New(gdrive.Config{
		ClientID: settings.ClientID, ClientSecret: settings.ClientSecret,
		RefreshToken: settings.RefreshToken, FolderID: settings.FolderID,
	})
}

// Drive-backed object deletion uses the same entry point as local object
// deletion. The upload record lets cleanup retry if Drive is unavailable.
type driveDisk struct {
	storage.DiskEngine
	drive *gdrive.Client
}

func (d *driveDisk) UnderlyingDisk() storage.DiskEngine { return d.DiskEngine }

func (d *driveDisk) Delete(ctx context.Context, path string) error {
	if id, ok := strings.CutPrefix(path, metadata.DrivePathPrefix); ok {
		return d.drive.Delete(ctx, id)
	}
	return d.DiskEngine.Delete(ctx, path)
}
