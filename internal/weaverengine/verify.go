// verify.go holds the plan-level verify, the verify fixer's spawn and the run's summary record.
// It also declares RunDeps, the seams the row's producer is told.

package weaverengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// verifySite labels the plan-level verify's runs in the running marker.
const verifySite = "weaver verify"

// VerifyGateName names the plan-level verify in the gate spans a row records for it.
const VerifyGateName = "verify"

// verifyFixerWayForward opens the findings of a failed plan-level verify.
const verifyFixerWayForward = "Weaver hands this failure to a verify fixer, which fixes it and commits; Weaver then runs the verify again."

// fixCommitPrefix opens the subject of every commit a verify fixer makes.
const fixCommitPrefix = "fix:"

// VerifyFunc runs command for site and returns its result.
type VerifyFunc func(site verifytree.Site, command string) (verifytree.Result, error)

// RunDeps is everything the row's producer is told.
// A nil Verify, DropPass or Clock takes the production value,
// and a nil DriftAmendments, ParentBranch, MergeParent or Deliver is legal.
// Run refuses any other nil seam as a wiring error naming the field.
type RunDeps struct {
	Geom Geometry
	// Config is the loaded weaver.yaml.
	Config Config
	// Ladder holds one resolved choice per rung of the config's ladder.
	Ladder []shuttleengine.ModelChoice
	// Batcher forms the batches from the remaining cards.
	Batcher batcher.Batcher
	// Gate is the row's own gate entries, which every batch attempt's gate spec ends with.
	Gate shuttleengine.GateSpec
	// DriftGate names the entry of Gate that checks the code's drift, empty when the row carries none.
	// An attempt may report NEEDS_PARENT with a need naming `lym drift amend` while that entry fails.
	// It then ends with no further re-prompt,
	// and its stop waits for the parent's drift amendment.
	// A pass_on_cap entry never ends an attempt this way.
	DriftGate string
	// DriftAmendments returns one text per amendment the run's parent recorded to the drift expectation, oldest first.
	// nil reads none.
	DriftAmendments func() ([]string, error)
	// Runner starts, probes and stops the batch strands.
	Runner StrandRunner
	// Fixer spawns, waits on and stops the plan-level verify fixers.
	Fixer gatefixer.Fixer
	// Reed answers strand liveness for a resume.
	Reed shuttleengine.ReedOps
	// Verify runs the plan-level verify.
	// Nil takes the production verify, run over the geometry's paths.
	Verify VerifyFunc
	// DropPass removes a command's entry from the verified-tree record.
	// Nil takes the production removal over the geometry's paths.
	DropPass func(command string) error
	// CommitRecords commits Weaver's run directory and the plan directory.
	CommitRecords func(msg string) error
	// RecordsHead returns the records repository's head, recorded at the run's first begin.
	RecordsHead func() (string, error)
	// ParentBranch names the parent branch a clean merge-in comes from.
	ParentBranch ParentBranchFunc
	// MergeParent merges the parent branch for a batch attempt's gate and for the plan-level verify.
	// It is used when the run's only failures are budget findings, some naming a landing the branch lacks.
	// It takes only a conflict-free merge.
	// Nil merges nothing.
	MergeParent verifytree.ParentMerge
	// Deliver sends a strand the decision entries recorded since it began whose headings delivered lacks.
	// It returns the headings it sent.
	// Nil sends nothing.
	Deliver func(strandName string, delivered []string) ([]string, error)
	// LanguageSkills are the hub's language skills, loaded after the implementer role's own.
	LanguageSkills []string
	// Rename is the hub's rename tools and the checks that run before a batch's attempts.
	Rename RenameTooling
	// FrictionDir is the friction directory, empty when friction capture is off.
	FrictionDir string
	// ReentryStep is the step that re-enters the run.
	// An empty one means the default re-entry step.
	ReentryStep string
	// RowName is the name of the recipe row the run serves, which every batch and fixer session records as its kind.
	// Empty for a run no row drives.
	RowName string
	// Clock stamps attempts.
	// Nil takes the wall clock.
	Clock runplan.Clock
}

// verify returns the told verify seam, or the production one.
func (d RunDeps) verify() VerifyFunc {
	if d.Verify != nil {
		return d.Verify
	}
	paths := verifytree.NewPaths(d.Geom.PaneCwd, d.Geom.VerifyDir)
	return func(site verifytree.Site, command string) (verifytree.Result, error) {
		return verifytree.Verify(context.Background(), paths, site, command)
	}
}

// dropPass returns the told entry-removal seam, or the production one.
func (d RunDeps) dropPass() func(command string) error {
	if d.DropPass != nil {
		return d.DropPass
	}
	paths := verifytree.NewPaths(d.Geom.PaneCwd, d.Geom.VerifyDir)
	return func(command string) error { return verifytree.RemovePass(paths, command) }
}

// driftAmendments returns what the told amendments seam reads,
// and none when no seam was told.
func (d RunDeps) driftAmendments() ([]string, error) {
	if d.DriftAmendments == nil {
		return nil, nil
	}
	return d.DriftAmendments()
}

// attemptTimeout returns the bound of one batch attempt's strand, from the config's attempt timeout in minutes.
func (d RunDeps) attemptTimeout() time.Duration {
	return time.Duration(d.Config.AttemptTimeoutMin) * time.Minute
}

// clock returns the told clock, or the wall clock.
func (d RunDeps) clock() runplan.Clock {
	if d.Clock != nil {
		return d.Clock
	}
	return wallClock{}
}

// wallClock is the production clock.
type wallClock struct{}

// Now returns the current time.
func (wallClock) Now() time.Time { return time.Now() }

// verifyOutcome is the result of one plan-level verify evaluation.
type verifyOutcome struct {
	// Passed reports that the verify passed, on its first run or its rerun.
	Passed bool
	// Flaky lists the identities that failed on the first run of a verify whose rerun passed.
	Flaky []string
	// Findings is the failure rendered for a fixer, or the halt's reason.
	// It is empty when the verify passed.
	Findings string
	// Report is the failure's record, and the zero value when the verify passed or halted.
	Report runplan.VerifyGateReport
	// Halts reports that no fixer can mend the verify, so the row stops on Findings.
	// The verify judged no code, or its only failures are test packages over their time budget, cost or test count.
	// It also halts when its rerun too was refused before any run failed, or failed on a resource shortage alone.
	// A parent merge that moves HEAD's tree is verified before such a budget halt.
	Halts bool
}

// runVerify runs the hub's verify gate call through the verify seam under the geometry's pause hold.
// A failure is rerun once, and a pass on the rerun is a pass whose failing identities are flaky.
// A timeout, a dirty tree, an unjudged run and a budget-only run are not rerun.
// A failure whose budget findings stand beside other failures is rerun.
// When that rerun passes, the first run's budget findings are left as a budget-only result,
// and any verified-tree entry of the call is dropped, so the verify runs again after a stop.
// An unjudged run halts with no fixer, and so does a rerun whose failure no source edit can fix.
// A budget-only result that names a landing the branch lacks first merges the parent once.
// A merge that moves HEAD's tree verifies again, and without one a budget-only result halts with no fixer.
// A failure writes the verify-failure record and returns its findings.
// Each run of the verify appends one gate span to spans.
func runVerify(deps RunDeps, st *State, evaluation int, spans *[]shuttleengine.GateSpan) (verifyOutcome, error) {
	return verifyOnce(deps, st, evaluation, spans, true)
}

// haltOnBudget settles res, a budget-only result: it halts, unless mayMerge is set and a parent merge can help.
// flaky holds the identities already found flaky in this evaluation.
func haltOnBudget(deps RunDeps, st *State, evaluation int, spans *[]shuttleengine.GateSpan, res verifytree.Result, mayMerge bool, flaky []string) (verifyOutcome, error) {
	if !mayMerge || deps.MergeParent == nil || res.BudgetBaselinesBehind == "" {
		return verifyOutcome{Halts: true, Findings: budgetFindings(res)}, nil
	}
	moved, note, err := verifytree.MergeForBaselines(deps.Geom.WorktreeRoot, verifySite, evaluation, deps.MergeParent)
	if err != nil {
		return verifyOutcome{}, fmt.Errorf("weaver: plan-level verify: %w", err)
	}
	note = strings.TrimSpace(note)
	if !moved {
		return verifyOutcome{Halts: true, Findings: budgetFindings(res) + "\n\n" + note}, nil
	}
	again, err := verifyOnce(deps, st, evaluation, spans, false)
	if err != nil {
		return verifyOutcome{}, err
	}
	if again.Passed {
		again.Flaky = append(flaky, again.Flaky...)
		return again, nil
	}
	again.Findings += "\n\n" + note
	return again, nil
}

// passedVerify returns the outcome of a verify that passed, with flaky as its Flaky identities.
// A pass with a log updates the verified-tree record.
// It records the changed tests left unrun when the log names any;
// otherwise it removes the tests the log shows as passed.
// A call whose log names none may not have looked for any.
// A test that ran only in a tier skipped as already green is not in the log, so it stays listed.
// A skipped pass leaves the record as it is.
func passedVerify(deps RunDeps, res verifytree.Result, flaky []string) (verifyOutcome, error) {
	if res.Status == verifytree.StatusPassed && res.Log != "" {
		output, err := readVerifyLog(res.Log)
		if err != nil {
			return verifyOutcome{}, err
		}
		if len(gateslot.UnrunTestLines(output)) > 0 {
			err = verifytree.RecordUnrunTests(deps.Geom.VerifyDir, res.Log)
		} else {
			err = verifytree.DropRunTests(deps.Geom.WorktreeRoot, deps.Geom.VerifyDir, res.Log)
		}
		if err != nil {
			return verifyOutcome{}, fmt.Errorf("weaver: plan-level verify: %w", err)
		}
	}
	return verifyOutcome{Passed: true, Flaky: flaky}, nil
}

// verifyOnce is one evaluation of the plan-level verify, which merges the parent only when mayMerge is set.
func verifyOnce(deps RunDeps, st *State, evaluation int, spans *[]shuttleengine.GateSpan, mayMerge bool) (verifyOutcome, error) {
	if deps.Geom.GateConfig == nil {
		return verifyOutcome{}, errors.New("weaver: the geometry carries no gate config reader; way forward: the CLI layer must set Geometry.GateConfig")
	}
	cfg, err := deps.Geom.GateConfig()
	if err != nil {
		return verifyOutcome{}, fmt.Errorf("weaver: read the gate config for the plan-level verify: %w", err)
	}
	call, err := cfg.GateCall(deps.Config.VerifyGate)
	if err != nil {
		return verifyOutcome{}, err
	}

	verify := timedVerify(deps.verify(), deps.clock(), spans)
	site := verifytree.Site{Label: verifySite, Attempt: evaluation, Hold: deps.Geom.VerifyHold, GateConfig: deps.Geom.GateConfig}
	res, err := verify(site, call)
	if err != nil {
		return verifyOutcome{}, fmt.Errorf("weaver: plan-level verify: %w", err)
	}
	if res.Status == verifytree.StatusPassed || res.Status == verifytree.StatusSkipped {
		return passedVerify(deps, res, nil)
	}

	var flaky []string
	if verdict := res.Verdict(); verdict == verifytree.VerdictFailed || verdict == verifytree.VerdictNoExit {
		first := res
		firstOutput, err := readVerifyLog(res.Log)
		if err != nil {
			return verifyOutcome{}, err
		}
		for _, failure := range runplan.ParseVerifyRun(firstOutput, false) {
			flaky = append(flaky, failure.ID)
		}
		res, err = verify(site, call)
		if err != nil {
			return verifyOutcome{}, fmt.Errorf("weaver: plan-level verify rerun: %w", err)
		}
		if res.Status == verifytree.StatusPassed || res.Status == verifytree.StatusSkipped {
			if first.BudgetFindings == "" {
				return passedVerify(deps, res, flaky)
			}
			if err := deps.dropPass()(call); err != nil {
				return verifyOutcome{}, fmt.Errorf("weaver: plan-level verify: drop the rerun's pass: %w", err)
			}
			res = first.CarriedBudget()
		}
	}

	switch res.Verdict() {
	case verifytree.VerdictUnjudged:
		return verifyOutcome{Halts: true, Findings: unjudgedFindings(res)}, nil
	case verifytree.VerdictBudgetOnly:
		return haltOnBudget(deps, st, evaluation, spans, res, mayMerge, flaky)
	}
	report := runplan.VerifyGateReport{Attempt: evaluation, Cap: len(deps.Ladder), Command: call, Fixer: "verify fixer"}
	if res.Status == verifytree.StatusDirty {
		report.Dirty = res.Dirty
	} else {
		output, err := readVerifyLog(res.Log)
		if err != nil {
			return verifyOutcome{}, err
		}
		if cause := unfixableCause(res, output); cause != "" {
			return verifyOutcome{Halts: true, Findings: unfixableFindings(res, cause)}, nil
		}
		report = failureReport(call, evaluation, len(deps.Ladder), res, gateslot.WithoutBudgetLines(output))
		report.Fixer = "verify fixer"
		report.Hint, err = cardHint(deps, st, report.Failures)
		if err != nil {
			return verifyOutcome{}, err
		}
	}
	if err := runplan.WriteVerifyGateReport(runplan.VerifyGateReportPath(deps.Geom.RunDir), report); err != nil {
		return verifyOutcome{}, err
	}
	return verifyOutcome{Findings: runplan.RenderVerifyGateFindings(report, verifyFixerWayForward), Report: report}, nil
}

// spentFixersCause words the stop of a verify that still fails as report says after the last fixer the run may start.
// ran counts the verify fixers whose strand was recorded as started, over every call.
// The cause leaves out the output tails and ends with the log path,
// so that the path outlasts the bound on a stop's cause.
// Only a failure that names neither a test nor a step keeps the end of its log tail.
func spentFixersCause(ran int, report runplan.VerifyGateReport) string {
	logPath := report.LogPath
	report.LogPath = ""
	if len(report.Failures) > 0 || report.TimedOut != "" || report.FailedStep != "" {
		report.LogTail = ""
	} else if cut := len(report.LogTail) - causeExcerptBytes; cut > 0 {
		report.LogTail = "..." + strings.ToValidUTF8(report.LogTail[cut:], "")
	}
	report.Failures = slices.Clone(report.Failures)
	for i := range report.Failures {
		report.Failures[i].Tail = ""
	}
	cause := fmt.Sprintf("every verify fixer is spent (%d ran) and the verify still does not pass. %s", ran, runplan.RenderVerifyGateFailure(report))
	if logPath != "" {
		cause += "Full log: " + logPath
	}
	return cause
}

// timedVerify returns verify wrapped to append one gate span to spans per call, measured on clock.
func timedVerify(verify VerifyFunc, clock runplan.Clock, spans *[]shuttleengine.GateSpan) VerifyFunc {
	return func(site verifytree.Site, command string) (verifytree.Result, error) {
		start := clock.Now()
		res, err := verify(site, command)
		*spans = append(*spans, shuttleengine.GateSpan{Kind: shuttleengine.GateSpanGate, Start: start, End: clock.Now()})
		return res, err
	}
}

// cardHint names the cards whose commits touched a failing package, from the batches' card trails.
// A failing package maps to a directory through the worktree's go.mod only on a hub whose row narrows by Go packages.
// An unreadable gate config gives no module path.
// A card's changed paths are those changed since its batch started and not changed again after its commit.
func cardHint(deps RunDeps, st *State, failures []runplan.VerifyFailure) ([]string, error) {
	if len(failures) == 0 {
		return nil, nil
	}
	var shas, labels []string
	starts := map[string]string{}
	numbers := make([]int, 0, len(st.Batches))
	for number := range st.Batches {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	for _, number := range numbers {
		bs := st.Batches[number]
		if bs == nil {
			continue
		}
		for _, sha := range bs.CardSHAs {
			shas = append(shas, sha)
			labels = append(labels, fmt.Sprintf("%02d-%s", number, bs.Slug))
			starts[sha] = bs.StartSHA
		}
	}
	repo := gitrepo.New(deps.Geom.WorktreeRoot)
	changedPaths := func(sha string) ([]string, error) {
		since, err := repo.ChangedFilesSince(starts[sha])
		if err != nil {
			return nil, err
		}
		after, err := repo.ChangedFilesSince(sha)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(since, func(path string) bool { return slices.Contains(after, path) }), nil
	}
	modulePath := ""
	if gateCfg, err := deps.Geom.GateConfig(); err == nil {
		modulePath = impactset.HubModulePath(gateCfg.ExtrasView().Language(), deps.Geom.WorktreeRoot)
	}
	return runplan.CardHint(modulePath, failures, shas, labels, changedPaths)
}

// fixerStore adapts the run's state to the gate fixer's store, for the fixer with one number.
type fixerStore struct {
	st     *State
	number int
}

// Live returns the newest fixer record that is set and not terminal,
// and nil when there is none.
func (s *fixerStore) Live() (*gatefixer.Record, error) {
	for i := len(s.st.Fixers) - 1; i >= 0; i-- {
		if rec := s.st.Fixers[i].Record; rec != nil && rec.Status == "" {
			return rec, nil
		}
	}
	return nil, nil
}

// Save sets rec as the record of the fixer state the store's number names.
func (s *fixerStore) Save(rec *gatefixer.Record) error {
	for _, fixer := range s.st.Fixers {
		if fixer.Number == s.number {
			fixer.Record = rec
			return nil
		}
	}
	return fmt.Errorf("weaver: no fixer %d is recorded to hold the strand %s", s.number, rec.StrandGUID)
}

// Discard clears the record of the fixer state the store's number names when it is the record of guid.
func (s *fixerStore) Discard(guid string) error {
	for _, fixer := range s.st.Fixers {
		if fixer.Number == s.number && fixer.Record != nil && fixer.Record.StrandGUID == guid {
			fixer.Record = nil
		}
	}
	return nil
}

// fixerSpec renders the launch of one plan-level verify fixer.
// Its prompt is the verify fixer body inside the shared fixer frame, told the findings and the journal path.
// It runs on its rung's choice within the config's fixer timeout.
// It carries no shuttle gates, since the verify's rerun judges it.
func fixerSpec(deps RunDeps, st *State, fixer *FixerState, findings string) (gatefixer.Spec, error) {
	if fixer.Rung < 0 || fixer.Rung >= len(deps.Ladder) {
		return gatefixer.Spec{}, fmt.Errorf("weaver: fixer %d names rung %d, but the ladder holds %d rung(s)", fixer.Number, fixer.Rung+1, len(deps.Ladder))
	}
	reportPath, err := filepath.Abs(runplan.VerifyGateReportPath(deps.Geom.RunDir))
	if err != nil {
		return gatefixer.Spec{}, fmt.Errorf("weaver: resolve the verify-failure report path: %w", err)
	}
	replyPath, err := filepath.Abs(fixer.ReplyPath)
	if err != nil {
		return gatefixer.Spec{}, fmt.Errorf("weaver: resolve fixer %d's reply path: %w", fixer.Number, err)
	}
	patternChanges, err := discussionparser.DeclaredPatternChanges(deps.Geom.DecisionRecordPath)
	if err != nil {
		return gatefixer.Spec{}, fmt.Errorf("weaver: read the declared PATTERN changes for fixer %d: %w", fixer.Number, err)
	}
	engine := deps.Runner.EngineName(deps.Ladder[fixer.Rung])
	prompt, err := gatefixer.RenderPrompt(gatefixer.PromptInputs{
		StencilsDir: deps.Geom.StencilsDir,
		Engine:      engine,
		BodyStencil: verifyFixBodyStencil,
		BodyValues: map[string]string{
			"findings":      findings,
			"journal_path":  JournalPath(deps.Geom.RunDir),
			"plan_dir":      deps.Geom.PlanDir,
			"worktree_root": deps.Geom.WorktreeRoot,
		},
		ReportPath:     reportPath,
		ReplyPath:      replyPath,
		AnchorPath:     deps.Geom.PaneCwd,
		RepoRoot:       deps.Geom.WorktreeRoot,
		PatternChanges: patternChanges,
		ParentName:     deps.Geom.ParentName,
		NotePath:       friction.NotePath(deps.FrictionDir, fmt.Sprintf("weaver-verify-fix-%d", fixer.Number)),
		Timeout:        time.Duration(deps.Config.FixerTimeoutMin) * time.Minute,
	})
	if err != nil {
		return gatefixer.Spec{}, err
	}
	return gatefixer.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ReportPath:   reportPath,
		ReplyPath:    replyPath,
		Role:         gatefixer.RoleVerifyFixer,
		RowName:      deps.RowName,
		ModelChoice:  deps.Ladder[fixer.Rung],
		Skills:       deps.LanguageSkills,
		Segment:      segmentcolor.Weaver,
		Timeout:      time.Duration(deps.Config.FixerTimeoutMin) * time.Minute,
	}, nil
}

// writeSummary writes `summary.md` in Weaver's run directory, in the shared final-summary format.
// It opens with the plan's title, or `Weaver run` when the plan overview has none.
// Then it lists each batch with its status and attempt count.
// Under each batch it names the files changed outside its targets and its `Pattern-Departure:` trailers.
// Either list reads `none` when empty.
// A batch that built a target with another signature than its card declared adds a line naming each such change.
// When flaky is not empty, it adds `## Integration suite triage`.
// When a verify fixer was recorded, it adds `## Verify gate fixes` with each fixer's findings.
// The fixers' `fix:` commits and departure lines follow, those made before a later batch included.
func writeSummary(deps RunDeps, st *State, flaky []string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n## Batches\n\n", readPlanTitle(deps.Geom.PlanDir))
	numbers := make([]int, 0, len(st.Batches))
	for number := range st.Batches {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	for _, number := range numbers {
		bs := st.Batches[number]
		if bs == nil {
			continue
		}
		attempts := 0
		for _, attempt := range st.Attempts {
			if attempt.Batch == number {
				attempts++
			}
		}
		fmt.Fprintf(&b, "- `%02d-%s`: %s after %d attempt(s)\n", number, bs.Slug, bs.Status, attempts)
		var deviations, departures, signatureChanges []string
		if bs.Digest != nil {
			for _, file := range bs.Digest.Deviations {
				deviations = append(deviations, "`"+file+"`")
			}
			departures = bs.Digest.Departures
			for _, change := range bs.Digest.SignatureChanges {
				signatureChanges = append(signatureChanges, signatureChangeText(change))
			}
		}
		fmt.Fprintf(&b, "  - Files changed outside its targets: %s\n", textOrNone(strings.Join(deviations, ", ")))
		fmt.Fprintf(&b, "  - Pattern departures: %s\n", textOrNone(strings.Join(departures, "; ")))
		if len(signatureChanges) > 0 {
			fmt.Fprintf(&b, "  - Signature changes: %s\n", strings.Join(signatureChanges, "; "))
		}
	}

	if len(flaky) > 0 {
		b.WriteString("\n## Integration suite triage\n\nThe plan-level verify failed once and passed on its rerun, so these identities are flaky:\n\n")
		for _, id := range flaky {
			fmt.Fprintf(&b, "- `%s`\n", id)
		}
	}

	if len(st.Fixers) > 0 {
		b.WriteString("\n## Verify gate fixes\n\n")
		for _, fixer := range st.Fixers {
			fmt.Fprintf(&b, "- Fixer %d on rung %d, ending %s, was given:\n\n```\n%s\n```\n\n", fixer.Number, fixer.Rung+1, fixer.Outcome, strings.TrimSpace(fixer.Findings))
		}
		commits, err := fixCommitLines(deps, st)
		if err != nil {
			return err
		}
		for _, line := range append(slices.Clone(st.FixCommits), commits...) {
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}

	path := summaryparser.Path(deps.Geom.RunDir)
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("weaver: write %s: %w", path, err)
	}
	return nil
}

// fixCommitLines returns one line per `fix:` commit above the last batch's end commit, and each departure line.
func fixCommitLines(deps RunDeps, st *State) ([]string, error) {
	if st.LastEnd == "" {
		return nil, nil
	}
	git := deps.Geom.git()
	head, err := git.HeadSHA(deps.Geom.WorktreeRoot)
	if err != nil {
		return nil, err
	}
	entries, err := git.CommitLog(deps.Geom.WorktreeRoot, st.LastEnd, head)
	if err != nil {
		return nil, fmt.Errorf("weaver: read the fixers' commits for the summary: %w", err)
	}
	var lines []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Subject, fixCommitPrefix) {
			lines = append(lines, fmt.Sprintf("`%s` %s", entry.SHA, entry.Subject))
		}
		lines = append(lines, entry.DepartureLines()...)
	}
	return lines, nil
}

// readPlanTitle returns the title heading of the plan's overview,
// or a fixed title when it has none.
func readPlanTitle(planDir string) string {
	data, err := os.ReadFile(filepath.Join(planDir, runplan.PlanOverviewFile))
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if title, ok := strings.CutPrefix(line, "# "); ok && strings.TrimSpace(title) != "" {
				return strings.TrimSpace(title)
			}
		}
	}
	return "Weaver run"
}
