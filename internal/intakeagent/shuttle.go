// shuttle.go holds the shuttle the intake agent runs through, built over a shuttle runner and reed.

package intakeagent

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Shuttle starts and stops the intake agent's strand through a shuttle runner and reads its liveness from reed.
// A started run is not waited on, since the verb that starts it ends at once: the agent's conclusion stops its strand.
type Shuttle struct {
	runner *shuttleengine.Runner
	reed   shuttleengine.ReedOps
}

// NewShuttle returns the shuttle that runs the agent through runner and reads strand liveness from reed.
func NewShuttle(runner *shuttleengine.Runner, reed shuttleengine.ReedOps) *Shuttle {
	return &Shuttle{runner: runner, reed: reed}
}

// EngineName names the engine a launch with choice resolves to, which the prompt is rendered for.
func (s *Shuttle) EngineName(choice shuttleengine.ModelChoice) string {
	return s.runner.EngineName(choice)
}

// Start launches spec in a fresh window and returns its strand once the agent is running.
func (s *Shuttle) Start(spec shuttleengine.Spec) (Strand, error) {
	run, err := s.runner.Start(spec)
	if err != nil {
		return Strand{}, err
	}
	return Strand{GUID: run.StrandGUID(), Name: run.StrandName()}, nil
}

// StopStrand ends the strand guid names.
func (s *Shuttle) StopStrand(guid string) error {
	return s.runner.StopStrand(guid)
}

// UsageLimitWaitWithin reports how long the run of strand guid waited at usage limits inside the window from to.
func (s *Shuttle) UsageLimitWaitWithin(guid string, from, to time.Time) (time.Duration, error) {
	return s.runner.UsageLimitWaitWithin(guid, from, to)
}

// StrandLive reports whether reed holds a live strand of the intake role carrying the full agent name name.
func (s *Shuttle) StrandLive(name string) (bool, error) {
	live, err := shuttleengine.LiveStrandsOf(s.reed, "", Role)
	return slices.Contains(live, name), err
}
