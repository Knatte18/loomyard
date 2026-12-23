// verifygate.go implements NewVerifyGate, the must-pass gate on Master's strand.
// It holds a webster run's done until the hub's `webster` gate passes on the committed tree.
// A failure returns to Master as findings; Master fixes it through a fixer fork, or the cold fixer when escalated.

package websterengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

// verifyGateName names the gate entry Run adds to Master's spec; a `deps.Gate` entry may not carry this name.
const verifyGateName = "verify"

// verifyGateSite is the site label the gate's verify call writes to the running marker.
const verifyGateSite = "webster gate"

// verifyGateUnjudgedFindingsPrefix opens the findings of a verify that judged no code.
// verifyGateStuckReason reads that prefix to end the stuck reason in reentry alone.
const verifyGateUnjudgedFindingsPrefix = "The verify command judged no code"

// verifyGateBudgetFindingsPrefix opens the findings of a verify whose only failures are test packages over budget.
// verifyGateStuckReason reads that prefix to end the stuck reason in reentry alone.
const verifyGateBudgetFindingsPrefix = "The verify gate halts on a budget finding"

// VerifyGateNotes collects what a gate's evaluations observed that is not a failure:
// the failures that passed on rerun, each with its first run's log, and the commits made above the pre-fix head.
// It is applied after the gate's wait, so a flaky pass reaches the warnings, summary.md and a friction note,
// and the fixer's commits reach summary.md.
// It also holds the fixer the latest failure went to, which the re-prompt line names.
type VerifyGateNotes struct {
	frictionDir string

	mu      sync.Mutex
	flaky   []flakyFailure
	commits []CommitLogEntry
	fixer   string
}

// setFixer records fixer as the one the latest failure went to.
func (n *VerifyGateNotes) setFixer(fixer string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.fixer = fixer
}

// Fixer returns the fixer the latest failure went to, FixerFork before any failure.
func (n *VerifyGateNotes) Fixer() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.fixer == "" {
		return FixerFork
	}
	return n.fixer
}

// addCommits records entries, keeping each commit once by SHA in first-seen order.
func (n *VerifyGateNotes) addCommits(entries []CommitLogEntry) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, entry := range entries {
		found := false
		for _, have := range n.commits {
			found = found || have.SHA == entry.SHA
		}
		if !found {
			n.commits = append(n.commits, entry)
		}
	}
}

// FixCommits returns the recorded commits whose subject starts with `fix:` or that carry a departure, in first-seen order.
func (n *VerifyGateNotes) FixCommits() []CommitLogEntry {
	n.mu.Lock()
	defer n.mu.Unlock()
	var kept []CommitLogEntry
	for _, entry := range n.commits {
		if strings.HasPrefix(entry.Subject, "fix:") || len(entry.Departures) > 0 {
			kept = append(kept, entry)
		}
	}
	return kept
}

// addFlaky records failures, parsed from the first run's log, as flaky, skipping any identity already recorded.
func (n *VerifyGateNotes) addFlaky(failures []VerifyFailure, log string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, failure := range failures {
		found := false
		for _, have := range n.flaky {
			found = found || have.failure.ID == failure.ID
		}
		if !found {
			n.flaky = append(n.flaky, flakyFailure{failure: failure, log: log})
		}
	}
}

// flakyFailures returns the failures recorded as flaky, in first-seen order.
func (n *VerifyGateNotes) flakyFailures() []flakyFailure {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]flakyFailure(nil), n.flaky...)
}

// Apply writes the flaky failures into the summary.md under websterDir and a friction note.
// It returns the warnings that name them.
// It writes the flaky failures only when some were flaky, and returns no warnings otherwise.
// It then appends the fixer's commits to summary.md.
// The gate's wait precedes this call, so the section lands after Master's last rewrite of summary.md.
// The friction note is best-effort: a failed note is logged and never fails the run.
func (n *VerifyGateNotes) Apply(websterDir string) ([]string, error) {
	var warnings []string
	if flaky := n.flakyFailures(); len(flaky) > 0 {
		ids, commandLogs := splitFlaky(flaky)
		if err := AppendIntegrationTriage(websterDir, ids, commandLogs); err != nil {
			return nil, err
		}
		if err := writeTriageFrictionNote(n.frictionDir, flaky); err != nil {
			logger.Warn("websterengine: verify gate friction note not written", "cause", err)
		}
		warnings = triageWarnings(flaky)
	}
	if err := AppendVerifyGateFixCommits(websterDir, n.FixCommits()); err != nil {
		return nil, err
	}
	return warnings, nil
}

// AppendVerifyGateFixCommits appends a "Verify gate fix commits" section to the summary.md under websterDir:
// one bullet per `fix:` commit naming its SHA and subject;
// then one bullet per departure line of every commit in commits, a non-`fix:` commit's included.
// It appends nothing when no commit's subject starts with `fix:`.
func AppendVerifyGateFixCommits(websterDir string, commits []CommitLogEntry) error {
	var b strings.Builder
	var departures []string
	fixes := 0
	for _, commit := range commits {
		if strings.HasPrefix(commit.Subject, "fix:") {
			fixes++
			fmt.Fprintf(&b, "- `%s` %s\n", commit.SHA, commit.Subject)
		}
		departures = append(departures, commit.DepartureLines()...)
	}
	if fixes == 0 {
		return nil
	}
	for _, line := range departures {
		fmt.Fprintf(&b, "- %s\n", line)
	}
	section := "\n\n## Verify gate fix commits\n\nThe verify-gate fixers' commits above the pre-fix head, and the PATTERN departures their messages declare.\n\n" + b.String()
	return appendToSummary(websterDir, "verify gate fix commits", section)
}

// verifyGateSeams are the reads and runs the gate closure makes, injected so its logic is testable offline.
type verifyGateSeams struct {
	// outcome returns the outcome outcome.yaml names.
	outcome func() (string, error)
	// verifyCommand returns the hub's `webster` gate call over the whole tree, or the gate config's refusal.
	verifyCommand func() (string, error)
	// dirty returns the worktree's dirty paths.
	dirty func() ([]string, error)
	// head returns the worktree's HEAD commit.
	head func() (string, error)
	// fixRejection returns the first commit from base to HEAD that is not an acceptable fix commit, and why.
	fixRejection func(base string) (commit, reason string, err error)
	// commitsSince returns the commits from base to HEAD, oldest first.
	commitsSince func(base string) ([]string, error)
	// commitLog returns the non-merge first-parent commits from base to HEAD, oldest first, with their departures.
	commitLog func(base string) ([]CommitLogEntry, error)
	// verify runs the verify command through verifytree.
	verify func(site verifytree.Site, command string) (verifytree.Result, error)
	// dropPass removes command's entry from the verified-tree record.
	dropPass func(command string) error
	// readLog returns the content of the verify log at path.
	readLog func(path string) (string, error)
	// trail returns the card commit trail and its parallel NN-slug labels.
	trail func() (shas, labels []string, err error)
	// changedPaths returns the paths one commit changed.
	changedPaths func(sha string) ([]string, error)
	// modulePath returns the module path of the worktree's go.mod on a hub whose row narrows by Go packages.
	// It is empty on any other hub, when the worktree has no go.mod, or when the gate config does not read.
	modulePath func() string
	// earlierPreFix returns the pre-fix head an earlier run left that this run's fixes still start from, or "".
	earlierPreFix func() (string, error)
	// recordPreFix persists head as state.json's PreFixHead.
	recordPreFix func(head string) error
	// recordPass clears state.json's PreFixHead and, when fixedHead is set, records it with its fixedBase.
	recordPass func(fixedBase, fixedHead string) error
	// mergeForBaselines merges the parent branch once, nil when the run merges nothing.
	// moved reports that HEAD's tree changed, and note words the outcome.
	mergeForBaselines func(attempt int) (moved bool, note string, err error)
}

// NewVerifyGate returns the must-pass shuttleengine.Gate for Master's spec, and the notes to apply after the wait.
// geom is the told Geometry.
// attempts is the cap the entry's budget carries, shown in the findings.
// batches is the run's execution order, which orders the card hint.
// parentBranch lets a clean parent merge made while fixing pass the commit check.
// It is nil in standalone mode, where no merge is accepted.
// mergeParent is the told conflict-free merge of the parent branch, and nil merges nothing.
// frictionDir is where the flaky note goes, empty when friction is off.
// fixPromptPath is the absolute path of the verify-fix prompt, which the findings name in their way forward.
//
// At each arrival the closure does, in order:
// it passes without verifying when outcome.yaml names an outcome other than done;
// it fails with the dirty paths when the tree is not clean;
// once a pre-fix head is recorded, it fails `Terminal` on a merge above it other than a clean parent merge;
// otherwise it records those commits in the notes;
// it renders the hub's `webster` gate call over the whole tree from the told gate config;
// it returns the config's refusal as its error, which names `lym config gate`;
// otherwise it runs that call through verifytree.Verify, told geom.VerifyHold on the first run and the rerun alike;
// on a failure it reruns once, and a failure whose rerun passes is flaky and passes the gate.
// A run that timed out or hung, as classifyHang reads its log and exit code, is not re-run: it fails at once.
// A run judged no code when its result is a crash, a pressure stop, a farm fault, a config refusal or a lost binary:
// it fails `Terminal` at once, on the first run or the rerun, naming those runs,
// and no fixer gets it, no attempt is spent and no report is written.
// A run whose only failures are test packages over time, cost or test count fails `Terminal` the same way.
// Its findings name them.
// Findings judged against baselines the branch lacks first get one parent merge.
// A merge that moves HEAD's tree makes the gate arrive again at once on the merged tree.
// A merge that is refused, fails or leaves HEAD's tree as it was keeps the halt.
// The findings then close with what the merge did.
// A failure whose budget findings stand beside other failures is rerun.
// When the rerun passes, the gate fails `Terminal` on the first run's budget findings alone.
// It first drops the command's verified-tree entry the pass wrote, so the reentry runs the gate again.
// A failure that survives returns findings.
// The first failure of any kind records HEAD as the pre-fix head, unless the gate took over an earlier run's.
// Each failure goes to a fixer, which the report, the findings and the re-prompt line name.
// A failure that reaches attempts goes to the cold fixer.
// So does one that follows a fixer which added no commit above the pre-fix head.
// Once a failure goes cold, every later failure does.
// Every other failure goes to the fixer fork.
// Every failed evaluation writes the verify-gate report.
// Attempt and failure counts and the routing live in the closure for one shuttle run.
// The pre-fix head is persisted as state.json's PreFixHead when recorded.
// A later run's gate takes over the persisted one while it is on HEAD's history, no batch has landed above it,
// and every commit above it passes the commit check; otherwise it starts with none.
// A passing evaluation clears it;
// when HEAD has moved above the pre-fix head, the pass also records the two as state.json's FixedBase and FixedHead.
func NewVerifyGate(geom Geometry, attempts int, batches []batcher.Batch, parentBranch ParentBranchFunc, mergeParent verifytree.ParentMerge, frictionDir, fixPromptPath string) (shuttleengine.Gate, *VerifyGateNotes) {
	notes := &VerifyGateNotes{frictionDir: frictionDir}
	return newVerifyGate(geom.ReportsDir, attempts, notes, fixPromptPath, productionVerifyGateSeams(geom, batches, parentBranch, mergeParent)), notes
}

// productionVerifyGateSeams returns the reads and runs of a verify gate over geom's repository and hub.
func productionVerifyGateSeams(geom Geometry, batches []batcher.Batch, parentBranch ParentBranchFunc, mergeParent verifytree.ParentMerge) verifyGateSeams {
	paths := verifytree.NewPaths(geom.PaneCwd, geom.VerifyDir)
	seams := verifyGateSeams{
		outcome: func() (string, error) {
			o, err := parseOutcome(OutcomePath(geom.WebsterDir))
			if err != nil {
				return "", err
			}
			return o.Outcome, nil
		},
		verifyCommand: func() (string, error) {
			cfg, err := geom.GateConfig()
			if err != nil {
				return "", err
			}
			return cfg.GateCall("webster")
		},
		dirty: func() ([]string, error) { return geom.git().DirtyPaths(geom.WorktreeRoot) },
		head:  func() (string, error) { return geom.git().HeadSHA(geom.WorktreeRoot) },
		fixRejection: func(base string) (string, string, error) {
			return fixCommitRejection(geom.WorktreeRoot, base, parentBranch)
		},
		commitsSince: func(base string) ([]string, error) { return commitsSince(geom.WorktreeRoot, base) },
		commitLog: func(base string) ([]CommitLogEntry, error) {
			head, err := geom.git().HeadSHA(geom.WorktreeRoot)
			if err != nil {
				return nil, err
			}
			return geom.git().CommitLog(geom.WorktreeRoot, base, head)
		},
		verify: func(site verifytree.Site, command string) (verifytree.Result, error) {
			site.Hold = geom.VerifyHold
			return verifytree.Verify(context.Background(), paths, site, command)
		},
		dropPass: func(command string) error { return verifytree.RemovePass(paths, command) },
		readLog: func(path string) (string, error) {
			data, err := os.ReadFile(path)
			return string(data), err
		},
		trail: func() ([]string, []string, error) {
			st, err := LoadState(geom.WebsterDir, geom.ScratchDir)
			if err != nil || st == nil {
				return nil, nil, err
			}
			shas, labels := accumulatedCardSHAs(batches, st)
			return shas, labels, nil
		},
		changedPaths: func(sha string) ([]string, error) { return commitChangedPaths(geom.WorktreeRoot, sha) },
		modulePath: func() string {
			cfg, err := geom.GateConfig()
			if err != nil {
				return ""
			}
			return impactset.HubModulePath(cfg.Language(), geom.WorktreeRoot)
		},
		earlierPreFix: func() (string, error) { return earlierPreFixHead(geom, parentBranch) },
		recordPreFix:  func(head string) error { return setPreFixHead(geom, head) },
		recordPass: func(fixedBase, fixedHead string) error {
			return recordGatePass(geom, parentBranch, fixedBase, fixedHead)
		},
	}
	if mergeParent != nil {
		seams.mergeForBaselines = func(attempt int) (bool, string, error) {
			return verifytree.MergeForBaselines(geom.WorktreeRoot, verifyGateSite, attempt, mergeParent)
		}
	}
	return seams
}

// accumulatedCardSHAs walks batches in execution order and collects the CardSHAs of every terminal batch.
// Each SHA gets a matching "NN-slug" label.
// The two slices run in parallel: they let a failure name the cards that touched a failing package.
// A batch with no persisted record contributes nothing;
// the case should not arise once every batch is confirmed terminal-done, so it is handled rather than assumed.
func accumulatedCardSHAs(batches []batcher.Batch, st *State) (shas, labels []string) {
	for _, b := range batches {
		number, slug := runplan.BatchIdentity(b)
		bs, ok := st.Batches[number]
		if !ok || bs == nil {
			continue
		}
		for _, sha := range bs.CardSHAs {
			shas = append(shas, sha)
			labels = append(labels, fmt.Sprintf("%02d-%s", number, slug))
		}
	}
	return shas, labels
}

// setPreFixHead sets state.json's PreFixHead to head.
func setPreFixHead(geom Geometry, head string) error {
	return mutateGateState(geom, func(st *State) bool {
		if st.PreFixHead == head {
			return false
		}
		st.PreFixHead = head
		return true
	})
}

// earlierPreFixHead returns state.json's PreFixHead while it still bounds the fixes made since it, and "" otherwise.
// It does while it is an ancestor of HEAD, the last recorded batch head is an ancestor of it,
// and every commit above it is a non-merge commit or a clean parent merge.
// A head with another merge above it would fail every later run's gate on that merge.
func earlierPreFixHead(geom Geometry, parentBranch ParentBranchFunc) (string, error) {
	st, err := LoadState(geom.WebsterDir, geom.ScratchDir)
	if err != nil || st == nil {
		return "", err
	}
	git := geom.git()
	facts := webstercore.EarlierPreFixFacts{Recorded: st.PreFixHead != ""}
	lastBatchHead := ""
	for {
		switch webstercore.StepEarlierPreFix(facts) {
		case webstercore.EarlierReadExists:
			exists := git.SHAExists(geom.WorktreeRoot, st.PreFixHead)
			facts.Exists = &exists
		case webstercore.EarlierReadOnHead:
			head, err := git.HeadSHA(geom.WorktreeRoot)
			if err != nil {
				return "", err
			}
			onHead, err := git.IsAncestor(geom.WorktreeRoot, st.PreFixHead, head)
			if err != nil {
				return "", err
			}
			facts.OnHead = &onHead
		case webstercore.EarlierReadBatchBases:
			bases, err := runplan.RunEvidenceBases(geom.runPlan(), &st.State)
			if err != nil {
				return "", err
			}
			missing := len(bases.Missing) > 0
			lastBatchHead = bases.Last
			facts.Missing, facts.HasLastBatch = &missing, lastBatchHead != ""
		case webstercore.EarlierReadAboveLastBatch:
			above, err := git.IsAncestor(geom.WorktreeRoot, lastBatchHead, st.PreFixHead)
			if err != nil {
				return "", err
			}
			facts.AboveLastBatch = &above
		case webstercore.EarlierReadRejection:
			commit, _, err := fixCommitRejection(geom.WorktreeRoot, st.PreFixHead, parentBranch)
			if err != nil {
				return "", err
			}
			rejected := commit != ""
			facts.Rejected = &rejected
		case webstercore.EarlierTakeOver:
			return st.PreFixHead, nil
		case webstercore.EarlierStartWithNone:
			return "", nil
		}
	}
}

// recordGatePass clears state.json's PreFixHead.
// When fixedHead is set, it records it as FixedHead and fixedBase as FixedBase.
// It keeps the earlier FixedBase when only clean parent merges, or nothing, lie from the earlier FixedHead to fixedBase.
func recordGatePass(geom Geometry, parentBranch ParentBranchFunc, fixedBase, fixedHead string) error {
	var walkErr error
	err := mutateGateState(geom, func(st *State) bool {
		facts := webstercore.GatePassFacts{
			RecordedPreFixHead: st.PreFixHead,
			RecordedFixedHead:  st.FixedHead,
			RecordedFixedBase:  st.FixedBase,
			FixedBase:          fixedBase,
			FixedHead:          fixedHead,
		}
		record := webstercore.RecordGatePass(facts)
		if record.WalkDue {
			_, err := walkParentMerges(geom.git(), geom.WorktreeRoot, st.FixedHead, fixedBase, "verify gate: earlier fixed head", parentBranch, headRefusal{})
			var mismatch headMismatchError
			switch {
			case errors.As(err, &mismatch):
				facts.Walk = webstercore.GatePassWalkMismatch
			case err != nil:
				walkErr = err
				facts.Walk = webstercore.GatePassWalkFailed
			default:
				facts.Walk = webstercore.GatePassWalkClean
			}
			record = webstercore.RecordGatePass(facts)
		}
		st.PreFixHead, st.FixedBase, st.FixedHead = "", record.FixedBase, record.FixedHead
		return record.Changed
	})
	return errors.Join(walkErr, err)
}

// mutateGateState loads state.json under the state-mutation lease and applies change,
// and it saves when change reports a change.
// Master is idle at a gate evaluation, so no bracket verb holds the lease then.
// A run with no state.json has nothing to record into and is left alone.
func mutateGateState(geom Geometry, change func(st *State) bool) error {
	lease, err := AcquireStateMutation(geom.ScratchDir)
	if err != nil {
		return err
	}
	defer func() { _ = lease.Release() }()
	st, err := LoadState(geom.WebsterDir, geom.ScratchDir)
	if err != nil {
		return err
	}
	if st == nil || !change(st) {
		return nil
	}
	return SaveState(geom.WebsterDir, geom.ScratchDir, st)
}

// newVerifyGate builds the gate closure over injected seams, which make its logic testable offline.
func newVerifyGate(reportsDir string, attempts int, notes *VerifyGateNotes, fixPromptPath string, s verifyGateSeams) shuttleengine.Gate {
	attempt := 0
	preFix := ""
	// readEarlier is set once the first done arrival has taken over an earlier run's pre-fix head.
	readEarlier := false
	reportPath := VerifyGateReportPath(reportsDir)
	failures := 0
	cold := false
	lastFixCommits := 0
	// command is the current arrival's verify command, empty until the arrival renders it.
	command := ""

	// fail records the pre-fix head on the first failure that finds none.
	// It routes the failure to a fixer, writes the report naming the arrival's verify command, and returns its findings.
	fail := func(report VerifyGateReport) (shuttleengine.GateResult, error) {
		failures++
		report.Command = command
		if preFix == "" {
			head, err := s.head()
			if err != nil {
				return shuttleengine.GateResult{}, err
			}
			if err := s.recordPreFix(head); err != nil {
				return shuttleengine.GateResult{}, err
			}
			preFix = head
		}
		fixCommits, err := s.commitsSince(preFix)
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		cold = webstercore.RouteFailure(cold, failures, attempts, len(fixCommits), lastFixCommits)
		lastFixCommits = len(fixCommits)
		report.Fixer = FixerFork
		if cold {
			report.Fixer = FixerCold
		}
		notes.setFixer(report.Fixer)
		report.Attempt = attempt
		report.Cap = attempts
		report.FixCommits = fixCommits
		if len(report.Failures) > 0 {
			shas, labels, err := s.trail()
			if err != nil {
				return shuttleengine.GateResult{}, err
			}
			report.Hint, err = runplan.CardHint(s.modulePath(), report.Failures, shas, labels, s.changedPaths)
			if err != nil {
				return shuttleengine.GateResult{}, err
			}
		}
		if err := WriteVerifyGateReport(reportPath, report); err != nil {
			return shuttleengine.GateResult{}, err
		}
		logger.Warn("websterengine: verify gate failed", "attempt", attempt, "cap", attempts, "dirty", len(report.Dirty), "failures", len(report.Failures))
		return shuttleengine.GateResult{Passed: false, Findings: renderVerifyGateFindings(report, fixPromptPath)}, nil
	}

	// pass clears the persisted pre-fix head and returns a passing result.
	// When fixes moved HEAD above the pre-fix head, it also records both as the fixed range.
	pass := func() (shuttleengine.GateResult, error) {
		fixedHead := ""
		if preFix != "" {
			head, err := s.head()
			if err != nil {
				return shuttleengine.GateResult{}, err
			}
			fixedHead = webstercore.FixedHeadOnPass(preFix, head)
		}
		if err := s.recordPass(preFix, fixedHead); err != nil {
			return shuttleengine.GateResult{}, err
		}
		return shuttleengine.GateResult{Passed: true}, nil
	}

	// readOutput returns the verify log of res without its budget lines,
	// so a fixer handed any part of the log never sees a budget finding.
	readOutput := func(res verifytree.Result) (string, error) {
		output, err := s.readLog(res.Log)
		if err != nil {
			return "", fmt.Errorf("websterengine: read verify log %s: %w", res.Log, err)
		}
		return gateslot.WithoutBudgetLines(output), nil
	}

	// failTimedOut fails the gate for res, a verify that outlived its timeout.
	// A hang is not flakiness, so it is never rerun.
	failTimedOut := func(res verifytree.Result) (shuttleengine.GateResult, error) {
		output, err := readOutput(res)
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		return fail(VerifyGateReport{TimedOut: res.Detail, LogPath: res.Log, LogTail: runplan.LogTail(output)})
	}

	// failHung fails the gate for res, a failed verify whose output classifyHang read as a hang.
	// A hang is not flakiness, so it is never rerun.
	failHung := func(res verifytree.Result, output string, hang verifyHang) (shuttleengine.GateResult, error) {
		return fail(VerifyGateReport{
			Failures:       runplan.ParseVerifyRun(output, false),
			LogPath:        res.Log,
			LogTail:        runplan.LogTail(output),
			Hang:           hang.Matched,
			HangStacks:     hang.Stacks,
			WatchdogWindow: hang.Window,
		})
	}

	// failUnjudged fails the gate terminally for res, a verify that judged no code.
	// No change to the code mends it, so no fixer gets it and it is never rerun.
	failUnjudged := func(res verifytree.Result) shuttleengine.GateResult {
		logger.Warn("websterengine: verify gate judged no code, so no fixer runs", "attempt", attempt, "detail", res.Detail, "log", res.Log)
		findings := fmt.Sprintf("%s, as its %s: %s. No change to the code mends it, so no fixer runs and the run stops here; before it runs again, note that %s; output: %s.", verifyGateUnjudgedFindingsPrefix, res.UnjudgedStop(), res.Detail, res.UnjudgedAdvice(), res.Log)
		return shuttleengine.GateResult{Passed: false, Terminal: true, Findings: findings}
	}

	// arrive runs one arrival; mayMerge lets a budget-only result behind its baselines merge the parent and arrive again.
	var arrive func(mayMerge bool) (shuttleengine.GateResult, error)

	// haltBudget fails the gate terminally for res, closing the findings with note.
	// The note closes them, since the stuck reason reads their opening.
	haltBudget := func(res verifytree.Result, note string) shuttleengine.GateResult {
		logger.Warn("websterengine: verify gate's only failures are test packages over their time budget, cost baseline or test count, so no fixer runs", "attempt", attempt, "packages", res.BudgetFindings, "log", res.Log)
		findings := fmt.Sprintf("%s: the verify command's %s. No rerun or fixer mends it, so the run stops here; way forward: %s; output: %s.", verifyGateBudgetFindingsPrefix, res.BudgetStop(), res.BudgetAdvice(), res.Log)
		if note != "" {
			findings += "\n\n" + strings.TrimSpace(note)
		}
		return shuttleengine.GateResult{Passed: false, Terminal: true, Findings: findings}
	}

	// failBudget ends the arrival for res, a verify with no failure but test packages over budget.
	// Cutting tests to meet a time is the writer's design call, so no fixer gets it and it is never rerun.
	// Findings judged against baselines the branch lacks first get one parent merge and one more arrival.
	failBudget := func(res verifytree.Result, mayMerge bool) (shuttleengine.GateResult, error) {
		if !mayMerge || s.mergeForBaselines == nil || res.BudgetBaselinesBehind == "" {
			return haltBudget(res, ""), nil
		}
		moved, note, err := s.mergeForBaselines(attempt)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("websterengine: verify gate: %w", err)
		}
		if !moved {
			return haltBudget(res, note), nil
		}
		// The merge commit is no fixer's, so it must not read as one the latest fixer added.
		if preFix != "" {
			lastFixCommits++
		}
		again, err := arrive(false)
		if err != nil || again.Passed {
			return again, err
		}
		again.Findings += "\n\n" + strings.TrimSpace(note)
		return again, nil
	}

	// readArrival makes the reads due before a verify.
	// It returns the arrival's result when the gate ends without verifying, and nil when the verify is due.
	readArrival := func() (*shuttleengine.GateResult, error) {
		outcome, err := s.outcome()
		if err != nil {
			// An unreadable outcome file is mapMasterDone's to report, not a verify failure to spend an attempt on.
			logger.Warn("websterengine: verify gate could not read outcome.yaml, passing without verifying", "cause", err)
		}
		facts := webstercore.VerifyArrivalFacts{Done: err == nil && outcome == outcomeDone, EarlierRead: readEarlier}
		rejectReason := ""
		for {
			facts.PreFixHead = preFix
			switch webstercore.StepVerifyArrival(facts) {
			case webstercore.ArrivalPassUnverified:
				return &shuttleengine.GateResult{Passed: true}, nil
			case webstercore.ArrivalReadEarlierPreFix:
				earlier, err := s.earlierPreFix()
				if err != nil {
					return nil, err
				}
				preFix, readEarlier = earlier, true
				facts.EarlierRead = true
			case webstercore.ArrivalReadDirtyPaths:
				dirty, err := s.dirty()
				if err != nil {
					return nil, err
				}
				facts.Dirty, facts.DirtyRead = dirty, true
			case webstercore.ArrivalFailDirtyPaths:
				result, err := fail(VerifyGateReport{Dirty: facts.Dirty})
				return &result, err
			case webstercore.ArrivalReadRejection:
				commit, reason, err := s.fixRejection(preFix)
				if err != nil {
					return nil, err
				}
				facts.Rejected, rejectReason = &commit, reason
			case webstercore.ArrivalFailRejectedCommit:
				findings := fmt.Sprintf("Commit %s, made above the pre-fix head %s, is neither a non-merge commit nor a clean merge of the parent branch: %s.", *facts.Rejected, preFix, rejectReason)
				return &shuttleengine.GateResult{Passed: false, Terminal: true, Findings: findings}, nil
			case webstercore.ArrivalRunVerify:
				if preFix != "" {
					entries, err := s.commitLog(preFix)
					if err != nil {
						return nil, err
					}
					notes.addCommits(entries)
				}
				return nil, nil
			}
		}
	}

	// judgedRun is one verify run's result with the choice over it.
	// output and hang are set only when the choice needed the run's log.
	type judgedRun struct {
		res    verifytree.Result
		choice webstercore.VerifyRunChoice
		output string
		hang   verifyHang
	}

	// judge chooses over res, reading its log only when the choice asks for it.
	judge := func(res verifytree.Result, rerun, firstBudget bool) (judgedRun, error) {
		run := judgedRun{res: res}
		facts := webstercore.VerifyRunFacts{
			Passed:     res.Status == verifytree.StatusPassed,
			Skipped:    res.Status == verifytree.StatusSkipped,
			Dirty:      res.Status == verifytree.StatusDirty,
			TimedOut:   res.TimedOut,
			Unjudged:   res.Unjudged(),
			BudgetOnly: res.BudgetOnly(),
		}
		run.choice = webstercore.ChooseAfterVerifyRun(facts, rerun, firstBudget)
		if run.choice != webstercore.RunReadLog {
			return run, nil
		}
		output, err := readOutput(res)
		if err != nil {
			return judgedRun{}, err
		}
		hang, hung := classifyHang(res, output)
		facts.Hung = &hung
		run.output, run.hang = output, hang
		run.choice = webstercore.ChooseAfterVerifyRun(facts, rerun, firstBudget)
		return run, nil
	}

	// failRun fails the gate for a run whose choice names what failed it.
	// mayMerge lets a budget-only run behind its baselines merge the parent and arrive again.
	failRun := func(run judgedRun, mayMerge bool) (shuttleengine.GateResult, error) {
		switch run.choice {
		case webstercore.RunFailDirty:
			return fail(VerifyGateReport{Dirty: run.res.Dirty})
		case webstercore.RunFailTimedOut:
			return failTimedOut(run.res)
		case webstercore.RunFailUnjudged:
			return failUnjudged(run.res), nil
		case webstercore.RunFailBudget:
			return failBudget(run.res, mayMerge)
		case webstercore.RunFailHung:
			return failHung(run.res, run.output, run.hang)
		}
		return shuttleengine.GateResult{}, fmt.Errorf("websterengine: verify gate: no failure for run choice %d", run.choice)
	}

	arrive = func(mayMerge bool) (shuttleengine.GateResult, error) {
		attempt++
		command = ""

		ended, err := readArrival()
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		if ended != nil {
			return *ended, nil
		}

		command, err = s.verifyCommand()
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("websterengine: verify gate: %w", err)
		}

		site := verifytree.Site{Label: verifyGateSite, Attempt: attempt}
		res, err := s.verify(site, command)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("websterengine: verify gate: %w", err)
		}
		run, err := judge(res, false, false)
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		switch run.choice {
		case webstercore.RunPass:
			return pass()
		case webstercore.RunRerun:
		default:
			return failRun(run, mayMerge)
		}

		first := runplan.ParseVerifyRun(run.output, false)
		firstRes := res
		res, err = s.verify(site, command)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("websterengine: verify gate: %w", err)
		}
		rerun, err := judge(res, true, firstRes.BudgetFindings != "")
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		switch rerun.choice {
		case webstercore.RunFlakyPass, webstercore.RunFailFirstBudget:
			notes.addFlaky(first, firstRes.Log)
			ids, commandLogs := splitFlaky(notes.flakyFailures())
			if len(ids) > 0 {
				logger.Warn("websterengine: verify gate failures passed on rerun", "flaky", strings.Join(ids, ", "))
			}
			if len(commandLogs) > 0 {
				logger.Warn("websterengine: verify command failure passed on rerun", "verify_command_failed", strings.Join(commandLogs, ", "))
			}
			if rerun.choice == webstercore.RunFailFirstBudget {
				if err := s.dropPass(command); err != nil {
					return shuttleengine.GateResult{}, fmt.Errorf("websterengine: verify gate: drop the rerun's pass: %w", err)
				}
				return failBudget(firstRes.CarriedBudget(), mayMerge)
			}
			return pass()
		case webstercore.RunFail:
		default:
			return failRun(rerun, mayMerge)
		}
		report := VerifyGateReport{Failures: runplan.ParseVerifyRun(rerun.output, false), LogPath: res.Log, ExitCode: res.ExitCode}
		if len(report.Failures) == 1 && report.Failures[0].Kind == FailureKindOpaque {
			// A failure that names no test, such as a build error or the gate tool's own error, is shown by its output alone.
			report.Failures = nil
			report.LogTail = runplan.LogTail(rerun.output)
		}
		return fail(report)
	}
	return func() (shuttleengine.GateResult, error) { return arrive(true) }
}

// readVerifyGateReport reads the verify-gate report at path.
func readVerifyGateReport(path string) (VerifyGateReport, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return VerifyGateReport{}, fmt.Errorf("websterengine: read verify-gate report %s: %w", path, err)
	}
	var r VerifyGateReport
	if err := yaml.Unmarshal(data, &r); err != nil {
		return VerifyGateReport{}, fmt.Errorf("websterengine: verify-gate report %s: %w", path, err)
	}
	return r, nil
}

// verifyGateStuckReason is the one-line stuck reason of a done run whose verify gate did not pass.
// A Terminal failure, the rejection of a fixer commit, names the gate's own reason.
// It ends in the reset to the pre-fix head, then reentry.
// A Terminal unjudged verify names the gate's own reason and ends in reentry alone.
// So does a Terminal verify whose only failures are over a time budget.
// Neither has a fixer commit to reset.
// Otherwise it opens with the re-prompts the failing entry sent against its limit.
// When the run ended with re-prompts left, it says why.
// It then names the verify command and what failed, and ends in a way forward.
func verifyGateStuckReason(reportsDir string, gate *shuttleengine.GateOutcome, reentry string) string {
	if strings.HasPrefix(gate.Reason, verifyGateUnjudgedFindingsPrefix) || strings.HasPrefix(gate.Reason, verifyGateBudgetFindingsPrefix) {
		return "verify gate failed: " + oneLine(gate.Reason) + "; " + wayForwardSteps(reentry)
	}
	if gate.Reason != "" {
		return "verify gate failed: " + oneLine(gate.Reason) + "; " + wayForwardSteps("lym webster reset --to pre-fix", reentry)
	}
	reportPath := VerifyGateReportPath(reportsDir)
	report, err := readVerifyGateReport(reportPath)
	if err != nil {
		return fmt.Sprintf("verify gate did not pass after %d re-prompt(s); its report could not be read: %v; %s", failedEntryReprompts(gate), err, wayForwardSteps(reentry))
	}
	return verifyGateStuckLead(gate, report.Cap) + ": " + verifyGateStuckFailure(report, reportPath, reentry)
}

// verifyGateStuckLead opens the stuck reason of a verify gate that did not pass with no terminal reason.
// It counts the failing entry's re-prompts against limit, the entry's re-prompt budget.
// When the run ended with re-prompts left, it says why.
func verifyGateStuckLead(gate *shuttleengine.GateOutcome, limit int) string {
	sent := failedEntryReprompts(gate)
	switch {
	case gate.EndedEarly == "":
		return fmt.Sprintf("verify gate did not pass after %d of %d re-prompt(s)", sent, limit)
	case sent == 0:
		return fmt.Sprintf("verify gate failed its first check and the session was never re-prompted, since %s", gate.EndedEarly)
	default:
		return fmt.Sprintf("verify gate did not pass after %d of %d re-prompt(s) and the run ended with re-prompts left, since %s", sent, limit, gate.EndedEarly)
	}
}

// failedEntryReprompts returns the re-prompts the failed gate entry sent.
// It returns every entry's re-prompts when none is marked failed.
func failedEntryReprompts(gate *shuttleengine.GateOutcome) int {
	for _, entry := range gate.Entries {
		if entry.State == shuttleengine.GateEntryFailed {
			return entry.Attempts
		}
	}
	return gate.Attempts
}

// verifyGateStuckTextBytes bounds each piece of gate output a stuck reason quotes, so the one-line reason stays readable.
const verifyGateStuckTextBytes = 400

// verifyGateStuckFailure names what the report's failure was and ends in its way forward.
// A failed verify names its command, then the hang, the failing identities, the dirty paths or the timeout.
// A failure that named no identity says so.
// It quotes the tail of the command's output, or says the output was empty, since the gate itself may have erred.
// A run-level entry's failure names the entry and opens its findings.
// It names reportPath, the verify-gate report holding all of them.
// The drift entry's way forward closes with the parent's acceptance of the drift as the alternative to fixing it.
// After a CPU watchdog quit, the hang's own way forward replaces the general one.
func verifyGateStuckFailure(report VerifyGateReport, reportPath, reentry string) string {
	fixStep := fmt.Sprintf("read %s and commit a fix on the task branch", report.LogPath)
	var what, alternative string
	switch {
	case report.Entry != "":
		findings := oneLine(cutHead(report.Findings, verifyGateStuckTextBytes))
		if len(report.Findings) > verifyGateStuckTextBytes {
			findings += "… (cut; the full findings are in " + reportPath + ")"
		} else {
			findings += "; the full report is " + reportPath
		}
		what = fmt.Sprintf("the run-level %q entry failed: %s", report.Entry, findings)
		fixStep = fmt.Sprintf("fix what the %q entry's findings name and commit it on the task branch", report.Entry)
		if report.Entry == driftGateEntry {
			alternative = "; or, when the drift is the change the plan intends, the run's parent accepts it with `lym drift amend <slug> --entries <file>`, then runs `lym loom resume`"
		}
	case len(report.Dirty) > 0:
		what = "the worktree held uncommitted paths " + strings.Join(report.Dirty, ", ")
		fixStep = "commit or remove those paths on the task branch"
	case report.Hang != "":
		what = hangStuckReason(report, reentry)
		if report.WatchdogWindow != "" {
			return withCommand(report.Command, what)
		}
	case report.TimedOut != "":
		what = fmt.Sprintf("the verify command timed out (%s) and was not re-run, see %s", report.TimedOut, report.LogPath)
	case len(report.Failures) > 0:
		what = fmt.Sprintf("failing %s, see %s", strings.Join(failureIDs(report.Failures), ", "), report.LogPath)
	default:
		output := "its output was empty"
		if report.LogTail != "" {
			output = "output tail: " + oneLine(cutTail(report.LogTail, verifyGateStuckTextBytes))
		}
		what = fmt.Sprintf("the verify command exited with code %d and its output named no failing test, so the gate itself may have erred; %s; see %s",
			report.ExitCode, output, report.LogPath)
	}
	return withCommand(report.Command, what) + "; " + wayForwardSteps(fixStep, reentry) + alternative
}

// driftGateEntry is the run-level gate entry name a recipe gives the drift check.
const driftGateEntry = "drift"

// withCommand opens what with the verify command it failed under, and returns what alone when command is empty.
func withCommand(command, what string) string {
	if command == "" {
		return what
	}
	return fmt.Sprintf("`%s`: %s", command, what)
}

// cutHead returns s cut to its first limit bytes on a rune boundary.
func cutHead(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// cutTail returns s cut to its last limit bytes on a rune boundary.
func cutTail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	start := len(s) - limit
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// hangStuckReason describes a hang report for the stuck reason.
// It names the hang and that the command was not re-run.
// After a CPU watchdog quit it also names the window, the way forward and reentry.
func hangStuckReason(report VerifyGateReport, reentry string) string {
	what := fmt.Sprintf("the verify command was killed or exited with %s and was not re-run, see %s", report.Hang, report.LogPath)
	if report.HangStacks {
		what = fmt.Sprintf("the verify command hung (%s) and was not re-run; its goroutine stacks are in %s", report.Hang, report.LogPath)
	}
	if report.WatchdogWindow != "" {
		what += fmt.Sprintf("; the gate test's CPU watchdog quit a test binary busy for %s: if that package is CPU-bound but healthy, %s, then %s", report.WatchdogWindow, gateslot.BusyQuitWayForward, reentry)
	}
	return what
}

// oneLine collapses the line breaks of s into spaces, so a multi-line reason fits a one-line outcome.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
