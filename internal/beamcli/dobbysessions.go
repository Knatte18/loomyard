// dobbysessions.go closes the reed session of a parked run and gives a paused run its session back.

package beamcli

import (
	"context"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedcli"
)

// closeParkedRun returns the function that takes down the reed session of a parked run's pair in the hub of prime.
func closeParkedRun(prime *lymcwd.Location) func(ctx context.Context, slug string) error {
	return func(ctx context.Context, slug string) error {
		pair, err := pairLocation(prime, slug)
		if err != nil {
			return err
		}
		_, err = reedcli.DownWorktree(ctx, pair)
		return err
	}
}

// restorePausedRun returns the function that gives a paused run in the hub of prime its session and windows back.
// The session gets a window showing the pause, and the run's terminal window opens as a resume opens it.
// A session with a live agent or an open paused window is left as it is.
// A terminal window that fails to open is logged and fails nothing, since the session stands.
func restorePausedRun(prime *lymcwd.Location) func(ctx context.Context, slug string) (bool, error) {
	return func(ctx context.Context, slug string) (bool, error) {
		pair, err := pairLocation(prime, slug)
		if err != nil {
			return false, err
		}
		restored, err := reedcli.RestorePausedWorktree(pair)
		if err != nil || !restored {
			return false, err
		}
		if err := battencli.ReopenRunWindow(ctx, prime, slug); err != nil {
			logger.Warn("beamcli: a paused run's session is back, but its terminal window did not open", "slug", slug, "error", err)
		}
		return true, nil
	}
}
