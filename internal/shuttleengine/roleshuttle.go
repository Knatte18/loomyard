// roleshuttle.go holds the shuttle of an agent that is started and stopped apart, with no caller waiting on its run.

package shuttleengine

import (
	"slices"
	"time"
)

// RoleShuttle starts and stops the strands of one agent role and reports whether one is live.
// A started run is not waited on, so its strand is stopped separately.
type RoleShuttle struct {
	runner *Runner
	reed   ReedOps
	role   string
}

// NewRoleShuttle returns the shuttle that runs role's agents through runner and reads strand liveness from reed.
func NewRoleShuttle(runner *Runner, reed ReedOps, role string) *RoleShuttle {
	return &RoleShuttle{runner: runner, reed: reed, role: role}
}

// EngineName names the engine a launch with choice resolves to.
func (s *RoleShuttle) EngineName(choice ModelChoice) (string, error) {
	return s.runner.EngineName(choice), nil
}

// StartNamed launches spec in a fresh window and returns its strand's GUID and full agent name once the agent runs.
func (s *RoleShuttle) StartNamed(spec Spec) (guid, name string, err error) {
	run, err := s.runner.Start(spec)
	if err != nil {
		return "", "", err
	}
	return run.StrandGUID(), run.StrandName(), nil
}

// StopStrand ends the strand guid names.
func (s *RoleShuttle) StopStrand(guid string) error {
	return s.runner.StopStrand(guid)
}

// UsageLimitWaitWithin reports how long the run of strand guid waited at usage limits inside the window from to.
func (s *RoleShuttle) UsageLimitWaitWithin(guid string, from, to time.Time) (time.Duration, error) {
	return s.runner.UsageLimitWaitWithin(guid, from, to)
}

// StrandLive reports whether a live strand of the role carries the full agent name name.
// slug is the beam whose worktree the strand runs in, empty for the prime.
func (s *RoleShuttle) StrandLive(slug, name string) (bool, error) {
	live, err := LiveStrandsOf(s.reed, slug, s.role)
	return slices.Contains(live, name), err
}
