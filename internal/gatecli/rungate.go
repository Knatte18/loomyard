// rungate.go is the in-process entry to one gate key, for a caller that runs the gate and hears each tier start and end.

package gatecli

import (
	"context"
	"io"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// TierObserver hears the tiers of one gate run.
// A nil func is skipped, so the zero TierObserver observes nothing.
type TierObserver struct {
	// Started is called with the tier's number once its slots are held, or at once if it takes none, before it runs.
	Started func(tier int)
	// Ended is called with the tier's run record when the tier ends.
	// A tier carried as already green, or blocked by a failed build, ends with no start of its own.
	Ended func(record gateslot.RunRecord)
}

// RunGate runs the tiers of the gate.yaml key gate in dir as `lym gate test --wait --gate <gate>` does.
// It calls observer for each tier and returns the call's exit code.
// The envelope goes to out and the summary lines to stderr.
func RunGate(ctx context.Context, dir, gate string, out, stderr io.Writer, observer TierObserver) int {
	request := testRequest{
		goBinary: defaultGoBinary, samplePeriod: defaultSamplePeriod, preTierCeiling: defaultPreTierCeiling, timeoutUnit: time.Minute, rerunDelay: defaultRerunDelay, pipeWaitDelay: defaultPipeWaitDelay,
		farmGrace: defaultFarmGrace, farmSetup: defaultFarmSetup, hostLoad: probeHostLoad,
		stderr: stderr, gate: gate, observer: observer,
	}
	return runTest(lymcwd.WithCwd(ctx, dir), out, request)
}
