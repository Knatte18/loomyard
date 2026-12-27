// deps.go declares Deps, the seams every pawl producer is told,
// the fail-loud check that each one a producer uses is set, and the context checks the producers share.

package pawlengine

import (
	"context"
	"fmt"
	"time"
)

// Step is one named, idempotent step of Beam-Up.
type Step struct {
	// Name names the step in a failure.
	Name string
	// Run does the step.
	Run func() error
}

// Deps carries every told value and seam of the pawl producers.
// Watch alone may be nil.
type Deps struct {
	// Slug is the beam's slug, which names its landing and start in a notice.
	Slug string
	// Paths holds the run's land request, dobby-stop marker, await marker, hand-off marker and drain marker.
	Paths Paths
	// RunID is the pawl run's seed id, which a land request names.
	RunID string
	// SetStatus writes the beam project entry's run status naming producer as the row the run is at.
	SetStatus func(producer string) error
	// EntryProducer reads the producer the entry's run status names.
	EntryProducer func() (string, error)
	// OwnedElsewhere reports whether another machine owns the beam.
	OwnedElsewhere func() (bool, error)
	// MarkBeam marks the pair a beam;
	// it is a no-op on a marked pair.
	// Before the first mark it drops the account keys and beam.autonomy the pair's beam.yaml forked with from its parent's.
	// It also sets beam.pull_request to off there.
	// A self-driven beam that works under an approved goal gets auto and away of the approved level as well.
	MarkBeam func() error
	// SpawnPush starts the beam's push.
	SpawnPush func() error
	// RegenerateWorkspace regenerates the hub's workspace file.
	RegenerateWorkspace func() error
	// Steps are the beam steps Beam-Up runs, in order, with no config reconcile.
	Steps []Step
	// StopDobby stops the beam's dobby so it starts no new member.
	StopDobby func() error
	// StartDobby starts the dobby that lands the beam again, with its orch.
	StartDobby func() error
	// DobbyLive reports whether the dobby that lands the beam runs.
	DobbyLive func() (bool, error)
	// StartCommand returns the command that starts the dobby DobbyLive reads.
	// A notice names it when that dobby is down or did not restart.
	StartCommand func() string
	// Recheck returns the blockers the landing re-check finds, empty when it passes.
	Recheck func() ([]string, error)
	// HandOff returns the line that hands the beam's Sketch and proposal to its orch,
	// with found false when the beam has none.
	HandOff func() (line string, found bool, err error)
	// ReadyStands reports whether the tracked ready record names this beam.
	ReadyStands func() (bool, error)
	// StampWake records that Beam-Await completed a wake at the given time.
	StampWake func(at time.Time) error
	// Notify posts one line to the beam's own orch and reports whether the post reached an orch.
	Notify func(line string) (posted bool, err error)
	// Down takes the beam's dobby and orch down.
	Down func() error
	// HoldsCommits reports whether the beam holds commits beyond its parent.
	HoldsCommits func() (bool, error)
	// WorkRemains reports whether any member task of the beam is open, drafts included, or any child pair of the beam exists.
	// It also reports true while work goes on towards an approved goal of the beam.
	WorkRemains func() (bool, error)
	// Watch delivers a value whenever the land request's directory changes;
	// nil leaves the timer alone.
	Watch <-chan struct{}
	// Now reads the clock.
	Now func() time.Time
	// Sleep waits d, returning the context's error when ctx ends first.
	Sleep func(ctx context.Context, d time.Duration) error
}

// seam names one field of Deps a producer uses and whether it is set.
type seam struct {
	field string
	set   bool
}

// requireSeams returns an error naming the first of seams that is unset, on behalf of producer.
func requireSeams(producer string, seams ...seam) error {
	for _, s := range seams {
		if !s.set {
			return fmt.Errorf("pawlengine: %s: Deps.%s is unset", producer, s.field)
		}
	}
	return nil
}

// pathsSeams returns the seams for the Paths fields every producer that reads or writes the run's files needs.
func (d Deps) pathsSeams() []seam {
	return []seam{
		{"Paths.LandRequest", d.Paths.LandRequest != ""},
		{"Paths.DobbyStopMarker", d.Paths.DobbyStopMarker != ""},
		{"Paths.AwaitMarker", d.Paths.AwaitMarker != ""},
		{"Paths.HandOffMarker", d.Paths.HandOffMarker != ""},
	}
}

// entryErr returns nil when ctx is not yet cancelled, and otherwise an error naming the producer that never started.
func entryErr(ctx context.Context, name string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("pawlengine: %s: context cancelled before run started: %w", name, ctx.Err())
}

// cancelErr returns nil when ctx is not cancelled, and otherwise an error naming the producer a cancellation ended.
// Check it before any non-Done exit, so a cancellation is never read as a verdict.
func cancelErr(ctx context.Context, name string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("pawlengine: %s: context cancelled during run: %w", name, ctx.Err())
}
