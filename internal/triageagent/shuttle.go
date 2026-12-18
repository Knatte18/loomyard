// shuttle.go holds the shuttle the triage agent runs through, built over a shuttle runner and reed.

package triageagent

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// RunnerShuttle starts and stops the triage agent's strand through a shuttle runner and reads its liveness from reed.
// A started run is not waited on, since the verb that starts it ends at once: the agent's concluder stops its strand.
type RunnerShuttle struct {
	runner *shuttleengine.Runner
	reed   shuttleengine.ReedOps
}

// NewShuttle returns the shuttle that runs the agent through runner and reads strand liveness from reed.
func NewShuttle(runner *shuttleengine.Runner, reed shuttleengine.ReedOps) *RunnerShuttle {
	return &RunnerShuttle{runner: runner, reed: reed}
}

// EngineName names the engine a launch with choice resolves to, which the prompt is rendered for.
func (s *RunnerShuttle) EngineName(choice shuttleengine.ModelChoice) (string, error) {
	return s.runner.EngineName(choice), nil
}

// StartNamed launches spec in a fresh window and returns its strand's GUID and full agent name once the agent runs.
func (s *RunnerShuttle) StartNamed(spec shuttleengine.Spec) (guid, name string, err error) {
	run, err := s.runner.Start(spec)
	if err != nil {
		return "", "", err
	}
	return run.StrandGUID(), run.StrandName(), nil
}

// StopStrand ends the strand guid names.
func (s *RunnerShuttle) StopStrand(guid string) error {
	return s.runner.StopStrand(guid)
}

// StrandLive reports whether reed holds a live strand of the triage role carrying the full agent name name.
// slug is the beam whose worktree the strand runs in, empty for the prime.
func (s *RunnerShuttle) StrandLive(slug, name string) (bool, error) {
	live, err := shuttleengine.LiveStrandsOf(s.reed, slug, Role)
	return slices.Contains(live, name), err
}
