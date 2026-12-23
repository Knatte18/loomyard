// detachfixer.go runs the card-fixer phase of the detached gate runner.
// It waits on a fixer an earlier run left and hands a red verdict to a cold fixer.
// It re-runs the gate over the tree that fixer left.

package gatecli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
)

const (
	// fixerReportFile receives the failure report the fixer reads.
	fixerReportFile = "fixer-report.md"
	// fixerReplyFile is the reply file the fixer writes as its final action.
	fixerReplyFile = "fixer-reply.md"
)

// fixerWaitSlice is how long one wait on a fixer blocks before the runner reads its context again.
const fixerWaitSlice = time.Second

// fixerOutcome is how a wait on a fixer ended.
type fixerOutcome struct {
	status     string
	deadReason string
	reply      string
}

// earlierReplyLine opens a fixer's reply where it follows the output of the gate's re-run.
const earlierReplyLine = "The cold fixer wrote this reply before the run reported above: " +
	"it describes the earlier, failed run and the tree of that time, not the run above."

// note is the text appended to a re-run's stderr for this outcome.
// It is the fixer's reply, marked as older than the re-run, or why the fixer ended without one.
func (o fixerOutcome) note() string {
	if o.status == gatefixer.StatusDone {
		return earlierReplyLine + "\n\n" + o.reply
	}
	return fmt.Sprintf("The cold fixer ended without a reply (%s); any change it left uncommitted is in the worktree.", o.deadReason)
}

// awaitFixer waits on rec's fixer in slices of `fixerWaitSlice` until the fixer ends.
// It returns ctx's error if ctx is cancelled first.
func awaitFixer(ctx context.Context, kit cardFixerKit, rec *gatefixer.Record) (fixerOutcome, error) {
	for {
		if err := ctx.Err(); err != nil {
			return fixerOutcome{}, err
		}
		result, err := kit.fixer.Await(rec, kit.timeout, fixerWaitSlice)
		if err != nil {
			return fixerOutcome{}, err
		}
		if result.Status != gatefixer.StatusRunning {
			return fixerOutcome{status: result.Status, deadReason: result.DeadReason, reply: result.Reply}, nil
		}
	}
}

// watchPhase watches a phase for a terminating signal and for a passed lease, which both cancel it.
// It returns the phase's context and a closer that ends the watch.
// The closer is called once and reports the abandoned exit: {128 + signal, abandoned} after a signal.
// After a passed lease it reports {1, abandoned} and writes abandonedLine to stderr.
// It reports false when neither event ended the phase.
// It reads the lease once per leaseRead.
func (d detachRun) watchPhase(ctx context.Context, leaseRead time.Duration) (context.Context, func() (detachExit, bool)) {
	signalCtx, caught, stopSignals := catchTerminatingSignals(ctx)
	phaseCtx, cancelPhase := context.WithCancel(signalCtx)
	var leasePassed atomic.Bool
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		d.cancelOnPassedLease(phaseCtx, cancelPhase, &leasePassed, leaseRead)
	}()
	return phaseCtx, func() (detachExit, bool) {
		cancelledDuringPhase := phaseCtx.Err() != nil
		cancelPhase()
		<-watchDone
		stopSignals()
		switch {
		case caught.Load() != 0:
			return detachExit{Code: exitAfterSignal(caught, 1), Abandoned: true}, true
		case cancelledDuringPhase && leasePassed.Load():
			d.appendStderr(abandonedLine(verbTest))
			return detachExit{Code: 1, Abandoned: true}, true
		}
		return detachExit{}, false
	}
}

// runWithFixer runs request as runRequest does, adding the card fixer around a `test` request.
// Before the gate runs, a live fixer record in the key directory is waited on and marked terminal.
// When that record cannot be attached to, its strand is stopped instead.
// A red verdict, reached after the run released its slots, goes to a cold fixer.
// The re-run's stderr carries the fixer's reply, and the re-run's exit is the call's.
// The first run's result ends the call for a pass, an abandoned exit, or a non-zero exit with nothing on stderr.
// A refusal leaves such an exit.
// It also ends the call for a red verdict in which no failed run judged the code:
// each crashed its test runner, was stopped by the memory guard, lost its prebuilt lym binary or got no farm verdict.
// It ends the call for one whose only failures are test packages over their time budget, cost baseline or test count too.
// It also ends the call for a request that is not `test`, and for a request the seam turns down or errors on.
func (d detachRun) runWithFixer(ctx context.Context, request detachRequest, gateTree func() *cobra.Command, seams detachSeams) detachExit {
	if request.Verb != verbTest {
		return d.runRequest(ctx, request, gateTree, seams.leaseRead())
	}
	kit, on, err := seams.cardFixer(request)
	if err != nil {
		logger.Warn("gate run-detached: the card fixer is off for this run", "dir", d.dir, "cause", err)
		on = false
	}
	store := keyFixerStore{dir: filepath.Dir(d.dir)}
	if exit, ended := d.settleLiveFixer(ctx, request, seams, kit, on, store); ended {
		return exit
	}
	first := d.runRequest(ctx, request, gateTree, seams.leaseRead())
	if !on || first.Abandoned || first.Code == 0 || !d.holdsFailureReport() || d.endedUnjudged() || d.endedBudgetOnly() {
		return first
	}
	return d.fixAndRerun(ctx, request, gateTree, seams, kit, store, first)
}

// holdsFailureReport reports whether the run's stderr file holds text, which a red gate verdict writes and a refusal, whose envelope goes to stdout, does not.
func (d detachRun) holdsFailureReport() bool {
	info, err := os.Stat(d.path(stderrFile))
	return err == nil && info.Size() > 0
}

// endedUnjudged reports whether the run's stderr file holds a line a call closes with when no failed run judged the code.
// Every failed run crashed its test runner, or the memory guard stopped it for a memory limit other load filled.
// Or it lost its prebuilt lym binary while its tests used it, or the farm's own state kept it from a verdict.
// No change to the code mends any of them.
func (d detachRun) endedUnjudged() bool {
	report, err := os.ReadFile(d.path(stderrFile))
	if err != nil {
		return false
	}
	_, crashed := gateslot.FindRunnerCrash(string(report))
	_, pressured := gateslot.FindMemoryPressureStop(string(report))
	_, lost := gateslot.FindPrebuiltLost(string(report))
	_, faulted := gateslot.FindFarmFault(string(report))
	return crashed || pressured || lost || faulted
}

// endedBudgetOnly reports whether the run's stderr file holds a budget line stating no other failure stands beside it.
// Cutting a package's tests to meet a time is a design call for the writer, so no cold fixer gets it.
func (d detachRun) endedBudgetOnly() bool {
	report, err := os.ReadFile(d.path(stderrFile))
	if err != nil {
		return false
	}
	facts, found := gateslot.FindBudgetFindings(string(report))
	return found && !facts.OthersStand
}

// settleLiveFixer waits on the live fixer record of an earlier run before the gate runs, under `phaseFixing`.
// It stops the record's strand when the record cannot be attached to: the card fixer is off or the wait failed.
// It marks the record dead only once that stop succeeded.
// A failed stop ends the call with exit 1 and the way forward, and leaves the record live.
// A wait that ended marks the record terminal.
// The files the fixer left are then formatted before the gate runs while the kit formats.
// It then ends the call with exit 1 when the fixer's tree breaks the card's commit apart from the fixer's own.
// It reports true with the exit to write when the call ends here.
func (d detachRun) settleLiveFixer(ctx context.Context, request detachRequest, seams detachSeams, kit cardFixerKit, on bool, store keyFixerStore) (detachExit, bool) {
	live, err := store.Live()
	if err != nil {
		logger.Warn("gate run-detached: could not read the fixer record, so the gate runs without waiting on a fixer", "dir", d.dir, "cause", err)
		return detachExit{}, false
	}
	if live == nil {
		return detachExit{}, false
	}
	d.writePhase(runPhase{State: phaseFixing})
	waitCtx, closeWatch := d.watchPhase(ctx, seams.leaseRead())
	var outcome fixerOutcome
	var waitErr error
	if on {
		outcome, waitErr = awaitFixer(waitCtx, kit, live)
	}
	if exit, abandoned := closeWatch(); abandoned {
		return exit, true
	}
	if on && waitErr == nil {
		if err := store.markTerminal(outcome.status, outcome.deadReason); err != nil {
			logger.Warn("gate run-detached: could not mark the fixer record terminal", "dir", d.dir, "cause", err)
		}
		if live.ReportPath != "" {
			before, _ := readRunFile[treeRecord](filepath.Join(filepath.Dir(live.ReportPath), treeFile))
			left, settled := kit.settledTree(ctx, seams.treeIdentity, before)
			if d.appendFixerTreeFindings(before, left, settled) {
				return detachExit{Code: 1}, true
			}
			d.rewriteTreeIdentity(settled)
		}
		d.writePhase(runPhase{State: phaseStarting})
		return detachExit{}, false
	}

	stop, err := seams.fixerStopper(request)
	if err == nil {
		err = stop(live.StrandGUID)
	}
	if err == nil {
		err = store.markTerminal(gatefixer.StatusDead, gatefixer.DeadReasonDied)
	}
	if err != nil {
		d.appendStderr(fmt.Sprintf("gate test: the cold fixer strand %s of an earlier run could not be stopped and recorded dead: %v; way forward: run the same gate call again, which retries the stop\n", live.StrandGUID, err))
		return detachExit{Code: 1}, true
	}
	d.writePhase(runPhase{State: phaseStarting})
	return detachExit{}, false
}

// fixAndRerun hands a red verdict to a cold fixer, then runs request again over the tree the fixer left.
// The phase is `phaseFixing` from before the spawn until the re-run starts.
// The report the fixer reads is the first run's stderr with its budget line left out,
// so a fixer handed test failures beside budget findings never acts on the findings.
// A fixer edit left uncommitted outside the caller's uncommitted work fails the call, with a line naming the paths;
// the caller's card commit would otherwise take that edit in.
// So does a path of the caller's uncommitted work that the fixer committed or reverted.
// The files the fixer left are formatted before the re-run while the kit formats.
// A launch that cannot be built or started ends with the first run's exit and a stderr line saying no fixer ran.
// A passed lease or a terminating signal during the phase stops the fixer and ends the call abandoned.
// It marks the fixer's record dead only once the stop succeeded.
func (d detachRun) fixAndRerun(ctx context.Context, request detachRequest, gateTree func() *cobra.Command, seams detachSeams, kit cardFixerKit, store keyFixerStore, first detachExit) detachExit {
	d.writePhase(runPhase{State: phaseFixing})
	reportPath, replyPath := d.path(fixerReportFile), d.path(fixerReplyFile)
	report, err := os.ReadFile(d.path(stderrFile))
	if err == nil {
		err = fsx.AtomicWriteBytes(reportPath, []byte(gateslot.WithoutBudgetLines(string(report))))
	}
	if err != nil {
		return d.endUnfixed(first, "the failure report could not be written", err)
	}
	spec, err := cardFixerSpec(kit, request, reportPath, replyPath)
	if err != nil {
		return d.endUnfixed(first, "the fixer's prompt could not be built", err)
	}

	waitCtx, closeWatch := d.watchPhase(ctx, seams.leaseRead())
	rec, _, spawnErr := kit.fixer.SpawnOrAttach(store, spec)
	var outcome fixerOutcome
	var waitErr error
	if spawnErr == nil {
		outcome, waitErr = awaitFixer(waitCtx, kit, rec)
	}
	exit, abandoned := closeWatch()
	switch {
	case spawnErr != nil && abandoned:
		return exit
	case spawnErr != nil:
		return d.endUnfixed(first, "the cold fixer could not be started", spawnErr)
	case abandoned:
		d.stopFixer(kit, store, rec)
		return exit
	case waitErr != nil:
		if err := kit.fixer.Stop(rec); err != nil {
			d.appendStderr(fmt.Sprintf("gate test: the cold fixer strand %s could not be waited on (%v) nor stopped (%v); way forward: run the same gate call again, which retries the stop\n", rec.StrandGUID, waitErr, err))
			return detachExit{Code: 1}
		}
		outcome = fixerOutcome{status: gatefixer.StatusDead, deadReason: gatefixer.DeadReasonDied}
	}

	before, _ := readRunFile[treeRecord](d.path(treeFile))
	left, settled := kit.settledTree(ctx, seams.treeIdentity, before)
	d.rewriteTreeIdentity(settled)
	d.writePhase(runPhase{State: phaseStarting})
	rerun := d.runRequest(ctx, request, gateTree, seams.leaseRead())
	// Marked only once the re-run has a result over the fixer's finished tree;
	// a restart during the re-run still finds the record live.
	if err := store.markTerminal(outcome.status, outcome.deadReason); err != nil {
		logger.Warn("gate run-detached: could not mark the fixer record terminal", "dir", d.dir, "cause", err)
	}
	if rerun.Abandoned {
		return rerun
	}
	d.appendStderr("\n## Cold fixer reply\n\n" + outcome.note() + "\n")
	if d.appendFixerTreeFindings(before, left, settled) {
		rerun.Code = max(rerun.Code, 1)
	}
	return rerun
}

// appendFixerTreeFindings compares before, the tree a red run judged, with left, the tree a cold fixer left.
// It appends a stderr line for each way the fixer's change breaks the card's commit apart from the fixer's own.
// One line names the paths the fixer left uncommitted outside the card's uncommitted work.
// A path that is clean in settled, the same tree once formatted, holds nothing to commit and is left out of it.
// The other names the card's uncommitted paths the fixer committed or reverted.
// It reports whether it appended any line.
func (d detachRun) appendFixerTreeFindings(before, left, settled treeRecord) bool {
	stray := uncommittedOutsideCardWork(before, left)
	if settled.Tree != "" {
		stray = slices.DeleteFunc(stray, func(path string) bool { return !slices.Contains(settled.Dirty, path) })
	}
	gone := cardWorkGone(before, left)
	if len(stray) > 0 {
		d.appendStderr(fmt.Sprintf("\ngate test: the cold fixer left edits uncommitted outside the card's uncommitted work: `%s`; the card's commit would take them in; "+
			"way forward: commit those paths on their own, staged by path with `git add`, with the subject `fix: <what they repair>`, then run the same gate call again\n",
			strings.Join(stray, "`, `")))
	}
	if len(gone) > 0 {
		d.appendStderr(fmt.Sprintf("\ngate test: the cold fixer committed or reverted the card's uncommitted work: `%s`; "+
			"way forward: inspect the fixer's fix commits with `git log` and `git show`, restore the card's work, then run the same gate call again\n",
			strings.Join(gone, "`, `")))
	}
	return len(stray)+len(gone) > 0
}

// uncommittedOutsideCardWork returns the paths dirty in after that were clean in before, sorted as after holds them.
// before is the tree the red run judged, whose dirty paths are the caller's uncommitted card work;
// after is the tree the fixer left, so each such path is an edit of the fixer's that it did not commit.
// It returns none when either identity could not be read.
func uncommittedOutsideCardWork(before, after treeRecord) []string {
	if before.Tree == "" || after.Tree == "" {
		return nil
	}
	var left []string
	for _, path := range after.Dirty {
		if !slices.Contains(before.Dirty, path) {
			left = append(left, path)
		}
	}
	return left
}

// cardWorkGone returns the paths dirty in before that are clean in after, sorted as before holds them.
// before is the tree the red run judged, whose dirty paths are the caller's uncommitted card work;
// a path clean in after, the tree the fixer left, was committed or reverted by the fixer.
// It returns none when either identity could not be read.
func cardWorkGone(before, after treeRecord) []string {
	if before.Tree == "" || after.Tree == "" {
		return nil
	}
	var gone []string
	for _, path := range before.Dirty {
		if !slices.Contains(after.Dirty, path) {
			gone = append(gone, path)
		}
	}
	return gone
}

// cardFixerSpec builds the launch of the fixer of request's red call.
// It renders the card body into the shared cold frame.
// The body fills in the gate call and the card ids named by the call's arguments.
// It also fills in the worktree root and the kit's earlier-commit list.
// The launch has no parent.
func cardFixerSpec(kit cardFixerKit, request detachRequest, reportPath, replyPath string) (gatefixer.Spec, error) {
	cardIDs := "none"
	if ids := flagValues(request.Args, "card"); len(ids) > 0 {
		cardIDs = strings.Join(ids, ", ")
	}
	prompt, err := gatefixer.RenderPrompt(gatefixer.PromptInputs{
		StencilsDir: kit.stencilsDir,
		BodyStencil: fixerBodyStencil,
		BodyValues: map[string]string{
			"gate_call":       "lym gate test " + strings.Join(request.Args, " "),
			"card_ids":        cardIDs,
			"worktree_root":   kit.worktreeRoot,
			"earlier_commits": kit.earlierCommits(),
		},
		ReportPath: reportPath,
		ReplyPath:  replyPath,
		AnchorPath: kit.anchorPath,
		RepoRoot:   kit.worktreeRoot,
		Engine:     kit.engine,
		Timeout:    kit.timeout,
	})
	if err != nil {
		return gatefixer.Spec{}, err
	}
	return gatefixer.Spec{
		Prompt:       prompt,
		PromptEngine: kit.engine,
		ReportPath:   reportPath,
		ReplyPath:    replyPath,
		Role:         gatefixer.RoleGateFixer,
		ModelChoice:  kit.model,
		Skills:       kit.skills,
		Segment:      segmentcolor.Weaver,
		Timeout:      kit.timeout,
	}, nil
}

// stopFixer stops rec's strand and marks its record dead only once the stop succeeded;
// a failed stop leaves the record live for the next run to retry.
func (d detachRun) stopFixer(kit cardFixerKit, store keyFixerStore, rec *gatefixer.Record) {
	if err := kit.fixer.Stop(rec); err != nil {
		logger.Warn("gate run-detached: could not stop the fixer strand of an abandoned run", "dir", d.dir, "strand", rec.StrandGUID, "cause", err)
		return
	}
	if err := store.markTerminal(gatefixer.StatusDead, gatefixer.DeadReasonDied); err != nil {
		logger.Warn("gate run-detached: could not mark the fixer record dead", "dir", d.dir, "cause", err)
	}
}

// endUnfixed ends a call whose fixer never ran and returns first;
// before that it writes a stderr line naming what failed and that no fixer ran.
func (d detachRun) endUnfixed(first detachExit, what string, cause error) detachExit {
	d.appendStderr(fmt.Sprintf("gate test: %s (%v); no cold fixer ran\n", what, cause))
	d.writePhase(runPhase{State: phaseRunning})
	return first
}

// rewriteTreeIdentity writes identity as the run's tree record,
// so a front joins the gate run that follows over the tree the fixer left.
// A failed write removes the old identity, so that run reads the worktree itself.
func (d detachRun) rewriteTreeIdentity(identity treeRecord) {
	data, err := json.Marshal(identity)
	if err == nil {
		err = fsx.AtomicWriteBytes(d.path(treeFile), data)
	}
	if err != nil {
		logger.Warn("gate run-detached: could not rewrite the tree identity", "dir", d.dir, "cause", err)
		if removeErr := os.Remove(d.path(treeFile)); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			logger.Warn("gate run-detached: could not remove the old tree identity", "dir", d.dir, "cause", removeErr)
		}
	}
}

// appendStderr appends text to the run's stderr file and makes sure its stdout file exists;
// it logs a failure because the text only informs the caller.
func (d detachRun) appendStderr(text string) {
	stdout, err := os.OpenFile(d.path(stdoutFile), os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		err = stdout.Close()
	}
	if err != nil {
		logger.Warn("gate run-detached: could not open the stdout file", "dir", d.dir, "cause", err)
		return
	}
	stderr, err := os.OpenFile(d.path(stderrFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		logger.Warn("gate run-detached: could not open the stderr file", "dir", d.dir, "cause", err)
		return
	}
	if _, err := stderr.WriteString(text); err != nil {
		logger.Warn("gate run-detached: could not append to the stderr file", "dir", d.dir, "cause", err)
	}
	if err := stderr.Close(); err != nil {
		logger.Warn("gate run-detached: could not close the stderr file", "dir", d.dir, "cause", err)
	}
}
