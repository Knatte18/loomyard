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
	"github.com/Knatte18/loomyard/internal/gatecore"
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

// fixerWaitSlice is how long one wait on a fixer blocks.
const fixerWaitSlice = time.Second

// fixerOutcome is how a wait on a fixer ended: its status is never running.
type fixerOutcome struct {
	status     string
	deadReason string
	reply      string
}

// earlierFixerChanges describes the files a report names for the fixer an earlier run left.
const earlierFixerChanges = "the files changed since the cold fixer of an earlier run started"

// earlierReplyLine opens a fixer's reply where it follows the output of the gate's re-run.
const earlierReplyLine = "The cold fixer wrote this reply before the run reported above: " +
	"it describes the earlier, failed run and the tree of that time, not the run above."

// Returns the fixer's reply, or why the fixer ended without one.
func (o fixerOutcome) note() string {
	if o.status == gatefixer.StatusDone {
		return o.reply
	}
	return fmt.Sprintf("The cold fixer ended without a reply (%s); any change it left uncommitted is in the worktree.", o.deadReason)
}

// Returns the note for a reader who has the output of a re-run above it, with a reply marked as older than that run.
func (o fixerOutcome) noteAfterRerun() string {
	if o.status == gatefixer.StatusDone {
		return earlierReplyLine + "\n\n" + o.note()
	}
	return o.note()
}

// Returns the section of a call's stderr that holds note and then changes, the text naming the fixer's changed files.
func fixerReplySection(note, changes string) string {
	return "\n## Cold fixer reply\n\n" + note + "\n" + changes
}

// Returns how rec's fixer ended, waiting until it does, or ctx's error when ctx is cancelled first.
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

// watchPhase returns the context of a phase that a terminating signal or a passed lease cancels,
// and a closer that ends the watch.
// The closer is called once.
// The closer reports the exit to write, and whether a signal or a passed lease ended the phase.
// After a signal the exit is 128 plus the signal number, abandoned.
// After a passed lease the exit is 1, abandoned, and an abandoned line is written to stderr.
// Without either, the closer reports false and an empty exit.
// leaseRead is how often the lease is checked.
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
		signalNumber := caught.Load()
		exit := gatecore.CallExit(signalNumber, 0, cancelledDuringPhase && leasePassed.Load())
		if exit.Abandoned && signalNumber == 0 {
			d.appendStderr(abandonedLine(verbTest))
		}
		return detachExit{Code: exit.Code, Abandoned: exit.Abandoned}, exit.Abandoned
	}
}

// runWithFixer runs request, and adds the card fixer around a `test` request.
// A live fixer record in the key directory from an earlier run is waited on and marked terminal before the gate runs,
// or its strand is stopped when the card fixer is off or the wait fails.
// A red verdict goes to a cold fixer, and the call's stderr carries the fixer's reply.
// The re-run's exit is the call's.
// When the fixer's changes conflict with the card's uncommitted work, the first run's exit ends the call with no re-run.
// The first run's result ends the call when it passes, is abandoned,
// or exits non-zero with nothing on stderr, as a refusal does.
// It also ends the call for a red verdict no failed run judged: a crashed test runner,
// a memory-guard stop, a missing toolchain, a lost prebuilt binary or a test farm fault.
// It also ends the call when the only failures are over-budget test packages: time, cost or test count.
// It also ends the call for a request that is not `test`, and for a request the seam turns down or errors on.
// With the card fixer on, stderr names the files changed since an earlier run's fixer, unless the call is abandoned.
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
	exit, earlierChanges, ended := d.settleLiveFixer(ctx, request, seams, kit, on, store)
	if ended {
		return exit
	}
	exit = d.runRequest(ctx, request, gateTree, seams.leaseRead())
	if on && !exit.Abandoned && exit.Code != 0 && d.holdsFailureReport() && !d.endedUnjudged() && !d.endedBudgetOnly() {
		exit = d.fixAndRerun(ctx, request, gateTree, seams, kit, store, exit)
	}
	if earlierChanges != "" && !exit.Abandoned {
		d.appendStderr(earlierChanges)
	}
	return exit
}

// Reports whether the run's stderr file holds text, which a red gate verdict writes and a refusal does not.
func (d detachRun) holdsFailureReport() bool {
	info, err := os.Stat(d.path(stderrFile))
	return err == nil && info.Size() > 0
}

// Reports whether the run's stderr file holds a line a call closes with when no failed run judged the code.
// Every failed run crashed its test runner, or the memory guard stopped it for a memory limit other load filled.
// Or it lost the prebuilt lym binary its tests used, or a fault of the test farm kept it from a verdict.
// Or its shell found no such program as its command starts.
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
	_, lacking := gateslot.FindMissingToolchain(string(report))
	return crashed || pressured || lost || faulted || lacking
}

// Reports whether the run's stderr file holds a budget line stating no other failure stands beside it.
// Cutting a package's tests to meet a time is a design call for the writer, so no cold fixer gets it.
func (d detachRun) endedBudgetOnly() bool {
	report, err := os.ReadFile(d.path(stderrFile))
	if err != nil {
		return false
	}
	facts, found := gateslot.FindBudgetFindings(string(report))
	return found && !facts.OthersStand
}

// settleLiveFixer settles the live fixer record of an earlier run before the gate runs.
// ended reports whether the call ends there, and exit is what to write when it does.
// changes is the text naming the files changed since that fixer started, for the caller to append to stderr.
// It is empty when the call ends there, when the card fixer is off, or when the record has no report path.
// The run's phase is fixing while the record is settled.
// A record that cannot be read is only logged, and the gate runs without a wait.
// A wait that succeeds marks the record terminal, after the check of the tree the fixer left,
// so a run that dies during the check leaves the record live.
// When the record has a report path and the kit formats, the files the fixer left are formatted before the gate runs.
// With a report path, the call ends with exit 1
// when the fixer's changes would get into the card's commit or undo the card's work.
// When the card fixer is off or the wait fails, the record's strand is stopped,
// and the record is marked dead only once the stop succeeds.
// When the stop fails, the call ends with exit 1 and a stderr line giving the way forward, and the record stays live.
func (d detachRun) settleLiveFixer(ctx context.Context, request detachRequest, seams detachSeams, kit cardFixerKit, on bool, store keyFixerStore) (exit detachExit, changes string, ended bool) {
	live, err := store.Live()
	if err != nil {
		logger.Warn("gate run-detached: could not read the fixer record, so the gate runs without waiting on a fixer", "dir", d.dir, "cause", err)
		return detachExit{}, "", false
	}
	if live == nil {
		return detachExit{}, "", false
	}
	d.writePhase(runPhase{State: phaseFixing})
	waitCtx, closeWatch := d.watchPhase(ctx, seams.leaseRead())
	var outcome fixerOutcome
	var waitErr error
	if on {
		outcome, waitErr = awaitFixer(waitCtx, kit, live)
	}
	if exit, abandoned := closeWatch(); abandoned {
		return exit, "", true
	}
	if on && waitErr == nil {
		if live.ReportPath != "" {
			earlier := detachRun{dir: filepath.Dir(live.ReportPath)}
			changes = earlier.fixerChangesText(kit, earlierFixerChanges)
			before, _ := readRunFile[treeRecord](earlier.path(treeFile))
			left, settled := kit.settledTree(ctx, seams.treeIdentity, before)
			if d.appendFixerTreeFindings(before, left, settled) {
				d.appendStderr(changes)
				d.markFixerEnded(store, outcome)
				d.rewriteTreeIdentity(settled)
				return detachExit{Code: 1}, "", true
			}
			d.rewriteTreeIdentity(settled)
		}
		d.markFixerEnded(store, outcome)
		d.writePhase(runPhase{State: phaseStarting})
		return detachExit{}, changes, false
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
		return detachExit{Code: 1}, "", true
	}
	if on && live.ReportPath != "" {
		changes = detachRun{dir: filepath.Dir(live.ReportPath)}.fixerChangesText(kit, earlierFixerChanges)
	}
	d.writePhase(runPhase{State: phaseStarting})
	return detachExit{}, changes, false
}

// markFixerEnded marks the store's fixer record with how the fixer ended; a failure is only logged.
func (d detachRun) markFixerEnded(store keyFixerStore, outcome fixerOutcome) {
	if err := store.markTerminal(outcome.status, outcome.deadReason); err != nil {
		logger.Warn("gate run-detached: could not mark the fixer record terminal", "dir", d.dir, "cause", err)
	}
}

// fixAndRerun hands a red verdict to a cold fixer, then runs request again over the tree the fixer left.
// The run's phase is fixing from before the spawn until the re-run starts.
// The fixer's report is the first run's stderr without its budget lines, so it never acts on budget findings.
// A fixer edit left uncommitted outside the card's uncommitted work ends the call with the first run's exit.
// The gate does not run again, and stderr names the edit;
// the card's commit would otherwise take that edit in.
// The same holds for a path of the card's uncommitted work that the fixer committed or reverted.
// The run's tree record is then the tree the fixer left.
// When the kit formats, the files the fixer left are formatted before the re-run.
// The call's stderr names every file the fixer changed, committed or not, whatever its reply says.
// If no fixer runs, the call ends with the first run's exit and a stderr line saying no cold fixer ran,
// unless the call was abandoned first.
// A passed lease or a terminating signal during the phase stops a started fixer and ends the call as abandoned.
// The fixer's record is marked dead only once the stop succeeds.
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

	d.recordFixerStart(kit)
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

	changes := d.fixerChangesText(kit, "the files the cold fixer changed")
	before, _ := readRunFile[treeRecord](d.path(treeFile))
	left, settled := kit.settledTree(ctx, seams.treeIdentity, before)
	// A re-run that is abandoned or dies loses what it would have reported, so the findings are written before one starts.
	if d.appendFixerTreeFindings(before, left, settled) {
		d.appendStderr(fixerReplySection(outcome.note(), changes))
		d.markFixerEnded(store, outcome)
		d.rewriteTreeIdentity(settled)
		return first
	}
	d.rewriteTreeIdentity(settled)
	d.writePhase(runPhase{State: phaseStarting})
	rerun := d.runRequest(ctx, request, gateTree, seams.leaseRead())
	// Marked only once the re-run has a result over the fixer's finished tree;
	// a restart during the re-run still finds the record live.
	d.markFixerEnded(store, outcome)
	if !rerun.Abandoned {
		d.appendStderr(fixerReplySection(outcome.noteAfterRerun(), changes))
	}
	return rerun
}

// appendFixerTreeFindings appends a stderr line for each way the fixer's changes conflict with uncommitted card work,
// and reports whether it appended any.
// before is the tree a red run judged, left is the tree the fixer left, and settled is left once formatted.
// One line names the paths the fixer left uncommitted outside the card's uncommitted work,
// which the card's commit would take in; a path clean in settled holds nothing to commit and is left out.
// The other line names the card's uncommitted paths the fixer committed or reverted.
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

// Returns the paths dirty in after that were clean in before, sorted as after holds them.
// before is the tree the red run judged, whose dirty paths are the caller's uncommitted card work;
// after is the tree the fixer left, so each such path is an edit of the fixer's that it did not commit.
// It returns none when either tree has no identity.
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

// Returns the paths dirty in before that are clean in after, sorted as before holds them.
// before is the tree the red run judged, whose dirty paths are the caller's uncommitted card work;
// a path clean in after, the tree the fixer left, was committed or reverted by the fixer.
// It returns none when either tree has no identity.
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

// Builds the launch of the fixer of request's red call.
// Its prompt names the gate call, the card ids the call's arguments name (none when they name none),
// the worktree root and the earlier-commit list.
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

// Stops rec's strand and marks its record dead only once the stop succeeded;
// until then the record stays live, for the next run to retry.
func (d detachRun) stopFixer(kit cardFixerKit, store keyFixerStore, rec *gatefixer.Record) {
	if err := kit.fixer.Stop(rec); err != nil {
		logger.Warn("gate run-detached: could not stop the fixer strand of an abandoned run", "dir", d.dir, "strand", rec.StrandGUID, "cause", err)
		return
	}
	if err := store.markTerminal(gatefixer.StatusDead, gatefixer.DeadReasonDied); err != nil {
		logger.Warn("gate run-detached: could not mark the fixer record dead", "dir", d.dir, "cause", err)
	}
}

// Ends a call whose fixer never ran and returns first;
// before that it writes a stderr line naming what failed and that no fixer ran, and sets the run's phase to running.
func (d detachRun) endUnfixed(first detachExit, what string, cause error) detachExit {
	d.appendStderr(fmt.Sprintf("gate test: %s (%v); no cold fixer ran\n", what, cause))
	d.writePhase(runPhase{State: phaseRunning})
	return first
}

// Writes identity, the tree the fixer left, as the run's tree record.
// A failed write removes the old identity, so the next run reads the worktree itself.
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

// Appends text to the run's stderr file, and makes sure its stdout file exists.
// A failure is only logged, because the text only informs the caller.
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
