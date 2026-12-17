//go:build !linux

package storage

import (
	"fmt"
	"os"
)

func mountedData(id, path, source string) (func() (*os.Root, error), error) {
	return nil, fmt.Errorf("NAS target %q: host mount verification requires Linux", id)
}
