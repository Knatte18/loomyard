// boltsquash.go implements the prime dobby's daily squash of the board branch's history.
// It names the outcomes of an attempt and says which of them end the day.

package dobbyengine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
)

// The outcomes of one squash attempt.
const (
	// BoltSquashSquashed is an attempt that rewrote the branch and pushed it.
	BoltSquashSquashed = "squashed"
	// BoltSquashNothing is an attempt that found no day to fold.
	BoltSquashNothing = "nothing to fold"
	// BoltSquashLeaseRefused is an attempt whose push the remote refused because the branch tip had moved.
	BoltSquashLeaseRefused = "lease refused"
	// BoltSquashRefused is an attempt whose push the remote refused for any reason other than a moved tip.
	BoltSquashRefused = "refused"
	// BoltSquashFailed is an attempt that stopped before its push, such as on a branch that differs from origin,
	// and the reading of a report that names no outcome.
	BoltSquashFailed = "failed"
)

// BoltSquashDeps are the seams of the daily squash of the board branch.
type BoltSquashDeps struct {
	// Enabled reads the hub's squash switch.
	Enabled func() (bool, error)
	// Squash squashes the board branch at now and returns what it did.
	// A nil Squash runs no job.
	Squash func(ctx context.Context, now time.Time) (BoltSquashReport, error)
}

// BoltSquashReport is what one run of the squash returns.
type BoltSquashReport struct {
	// Outcome is one of the BoltSquash outcome constants; an empty one reads as BoltSquashFailed.
	Outcome string
	// Folds are the groups folded, each with the commits it held.
	Folds []BoltSquashFold
	// OldTip and NewTip are the branch tips before and after the rewrite, empty when none applies.
	OldTip, NewTip string
}

// BoltSquashFold is one group of commits the squash folded into one.
type BoltSquashFold struct {
	// Value names the group, such as the day it covers.
	Value string
	// Commits is how many commits the group held.
	Commits int
}

// squashBoard runs the daily squash of the board branch as due at now; a dobby given no squash runs none.
// A pushed squash or nothing to fold ends the attempt's UTC day, and any other outcome leaves it open to a retry.
func (d *daemon) squashBoard(ctx context.Context, now time.Time) error {
	deps := d.deps.BoltSquash
	if deps.Squash == nil {
		return nil
	}
	return d.runDailyJob(ctx, now, dailyJob{
		name:      "board squash",
		eventKind: hubevents.KindBoltSquash,
		flight:    &d.boltSquash,
		state:     func(s *State) *DailyJobState { return &s.BoltSquash },
		enabled:   deps.Enabled,
		attempt: func(ctx context.Context, now time.Time) dailyJobResult {
			report, err := deps.Squash(ctx, now)
			outcome := report.Outcome
			if outcome == "" {
				outcome = BoltSquashFailed
			}
			return dailyJobResult{
				outcome: outcome,
				endsDay: outcome == BoltSquashSquashed || outcome == BoltSquashNothing,
				detail:  boltSquashDetail(report),
				err:     err,
			}
		},
	})
}

// boltSquashDetail renders the folds and the tips of report for the event line, each opened by a semicolon.
func boltSquashDetail(report BoltSquashReport) string {
	detail := ""
	if len(report.Folds) > 0 {
		folds := make([]string, len(report.Folds))
		for i, fold := range report.Folds {
			folds[i] = fmt.Sprintf("%s (%d commits)", fold.Value, fold.Commits)
		}
		detail += "; folded " + strings.Join(folds, ", ")
	}
	if report.OldTip != "" {
		detail += "; old tip " + report.OldTip
	}
	if report.NewTip != "" {
		detail += "; new tip " + report.NewTip
	}
	return detail
}
