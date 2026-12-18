// dobbyscope.go moves the running dobby into the memory-capped scope of its own that its pid names.

package beamcli

import (
	"os"
	"path"
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// dobbyConfine returns the seam that moves the dobby into its scope, nil in a test binary.
// A test runs its dobby in its own process, and moving that process would take it out of the cap its test run holds.
func dobbyConfine() func(limit int64) (string, error) {
	if testing.Testing() {
		return nil
	}
	return confineDobby
}

// confineDobby moves this process into the scope dobbyengine.ScopeUnit names for its pid.
// The scope caps its memory at limit bytes with no swap, and a limit of 0 sets no cap.
// It returns the cgroup the process runs in afterwards.
// A process already in that scope, as after a re-exec, stays there and nothing is spawned.
// A move that fails returns its error beside the cgroup the process stayed in, "" when that does not read.
func confineDobby(limit int64) (string, error) {
	pid := os.Getpid()
	unit := dobbyengine.ScopeUnit(pid)
	current, readErr := proc.ProcessCgroup(pid)
	if readErr == nil && path.Base(current) == unit {
		return current, nil
	}
	logger.Info("beamcli: moving the dobby into a scope of its own through busctl", "pid", pid, "scope", unit, "bytes", limit)
	cgroup, err := proc.CapProcessMemory(pid, unit, limit)
	if err != nil {
		return current, err
	}
	return cgroup, nil
}
