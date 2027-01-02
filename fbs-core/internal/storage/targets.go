package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Target IDs are persistent; changing the class mapping only affects new writes.
type nasConfig struct {
	Targets map[string]struct {
		Mount  string
		Source string
	}
	Classes map[string]string
}
type targetDisk struct {
	DiskEngine
	targets map[string]*engine
	classes map[string]string
}

var targetID = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,62}$")

const targetPrefix = "@nas/"

func NewConfigured(dataDir, file string) (DiskEngine, error) {
	local, err := New(dataDir)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(local.dataDir)
	if err != nil {
		return nil, err
	}
	if file == "" {
		return &targetDisk{DiskEngine: local}, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var cfg nasConfig
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("unexpected data after NAS configuration")
	}
	r := &targetDisk{local, map[string]*engine{}, cfg.Classes}
	mounts := map[string]bool{}
	for id, v := range cfg.Targets {
		if !targetID.MatchString(id) || v.Source == "" || !filepath.IsAbs(v.Mount) || v.Mount == "/" || filepath.Clean(v.Mount) != v.Mount || mounts[v.Mount] {
			return nil, fmt.Errorf("invalid NAS target %q", id)
		}
		if root == v.Mount || strings.HasPrefix(root+"/", v.Mount+"/") || strings.HasPrefix(v.Mount+"/", strings.TrimSuffix(root, "/")+"/") {
			return nil, fmt.Errorf("NAS mount and local data directory must not overlap")
		}
		for mount := range mounts {
			if strings.HasPrefix(v.Mount+"/", mount+"/") || strings.HasPrefix(mount+"/", v.Mount+"/") {
				return nil, fmt.Errorf("NAS mounts %q and %q must not overlap", v.Mount, mount)
			}
		}
		mounts[v.Mount] = true
	}
	for id, v := range cfg.Targets {
		open, err := mountedData(id, v.Mount, v.Source)
		if err != nil {
			return nil, err
		}
		r.targets[id] = &engine{mounted: open}
	}
	for class, id := range r.classes {
		if (class != "STANDARD" && class != "STANDARD_IA") || r.targets[id] == nil {
			return nil, fmt.Errorf("invalid NAS mapping %q to %q", class, id)
		}
	}
	return r, nil
}

// Underlying unwraps middleware for placement decisions without bypassing it for ordinary reads or deletes.
func Underlying(d DiskEngine) DiskEngine {
	if w, ok := d.(interface{ UnderlyingDisk() DiskEngine }); ok {
		return w.UnderlyingDisk()
	}
	return d
}
func HasDistinctTarget(d DiskEngine, from, to string) bool {
	td, ok := Underlying(d).(*targetDisk)
	if !ok {
		return false
	}
	if from == "" {
		from = "STANDARD"
	}
	if to == "" {
		to = "STANDARD"
	}
	return td.classes[from] != td.classes[to]
}

func WriteForClass(ctx context.Context, d DiskEngine, class, bucket, key string, r io.Reader) (string, int64, error) {
	if d, ok := Underlying(d).(*targetDisk); ok {
		if class == "" {
			class = "STANDARD"
		}
		if id, ok := d.classes[class]; ok {
			p, n, e := d.targets[id].Write(ctx, bucket, key, r)
			if e != nil {
				return "", 0, e
			}
			return targetPrefix + id + "/" + p, n, nil
		}
		return d.DiskEngine.Write(ctx, bucket, key, r)
	}
	return d.Write(ctx, bucket, key, r)
}
func (d *targetDisk) Write(ctx context.Context, b, k string, r io.Reader) (string, int64, error) {
	return WriteForClass(ctx, d, "STANDARD", b, k, r)
}
func targetPath(p string) (string, string, error) {
	tail, tagged := strings.CutPrefix(p, targetPrefix)
	if !tagged {
		return "", p, nil
	}
	id, inner, ok := strings.Cut(tail, "/")
	if !ok || !targetID.MatchString(id) || !filepath.IsLocal(inner) || filepath.Clean(inner) != inner || inner == "." {
		return "", "", fmt.Errorf("invalid NAS backing path")
	}
	return id, inner, nil
}
func (d *targetDisk) resolve(p string) (DiskEngine, string, error) {
	id, p, e := targetPath(p)
	if e != nil {
		return nil, "", e
	}
	if id == "" {
		return d.DiskEngine, p, nil
	}
	disk, ok := d.targets[id]
	if !ok {
		return nil, "", fmt.Errorf("NAS target %q not configured", id)
	}
	return disk, p, nil
}
func (d *targetDisk) Open(c context.Context, p string) (*os.File, error) {
	disk, p, e := d.resolve(p)
	if e != nil {
		return nil, e
	}
	return disk.Open(c, p)
}
func (d *targetDisk) Read(c context.Context, p string) (io.ReadCloser, error) {
	f, e := d.Open(c, p)
	if e != nil {
		return nil, e
	}
	return f, nil
}
func (d *targetDisk) Delete(c context.Context, p string) error {
	disk, p, e := d.resolve(p)
	if e != nil {
		return e
	}
	return disk.Delete(c, p)
}
func (d *targetDisk) Reconcile(c context.Context, known func(string) ([]string, error), opts ReconcileOptions) (ReconcileReport, error) {
	engines := map[string]*engine{"": d.DiskEngine.(*engine)}
	for id, disk := range d.targets {
		engines[id] = disk
	}
	roots := make(map[string]*os.Root, len(engines))
	infos := make(map[string]os.FileInfo, len(engines))
	for id, disk := range engines {
		root, err := disk.openRoot()
		if err != nil {
			return ReconcileReport{}, err
		}
		defer root.Close()
		info, err := root.Stat(".")
		if err != nil {
			return ReconcileReport{}, err
		}
		for other, seen := range infos {
			if os.SameFile(info, seen) {
				return ReconcileReport{}, fmt.Errorf("storage targets %q and %q use the same backing directory", other, id)
			}
		}
		roots[id], infos[id] = root, info
	}
	// Directory identities also catch another target nested below an aliased
	// parent, even when the configured paths have no common prefix.
	if len(roots) > 1 {
		for id, root := range roots {
			if err := fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if err := c.Err(); err != nil {
					return err
				}
				if path == "." || !entry.IsDir() {
					return nil
				}
				info, err := entry.Info()
				if err != nil {
					return err
				}
				for other, seen := range infos {
					if os.SameFile(info, seen) {
						return fmt.Errorf("storage target %q contains backing directory of target %q", id, other)
					}
				}
				return nil
			}); err != nil {
				return ReconcileReport{}, err
			}
		}
	}
	// Reconcile through the verified handles rather than reopening the paths.
	run := func(id string, root *os.Root) (ReconcileReport, error) {
		return reconcileRoot(c, root, func(bucket string) ([]string, error) {
			paths, e := known(bucket)
			if e != nil {
				return nil, e
			}
			out := make([]string, 0, len(paths))
			for _, p := range paths {
				owner, inner, e := targetPath(p)
				if e != nil {
					return nil, e
				}
				if owner == id {
					out = append(out, inner)
				}
			}
			return out, nil
		}, opts)
	}
	total, e := run("", roots[""])
	if e != nil {
		return total, e
	}
	for id, root := range roots {
		if id == "" {
			continue
		}
		rep, e := run(id, root)
		total.Quarantined += rep.Quarantined
		if total.QuarantineDir == "" && rep.QuarantineDir != "" {
			total.QuarantineDir = rep.QuarantineDir
		}
		if e != nil {
			return total, e
		}
	}
	return total, nil
}
