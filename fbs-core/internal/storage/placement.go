package storage

import "fmt"

// targetRouter is optional. Existing engines use the local target (empty ID).
type targetRouter interface {
	TargetForClass(class string) string
	ForTarget(target string) (DiskEngine, error)
}

// TargetForClass resolves new writes; never use it to look up an existing upload.
func TargetForClass(engine DiskEngine, class string) string {
	if router, ok := Underlying(engine).(targetRouter); ok {
		return router.TargetForClass(class)
	}
	return ""
}

// ForTarget binds an already resolved placement. An unavailable target must
// fail rather than fall back to a different filesystem.
func ForTarget(engine DiskEngine, target string) (DiskEngine, error) {
	if router, ok := Underlying(engine).(targetRouter); ok {
		return router.ForTarget(target)
	}
	if target != "" {
		return nil, fmt.Errorf("storage target %q is not configured", target)
	}
	return engine, nil
}
