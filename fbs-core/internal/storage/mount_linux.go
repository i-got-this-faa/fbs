//go:build linux

package storage

import (
	"fmt"
	"os"
	"strings"
)

// Check the actual opened directory, not a pathname that could be unmounted
// between validation and I/O. Relative operations stay on the pinned root.
func mountedData(id, path, source string) (func() (*os.Root, error), error) {
	var initial string
	open := func() (*os.Root, error) {
		root, e := os.OpenRoot(path)
		if e != nil {
			return nil, fmt.Errorf("NAS %q unavailable: %v", id, e)
		}
		defer root.Close()
		f, e := root.Open(".")
		if e != nil {
			return nil, e
		}
		defer f.Close()
		info, e := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", f.Fd()))
		if e != nil {
			return nil, e
		}
		mountID := ""
		for line := range strings.SplitSeq(string(info), "\n") {
			if v, ok := strings.CutPrefix(line, "mnt_id:"); ok {
				mountID = strings.TrimSpace(v)
				break
			}
		}
		mounts, e := os.ReadFile("/proc/self/mountinfo")
		if e != nil {
			return nil, e
		}
		if mountID == "" || (initial != "" && mountID != initial) || !matchesMount(string(mounts), mountID, path, source) {
			return nil, fmt.Errorf("NAS %q: expected mount %s from %s unavailable or replaced", id, path, source)
		}
		dir := ".fbs-" + id
		stat, e := root.Lstat(dir)
		if e != nil || !stat.IsDir() {
			return nil, fmt.Errorf("NAS %q: missing provisioned data directory %s", id, dir)
		}
		sub, e := root.OpenRoot(dir)
		if e != nil {
			return nil, e
		}
		if initial == "" {
			initial = mountID
		}
		return sub, nil
	}
	sub, e := open()
	if e != nil {
		return nil, e
	}
	defer sub.Close()
	if e = sub.MkdirAll(tempDirectory, 0755); e != nil {
		return nil, e
	}
	return open, nil
}
func matchesMount(data, id, path, source string) bool {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")
	for line := range strings.SplitSeq(data, "\n") {
		a, b, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		l, r := strings.Fields(a), strings.Fields(b)
		if len(l) >= 6 && len(r) >= 3 && l[0] == id && unescape.Replace(l[4]) == path && unescape.Replace(r[1]) == source {
			return true
		}
	}
	return false
}
