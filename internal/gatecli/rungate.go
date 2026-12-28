// rungate.go is the in-process entry to one gate key, reporting each tier's start and end to an observer.

package gatecli

import (
	"context"
	"io"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/lymnet/cpuload"
)

// TierObserver hears the tiers of one gate run.
// Either func may be nil;
// the zero TierObserver observes nothing.
type TierObserver struct {
	// Started is called with the tier's number once its slots are held,
	// or at once if it takes none, before it runs.
	Started func(tier int)
	// Ended is called with the tier's run record when the tier ends.
	// A tier carried as already green, or blocked by a failed build, ends with no start of its own.
	Ended func(record gateslot.RunRecord)
}

// RunGate runs the tiers of the gate.yaml key gate in dir.
// It calls observer for each tier and returns the call's exit code.
// The envelope goes to out and the summary lines to stderr.
// In a hub's worktree the tiers run on the provider account of that worktree's sessions.
func RunGate(ctx context.Context, dir, gate string, out, stderr io.Writer, observer TierObserver) int {
	request := testRequest{
		goBinary: defaultGoBinary, samplePeriod: defaultSamplePeriod, preTierCeiling: defaultPreTierCeiling, timeoutUnit: time.Minute, rerunDelay: defaultRerunDelay, pipeWaitDelay: defaultPipeWaitDelay,
		farmGrace: defaultFarmGrace, farmSetup: defaultFarmSetup, hostLoad: cpuload.BusyShare,
		stderr: stderr, gate: gate, observer: observer, ownCall: true,
	}
	return runTest(lymcwd.WithCwd(ctx, dir), out, request)
}
