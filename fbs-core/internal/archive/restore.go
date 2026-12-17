// Package archive stages retrieval-only objects into a temporary online cache.
package archive

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var ErrUnavailable = errors.New("archive object must be restored before reading")
var ErrInProgress = errors.New("archive restoration already in progress")

type Item struct {
	Generation string
	SHA256     string // optional base64 S3 checksum
	Size       int64
}
type Cache struct {
	Dir     string
	Now     func() time.Time
	mu      sync.Mutex
	pending map[string]bool
}

func (c *Cache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}
func (c *Cache) path(item Item) string {
	id := sha256.Sum256([]byte(item.Generation))
	return filepath.Join(c.Dir, hex.EncodeToString(id[:]))
}
func (c *Cache) status(path string) time.Time {
	f, e := os.Stat(path)
	if e != nil {
		return time.Time{}
	}
	expiry := f.ModTime().UTC()
	if !c.now().Before(expiry) {
		_ = os.Remove(path)
		return time.Time{}
	}
	return expiry
}

// Status returns the state without touching the offline provider.
func (c *Cache) Status(item Item) (pending bool, expiry time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.path(item)
	return c.pending[path], c.status(path)
}

func (c *Cache) Open(item Item) (*os.File, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.path(item)
	if c.status(path).IsZero() {
		return nil, ErrUnavailable
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrUnavailable
	}
	return f, err
}

// Restore starts a background provider retrieval. Failure leaves no published
// bytes. A subsequent request, including after restart, can retry it.
func (c *Cache) Restore(ctx context.Context, item Item, days int, retrieve func(context.Context) (io.ReadCloser, error)) (alreadyRestored bool, err error) {
	if item.Generation == "" || item.Size < 0 || days < 1 || days > 365 {
		return false, errors.New("invalid archive restore parameters")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.path(item)
	if c.pending[path] {
		return false, ErrInProgress
	}
	expiry := func() time.Time {
		return c.now().UTC().AddDate(0, 0, days).Truncate(24 * time.Hour).Add(24 * time.Hour)
	}
	if !c.status(path).IsZero() {
		t := expiry()
		return true, os.Chtimes(path, t, t)
	}
	if err := os.MkdirAll(c.Dir, 0700); err != nil {
		return false, err
	}
	if c.pending == nil {
		c.pending = map[string]bool{}
	}
	c.pending[path] = true
	go func() {
		defer func() { c.mu.Lock(); delete(c.pending, path); c.mu.Unlock() }()
		ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
		defer cancel()
		src, err := retrieve(ctx)
		if err != nil {
			return
		}
		defer src.Close()
		f, err := os.CreateTemp(c.Dir, ".restore-*")
		if err != nil {
			return
		}
		defer os.Remove(f.Name())
		digest := sha256.New()
		n, err := io.Copy(io.MultiWriter(f, digest), src)
		if err != nil || n != item.Size || (item.SHA256 != "" && item.SHA256 != base64.StdEncoding.EncodeToString(digest.Sum(nil))) || ctx.Err() != nil {
			_ = f.Close()
			return
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return
		}
		if err := f.Close(); err != nil {
			return
		}
		t := expiry()
		if err := os.Chtimes(f.Name(), t, t); err != nil {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if ctx.Err() == nil {
			_ = os.Rename(f.Name(), path)
		}
	}()
	return false, nil
}

// SweepExpired removes expired published copies. Run on the archive worker's
// periodic tick so untouched objects do not retain restored bytes indefinitely.
func (c *Cache) SweepExpired() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, err := os.ReadDir(c.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || len(entry.Name()) != sha256.Size*2 {
			continue
		}
		if _, err := hex.DecodeString(entry.Name()); err != nil {
			continue
		}
		path := filepath.Join(c.Dir, entry.Name())
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !c.now().Before(info.ModTime()) {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
