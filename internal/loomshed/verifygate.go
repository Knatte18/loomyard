// verifygate.go implements NewVerifyGate, the must-pass gate that holds a handoff.
// It passes once the worktree is clean and the lints and the told verify command pass on the committed tree.

package loomshed

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/commentlint"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/notebooklint"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// verifyLogTailBytes bounds how much of the verify log a failing verdict quotes.
const verifyLogTailBytes = 4096

// verifyFailuresBytes bounds the failures section a failing verdict quotes in place of the log tail;
// one failure longer than the bound is cut to it.
const verifyFailuresBytes = 8192

// verifyFailureTruncated ends a failure cut to verifyFailuresBytes.
const verifyFailureTruncated = "\n[truncated]"

// failedAloneNote opens the findings of failed tests that failed again when run alone.
const failedAloneNote = "The tests that failed the last verify run were run alone first, and they fail again, " +
	"so the full verify command did not run; it runs once they pass.\n\n"

// NewVerifyGate returns a must-pass gate over worktreeRoot.
// Each arrival at the gate lints the comments the work added and runs the told verify command.
// Before any lint, a worktree with uncommitted or untracked paths fails the arrival with those paths.
// The gate keeps its record, marker and log in verifyDir.
// The headroom lint reads PATTERN.md at anchorPath, and at worktreeRoot when the anchor holds none.
// siteLabel names the call site in the running marker, and the count of the gate's arrivals is the attempt.
// command answers the told verify command: the site's own `lym gate test --wait --gate <key>` call.
// It is read at each arrival and runs as it is.
// A pass keeps its record entry, so a later arrival on the same tree skips.
// gateConfig is the told reader of the hub's gate config, and nil reads none.
// An arrival skips only while that config declares the same tiers and gate keys for the command.
// It never skips for a key that sets reuse to false.
// hold is the told pause hold of the worktree's scope.
// A non-nil hold holds the verify under a pause covering the worktree, and nil holds nothing.
// commentExtensions answers the extensions of the source files the comment lint reads, and is read at each lint.
// Nil, or an empty answer, lints no comments.
// budget is the told time budget, counted from the gate's first arrival with the pauses for the farm left out;
// a zero Limit or a nil Notify turns it off.
// Once it is spent, Notify gets one line naming the attempt and the failed runs so far, and the attempts go on.
// The line goes out at an arrival or while a verify command runs, never after the gate stopped running.
// With recordsUnrun set, an arrival whose command passes records in verifyDir the changed tests the command left unrun,
// as the lines of its log that name them.
// A pass that names none, and a darn-form pass that ran no command, clear the record.
// Without recordsUnrun, a passing arrival only takes off the record the tests its log shows as passed.
// A skipped arrival leaves the record as it is.
//
// With treeScope nil the gate takes the round form.
// The comment lint runs before any test, from its own base.
// That base is the commit of the told command's latest recorded pass, when that commit is an ancestor of HEAD.
// Otherwise it is the merge base mergeBase reads.
// With neither base, no comment lint runs.
// An empty told command passes with a logged warning.
// When mergeBase is non-nil, the headroom lint and then the notebook lint also run before the comment lint and any test.
// Both run from the merge base mergeBase reads to HEAD.
// The notebook lint fails each Jupyter notebook the branch adds or changes that still holds outputs at HEAD.
//
// With treeScope non-nil the gate takes the darn form, and mergeBase must be non-nil.
// The headroom lint, the notebook lint and then the comment lint run from the merge base mergeBase reads to HEAD.
// After them, a diff that treeScope reports as tree-scoped runs the tree-scoped command treeScope answers.
// When that command is empty, the arrival passes with a logged note and runs nothing.
// Any other diff runs the told command.
// The form has no skip path.
// A failed run whose log's failure report names failed tests alone keeps them for the next arrival.
// That arrival first runs them alone.
// Tests that fail again fail the arrival with their findings alone and are kept for the arrival after.
// A run of them that passes, or fails naming no failed test, leaves the arrival to the full command.
// A timed-out run, an unjudged run and a failure outside any test keep nothing,
// so the next arrival runs the full command.
//
// A passed or skipped command passes the arrival.
// `StatusFailed` fails with the exit code, the log path and the log's tail.
// After a CPU watchdog quit, the findings add the window and the `gate.busy_quit_sec` way forward.
// farmWait is the told wait for a farm that gives the command no verdict, and nil waits for none.
// The run of failed tests alone never waits, since the full command follows it.
// Every arrival reports the time it waited so, whatever its verdict.
// An unjudged failure, one where no test judged the code, fails terminally and names the runs at fault.
// So does a gate call that ended on an error of its own before any run failed, and the findings quote that error.
// So does a command whose shell could not start, and the findings say why.
// No change the writer makes mends any of these, so no fixer gets it.
// A call that refused its scope is the exception, since the tree's own code can cause that.
// A failed command also fails terminally when its only failures are test packages over budget:
// the time budget, the cost baseline or the test count.
// The findings name the packages with each finding's measured counts from the log.
// Cutting tests to a time is a call for the run's parent to send back.
// mergeParent is the told merge of the run's parent branch, and nil merges nothing.
// Told one, the gate merges the parent once on a budget-only result that names packages behind their baselines.
// Those are packages whose cost finding names a landing the branch lacks.
// A merge that moves HEAD's tree makes the gate arrive again at once on the merged tree, with no further merge.
// That arrival's failure opens with the tip merged.
// A refused or failed merge fails terminally, opening with why the merge did not help.
// So does a merge that leaves HEAD's tree as it was.
// A headroom finding or a comment lint finding fails with its file and line or its bytes and the way forward.
// A notebook finding fails with each notebook and the strip command over the merge base.
// Comment lint findings also name the `lym loom lint-comments --base` call that checks a fix from the lint's own base.
func NewVerifyGate(worktreeRoot, anchorPath, verifyDir, siteLabel string, command, mergeBase func() (string, error), treeScope func() (string, bool, error), hold *verifytree.PauseHold, gateConfig func() (gateslot.Config, error), farmWait *verifytree.FarmWait, commentExtensions func() ([]string, error), budget VerifyBudget, mergeParent verifytree.ParentMerge, recordsUnrun bool) shuttleengine.Gate {
	attempt := 0
	// waited is the time the current arrival has waited for the farm.
	var waited time.Duration
	darnForm := treeScope != nil
	paths := verifytree.NewPaths(worktreeRoot, verifyDir)
	clock := &budgetClock{budget: budget, site: siteLabel}
	// failedBefore holds the failed tests of the darn form's latest failed run, nil when it named none.
	var failedBefore []gateslot.FailedTest
	// arrive runs one arrival; mayMerge lets a budget-only result behind its baselines merge the parent and arrive again.
	var arrive func(mayMerge bool) (shuttleengine.GateResult, error)
	arrive = func(mayMerge bool) (shuttleengine.GateResult, error) {
		attempt++
		clock.arrive(attempt)
		told, err := command()
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: read the verify command: %w", err)
		}
		if told == "" && darnForm {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: the told verify command source returned an empty command")
		}
		if told == "" {
			logger.Warn("loomshed: verify gate was told no verify command", "gate", siteLabel)
			return shuttleengine.GateResult{Passed: true}, nil
		}
		if darnForm && mergeBase == nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: the darn form was told no merge base reader")
		}
		dirty, err := verifytree.DirtyPaths(worktreeRoot)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: %w", err)
		}
		if len(dirty) > 0 {
			return dirtyResult(verifytree.Result{Status: verifytree.StatusDirty, Dirty: dirty}, siteLabel, attempt), nil
		}

		var lintBase, headroomBase string
		runCommand := told
		if mergeBase != nil {
			headroomBase, err = mergeBase()
			if err != nil {
				return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: read the merge base: %w", err)
			}
		}
		if darnForm {
			lintBase = headroomBase
		} else if pass, ok := verifytree.LatestPass(paths, told); ok && isAncestorOfHead(worktreeRoot, pass.Commit) {
			lintBase = pass.Commit
		} else {
			lintBase = headroomBase
		}
		if mergeBase != nil {
			finding, found, err := patternlint.Lint(worktreeRoot, anchorPath, headroomBase)
			if err != nil {
				return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: lint the overview headroom: %w", err)
			}
			if found {
				logger.Warn("loomshed: verify gate found the overview past its headroom line", "gate", siteLabel, "attempt", attempt)
				return shuttleengine.GateResult{Passed: false, Findings: headroomFindings(finding)}, nil
			}
			var notebookFindings []notebooklint.Finding
			// An empty merge base names no range to lint, as the comment lint below also assumes.
			if headroomBase != "" {
				notebookFindings, err = notebooklint.LintCommitRange(worktreeRoot, headroomBase)
				if err != nil {
					return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: lint the notebooks: %w", err)
				}
			}
			if len(notebookFindings) > 0 {
				logger.Warn("loomshed: verify gate found changed notebooks that hold outputs", "gate", siteLabel, "attempt", attempt, "count", len(notebookFindings))
				return shuttleengine.GateResult{Passed: false, Findings: notebookLintFindings(notebookFindings, headroomBase)}, nil
			}
		}
		if lintBase != "" && commentExtensions != nil {
			extensions, err := commentExtensions()
			if err != nil {
				return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: read the comment lint's file extensions: %w", err)
			}
			commentFindings, err := commentlint.LintCommitRange(worktreeRoot, lintBase, extensions)
			if err != nil {
				return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: lint the comments: %w", err)
			}
			if len(commentFindings) > 0 {
				logger.Warn("loomshed: verify gate found comment line findings", "gate", siteLabel, "attempt", attempt, "count", len(commentFindings))
				return shuttleengine.GateResult{Passed: false, Findings: commentLintFindings(commentFindings, lintBase)}, nil
			}
		}
		if darnForm {
			scoped, isScoped, err := treeScope()
			if err != nil {
				return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: read the tree scope: %w", err)
			}
			switch {
			case isScoped && scoped == "":
				logger.Info("loomshed: verify gate ran nothing, the tree-scoped command is empty", "gate", siteLabel, "attempt", attempt)
				if recordsUnrun {
					if err := verifytree.RecordUnrunTests(verifyDir, ""); err != nil {
						return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: %w", err)
					}
				}
				return shuttleengine.GateResult{Passed: true}, nil
			case isScoped:
				runCommand = scoped
			}
		}

		site := verifytree.Site{Label: siteLabel, Attempt: attempt, BaseCommand: told, Hold: hold, GateConfig: gateConfig}
		if darnForm && len(failedBefore) > 0 {
			rerun := failedBefore
			failedBefore = nil
			result, stillFailed, decided, err := runFailedTestsAlone(paths, site, rerun, clock)
			if err != nil {
				return shuttleengine.GateResult{}, err
			}
			if decided {
				failedBefore = stillFailed
				return result, nil
			}
		}
		var disarm func()
		site.FarmWait, disarm = clock.armOutsideFarmPauses(farmWait)
		res, err := verifytree.Verify(context.Background(), paths, site, runCommand)
		disarm()
		waited += res.FarmWaited
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: %w", err)
		}
		switch res.Status {
		case verifytree.StatusPassed, verifytree.StatusSkipped:
			if res.Status == verifytree.StatusPassed {
				var err error
				if recordsUnrun {
					err = verifytree.RecordUnrunTests(verifyDir, res.Log)
				} else {
					err = verifytree.DropRunTests(worktreeRoot, verifyDir, res.Log)
				}
				if err != nil {
					return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: %w", err)
				}
			}
			return shuttleengine.GateResult{Passed: true}, nil
		case verifytree.StatusDirty:
			return dirtyResult(res, siteLabel, attempt), nil
		default:
			clock.failed(attempt, res)
			if darnForm {
				failedBefore, _ = namedFailures(res)
			}
			findings := verifyFailureFindings(res, res.Log)
			logger.Warn("loomshed: verify gate failed", "gate", siteLabel, "attempt", attempt, "exitCode", res.ExitCode, "runnerCrash", res.Cause == gateslot.CauseRunnerCrash, "memoryPressure", res.Cause == gateslot.CauseMemoryPressure, "log", res.Log)
			if mayMerge && mergeParent != nil && res.BudgetOnly() && res.BudgetBaselinesBehind != "" {
				moved, note, err := verifytree.MergeForBaselines(worktreeRoot, siteLabel, attempt, mergeParent)
				if err != nil {
					return shuttleengine.GateResult{}, fmt.Errorf("loomshed: verify gate: %w", err)
				}
				if !moved {
					return shuttleengine.GateResult{Passed: false, Findings: note + findings, Terminal: true}, nil
				}
				again, err := arrive(false)
				if err != nil || again.Passed {
					return again, err
				}
				again.Findings = note + again.Findings
				return again, nil
			}
			log, _ := os.ReadFile(res.Log)
			_, ended := endedCallError(res, log)
			terminal := ended
			switch res.Verdict() {
			case verifytree.VerdictUnjudged, verifytree.VerdictBudgetOnly:
				terminal = true
			case verifytree.VerdictNoExit:
				// A shell that a signal ended has no detail, and it may pass when it runs again.
				terminal = ended || res.Detail != ""
			}
			return shuttleengine.GateResult{Passed: false, Findings: findings, Terminal: terminal}, nil
		}
	}
	return func() (shuttleengine.GateResult, error) {
		waited = 0
		result, err := arrive(true)
		result.Waited = waited
		return result, err
	}
}

// runFailedTestsAlone runs failed alone.
// It reports whether that run settles the arrival.
// A dirty tree settles it with the dirty paths and keeps failed for the next arrival.
// Tests that fail again settle it with their findings alone, and stillFailed holds them.
// A run that passes, or fails naming no failed test, leaves the arrival to the full command.
func runFailedTestsAlone(paths verifytree.Paths, site verifytree.Site, failed []gateslot.FailedTest, clock *budgetClock) (result shuttleengine.GateResult, stillFailed []gateslot.FailedTest, decided bool, err error) {
	call, err := gateslot.FailedTestsCall(runtime.GOOS, failed)
	if err != nil {
		logger.Warn("loomshed: verify gate cannot render the run of the failed tests alone; it runs the full command", "gate", site.Label, "attempt", site.Attempt, "error", err)
		return shuttleengine.GateResult{}, nil, false, nil
	}
	disarm := clock.arm()
	res, err := verifytree.Verify(context.Background(), paths, site, call)
	disarm()
	if err != nil {
		return shuttleengine.GateResult{}, nil, false, fmt.Errorf("loomshed: verify gate: run the failed tests alone: %w", err)
	}
	switch res.Status {
	case verifytree.StatusDirty:
		return dirtyResult(res, site.Label, site.Attempt), failed, true, nil
	case verifytree.StatusFailed:
		if again, ok := namedFailures(res); ok {
			clock.failed(site.Attempt, res)
			logger.Warn("loomshed: verify gate's failed tests fail again alone", "gate", site.Label, "attempt", site.Attempt, "tests", len(again), "log", res.Log)
			return shuttleengine.GateResult{Passed: false, Findings: failedAloneNote + verifyFailureFindings(res, res.Log)}, again, true, nil
		}
		logger.Info("loomshed: verify gate's run of the failed tests alone named no failed test; it runs the full command", "gate", site.Label, "attempt", site.Attempt, "log", res.Log)
	default:
		logger.Info("loomshed: verify gate's failed tests pass alone; it runs the full command", "gate", site.Label, "attempt", site.Attempt)
	}
	return shuttleengine.GateResult{}, nil, false, nil
}

// namedFailures returns the failed tests res's log names, when its failure report names failed tests alone.
// A timed-out run and an unjudged run name none.
func namedFailures(res verifytree.Result) ([]gateslot.FailedTest, bool) {
	if res.TimedOut || res.Verdict() == verifytree.VerdictUnjudged || res.Log == "" {
		return nil, false
	}
	log, err := os.ReadFile(res.Log)
	if err != nil {
		return nil, false
	}
	return gateslot.FailedTests(string(log))
}

// dirtyResult is the failing verdict of an arrival that found the worktree dirty and ran nothing.
func dirtyResult(res verifytree.Result, siteLabel string, attempt int) shuttleengine.GateResult {
	findings := fmt.Sprintf("The worktree has uncommitted changes, so the gate ran no lint and no verify command: %s. Commit or discard them.\n%s\n%s", verifytree.NamePaths(res.Dirty), verifytree.UndoHint, verifytree.SetAsideHint)
	logger.Warn("loomshed: verify gate found a dirty tree", "gate", siteLabel, "attempt", attempt, "paths", strings.Join(res.Dirty, ", "))
	return shuttleengine.GateResult{Passed: false, Findings: findings}
}

// isAncestorOfHead reports whether commit is an ancestor of HEAD in worktreeRoot;
// any git refusal reads as not an ancestor.
func isAncestorOfHead(worktreeRoot, commit string) bool {
	ancestor, err := gitrepo.New(worktreeRoot).IsAncestor(commit, "HEAD")
	return err == nil && ancestor
}

// headroomFindings renders a headroom finding with its message, the way forward and the instruction to re-step the row.
func headroomFindings(f pattern.Finding) string {
	return fmt.Sprintf("The branch grew PATTERN.md past its headroom line, so no test ran: %s.\n\nWay forward: %s, then re-step the row.\n", f.Message, patternlint.WayForward)
}

// notebookLintFindings renders the notebook lint's findings as one line each, and closes with the way forward over base.
// base is the merge base the lint ran from.
func notebookLintFindings(findings []notebooklint.Finding, base string) string {
	var b strings.Builder
	b.WriteString("The branch changed Jupyter notebooks that still hold outputs or that the lint cannot read as an nbformat 4 notebook, so no test ran. " +
		"A notebook the branch edits is committed with no output and no execution count in any code cell:\n\n")
	for _, f := range findings {
		fmt.Fprintln(&b, f.String())
	}
	fmt.Fprintf(&b, "\nWay forward: %s, then re-step the row.\n", notebooklint.WayForward(base))
	return b.String()
}

// commentLintFindings renders the comment lint's findings as one line each, file and line first.
// It closes with the `lym loom lint-comments` call that lints the working tree from base.
// base is the commit the lint ran from.
func commentLintFindings(findings []commentlint.Finding, base string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The round added comment lines that wrap at a fixed column or reach %d characters, so no test ran. "+
		"Break each wrapped comment at sentence boundaries, one sentence per line, "+
		"and split each over-long line at a clause boundary or rewrite it as shorter sentences:\n\n", commentlint.LineLengthLimit)
	for _, f := range findings {
		fmt.Fprintln(&b, f.String())
	}
	fmt.Fprintf(&b, "\nCheck the fixes before you commit them with `lym loom lint-comments --base %s`, "+
		"which lints the working tree from the commit this gate lints from; then commit them.\n", base)
	return b.String()
}

// endedCallError returns the error the gate call of the failed result res ended on before any run failed.
// log is the content of res's log.
// It reports false for a timed-out call and for one that refused its scope, which a change to the tree may mend.
func endedCallError(res verifytree.Result, log []byte) (string, bool) {
	call, ended := verifytree.FindEndedCall(string(log))
	return call.Error, ended && !call.ScopeRefused && !res.TimedOut
}

// verifyFailureFindings renders a StatusFailed result with its log path and what stopped it:
// its exit code, timeout, unjudged or budget stop, or the error its gate call ended on.
// It quotes each failing test and package the log names, with its own output.
// It also quotes the gate's closing line of failed runs.
// A log that names no failing test or package is quoted as its tail instead, cut at a line boundary.
// Its failure lines come ahead of that tail:
// each budget finding, unless the result stops on those findings alone, and the closing line.
// When the whole log holds the CPU watchdog's line, the rendered text adds a paragraph after its first sentence.
// That paragraph names the window and the way forward for a healthy package that is CPU-bound.
func verifyFailureFindings(res verifytree.Result, logPath string) string {
	log, _ := os.ReadFile(logPath)
	endedOn, ended := endedCallError(res, log)
	var b strings.Builder
	verdict := res.Verdict()
	switch {
	case res.TimedOut:
		fmt.Fprintf(&b, "The verify command timed out: %s.", res.Detail)
	case verdict == verifytree.VerdictUnjudged:
		fmt.Fprintf(&b, "The verify command's %s, so no test judged the code: %s. No change to the code mends it, so the run stops here; resuming it runs the gate again, and %s.", res.UnjudgedStop(), res.Detail, res.Cause.Advice())
	case verdict == verifytree.VerdictBudgetOnly:
		fmt.Fprintf(&b, "The verify command's %s", res.BudgetStop())
		if counts := gateslot.BudgetFindingLines(string(log)); len(counts) > 0 {
			fmt.Fprintf(&b, "; %s", strings.Join(counts, "; "))
		}
		fmt.Fprintf(&b, ". No rerun or fixer mends it, so the run stops here; way forward: %s.", res.BudgetAdvice())
	case ended:
		fmt.Fprintf(&b, "The gate call ended before any run failed: %s. No change to the code mends it, so the run stops here; way forward: clear that cause, then resume the run, which runs the gate again.", endedOn)
	default:
		fmt.Fprintf(&b, "The verify command failed with exit code %d.", res.ExitCode)
		if res.Detail != "" {
			fmt.Fprintf(&b, " Its shell could not start: %s.", res.Detail)
		}
	}
	if window, quit := gateslot.FindWatchdogQuit(string(log)); quit {
		fmt.Fprintf(&b, "\n\nThe gate test's CPU watchdog quit a test binary that kept a CPU core busy for %s, so its goroutine stacks are in the log: look there for a livelock or a spin, and if the package is CPU-bound but healthy, %s, then re-step the row.", window, gateslot.BusyQuitWayForward)
	}
	fmt.Fprintf(&b, "\n\nFull log: %s\n", logPath)
	if failures := failuresSection(log); failures != "" {
		fmt.Fprintf(&b, "\nFailures:\n\n%s\n", failures)
		if line := failedRunsLine(log); line != "" {
			fmt.Fprintf(&b, "\n%s\n", line)
		}
	} else if tail := logTail(log); tail != "" {
		if lines := failureLines(res, log); len(lines) > 0 {
			fmt.Fprintf(&b, "\nFailure lines:\n\n%s\n", strings.Join(lines, "\n"))
		}
		fmt.Fprintf(&b, "\nLog tail:\n\n%s\n", tail)
	}
	return b.String()
}

// failureLines returns the lines of log that state a failure.
// They are each budget finding and then the gate's closing line of failed runs.
// The budget findings are left out when res stops on them alone, since its lead names them.
func failureLines(res verifytree.Result, log []byte) []string {
	var lines []string
	if !res.BudgetOnly() {
		lines = gateslot.BudgetFindingLines(string(log))
	}
	if line := failedRunsLine(log); line != "" {
		lines = append(lines, line)
	}
	return lines
}

// logTail returns the whole lines within the last verifyLogTailBytes of log, trimmed.
// A cut that lands inside a line drops that line's start, unless only blank space follows that line.
func logTail(log []byte) string {
	if len(log) > verifyLogTailBytes {
		cut := len(log) - verifyLogTailBytes
		if log[cut-1] != '\n' {
			if next := bytes.IndexByte(log[cut:], '\n'); next >= 0 && len(bytes.TrimSpace(log[cut+next+1:])) > 0 {
				cut += next + 1
			}
		}
		log = log[cut:]
	}
	return string(bytes.TrimSpace(log))
}

// failuresSection returns the failing tests and packages named in log, each as its identity and its own output.
// The result is capped at verifyFailuresBytes and is "" when log names no failure.
// A test's output is what the parser attaches to it when it attaches any;
// otherwise it is the output above the test's header in its package's block.
func failuresSection(log []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(log), "\r\n", "\n"), "\n")
	var b strings.Builder
	for _, failure := range runplan.ParseVerifyFailures(string(log)) {
		if failure.Kind == runplan.FailureKindOpaque {
			continue
		}
		output := strings.TrimSpace(failure.Tail)
		if output == "" && failure.Kind == runplan.FailureKindTest {
			output = outputAboveHeader(lines, failure.Package, strings.TrimPrefix(failure.ID, failure.Package+"."))
		}
		entry := fmt.Sprintf("%s:\n%s\n\n", failure.ID, output)
		if len(entry) > verifyFailuresBytes {
			cut := verifyFailuresBytes - len(verifyFailureTruncated) - len("\n\n")
			for cut > 0 && !utf8.RuneStart(entry[cut]) {
				cut--
			}
			entry = entry[:cut] + verifyFailureTruncated + "\n\n"
		}
		if b.Len() > 0 && b.Len()+len(entry) > verifyFailuresBytes {
			b.WriteString("More failures are in the full log.\n")
			break
		}
		b.WriteString(entry)
	}
	return strings.TrimSpace(b.String())
}

// failedRunsLine returns the last line of log that `lym gate test` closes a failed call with, or "" when log holds none.
// The line names each failed run.
func failedRunsLine(log []byte) string {
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); strings.HasPrefix(line, gateslot.FailedRunsPrefix) {
			return line
		}
	}
	return ""
}

// verifyOutputAboveLines caps the lines of output quoted from above one test's failure header.
const verifyOutputAboveLines = 40

// outputAboveHeader returns the output lines directly above the first `--- FAIL: <test> ` header in pkg's block.
// The lines stop at the nearest `=== ` or `--- ` marker line, and at most verifyOutputAboveLines of them.
// It returns "" when no block of pkg holds such a header.
// A block runs from the line after the previous package's closing line to pkg's own `FAIL\t<pkg>` line;
// so a test name another package shares never borrows that package's output.
func outputAboveHeader(lines []string, pkg, test string) string {
	header := "--- FAIL: " + test + " "
	blockStart := 0
	for closing, line := range lines {
		isFail := strings.HasPrefix(line, "FAIL\t")
		if !isFail && !strings.HasPrefix(line, "ok  \t") && !strings.HasPrefix(line, "?   \t") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "FAIL\t"))
		if !isFail || len(fields) == 0 || fields[0] != pkg {
			blockStart = closing + 1
			continue
		}
		for i := blockStart; i < closing; i++ {
			if !strings.HasPrefix(strings.TrimSpace(lines[i]), header) {
				continue
			}
			start := i
			for start > blockStart && i-start < verifyOutputAboveLines {
				above := strings.TrimSpace(lines[start-1])
				if strings.HasPrefix(above, "=== ") || strings.HasPrefix(above, "--- ") {
					break
				}
				start--
			}
			return strings.TrimSpace(strings.Join(lines[start:i], "\n"))
		}
		blockStart = closing + 1
	}
	return ""
}
