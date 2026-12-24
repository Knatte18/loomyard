// paths.go declares the prime-anchored lifecycle path constructors.
// `StatusFile` is durable, fabric-synced state under `_lym`, while every other path is ephemeral under the mirrored `.lym`.
// Derive no path under the "shed" segment here, since `shedrun` is their sole builder.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// BattenDir returns the path to a run's ephemeral scratch directory, under which its run lock and status lock live.
func BattenDir(l *lymcwd.Location, runID string) string {
	return shedrun.ScratchDir(l, runID)
}

// StatusFile returns the path to a run's durable, fabric-synced status.json.
func StatusFile(l *lymcwd.Location, runID string) string {
	return shedrun.StatusFile(l, runID)
}

// RunLock returns the path to a run's ephemeral run lock.
// It must never equal the status lock's path: that configuration is rejected outright,
// and a shared file would hang on the first persist rather than fail.
func RunLock(l *lymcwd.Location, runID string) string {
	return shedrun.RunLock(l, runID)
}

// StatusLock returns the path to the advisory lock guarding concurrent access to a run's status file.
func StatusLock(l *lymcwd.Location, runID string) string {
	return shedrun.StatusLock(l, runID)
}

// PrimeRunLock returns the path to the hub-scoped advisory lock that serialises every slug's create and teardown.
func PrimeRunLock(l *lymcwd.Location) string {
	return shedrun.PrimeRunLock(l)
}

// LandLock returns the path to the hub's advisory lock that a landing or an action's script run holds throughout.
func LandLock(l *lymcwd.Location) string {
	return shedrun.LandLock(l)
}
