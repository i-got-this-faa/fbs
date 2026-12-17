// Package lifecycle moves immutable object generations between storage targets.
package lifecycle

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"io"
)

// Source identifies a single generation. A metadata implementation must compare
// both Generation and Location when publishing the destination.
type Source struct {
	Bucket, Key, Generation, Location string
	Size                              int64
}

type Copier interface {
	Open(context.Context, string) (io.ReadCloser, error)
	// Stage writes to a new, unique location; success means the full copy is durable.
	// A failed or abandoned stage is reclaimed through reconciliation.
	Stage(context.Context, string, io.Reader) (string, error)
}

type Publisher interface {
	// Swap atomically switches only the unchanged generation and queues its old
	// location for reclamation in the same transaction. False means another write won.
	Swap(context.Context, Source, string, string) (bool, error)
}

// Move does not delete either location. On an ambiguous database error the
// target may already be live. Only reference-aware reconciliation may remove it.
func Move(ctx context.Context, source Source, class string, disk Copier, meta Publisher) (bool, error) {
	in, err := disk.Open(ctx, source.Location)
	if err != nil {
		return false, err
	}
	defer in.Close()
	digest := sha256.New()
	loc, err := disk.Stage(ctx, class, io.TeeReader(in, digest))
	if err != nil {
		return false, err
	}
	if loc == "" || loc == source.Location {
		return false, fmt.Errorf("transition did not stage a distinct destination")
	}
	out, err := disk.Open(ctx, loc)
	if err != nil {
		return false, err
	}
	verify := sha256.New()
	n, err := io.Copy(verify, out)
	closeErr := out.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	if n != source.Size || subtle.ConstantTimeCompare(verify.Sum(nil), digest.Sum(nil)) != 1 {
		return false, fmt.Errorf("staged object failed verification")
	}
	return meta.Swap(ctx, source, class, loc)
}
