// ctx.go holds the context-cancellation checks for the entry and the exits of an adapter's Call.

package shedadapters

import (
	"context"
	"fmt"
)

// entryErr returns nil when ctx is not yet cancelled.
// Otherwise it returns a wrapped error naming name (the told producer name) and engine (a short engine label).
// The error states that the run never started because ctx was already cancelled.
// Call it before an adapter's Call starts anything.
func entryErr(ctx context.Context, name, engine string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("shedadapters: %s (%s): context cancelled before run started: %w", name, engine, ctx.Err())
}

// cancelErr returns nil when ctx is not cancelled.
// Otherwise it returns a wrapped error naming name (the told producer name) and engine (a short engine label).
// The error states that ctx was cancelled during the run.
// Call it before every non-success return of an adapter's Call, and let its error replace that path's verdict;
// a genuine success verdict survives cancellation.
func cancelErr(ctx context.Context, name, engine string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("shedadapters: %s (%s): context cancelled during run: %w", name, engine, ctx.Err())
}
