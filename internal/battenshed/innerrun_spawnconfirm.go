// innerrun_spawnconfirm.go holds InnerRun's spawn-confirmation marker:
// the per-process record that this batten's own spawn of the inner shed run returned success.
// It also reads the spawn refusals the row waits on with no confirmation recorded.

package battenshed

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// spawnConfirmedFileSuffix is the fixed suffix of the marker a producer writes once its spawn has returned success.
// The marker holds the pid of the process that wrote it, so it confirms the spawn for that process only.
const spawnConfirmedFileSuffix = "-spawned"

// SpawnConfirmedFile returns the path of the marker a producer writes once its spawn has returned success.
// It is exported so the file's reader and writer share one declarer of its name.
func SpawnConfirmedFile(scratchDir, producer string) string {
	return filepath.Join(scratchDir, producer+spawnConfirmedFileSuffix)
}

// spawnConfirmed reports whether the spawn-confirmation marker at path names this process's own pid.
// A marker from an earlier process, one that does not hold a pid, and any read failure all report false.
// The cost of a wrong false is one idempotent re-spawn or adoption check;
// the cost of a wrong true is a driverless child watched as running for the whole bounce budget.
func spawnConfirmed(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	return err == nil && pid == os.Getpid()
}

// spawnWaits reports whether spawnErr is a refusal the row yields on, recording no spawn, rather than a failed spawn.
// A driver still starting is adopted by a later pass once it holds its driver lock.
// A run parked at a dependency wait row is resumed by the dobby that drives it once the dependencies land;
// its wait reason goes to the reason file on each refused spawn.
// Once the respawn cap is spent, the row spawns no more and reports the generic running wait.
// It logs the wait.
func (p *innerRunProducer) spawnWaits(spawnErr error) bool {
	switch {
	case errors.Is(spawnErr, ErrChildDriverStarting):
		logger.Info("battenshed: the inner shed run's driver is still starting; a later pass adopts it once it holds its driver lock", "producer", p.name, "slug", p.slug, "error", spawnErr)
		return true
	case errors.Is(spawnErr, ErrChildParked):
		reportWait(p.name, "the child's run is parked at a dependency wait row until its dependencies land; its dobby resumes it then", p.scratchDir, "slug", p.slug)
		return true
	}
	return false
}

// recordSpawnConfirmed writes the spawn-confirmation marker at path, holding this process's pid.
// A write failure is logged rather than escalated, since the spawn itself succeeded.
// A missing marker costs only one idempotent re-spawn or adoption check on the next Call.
func recordSpawnConfirmed(producer, slug, scratchDir, path string) {
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		logger.Warn("battenshed: create scratch directory for spawn confirmation failed", "producer", producer, "slug", slug, "scratchDir", scratchDir, "error", err)
		return
	}
	if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		logger.Warn("battenshed: write spawn confirmation failed", "producer", producer, "slug", slug, "path", path, "error", err)
	}
}
