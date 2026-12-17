// Package archive stages retrieval-only objects into a temporary online cache.
package archive

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var ErrUnavailable = errors.New("archive object must be restored before reading")
var ErrCapacity = errors.New("archive restore capacity exhausted")

const maxRestoreBytes int64 = 20_000_000_000
const maxPendingRestores = 2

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
	pending map[string]int64
	cancel  map[string]context.CancelFunc
	// open tracks published copies that readers hold open. When such a copy
	// is unlinked it moves to retired, because its blocks stay allocated
	// until the last reader closes and must still count against the limit.
	open    map[string]*openCopy
	retired map[*openCopy]struct{}
}

type openCopy struct {
	readers int
	size    int64
}

// cachedReader releases its reader slot on the first Close.
type cachedReader struct {
	*os.File
	cache   *Cache
	path    string
	held    *openCopy
	release sync.Once
}

func (r *cachedReader) Close() error {
	err := r.File.Close()
	r.release.Do(func() { r.cache.releaseReader(r.path, r.held) })
	return err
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
		_ = c.removeLocked(path)
		return time.Time{}
	}
	return expiry
}

// removeLocked unlinks a published copy. Bytes that readers still hold open
// stay charged until the last of them closes.
func (c *Cache) removeLocked(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	c.retireLocked(path)
	return nil
}

// retireLocked records that path no longer names the file its readers hold.
func (c *Cache) retireLocked(path string) {
	held := c.open[path]
	if held == nil {
		return
	}
	delete(c.open, path)
	if c.retired == nil {
		c.retired = map[*openCopy]struct{}{}
	}
	c.retired[held] = struct{}{}
}

func (c *Cache) releaseReader(path string, held *openCopy) {
	c.mu.Lock()
	defer c.mu.Unlock()
	held.readers--
	if held.readers > 0 {
		return
	}
	delete(c.retired, held)
	if c.open[path] == held {
		delete(c.open, path)
	}
}

// Status returns the state without touching the offline provider.
func (c *Cache) Status(item Item) (pending bool, expiry time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.path(item)
	_, pending = c.pending[path]
	return pending, c.status(path)
}

// Open returns a reader for a restored copy. Close it to release the copy's
// share of the restore allowance once the copy has expired or been evicted.
func (c *Cache) Open(item Item) (io.ReadSeekCloser, error) {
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
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	held := c.open[path]
	if held == nil {
		if c.open == nil {
			c.open = map[string]*openCopy{}
		}
		held = &openCopy{size: info.Size()}
		c.open[path] = held
	}
	held.readers++
	return &cachedReader{File: f, cache: c, path: path, held: held}, nil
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
	if _, pending := c.pending[path]; pending {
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
		c.pending = map[string]int64{}
	}
	if len(c.pending) >= maxPendingRestores {
		return false, ErrCapacity
	}
	used, err := c.activeBytes()
	if err != nil {
		return false, err
	}
	if item.Size > maxRestoreBytes-used {
		return false, ErrCapacity
	}
	c.pending[path] = item.Size
	if c.cancel == nil {
		c.cancel = map[string]context.CancelFunc{}
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	c.cancel[path] = cancel
	go func() {
		defer func() { c.mu.Lock(); delete(c.pending, path); delete(c.cancel, path); c.mu.Unlock() }()
		failed := func(err error) { slog.Error("archive restore failed", "generation", item.Generation, "error", err) }
		defer cancel()
		src, err := retrieve(ctx)
		if err != nil {
			failed(err)
			return
		}
		defer src.Close()
		f, err := os.CreateTemp(c.Dir, ".restore-*")
		if err != nil {
			failed(err)
			return
		}
		defer os.Remove(f.Name())
		digest := sha256.New()
		n, err := io.Copy(io.MultiWriter(f, digest), io.LimitReader(src, item.Size+1))
		if err != nil || n != item.Size || (item.SHA256 != "" && item.SHA256 != base64.StdEncoding.EncodeToString(digest.Sum(nil))) || ctx.Err() != nil {
			_ = f.Close()
			if err != nil {
				failed(err)
			} else if ctx.Err() != nil {
				failed(ctx.Err())
			} else {
				failed(errors.New("restored bytes failed size or checksum verification"))
			}
			return
		}
		if err := f.Sync(); err != nil {
			failed(err)
			_ = f.Close()
			return
		}
		if err := f.Close(); err != nil {
			failed(err)
			return
		}
		t := expiry()
		if err := os.Chtimes(f.Name(), t, t); err != nil {
			failed(err)
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if ctx.Err() == nil {
			if err := os.Rename(f.Name(), path); err != nil {
				failed(err)
			} else {
				c.retireLocked(path)
			}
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
			if err := c.removeLocked(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Cache) activeBytes() (int64, error) {
	var used int64
	for _, n := range c.pending {
		used += n
	}
	items, err := os.ReadDir(c.Dir)
	if err != nil {
		return 0, err
	}
	for _, item := range items {
		name := item.Name()
		if item.IsDir() || len(name) != 64 {
			continue
		}
		if _, err := hex.DecodeString(name); err != nil {
			continue
		}
		if _, pending := c.pending[filepath.Join(c.Dir, name)]; pending {
			continue
		}
		info, err := item.Info()
		if err != nil {
			return 0, err
		}
		if !c.now().Before(info.ModTime()) {
			if err := c.removeLocked(filepath.Join(c.Dir, name)); err == nil {
				continue
			}
		}
		// A file whose unlink failed still occupies the volume.
		used += info.Size()
	}
	// Count retired copies last so ones the scan above just unlinked while
	// readers hold them open are included.
	for held := range c.retired {
		used += held.size
	}
	return used, nil
}

// Evict removes the restored copy for a displaced immutable archive location
// and prevents an already-running restore from publishing it again.
func (c *Cache) Evict(location string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.path(Item{Generation: location})
	if cancel := c.cancel[path]; cancel != nil {
		cancel()
	}
	return c.removeLocked(path)
}
