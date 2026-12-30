// redfirstgate.go implements NewRedFirstGate, the must-pass gate that holds a bug fix until its test is shown red first.
package loomshed

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// RedFirstGate holds the two closures of a red-first gate entry, which share one attempt count.
type RedFirstGate struct {
	// Gate is the closure each arrival runs.
	// It answers pending on a refusal the writer's next turn may not lift, so its entry must be MayHold.
	Gate shuttleengine.Gate
	// Final is the closure a final evaluation runs in place of Gate: it fails on that refusal with its findings.
	Final shuttleengine.Gate
}

// NewRedFirstGate returns the closures of a must-pass gate entry that proves a bug fix's test was red before the fix.
// An entry whose labels lack `gateslot.BugLabel` passes at once and runs nothing.
// The entry passes the same way when the decision record at recordPath has an added entry
// whose title opens with `gateslot.NoTestSeamTitle` or `gateslot.NoBugFixedTitle`, compared case-insensitively.
// mergeBase returns the task branch's merge base.
// A diff from it to HEAD that changes only prose passes too:
// a fix that changes no code has no test to show red, and no agent need ask for a record.
// A nil mergeBase skips that check.
// Otherwise command runs over worktreeRoot, with its record, marker and log kept in verifyDir.
// command is the site's own `lym gate red-first --gate <key>` call.
// siteLabel names the call site in the running marker, and the closures' shared count of their calls is the attempt.
// hold is the told pause hold of the worktree's scope; nil holds nothing.
// gateConfig is the told reader of the hub's gate config; nil reads none.
// A recorded pass stands for a run only while that config declares the same tiers and gate keys for command.
// farmWait is the told wait for a farm that gives the check no verdict; nil waits for none.
// Each closure reports the time it waited so, whatever its answer.
//
// A run that passes or is skipped passes the gate, and a run on a dirty tree fails with the dirty paths.
// A failed run whose tests are green on the merge base fails with the way forward of a green test.
// A run that cannot judge the tests passes, as when their language's row has the red-first kind none:
// holding would halt a bug fix that no change of the writer's can let through.
// A run that finds no added or changed test waits on a new commit or the parent's record:
// Gate answers it pending, so the run holds without spending an attempt.
// A hold's pending answers carry one line telling the writer its way forward until that line is reported delivered;
// later ones send nothing.
// While HEAD's tree stays the one the refusal judged, Gate answers pending again without running command.
// Final answers that refusal as a failure whose findings name the same way forward,
// and on that same tree it runs no command again.
// Any other failed run did not judge every test of the diff.
// It fails terminally only when no change to the code can mend it:
// for one whose shell could not start, and for an unjudged run.
// Such a run shows no test package over a budget, no signal and no refusal of another step.
// A refusal beside a refused config or a farm fault is not told apart from that cause's own, so it does not count.
// Every other one, such as a timeout or a test package over its time budget, fails with findings that name its cause.
func NewRedFirstGate(worktreeRoot, verifyDir, siteLabel, command string, labels func() ([]string, error), recordPath string, mergeBase func() (string, error), hold *verifytree.PauseHold, gateConfig func() (gateslot.Config, error), farmWait *verifytree.FarmWait) RedFirstGate {
	g := &redFirstGate{
		paths:        verifytree.NewPaths(worktreeRoot, verifyDir),
		worktreeRoot: worktreeRoot,
		siteLabel:    siteLabel,
		command:      command,
		labels:       labels,
		recordPath:   recordPath,
		mergeBase:    mergeBase,
		hold:         hold,
		gateConfig:   gateConfig,
		farmWait:     farmWait,
	}
	return RedFirstGate{Gate: g.reportingWait(g.arrival), Final: g.reportingWait(g.final)}
}

// reportingWait returns closure with the time its call waited for the farm set on its result.
func (g *redFirstGate) reportingWait(closure shuttleengine.Gate) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		g.waited = 0
		result, err := closure()
		result.Waited = g.waited
		return result, err
	}
}

// redFirstGate is the state a red-first entry's closures share.
type redFirstGate struct {
	paths        verifytree.Paths
	worktreeRoot string
	siteLabel    string
	command      string
	labels       func() ([]string, error)
	recordPath   string
	mergeBase    func() (string, error)
	hold         *verifytree.PauseHold
	gateConfig   func() (gateslot.Config, error)
	farmWait     *verifytree.FarmWait
	// waited is the time the current call has waited for the farm.
	waited time.Duration
	// attempt counts the closures' calls.
	attempt int
	// heldTree is the HEAD tree a held refusal judged, empty while the gate holds nothing.
	heldTree string
	// heldResult is the refusal the hold judged on heldTree.
	heldResult verifytree.Result
	// holdLine is the line the hold offers the writer until told.
	holdLine string
	// told reports that holdLine was delivered to the writer.
	told bool
}

// arrival answers as the entry's Gate closure.
func (g *redFirstGate) arrival() (shuttleengine.GateResult, error) {
	g.attempt++
	exempt, err := g.exempt()
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	if exempt {
		g.heldTree = ""
		return shuttleengine.GateResult{Passed: true}, nil
	}
	if g.heldTree != "" {
		tree, err := gitrepo.New(g.worktreeRoot).HeadTree()
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: red-first gate: %w", err)
		}
		if tree == g.heldTree {
			return g.holdResult(), nil
		}
	}

	res, run, verdict, err := g.verify()
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	if verdict != nil {
		g.heldTree = ""
		return *verdict, nil
	}
	if run != redFirstRunHold {
		g.heldTree = ""
		return redFirstFailure(res), nil
	}
	if g.heldTree == "" {
		logger.Info("loomshed: red-first gate holds until a new commit or the parent's record", "gate", g.siteLabel, "attempt", g.attempt, "exitCode", res.ExitCode, "log", res.Log)
		g.told = false
	}
	if !g.told {
		g.holdLine = redFirstHoldLine(res)
	}
	g.heldTree = res.Tree
	g.heldResult = res
	return g.holdResult(), nil
}

// holdResult returns the pending answer of a hold.
// It offers the hold line until that line is reported delivered.
func (g *redFirstGate) holdResult() shuttleengine.GateResult {
	result := shuttleengine.GateResult{Pending: true, SendFailedWayForward: redFirstHoldSendFailed, Delivered: &g.told}
	if !g.told {
		result.Send = g.holdLine
	}
	return result
}

// final answers as the entry's Final closure.
func (g *redFirstGate) final() (shuttleengine.GateResult, error) {
	g.attempt++
	exempt, err := g.exempt()
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	if exempt {
		return shuttleengine.GateResult{Passed: true}, nil
	}
	if g.heldTree != "" {
		tree, err := gitrepo.New(g.worktreeRoot).HeadTree()
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: red-first gate: %w", err)
		}
		if tree == g.heldTree {
			return redFirstFailure(g.heldResult), nil
		}
	}
	res, _, verdict, err := g.verify()
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	if verdict != nil {
		return *verdict, nil
	}
	return redFirstFailure(res), nil
}

// exempt reports whether the entry needs no red-first check:
// it is not labelled a bug, the parent recorded that the bug has no test seam or that the change fixes no bug,
// or the committed diff from the merge base changes only prose.
func (g *redFirstGate) exempt() (bool, error) {
	entryLabels, err := g.labels()
	if err != nil {
		return false, fmt.Errorf("loomshed: red-first gate: read the entry's labels: %w", err)
	}
	facts := redFirstExemptFacts{bugLabel: slices.Contains(entryLabels, gateslot.BugLabel), hasMergeBase: g.mergeBase != nil}
	var liftingTitle, base string
	for {
		switch decideRedFirstExempt(facts) {
		case redFirstExemptNoBugLabel:
			return true, nil
		case redFirstReadRecord:
			record, err := os.ReadFile(g.recordPath)
			if err != nil {
				return false, fmt.Errorf("loomshed: red-first gate: read the decision record: %w", err)
			}
			added, err := discussionparser.ParseAddedDecisions(record)
			if err != nil {
				return false, fmt.Errorf("loomshed: red-first gate: parse the decision record's added entries: %w", err)
			}
			facts.recordRead = true
			for _, entry := range added {
				if gateslot.LiftsRedFirst(entry.Title) {
					facts.recordLifts, liftingTitle = true, entry.Title
					break
				}
			}
		case redFirstExemptByRecord:
			logger.Info("loomshed: red-first gate ran nothing, the decision record lifts the check", "gate", g.siteLabel, "attempt", g.attempt, "title", liftingTitle)
			return true, nil
		case redFirstNotExemptNoMergeBase, redFirstNotExempt:
			return false, nil
		case redFirstReadDiff:
			base, err = g.mergeBase()
			if err != nil {
				return false, fmt.Errorf("loomshed: red-first gate: read the merge base: %w", err)
			}
			changed, err := gitrepo.New(g.worktreeRoot).ChangedPaths(base, "HEAD", gitrepo.DiffQuery{})
			if err != nil {
				return false, fmt.Errorf("loomshed: red-first gate: %w", err)
			}
			facts.diffRead, facts.proseOnly = true, gateslot.ProseOnly(changed)
		case redFirstExemptProseOnly:
			logger.Info("loomshed: red-first gate ran nothing, the diff from the merge base changes only prose", "gate", g.siteLabel, "attempt", g.attempt, "base", base)
			return true, nil
		}
	}
}

// verify runs the red-first command and returns its result and what the run means.
// The gate result is set for a run that passed, was skipped, found the tree dirty or could not judge the tests,
// and nil for a run that failed.
func (g *redFirstGate) verify() (verifytree.Result, redFirstRunVerdict, *shuttleengine.GateResult, error) {
	site := verifytree.Site{Label: g.siteLabel, Attempt: g.attempt, BaseCommand: g.command, Hold: g.hold, GateConfig: g.gateConfig, FarmWait: g.farmWait}
	res, err := verifytree.Verify(context.Background(), g.paths, site, g.command)
	g.waited += res.FarmWaited
	if err != nil {
		return verifytree.Result{}, 0, nil, fmt.Errorf("loomshed: red-first gate: %w", err)
	}
	// A run that wrote no log reads as an empty one.
	log, _ := os.ReadFile(res.Log)
	run := decideRedFirstRun(redFirstRunFactsOf(res, log))
	switch run {
	case redFirstRunPassed:
		return res, run, &shuttleengine.GateResult{Passed: true}, nil
	case redFirstRunDirty:
		dirty := dirtyResult(res, g.siteLabel, g.attempt)
		return res, run, &dirty, nil
	case redFirstRunCannotJudge:
		logger.Info("loomshed: red-first gate passed unjudged, the check cannot judge the tests", "gate", g.siteLabel, "attempt", g.attempt, "log", res.Log)
		return res, run, &shuttleengine.GateResult{Passed: true}, nil
	}
	logger.Warn("loomshed: red-first gate failed", "gate", g.siteLabel, "attempt", g.attempt, "exitCode", res.ExitCode, "timedOut", res.TimedOut, "runnerCrash", res.Cause == gateslot.CauseRunnerCrash, "memoryPressure", res.Cause == gateslot.CauseMemoryPressure, "log", res.Log)
	return res, run, nil, nil
}

// redFirstHoldLine returns the one line a hold sends the writer, naming the way forward of res's refusal.
func redFirstHoldLine(res verifytree.Result) string {
	return fmt.Sprintf("The red-first gate holds your handoff, spending no attempt, since the diff adds or changes no test (log: %s): "+
		"add and commit a test that fails on the merge base and passes with the fix, then end your turn; "+
		"when the bug has no seam a test can reach, %s", res.Log, parentRecordAsk(gateslot.NoTestSeamTitle))
}

// redFirstHoldSendFailed is the way forward logged when the hold's line cannot reach the writer.
const redFirstHoldSendFailed = "the writer was not told why the red-first gate holds; " +
	"the hold lifts on a commit that adds a failing test or on the parent's `lym loom decision add` record under a title opening \"" +
	gateslot.NoTestSeamTitle + "\""

// redFirstFailure renders a StatusFailed red-first result as a failing verdict, whose findings name what failed.
// The verdict is terminal only for a run that no change to the code can mend.
func redFirstFailure(res verifytree.Result) shuttleengine.GateResult {
	log, _ := os.ReadFile(res.Log)
	var b strings.Builder
	run := decideRedFirstRun(redFirstRunFactsOf(res, log))
	switch run {
	case redFirstRunTimedOut:
		fmt.Fprintf(&b, "The red-first check timed out, so it did not judge every test of the diff: %s.%s", res.Detail, budgetSentence(log))
		fmt.Fprintf(&b, "\n\nWay forward: when a test the diff adds or changes hangs or runs long on the merge base, "+
			"bound it so that it fails there soon, and commit it. %s", redFirstAskParent)
	case redFirstRunUnjudged:
		fmt.Fprintf(&b, "The red-first check's %s, so it did not judge every test of the diff: %s. No change to the code mends it, so the run stops here; resuming it runs the check again, and %s.", res.UnjudgedStop(), res.Detail, res.Cause.Advice())
	case redFirstRunGreen:
		fmt.Fprintf(&b, "Every test the diff adds or changes passed on the merge base, so none of them fails before the change.\n\n"+
			"Way forward: when the change fixes a bug, make a test fail on the merge base and pass with the fix, "+
			"reaching the bug through code the base already has, and commit it. "+
			"When the change fixes no bug, as one that only adds tests pinning existing behaviour, invent no bug and keep the tests: %s",
			parentRecordAsk(gateslot.NoBugFixedTitle))
	case redFirstRunHold:
		fmt.Fprintf(&b, "The diff adds or changes no test, so nothing shows the bug the fix fixes.\n\n"+
			"Way forward: add and commit a test that fails on the merge base and passes with the fix. "+
			"When the bug has no seam a test can reach, %s", parentRecordAsk(gateslot.NoTestSeamTitle))
	case redFirstRunBudgetOnly:
		if refusal := earlierRefusal(log); refusal != "" {
			fmt.Fprintf(&b, "The red-first check did not judge every test of the diff, since its log holds an error beside its verdict: %s. "+
				"Test packages are also over a budget: %s", refusal, res.BudgetFindings)
		} else {
			fmt.Fprintf(&b, "The red-first check did not judge every test of the diff, since its %s", res.BudgetStop())
		}
		if findings := gateslot.BudgetFindingLines(string(log)); len(findings) > 0 {
			fmt.Fprintf(&b, "; %s", strings.Join(findings, "; "))
		}
		b.WriteString(".")
		if lines := failedRunsLines(log); len(lines) > 0 {
			fmt.Fprintf(&b, "\n\n%s", strings.Join(lines, "\n"))
		}
		fmt.Fprintf(&b, "\n\nWay forward: make the tests the diff adds or changes cheaper, "+
			"such as by calling the code in process or by moving the case into a faster existing test, and commit them. %s", redFirstAskParent)
	case redFirstRunNoExit:
		fmt.Fprintf(&b, "The red-first check's shell could not start, so it judged none of the diff's tests: %s. "+
			"No change to the code mends it, so the run stops here; resuming it runs the check again.", res.Detail)
	case redFirstRunSignalled:
		fmt.Fprintf(&b, "A signal ended the red-first check, so it did not judge every test of the diff.%s%s\n\n"+
			"Way forward: when a test the diff adds or changes uses too much memory or time, bound it, and commit it. %s",
			causeSentence(res), budgetSentence(log), redFirstAskParent)
	default:
		fmt.Fprintf(&b, "The red-first check failed with exit code %d, so it did not judge every test of the diff.%s", res.ExitCode, causeSentence(res))
		if endedOn, ended := endedCallError(res, log); ended {
			fmt.Fprintf(&b, " It ended before any run failed: %s.", endedOn)
		} else if refusal := earlierRefusal(log); refusal != "" {
			fmt.Fprintf(&b, " Its log holds an error beside its verdict: %s.", refusal)
		}
		lines := gateslot.BudgetFindingLines(string(log))
		if line := failedRunsLine(log); line != "" {
			lines = append(lines, line)
		}
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n\nFailure lines:\n\n%s", strings.Join(lines, "\n"))
		}
		fmt.Fprintf(&b, "\n\nWay forward: mend what the diff causes of the failure, and commit it. %s", redFirstAskParent)
	}
	fmt.Fprintf(&b, "\n\nFull log: %s\n", res.Log)
	if tail := logTail(log); tail != "" {
		fmt.Fprintf(&b, "\nLog tail:\n\n%s\n", tail)
	}
	return shuttleengine.GateResult{Passed: false, Findings: b.String(), Terminal: run.terminal()}
}

// causeSentence returns a sentence, led by a blank, that names why res judged no code, or "" when res names no cause.
func causeSentence(res verifytree.Result) string {
	if res.Cause == "" {
		return ""
	}
	return fmt.Sprintf(" The check's %s: %s.", res.UnjudgedStop(), res.Detail)
}

// budgetSentence returns a sentence, led by a blank, that states each budget finding of log, or "" when log holds none.
func budgetSentence(log []byte) string {
	findings := gateslot.BudgetFindingLines(string(log))
	if len(findings) == 0 {
		return ""
	}
	return fmt.Sprintf(" %s.", strings.Join(findings, "; "))
}

// earlierRefusal returns the message of the first error envelope in log, or "" when log holds fewer than two.
// The last envelope of a log states the verdict of the whole command, so it is no refusal of one of its steps.
func earlierRefusal(log []byte) string {
	var messages []string
	for _, line := range strings.Split(string(log), "\n") {
		envelope, found := output.ErrorEnvelopeLine(line)
		if !found {
			continue
		}
		var fields struct {
			Error string `json:"error"`
		}
		// A found envelope is a JSON object with a string under "error", so it always decodes.
		_ = json.Unmarshal([]byte(envelope), &fields)
		messages = append(messages, fields.Error)
	}
	if len(messages) < 2 {
		return ""
	}
	return messages[0]
}

// failedRunsLines returns each line of log that names the failed runs of one test call, in order.
func failedRunsLines(log []byte) []string {
	var lines []string
	for _, line := range strings.Split(string(log), "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, gateslot.FailedRunsPrefix) {
			lines = append(lines, line)
		}
	}
	return lines
}

// parentRecordAsk returns a way forward that only the run's parent can take:
// it records, under an added decision whose title opens title, why the red-first check does not apply.
func parentRecordAsk(title string) string {
	return fmt.Sprintf("send your parent `lym creel post --parent --expect-reply \"<text>\"` asking it to record that with "+
		"`lym loom decision add` under a title opening %q and naming why, then end your turn.", title)
}

// redFirstAskParent closes the way forward of a failed red-first run that the diff need not have caused.
const redFirstAskParent = "When nothing in the diff causes it, name the failure to your parent with " +
	"`lym creel post --parent --expect-reply \"<text>\"`, then end your turn."
