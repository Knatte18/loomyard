// ctx.go turns a cancelled context into Resolve's errors,
// for a context cancelled before Resolve starts and for one cancelled during its run.

package mergeresolve

import (
	"context"
	"fmt"
)

// entryErr returns nil when ctx is not cancelled.
// Otherwise it returns an error stating that Resolve never started because ctx was already cancelled.
func entryErr(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("mergeresolve: context cancelled before Resolve started: %w", ctx.Err())
}

// cancelErr returns nil when ctx is not cancelled.
// Otherwise it returns an error stating that ctx was cancelled during Resolve's run.
// Return this error in place of any non-success verdict:
// a stuck verdict returned under a cancelled context is indistinguishable from a genuine one to Resolve's caller.
func cancelErr(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("mergeresolve: context cancelled during Resolve: %w", ctx.Err())
}
