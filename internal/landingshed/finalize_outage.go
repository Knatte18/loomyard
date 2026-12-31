// finalize_outage.go keeps a landing gate under the parent lock going through a farm outage.
// A gate call that failed with no failed run judged no code, so the same gate is called again after a growing pause.
// The lock stays held meanwhile, so the outage sends no queued run to merge and gate again.

package landingshed

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// The pause before a gate call that follows one with no failed run starts at outagePauseBase.
// It doubles to outagePauseCeiling while no call judges code.
// Such a pause goes at most outagePauseStep between two reads of the operator's pause request.
const (
	outagePauseBase    = 2 * time.Minute
	outagePauseCeiling = 15 * time.Minute
	outagePauseStep    = 30 * time.Second
)

// gateUntilJudged calls gate until a call judges code, and returns that call's ending.
// gate makes one landing gate call.
// It returns the call's result and the reason the gate failed, empty for a pass.
// It returns how the landing ends too, nil when it goes on.
// A call that failed with no failed run blames no run.
// The run then keeps the parent lock and its place in the landing queue.
// The orchestrator is told once, after the first pause that ends with no recent wake of the machine.
// A notice that could not be sent is sent again after each later pause until one goes out.
// Each later call is marked in the queue as the gate of the runs watch names, and watched for a run that joins them.
// A nil watch marks and watches none.
// A joining run that stops a call ends the calls with a nil ending.
// An operator's pause asking for the run's wait to end halts it between two calls and is spent.
func (fz *Finalize) gateUntilJudged(ctx context.Context, watch []string, gate func() (verifytree.Result, string, *ending)) *ending {
	placed, told := false, false
	for pause := outagePauseBase; ; pause = min(2*pause, outagePauseCeiling) {
		result, reason, end := gate()
		if end != nil || fz.join.joined || reason == "" || !failedWithNoFailingRun(result) {
			return end
		}
		logger.Warn("landingshed: the landing gate failed with no failed run, so the run keeps the parent lock and gates again",
			"producer", finalizeName, "branch", fz.deps.ParentBranch, "pause", pause, "log", result.Log)
		if !placed {
			fz.holdPlace()
			placed = true
		}
		if end := fz.pauseBeforeGate(ctx, pause, result.Log); end != nil {
			return end
		}
		// Hours can pass in an outage, and another run may hold the lock by now if something released it.
		if end := fz.recheckLock(ctx); end != nil {
			return end
		}
		// A sleep that broke the gate call is on record only a while after the wake, so it is read after the pause.
		if !told && (fz.deps.WokeRecently == nil || !fz.deps.WokeRecently()) {
			told = fz.tellOutage(result)
		}
		fz.join.watch = watch
	}
}

// gateAlone runs the landing gate of a run gating alone and returns its verdict.
// Under the parent lock it calls the gate until a call judges code or a pause that names Finalize halts the row.
// A lock-free pre-verify makes one call.
// What the first run of the judged call failed is kept when that call ran its failed tests once more.
// A non-nil ending ends the landing.
func (fz *Finalize) gateAlone(ctx context.Context, gate verifyGate) (reason string, halting bool, result verifytree.Result, end *ending) {
	call := func() (verifytree.Result, string, *ending) {
		var err error
		fz.firstRun = gateFailures{}
		if reason, halting, result, err = fz.checkGate(ctx, gate); err != nil {
			return result, reason, fail(ctx, finalizeName, err)
		}
		return result, reason, nil
	}
	if fz.preVerifying {
		_, _, end = call()
		return reason, halting, result, end
	}
	end = fz.gateUntilJudged(ctx, fz.join.watch, call)
	return reason, halting, result, end
}

// pauseBeforeGate waits d before the next gate call.
// log is the output of the gate call that judged no code.
// It returns nil when the wait passed, and the landing's ending otherwise.
// A pause asking for the run's wait to end halts the landing, also when it stands as the wait begins or ends.
func (fz *Finalize) pauseBeforeGate(ctx context.Context, d time.Duration, log string) *ending {
	var pauseFailures logger.Episode
	for left := d; ; left -= outagePauseStep {
		if fz.guard.pauseRequested(&pauseFailures) {
			return lockEnding(ctx, finalizeName, outagePausedReason(log), parentlock.ErrPaused)
		}
		if left <= 0 {
			return nil
		}
		if err := fz.deps.Gather.Sleep(ctx, min(left, outagePauseStep)); err != nil {
			if cerr := cancelErr(ctx, finalizeName); cerr != nil {
				return &ending{err: cerr}
			}
			return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: wait to gate again: %w", finalizeName, err))
		}
	}
}

// outagePausedReason returns the halt reason of a landing paused while its gate judged no code.
// log is the output of the last gate call.
func outagePausedReason(log string) string {
	return fmt.Sprintf("halted while the landing gate judged no code, as \"lym loom pause --after %s\" asked, and that pause is now cleared; nothing was landed; output: %s; way forward: run \"lym loom resume\", which merges the parent and gates again", finalizeName, log)
}

// holdPlace holds the run's queue entry, when one stands, so the run keeps its place if its process ends in the outage.
// A failed read or write is logged, since the held lock keeps the place while the process lives.
func (fz *Finalize) holdPlace() {
	if fz.deps.Queue == nil {
		return
	}
	_, found, err := fz.deps.Queue.Read(fz.deps.Slug)
	if err == nil && found {
		err = fz.deps.Queue.Hold(fz.deps.Slug)
	}
	if err != nil {
		logger.Warn("landingshed: could not hold the run's place in the landing queue", "producer", finalizeName, "cause", err)
	}
}

// tellOutage sends the orchestrator one notice of a landing gate that result kept from judging code.
// It names the held lock, the gate's output and the way forward.
// It reports whether nothing is left to send: the notice went out, or the landing has no orchestrator to notify.
// A failed send is logged.
func (fz *Finalize) tellOutage(result verifytree.Result) bool {
	if fz.deps.Notify == nil {
		return true
	}
	cause := "failed with no failed run, as when a farm takes no run of this hub"
	if result.Cause == gateslot.CauseFarmFault {
		cause = "got no verdict from the farm: " + result.Detail
	}
	notice := fmt.Sprintf("loom: the landing gate of %s %s; no run is to blame, so the run keeps the lock on parent branch %q and gates again until a call judges the code; "+
		"output: %s; way forward: mend the cause the output names, such as a farm that `lym gate status` shows takes no run, and the landing goes on by itself",
		fz.deps.Slug, cause, fz.deps.ParentBranch, result.Log)
	if err := fz.deps.Notify(singleLine(notice)); err != nil {
		logger.Warn("landingshed: queue the notice of a landing gate with no failed run failed", "producer", finalizeName, "cause", err)
		return false
	}
	return true
}
