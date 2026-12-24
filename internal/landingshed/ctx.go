// ctx.go implements the context checks and the transient-failure check the producers in this package share.
// Producers must return exactly Done, Stuck or Awaiting, and surface cancellation as a non-nil error, never as Stuck.

package landingshed

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/shedtransient"
)

// entryErr returns nil when ctx is not cancelled, and otherwise a wrapped error naming the producer given as name.
// The error states that the run never started because ctx was already cancelled.
func entryErr(ctx context.Context, name string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("landingshed: %s: context cancelled before run started: %w", name, ctx.Err())
}

// cancelErr returns nil when ctx is not cancelled, and otherwise a wrapped error naming the producer given as name.
// The error states that ctx was cancelled during the run.
// Check it before every non-Done return of a producer's Call, and return its error in place of the verdict:
// a Stuck returned under a cancelled context is indistinguishable from a genuine verdict to the caller that reads it,
// and acting on such a verdict would silently consume bounce budget for an operator stop.
func cancelErr(ctx context.Context, name string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("landingshed: %s: context cancelled during run: %w", name, ctx.Err())
}

// transientFailure returns the hard error a failed remote call ends the call with, or nil when there is none.
// When ctx is cancelled, it returns the cancellation error and does not look at err.
// Otherwise, when err is transient, it wraps err as `landingshed: <name>: <action>: %w`.
// It returns nil for every other failure, to be kept as a Stuck verdict for a human.
func transientFailure(ctx context.Context, name, action string, err error) error {
	if cerr := cancelErr(ctx, name); cerr != nil {
		return cerr
	}
	if shedtransient.Class(err) == "" {
		return nil
	}
	return fmt.Errorf("landingshed: %s: %s: %w", name, action, err)
}
