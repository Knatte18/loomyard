// dialog.go holds the pending-dialog latch of an autonomous run's wait loop.
// It also holds the notice sent to the parent once a dialog has stood for a bound,
// and the attach command a notice names.

package shuttleengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shell"
)

// DialogNoticeBound is the age, from its newest ask, at which a permission or input dialog needs the operator.
// A provider may deny an unanswered dialog by itself after two minutes, and the agent then goes on.
// The bound leaves that time and a margin, so a dialog that ends by itself is never reported as a stop.
// It is short enough to surface a stall well inside any run's timeout.
const DialogNoticeBound = 150 * time.Second

// dialogLatch is the in-memory state of a run's pending-dialog watch in its wait loop.
type dialogLatch struct {
	// cursor is the events-file offset the next ask read resumes from.
	cursor int64
	// set is true while an ask has been folded and no input box has shown since.
	set bool
	// since is the stamp of the newest ask folded into the current episode before its notice was sent.
	since time.Time
	// latestOffset is the cursor after the batch holding the latest ask folded into the current episode.
	latestOffset int64
	// notified is true once the current episode's notice was sent.
	notified bool
}

// dialogNotice builds the single-line notice for a dialog on the pane of the agent named strandName.
// It names the strand and says the pane shows a permission or input dialog lym cannot answer.
// It tells the operator to answer the dialog in the pane, reached with the command attach in the run's worktree.
func dialogNotice(strandName, attach string) string {
	return fmt.Sprintf("Shuttle notice: Agent %s has a permission or input dialog on its pane that lym cannot answer. "+
		"To answer it, attach to the pane with `%s` in the run's worktree.", strandName, attach)
}

// attachCommand returns the shell command that attaches to a worktree's panes with the runner's own lym binary.
// That binary may be another build than the `lym` on the operator's PATH.
// It names a bare `lym` when that binary does not resolve.
func (r *Runner) attachCommand() string {
	resolve := r.lymBinary
	if resolve == nil {
		resolve = selfexec.LymBinary
	}
	binary, err := resolve()
	if err != nil {
		logger.Debug("shuttle: could not resolve this binary; the notice names a bare lym", "error", err)
		return "lym reed attach"
	}
	return shell.ForGOOS().Invoke(binary) + " reed attach"
}

// watchDialog advances the dialog latch one tick.
// It notifies the parent once when the newest ask is the dialog notice bound old and no input box has shown since.
// It does nothing for an interactive run or for a runner with no notifier.
// It also does nothing for an engine that cannot parse session signals or read an input box.
// A failed capture is logged, changes nothing and is retried on a later tick.
// A pane too short to draw the input box also changes nothing and is retried on a later tick.
// While a pause covers the run the latch stands but no notice is sent.
// It never types into the pane and never changes the run's outcome.
func (run *Run) watchDialog() {
	if run.runner.notifier == nil || run.spec.Interactive {
		return
	}
	parser, canParse := run.engine.(SessionSignalParser)
	_, canRead := run.engine.(InputBoxReader)
	if !canParse || !canRead {
		return
	}
	run.foldDialogAsks(parser)
	if !run.dialog.set {
		return
	}
	capture, err := run.runner.reed.CapturePane(run.state.StrandGUID)
	if err != nil {
		run.failures.Fail("dialog capture", "shuttle: capture pane for the dialog watch failed, retrying on a later tick", "strandGUID", run.state.StrandGUID, "error", err)
		return
	}
	run.failures.Recover("dialog capture", "shuttle: capture pane for the dialog watch works again", "strandGUID", run.state.StrandGUID)
	box := readBox(run.engine, capture)
	switch {
	case box.tooShort:
		return
	case box.read:
		run.dialog.set, run.dialog.notified = false, false
	case !run.dialog.notified && !run.covered && run.clock.Now().Sub(run.dialog.since) >= DialogNoticeBound:
		run.dialog.notified = run.notifyDialog()
	}
}

// foldDialogAsks reads the events file from the latch's cursor.
// It folds each ask that is not also an event into the latch.
// An ask sets a clear latch.
// Until the episode's notice is sent, each ask restamps the latch, so the bound counts from the newest ask;
// after the notice the stamp is kept.
// The stamp is the signal's time or, when that is zero, the run clock's.
// A later turn end or turn start never clears the latch.
// When an ask folds into an episode whose notice was sent, the run's record keeps how far the events were read,
// so a reattach never rebuilds a latch from that episode's later asks.
func (run *Run) foldDialogAsks(parser SessionSignalParser) {
	data, _, err := readEventsFrom(run.state.EventsPath, run.dialog.cursor)
	if err != nil || len(data) == 0 {
		return
	}
	signals, consumed := parser.ParseSessionSignals(data)
	run.dialog.cursor += int64(consumed)
	folded := false
	for _, signal := range signals {
		if signal.Kind != SessionSignalAsk || signal.Event {
			continue
		}
		folded = true
		if !run.dialog.set {
			run.dialog.set, run.dialog.notified = true, false
		}
		if !run.dialog.notified {
			run.dialog.since = signal.At
			if run.dialog.since.IsZero() {
				run.dialog.since = run.clock.Now()
			}
		}
	}
	if !folded {
		return
	}
	run.dialog.latestOffset = run.dialog.cursor
	if run.dialog.notified {
		if err := run.persistDialogNotifiedOffset(run.dialog.latestOffset); err != nil {
			logger.Warn("shuttle: persist dialog notified offset failed", "runDir", run.runDir, "strandGUID", run.state.StrandGUID, "error", err)
		}
	}
}

// notifyDialog sends the parent one notice for the current dialog episode and reports whether the notice counts as sent.
// The latest folded offset is persisted as RunState.DialogNotifiedOffset before the notice is sent,
// so a crash between the two loses that one notice and never repeats it.
// Without that write it sends nothing and returns false; a failure to send is only logged and still counts as sent.
func (run *Run) notifyDialog() bool {
	if err := run.persistDialogNotifiedOffset(run.dialog.latestOffset); err != nil {
		logger.Warn("shuttle: persist dialog notified offset failed, skipping this dialog notice", "runDir", run.runDir, "strandGUID", run.state.StrandGUID, "error", err)
		return false
	}
	strandName := run.state.StrandName
	if strandName == "" {
		strandName = run.state.StrandGUID
	}
	if err := run.runner.notifier(dialogNotice(strandName, run.runner.attachCommand())); err != nil {
		logger.Warn("shuttle: dialog notice failed", "runDir", run.runDir, "strandGUID", run.state.StrandGUID, "error", err)
	}
	return true
}

// persistDialogNotifiedOffset writes offset as RunState.DialogNotifiedOffset.
func (run *Run) persistDialogNotifiedOffset(offset int64) error {
	run.recordMu.Lock()
	defer run.recordMu.Unlock()
	return run.updateState(func(rs *RunState) { rs.DialogNotifiedOffset = offset })
}
