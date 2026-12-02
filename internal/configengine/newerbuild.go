// newerbuild.go names the config writer file of a hub, the build that last committed its hub-wide config on this machine.
// A config refusal on a hub a newer build wrote is told apart from a config at fault through it.

package configengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/buildvcs"
)

// buildStampName is the build stamp's file name in the scratch dir of the hub-wide config.
const buildStampName = "build-stamp.json"

// BuildStampPath returns the build stamp file of the hub whose board dir is boardDir.
// The hub-wide reconcile writes it, naming the lym build that last reconciled the hub's config on this machine.
// It tells the walk whether the hub is current, and classes no refusal.
func BuildStampPath(boardDir string) string {
	return filepath.Join(ScratchDir(boardDir), buildStampName)
}

// configWriterName is the config writer file's name in the scratch dir of the hub-wide config.
const configWriterName = "config-writer.json"

// ConfigWriterPath returns the config writer file of the hub whose board dir is boardDir.
// The hub-wide reconcile writes the running build's identity there once its hub-wide commit lands.
// The file names the build that last committed the hub's config on this machine.
// It does so whether or not the walk that followed the commit finished.
func ConfigWriterPath(boardDir string) string {
	return filepath.Join(ScratchDir(boardDir), configWriterName)
}

// NewerBuildError is a config refusal on a hub whose config a lym build newer than the running one reconciled.
// The newer build may have written a value only it reads, so the config needs no fix:
// the step that refused it runs again on the current lym binary.
type NewerBuildError struct {
	// ReconciledBy is the label of the build that last reconciled the hub's config.
	ReconciledBy string
	// Running is the label of the running build.
	Running string
	// Err is the refusal.
	Err error
}

// Error names the refusal, both builds and the way forward.
func (e *NewerBuildError) Error() string {
	return fmt.Sprintf("%v; this refusal is a build skew: lym build %s, newer than the running build %s, last reconciled the hub's config and may have written a value only it reads, so the config needs no fix; way forward: run the step again on the current lym binary, updating that binary first when it is older than build %s",
		e.Err, e.ReconciledBy, e.Running, e.ReconciledBy)
}

// Unwrap returns the refusal.
func (e *NewerBuildError) Unwrap() error { return e.Err }

// RefusalOfNewerBuild returns the config refusal err as a *NewerBuildError when a newer build reconciled the hub.
// The hub is the one whose board dir dirs names, and the build is the one its config writer file names.
// That build is newer when its revision differs from running's and its commit time is after running's.
// It returns err unchanged when dirs name no board or running has no commit time.
// It also returns err unchanged when the config writer file is absent or does not parse.
func RefusalOfNewerBuild(dirs Dirs, running buildvcs.Identity, err error) error {
	if dirs.Board == "" {
		return err
	}
	writer, newer := newerConfigWriter(dirs.Board, running)
	if !newer {
		return err
	}
	return &NewerBuildError{ReconciledBy: writer.Label(), Running: running.Label(), Err: err}
}

// ConfigWriterIsNewer reports whether the config writer file of the hub at boardDir names a build newer than running.
// A caller about to replace the file keeps it when this holds, so a build older than the file's never erases it.
func ConfigWriterIsNewer(boardDir string, running buildvcs.Identity) bool {
	_, newer := newerConfigWriter(boardDir, running)
	return newer
}

// newerConfigWriter returns the build the config writer file of boardDir names, and whether it is newer than running.
// That build is newer when its revision differs from running's and its commit time is after running's.
// It reports false when running has no commit time or the file is absent or does not parse.
func newerConfigWriter(boardDir string, running buildvcs.Identity) (buildvcs.Identity, bool) {
	if running.Time.IsZero() {
		return buildvcs.Identity{}, false
	}
	data, err := os.ReadFile(ConfigWriterPath(boardDir))
	if err != nil {
		return buildvcs.Identity{}, false
	}
	var writer buildvcs.Identity
	if json.Unmarshal(data, &writer) != nil {
		return buildvcs.Identity{}, false
	}
	if writer.Revision == "" || writer.Revision == running.Revision || !writer.Time.After(running.Time) {
		return buildvcs.Identity{}, false
	}
	return writer, true
}
