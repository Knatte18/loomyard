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
func SpawnConfirmedFile(scratchDir, producer string) string {
	return filepath.Join(scratchDir, producer+spawnConfirmedFileSuffix)
}

// spawnConfirmed reports whether the spawn-confirmation marker at path names this process's own pid.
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
// Such a refusal is a driver still starting, or a run parked at a dependency wait row until its dependencies land.
// It logs each such wait, and writes a parked run's wait reason to the reason file.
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
// A write failure is only logged, since the spawn itself succeeded.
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
