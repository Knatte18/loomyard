// replyhold.go holds a run's finishing turn end while its agent awaits the reply to a question it asked.
// The reply starts the agent's next turn, and that turn's end decides afresh.

package shuttleengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// replyQuietProbes is how many probes in a row, one recheck interval apart, must find no reply awaited before a hold may end.
// A reply read between two probes starts the agent's turn, which ends the hold first when it writes a turn start.
// A turn the reply wakes may write none, so the release also needs the agent's pane idle.
const replyQuietProbes = 2

// replyHold is one turn end held while the run's strand awaits a reply.
type replyHold struct {
	// probedAt is the run clock's time of the latest probe.
	probedAt time.Time
	// quietProbes counts the latest probes in a row that found no reply awaited.
	quietProbes int
}

// awaitsReply reports whether the run's strand awaits a reply.
// A runner told no probe and a run whose record names no strand answer false.
// A probe failure is only logged, and answers false too.
func (run *Run) awaitsReply() bool {
	probe, strand := run.runner.replyProbe, run.record().StrandName
	if probe == nil || strand == "" {
		return false
	}
	awaits, err := probe(strand)
	if err != nil {
		run.failures.Fail("reply-probe", "shuttle: reply probe failed, reading the strand as awaiting no reply", "strandGUID", run.record().StrandGUID, "strand", strand, "error", err)
		return false
	}
	run.failures.Recover("reply-probe", "shuttle: reply probe answers again", "strandGUID", run.record().StrandGUID, "strand", strand)
	return awaits
}

// setAwaitsReply records value as RunState.AwaitsReply.
// An unchanged value writes nothing, and a failed write leaves the previous value and is logged at Warn.
func (run *Run) setAwaitsReply(value bool) {
	run.recordMu.Lock()
	defer run.recordMu.Unlock()
	if run.state.AwaitsReply == value {
		return
	}
	if err := run.updateState(func(rs *RunState) { rs.AwaitsReply = value }); err != nil {
		logger.Warn("shuttle: persist the awaited-reply flag failed", "runDir", run.runDir, "strandGUID", run.state.StrandGUID, "error", err)
	}
}

// holdForReply reports whether a turn end that would end the run, or start its gate's evaluation, is held for a reply.
// It starts the hold when the run's strand awaits one.
// The hold sends no notice, since the parent already holds the question,
// and it never extends the run deadline.
func (run *Run) holdForReply() bool {
	if !run.awaitsReply() {
		return false
	}
	run.replyHold = &replyHold{probedAt: run.clock.Now()}
	logger.Info("shuttle: turn end held, the agent awaits a reply", "strandGUID", run.record().StrandGUID, "strand", run.record().StrandName)
	return true
}

// agentBusy reports whether the run's pane shows the agent mid-turn.
// A pane that cannot be captured reads as not busy, so the hold never depends on a reading it cannot take.
func (run *Run) agentBusy() bool {
	capture, err := run.runner.reed.CapturePane(run.record().StrandGUID)
	if err != nil {
		return false
	}
	return run.engine.Startup(capture) != StartupReady || !run.engine.IdleSession(capture)
}

// releaseReplyHold ends the held turn end once consecutive probes find no reply awaited.
// The pane must also read idle: a busy pane keeps the hold.
// It reports whether the run is finished with the returned Result and error.
// An ungated run then finalizes done.
// A gated one evaluates its gate at the boundary, as at the turn end it held;
// under a pause the boundary waits for the first uncovered tick.
func (run *Run) releaseReplyHold() (Result, bool, error) {
	hold := run.replyHold
	now := run.clock.Now()
	if now.Sub(hold.probedAt) < gateRecheckEvery {
		return Result{}, false, nil
	}
	hold.probedAt = now
	if run.awaitsReply() {
		hold.quietProbes = 0
		return Result{}, false, nil
	}
	hold.quietProbes++
	if hold.quietProbes < replyQuietProbes || run.agentBusy() {
		return Result{}, false, nil
	}
	run.replyHold = nil
	logger.Info("shuttle: turn end released, no reply awaited", "strandGUID", run.record().StrandGUID, "strand", run.record().StrandName)
	if len(run.gate) == 0 {
		result, err := run.finalizeAndRemoveDiedWindow(OutcomeDone)
		return result, true, err
	}
	if run.covered {
		run.boundaryHeld = true
		return Result{}, false, nil
	}
	if run.gateAtBoundary && run.boundaryIdle() {
		return run.handleGatedBoundary()
	}
	return Result{}, false, nil
}
