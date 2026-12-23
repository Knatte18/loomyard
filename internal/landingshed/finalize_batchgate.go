// finalize_batchgate.go judges a landing batch's gate result for the leader:
// whether the chain lands, a bisection finds the run to blame, the batch is given up or the row halts.
// A gate whose call failed with no failed run blames no run, so every run of the batch keeps its place in the queue.

package landingshed

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// chainGateReruns is how many more times a leader gates the same chain after its gate failed with no failed run.
const chainGateReruns = 2

// chainGateRerunWait is how long a leader waits before each of those reruns, so a short farm outage can end first.
const chainGateRerunWait = 2 * time.Minute

// waitToGateChainAgain waits out the pause before a rerun of the chain's gate.
// It returns nil when the wait passed, and the call's ending otherwise.
func (fz *Finalize) waitToGateChainAgain(ctx context.Context) *ending {
	err := fz.deps.Gather.Sleep(ctx, chainGateRerunWait)
	if err == nil {
		return nil
	}
	if cerr := cancelErr(ctx, finalizeName); cerr != nil {
		return &ending{err: cerr}
	}
	return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: wait to gate the chain again: %w", finalizeName, err))
}

// batchGateVerdict is what one batch gate's result means for the batch.
type batchGateVerdict int

const (
	// batchGatePassed lets the gated commits land.
	batchGatePassed batchGateVerdict = iota
	// batchGateUnjudged judged no code, so no run is to blame and the row halts.
	batchGateUnjudged
	// batchGateBudgetOnly fails only on test packages over their time budget, cost baseline or test count.
	// A budget is judged over one run's own touched set, so it gives up the batch.
	batchGateBudgetOnly
	// batchGateNoFailingRun failed with no failed run, as a call a farm that takes no run of the hub stops.
	// It judged no code, so no run is to blame and the batch keeps its place.
	batchGateNoFailingRun
	// batchGateBlames fails on some run's work, which a bisection finds.
	batchGateBlames
)

// judgeBatchGate returns the verdict on a batch gate's result, given the reason the gate failed, empty for a pass.
// noFailingRun tells whether the failed call's log shows no failed run.
func judgeBatchGate(result verifytree.Result, reason string, noFailingRun bool) batchGateVerdict {
	switch {
	case reason == "":
		return batchGatePassed
	case noFailingRun:
		return batchGateNoFailingRun
	case result.Unjudged():
		return batchGateUnjudged
	case result.BudgetOnly():
		return batchGateBudgetOnly
	}
	return batchGateBlames
}

// failedWithNoFailingRun reports whether result is a failed gate call whose log shows no failed run:
// the log holds the error envelope a call that ends on its own prints.
// It also holds no failure report and no tier or build summary line with a failing exit code.
// Such a call stopped before or between its runs, as on a farm that takes no run of the hub, so it judged no code.
// A call the farm's own state kept from a verdict counts as one too, though its log shows the runs that got none.
// A result that is no failed call, a timeout, an unjudged or budget-only result and an unreadable log report false.
// So does a log cut off before the envelope, as a killed gate process leaves, since the code under test may be the cause.
// So does a call that refused to derive its scope or scan its guard tests, which the tree's own code can cause.
func failedWithNoFailingRun(result verifytree.Result) bool {
	if result.FarmFault {
		return true
	}
	if result.Status != verifytree.StatusFailed || result.TimedOut || result.Unjudged() || result.BudgetOnly() || result.Log == "" {
		return false
	}
	content, err := os.ReadFile(result.Log)
	if err != nil {
		logger.Warn("landingshed: could not read the batch gate's log, so its failure blames a run", "producer", finalizeName, "log", result.Log, "cause", err)
		return false
	}
	log := strings.ReplaceAll(string(content), "\r\n", "\n")
	envelope, ended := output.ErrorEnvelopeLine(log)
	if !ended || strings.Contains(envelope, `"`+gateslot.ScopeRefusedKey+`":true`) {
		return false
	}
	_, _, runFailed := gateslot.FailedTier(log)
	return !runFailed && !slices.Contains(strings.Split(log, "\n"), gateslot.FailureReportHeader)
}

// gateStop ends the call of a run gating alone whose gate judged no code, and returns nil for any other gate.
// halting says the gate already named such a stop, and reason is why it failed, empty for a pass.
// A lock-free pre-verify whose gate failed with no failed run halts nothing.
// A gate under the lock is still to come.
// It is marked in preVerifyDropped, and the failed gate's landing failure record is cleared.
func (fz *Finalize) gateStop(ctx context.Context, halting bool, reason string, result verifytree.Result) *ending {
	switch {
	case reason != "" && failedWithNoFailingRun(result):
		// A run a batch landed during its pre-verify has nothing left to halt over or to drop.
		if fz.landedWhilePreVerifying() {
			return nil
		}
		if !fz.preVerifying {
			return fz.haltNoFailingRun(ctx, noFailingRunReason(nil, result))
		}
		logger.Info("landingshed: the pre-verify's gate failed with no failed run, so it is dropped and the run waits for the parent lock",
			"producer", finalizeName, "log", result.Log)
		fz.gate.clearFailure()
		fz.preVerifyDropped = true
	case halting:
		return landingHalt(ctx, finalizeName, gateHaltKind(result), reason)
	}
	return nil
}

// chainSlugs returns the slugs of the runs of chain, in chain order.
func chainSlugs(chain []fabricengine.ChainCommit) []string {
	slugs := make([]string, len(chain))
	for i, link := range chain {
		slugs[i] = link.Slug
	}
	return slugs
}

// noFailingRunReason is the halt reason of a landing gate that failed with no failed run.
// batch names the runs a batch gate judged, and is empty for the gate of a run landing alone.
func noFailingRunReason(batch []string, result verifytree.Result) string {
	gate := "the landing gate"
	if len(batch) > 0 {
		gate = "the batch landing gate over " + strings.Join(batch, ", ")
	}
	if result.FarmFault {
		return fmt.Sprintf("%s%s's %s (%s), so no run is to blame and each keeps its place in the landing queue; output: %s; "+
			"way forward: wait until `lym gate status` shows that the farm takes runs, then `lym loom resume`, which gates again; "+
			"when it takes none, the operator takes the step the output names for the farm machine",
			LandingStopPrefix, gate, result.UnjudgedStop(), result.Detail, result.Log)
	}
	return fmt.Sprintf("%s%s failed with no failed run, as when a farm takes no run of this hub, so no run is to blame and each keeps its place in the landing queue; output: %s; way forward: read the output for why the gate call stopped, mend that cause, then `lym loom resume`, which gates again",
		LandingStopPrefix, gate, result.Log)
}
