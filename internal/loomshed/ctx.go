// ctx.go implements the context checks of a producer's run:
// one before the run starts anything, and one for every non-success exit.

package loomshed

import (
	"context"
	"fmt"
)

// entryErr returns nil when ctx is not cancelled, and otherwise an error that includes name.
// The error means the run never started, because ctx was already cancelled.
func entryErr(ctx context.Context, name string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("loomshed: %s: context cancelled before run started: %w", name, ctx.Err())
}

// cancelErr returns nil when ctx is not cancelled, and otherwise an error that includes name.
// The error means ctx was cancelled during the run.
// Consult it before every non-Done return of a producer's Call, and return its error in place of that verdict:
// a Stuck returned under a cancelled context looks like a genuine verdict;
// it would silently consume bounce budget for what was an operator stop.
func cancelErr(ctx context.Context, name string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("loomshed: %s: context cancelled during run: %w", name, ctx.Err())
}
