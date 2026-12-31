// launchspec.go keeps the spec a run was started with in its run directory.
// A handle attached to the run relaunches its session from that spec.
// An attach spec may name only the output files.
// A later start that resumes the session reads the skills it was launched with from it.

package shuttleengine

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// launchSpecFileName is the file in a run directory that holds the spec the run was started with.
const launchSpecFileName = "launch-spec.json"

// saveLaunchSpec writes spec to the launch-spec file in runDir.
func saveLaunchSpec(runDir string, spec Spec) error {
	path := filepath.Join(runDir, launchSpecFileName)
	return state.WriteJSON(path, path+".lock", spec)
}

// recordedSkills returns the skills the launch spec in runDir names.
// It returns none when runDir holds no readable launch spec; a failed read is logged.
func recordedSkills(runDir string) []string {
	path := filepath.Join(runDir, launchSpecFileName)
	spec, _, err := state.ReadJSON[Spec](path, path+".lock")
	if err != nil {
		logger.Warn("shuttle: could not read which skills the resumed session loaded; the resume names the skills of this start", "runDir", runDir, "error", err)
		return nil
	}
	return spec.Skills
}

// launchSpec returns the spec a relaunch of the run's session starts from.
// It is the handle's own spec for a run this handle started, and the recorded start's spec for an attached one.
// An attached run whose directory holds no readable launch spec gives the spec it was attached with.
func (run *Run) launchSpec() Spec {
	if !run.attached {
		return run.spec
	}
	path := filepath.Join(run.runDir, launchSpecFileName)
	spec, found, err := state.ReadJSON[Spec](path, path+".lock")
	if err != nil {
		logger.Warn("shuttle: read the spec the attached run was started with failed; relaunching from the attach spec", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "error", err)
	}
	if err != nil || !found {
		return run.spec
	}
	return spec
}
