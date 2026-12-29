// await.go implements the capped keep-cache-warm waits: one over files, one over a run's outstanding forks.

package shuttleengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// DefaultAwaitCap is the longest one call of a keep-cache-warm wait blocks by default,
// under the 5-minute prompt-cache lifetime.
// It is also the fallback when the keep-warm cap cannot be resolved.
// Run such a wait with a Bash tool timeout of 3600000 ms, so that a long or raised cap fits,
// and re-run it to keep the cache warm.
const DefaultAwaitCap = 250 * time.Second

// AwaitAny waits until one of the told absolute paths exists or cap elapses, on the real clock,
// looking once a second.
// It returns the first existing path, in the order told, with true; "", false and no error when cap elapses first.
// A path's parent directory need not exist yet.
func AwaitAny(ctx context.Context, paths []string, cap time.Duration) (string, bool, error) {
	return awaitAny(ctx, realClock{}, paths, cap, pollFloor)
}

// AwaitAnyEvery waits until one of the told absolute paths exists or cap elapses, on the real clock,
// looking once per period.
// It returns the first existing path, in the order told, with true; "", false and no error when cap elapses first.
// A path's parent directory need not exist yet.
func AwaitAnyEvery(ctx context.Context, paths []string, cap, period time.Duration) (string, bool, error) {
	return awaitAny(ctx, realClock{}, paths, cap, period)
}

// awaitAny waits until one of the paths exists or cap elapses, on the told clock, looking once per period.
// It returns the first existing path, in the order told, with true; "", false and no error when cap elapses first.
// It never sleeps past the cap.
func awaitAny(ctx context.Context, clock Clock, paths []string, cap, period time.Duration) (string, bool, error) {
	deadline := clock.Now().Add(cap)
	for {
		for _, path := range paths {
			_, err := os.Stat(path)
			if err == nil {
				return path, true, nil
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return "", false, err
			}
		}

		remaining := deadline.Sub(clock.Now())
		if remaining <= 0 {
			return "", false, nil
		}
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		clock.Sleep(min(period, remaining))
	}
}

// AwaitForks waits until the session of the run identified by guid has no fork outstanding or cap elapses.
// A session that spawns forks and then waits in this call takes every fork's result in the one turn after it returns,
// instead of waking once per fork.
// It returns true once no fork is outstanding, and the forks still outstanding with false when cap elapses first.
// Before it returns true for a run that marked its forks' target, it records the target's git state in the run directory.
func (r *Runner) AwaitForks(ctx context.Context, guid string, cap time.Duration) ([]BackgroundTask, bool, error) {
	if r.toldErr != nil {
		return nil, false, r.toldErr
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return nil, false, fmt.Errorf("shuttle: find the run of strand %q: %w", guid, err)
	}
	engine, name, err := r.engineFor(state)
	if err != nil {
		return nil, false, err
	}
	reader, ok := engine.(OutstandingForkReader)
	if !ok {
		return nil, false, fmt.Errorf("shuttle: engine %q does not implement the OutstandingForkReader capability, so a session cannot wait on its forks", name)
	}
	sessionID := readRunSessions(engine, state).current()
	outstanding, ready, err := awaitForks(ctx, r.clock, func() ([]BackgroundTask, error) {
		return reader.OutstandingForks(sessionID, r.paneCwd)
	}, cap)
	if ready {
		// The forks' results matter more than the mark,
		// and the audit reports a missing one.
		if err := markForkEnd(runDir); err != nil {
			logger.Warn("shuttle: could not mark the forks' target after the forks", "runDir", runDir, "error", err)
		}
	}
	return outstanding, ready, err
}

// awaitForks waits until readOutstanding reports no fork outstanding or cap elapses, on the told clock,
// looking once a second.
// It returns true once no fork is outstanding, and the forks still outstanding with false when cap elapses first.
// It never sleeps past the cap.
func awaitForks(ctx context.Context, clock Clock, readOutstanding func() ([]BackgroundTask, error), cap time.Duration) ([]BackgroundTask, bool, error) {
	deadline := clock.Now().Add(cap)
	for {
		outstanding, err := readOutstanding()
		if err != nil {
			return nil, false, err
		}
		if len(outstanding) == 0 {
			return nil, true, nil
		}

		remaining := deadline.Sub(clock.Now())
		if remaining <= 0 {
			return outstanding, false, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		clock.Sleep(min(pollFloor, remaining))
	}
}
