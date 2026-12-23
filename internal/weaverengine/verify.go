// verify.go holds the plan-level verify Weaver's Done rests on, the verify fixer's spawn and the run's summary record.
// RunDeps, the seams the row's producer is told, is declared here for its first user.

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
	"github.com/Knatte18/loomyard/internal/secretpath"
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

// VerifyFunc runs command through the verified-tree record for site and returns its result.
type VerifyFunc func(site verifytree.Site, command string) (verifytree.Result, error)

// RunDeps is everything the row's producer is told.
// A nil Verify or Clock takes the production value, and a nil Deliver, ParentBranch or SecretPaths is legal.
// Run refuses any other nil seam as a wiring error naming the field.
type RunDeps struct {
	// Geom is the told geometry.
	Geom Geometry
	// Config is the loaded weaver.yaml.
	Config Config
	// Ladder is the resolved rung choices, one per rung of Config.Ladder.
	Ladder []shuttleengine.ModelChoice
	// Batcher forms the batches from the remaining cards.
	Batcher batcher.Batcher
	// Gate is the row's own gate entries, which every batch attempt's gate spec ends with.
	Gate shuttleengine.GateSpec
	// DriftGate names the entry of Gate that checks the code's drift, empty when the row carries none.
	// An attempt may report NEEDS_PARENT with a need naming `lym drift amend` while that entry fails.
	// It then ends with no further re-prompt, and its stop waits for the parent's drift amendment.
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
	// Verify runs the plan-level verify; nil takes verifytree.Verify over the geometry's paths.
	Verify VerifyFunc
	// DropPass removes a command's entry from the verified-tree record;
	// nil takes verifytree.RemovePass over the geometry's paths.
	DropPass func(command string) error
	// CommitRecords commits Weaver's run directory and the plan directory.
	CommitRecords func(msg string) error
	// RecordsHead returns the records repository's head, recorded at the run's first begin.
	RecordsHead func() (string, error)
	// ParentBranch names the parent branch a clean merge-in comes from.
	ParentBranch ParentBranchFunc
	// SecretPaths loads the matcher of the secret files a batch's commits must not add.
	// Run loads it once per call; nil matches the shipped patterns alone.
	SecretPaths func() (secretpath.Matcher, error)
	// secrets is what SecretPaths loaded.
	secrets secretpath.Matcher
	// MergeParent merges the parent branch for the plan-level verify.
	// The verify calls it when its only failures are cost findings judged against baselines the branch lacks.
	// It takes a conflict-free merge alone, since the head checks accept no other; nil merges nothing.
	MergeParent verifytree.ParentMerge
	// Deliver sends a strand the decision entries recorded since it began whose headings delivered lacks.
	// It returns the headings it sent; nil sends nothing.
	Deliver func(strandName string, delivered []string) ([]string, error)
	// LanguageSkills are the hub's language skills, loaded after the implementer role's own.
	LanguageSkills []string
	// Rename is the hub's rename tools, which the batch prompt lists, and the checks that run before a batch's attempts.
	Rename RenameTooling
	// FrictionDir is the friction directory, empty when friction capture is off.
	FrictionDir string
	// ReentryStep is the step that re-enters the run, and an empty one means defaultReentryStep.
	ReentryStep string
	// RowName is the name of the recipe row the run serves, which every batch and fixer session records as its kind.
	// Empty for a run no row drives.
	RowName string
	// Clock stamps attempts; nil takes the wall clock.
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

// driftAmendments returns what the told amendments seam reads, and none when no seam was told.
func (d RunDeps) driftAmendments() ([]string, error) {
	if d.DriftAmendments == nil {
		return nil, nil
	}
	return d.DriftAmendments()
}

// attemptTimeout returns the bound of one batch attempt's strand, from `weaver.attempt_timeout_min`.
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

func (wallClock) Now() time.Time { return time.Now() }

// verifyOutcome is the result of one plan-level verify evaluation.
type verifyOutcome struct {
	// Passed reports that the verify passed, on its first run or its rerun.
	Passed bool
	// Flaky lists the identities that failed on the first run of a verify whose rerun passed.
	Flaky []string
	// Findings is the failure rendered for a fixer, or the halt's reason; empty when the verify passed.
	Findings string
	// Report is the failure's record, and the zero value when the verify passed or halted.
	Report runplan.VerifyGateReport
	// Halts reports that no fixer can mend the verify, so the row stops on Findings:
	// it judged no code, by a runner crash, a memory pressure stop, a farm fault or a gate config refusal;
	// or it lost its prebuilt binary, or its only failures are test packages over their time budget, cost or test count.
	Halts bool
}

// runVerify runs the hub's verify gate call through the verify seam under the geometry's pause hold.
// A failure is rerun once, and a pass on the rerun is a pass whose failing identities are flaky.
// A timeout, a dirty tree, an unjudged run and a budget-only run are not rerun,
// and an unjudged or budget-only run halts with no fixer.
// A failure whose budget findings stand beside other failures is rerun.
// A rerun that passes halts on the first run's budget findings alone.
// It first drops the call's verified-tree entry the pass wrote, so the verify runs again after the stop.
// A failure writes the verify-failure record and returns its findings.
// A budget-only result judged against baselines the branch lacks first merges the parent once,
// and a merge that moves HEAD's tree verifies again.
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

// passedVerify returns the outcome of a verify that passed as res says, with the identities in flaky.
// A pass that ran the call replaces the record of changed tests left unrun when its log names some.
// Otherwise it only takes the tests its log shows as passed off the record.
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
	site := verifytree.Site{Label: verifySite, Attempt: evaluation, Hold: deps.Geom.VerifyHold}
	res, err := verify(site, call)
	if err != nil {
		return verifyOutcome{}, fmt.Errorf("weaver: plan-level verify: %w", err)
	}
	if res.Status == verifytree.StatusPassed || res.Status == verifytree.StatusSkipped {
		return passedVerify(deps, res, nil)
	}

	var flaky []string
	if res.Status == verifytree.StatusFailed && !res.TimedOut && !res.Unjudged() && !res.BudgetOnly() {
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

	if res.Unjudged() {
		return verifyOutcome{Halts: true, Findings: unjudgedFindings(res)}, nil
	}
	if res.BudgetOnly() {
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
		report = failureReport(call, evaluation, len(deps.Ladder), res, gateslot.WithoutBudgetLines(output))
		report.Fixer = "verify fixer"
		report.Hint, err = cardHint(deps, st, report.Failures)
		if err != nil {
			return verifyOutcome{}, err
		}
	}
	if err := runplan.WriteVerifyGateReport(runplan.VerifyGateReportPath(deps.Geom.ReportsDir), report); err != nil {
		return verifyOutcome{}, err
	}
	return verifyOutcome{Findings: runplan.RenderVerifyGateFindings(report, verifyFixerWayForward), Report: report}, nil
}

// spentFixersCause words the stop of a verify that still fails as report says after the last fixer the run may start.
// ran counts the verify fixers whose strand was recorded as started, over every call.
// It leaves out the output tails and puts the log path last, so that the path outlasts the bound on a stop's cause.
func spentFixersCause(ran int, report runplan.VerifyGateReport) string {
	logPath := report.LogPath
	report.LogPath = ""
	report.LogTail = ""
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
// A card's changed paths are the paths that differ between its batch's start and HEAD but not between its end and HEAD,
// so a path a later batch changed again is not attributed to it.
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
		modulePath = impactset.HubModulePath(gateCfg.Language(), deps.Geom.WorktreeRoot)
	}
	return runplan.CardHint(modulePath, failures, shas, labels, changedPaths)
}

// fixerStore adapts State.Fixers to gatefixer.Store for the fixer number it holds.
type fixerStore struct {
	st     *State
	number int
}

// Live returns the newest fixer record that is set and not terminal, and nil when there is none.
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

// fixerSpec renders the launch of one plan-level verify fixer.
// Its prompt is the verify fixer body behind gatefixer's cold frame, told the findings and the journal path.
// It runs on its rung's choice under weaver.fixer_timeout_min and carries no shuttle gates:
// Weaver's re-run of the verify judges it.
func fixerSpec(deps RunDeps, st *State, fixer *FixerState, findings string) (gatefixer.Spec, error) {
	if fixer.Rung < 0 || fixer.Rung >= len(deps.Ladder) {
		return gatefixer.Spec{}, fmt.Errorf("weaver: fixer %d names rung %d, but the ladder holds %d rung(s)", fixer.Number, fixer.Rung+1, len(deps.Ladder))
	}
	reportPath, err := filepath.Abs(runplan.VerifyGateReportPath(deps.Geom.ReportsDir))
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

// writeSummary writes summary.md in Weaver's run directory in the shared final-summary format.
// It opens with a title naming the task, then lists the batches with their outcomes.
// Under each batch it names the files the batch changed outside its targets and its `Pattern-Departure:` trailers.
// Either list reads `none` when it is empty.
// A batch that built a target with another signature than its card declared adds a line naming each such change.
// When flaky is non-empty it adds `## Integration suite triage`.
// When a verify fixer ran it adds `## Verify gate fixes` with each fixer's findings.
// The fixers' `fix:` commits and departure lines follow them, those made before a later batch included.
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

// readPlanTitle returns the title heading of the plan's overview, or a fixed title when it has none.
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
