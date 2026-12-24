// dobbysleep.go holds the sleep of a dobby between its ticks.

package beamcli

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// releaseAfterSleeping is how long a sleep of a dobby runs before it drops what the process's git reads loaded.
// A sleep ended sooner keeps the pack indexes, so a dobby woken often does not decode them again on each tick.
const releaseAfterSleeping = 5 * time.Second

// sleepReleasing waits d, or returns early when ctx ends.
// A wait longer than the release delay drops what the process's git reads loaded once that delay has passed.
func sleepReleasing(ctx context.Context, d time.Duration) {
	if d > releaseAfterSleeping {
		select {
		case <-time.After(releaseAfterSleeping):
		case <-ctx.Done():
			return
		}
		gitrepo.ReleaseObjectMemory()
		d -= releaseAfterSleeping
	}
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}
