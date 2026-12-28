// pauseseams.go builds the functions through which a driver and its agents read the hub's pause record for one run.

package sheddriver

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// PauseSeams are the reads of the hub's pause record for one run.
type PauseSeams struct {
	// Coverage returns what the record says about the run at now.
	Coverage func(now time.Time) (pauserecord.Coverage, error)
	// Hold waits until no pause covers the run.
	Hold func(ctx context.Context) error
	// Within returns how long the record covered the run inside the window from to.
	Within func(from, to time.Time) (time.Duration, error)
}

// NewPauseSeams returns the pause reads of the run whose record and slug geometry gives.
// Every read asks geometry again.
func NewPauseSeams(geometry func() (pauserecord.Geometry, error)) PauseSeams {
	coverage := func(now time.Time) (pauserecord.Coverage, error) {
		told, err := geometry()
		if err != nil {
			return pauserecord.Coverage{}, err
		}
		return pauserecord.ReadCoverage(told.RecordPath, told.Slug, now)
	}
	return PauseSeams{
		Coverage: coverage,
		Hold: func(ctx context.Context) error {
			told, err := geometry()
			if err != nil {
				return err
			}
			return pauserecord.WaitUncovered(ctx, told.RecordPath, told.Slug, pauserecord.Waiter{})
		},
		Within: func(from, to time.Time) (time.Duration, error) {
			covered, err := coverage(to)
			if err != nil {
				return 0, err
			}
			return pauserecord.Excluded(covered.Intervals, from, to), nil
		},
	}
}
