// run_test.go pins Run's behavior:
// the batches it runs, the ladder it climbs, how it stops and how it ends the run.

package weaverengine_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// mustRun runs the fixture's deps and fails the test on an error.
func mustRun(t *testing.T, fx *runFixture) weaverengine.RunResult {
	t.Helper()
	result, err := weaverengine.Run(fx.deps)
	if err != nil {
		t.Fatalf("Run() error = %v; want nil", err)
	}
	return result
}

// requireDone fails the test unless result is done and fx's saved state records batches batches done.
func requireDone(t *testing.T, fx *runFixture, result weaverengine.RunResult, batches int) {
	t.Helper()
	done := 0
	for _, record := range fx.loadState().Batches {
		if record.Terminal && record.Status == runplan.DigestStatusDone {
			done++
		}
	}
	if result.Outcome != "done" || done != batches {
		t.Fatalf("Run() = %+v with %d batch(es) recorded done; want done after %d batch(es)", result, done, batches)
	}
}

// requireStuck fails the test unless result is stuck with a reason holding every want.
func requireStuck(t *testing.T, result weaverengine.RunResult, want ...string) {
	t.Helper()
	if result.Outcome != "stuck" {
		t.Fatalf("Run() = %+v; want stuck", result)
	}
	for _, w := range want {
		if !strings.Contains(result.StuckReason, w) {
			t.Errorf("stuck reason lacks %q:\n%s", w, result.StuckReason)
		}
	}
}

// requireSpentFixersStop fails the test unless result is the stop of a verify that fails TestBroken after its last fixer.
// The reason must hold spent, the failing identity and the log of the last verify run, and promise no further repair.
func requireSpentFixersStop(t *testing.T, fx *runFixture, result weaverengine.RunResult, spent string) {
	t.Helper()
	lastLog := filepath.Join(fx.verify.dir, fmt.Sprintf("verify-%d.log", len(fx.verify.calls)-1))
	requireStuck(t, result, "the plan-level verify stopped: "+spent, "example.test/pkg.TestBroken", "Full log: "+lastLog)
	for _, promise := range []string{"hands this failure", "runs the verify again", "may be re-prompted"} {
		if strings.Contains(result.StuckReason, promise) {
			t.Errorf("stuck reason promises a repair with %q after the last fixer:\n%s", promise, result.StuckReason)
		}
	}
}

// spanKinds returns the kind of each of result's verify spans, in order.
func spanKinds(result weaverengine.RunResult) []shuttleengine.GateSpanKind {
	var kinds []shuttleengine.GateSpanKind
	for _, span := range result.VerifySpans {
		kinds = append(kinds, span.Kind)
	}
	return kinds
}

// spanAt returns a verify span of kind between two minute marks counted from the fixture clock's start.
func spanAt(kind shuttleengine.GateSpanKind, startMin, endMin int64) shuttleengine.GateSpan {
	return shuttleengine.GateSpan{Kind: kind, Start: time.Unix(startMin*60, 0), End: time.Unix(endMin*60, 0)}
}

// readFile returns the content of path, or fails the test.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("AFailedRenameCheckStopsTheRowBeforeAnyStrand", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		plankit.Write(t, fx.deps.Geom.PlanDir, plankit.Plan{Approved: true, Language: "none", Framing: "A test plan.", Cards: []plankit.Card{
			{Number: 1, Slug: "one", Groups: []plankit.Group{{Label: "Rename", Targets: []string{"`sub#Foo` -> `plan:sub#Bar`"}}}},
		}})
		var ranFrom string
		fx.deps.Rename = weaverengine.RenameTooling{
			Tools:  []string{"rename Python symbols with rope"},
			Checks: []string{"import rope"},
			Run: func(_, dir string) (int, string, error) {
				ranFrom = dir
				return 1, "No module named 'rope'", nil
			},
		}

		result := mustRun(t, fx)

		requireStuck(t, result, "01-one", "`import rope`", "exited 1: No module named 'rope'", "make the rename tool run on this machine")
		if ranFrom != fx.deps.Geom.WorktreeRoot {
			t.Errorf("the rename check ran from %q; want the worktree root %q", ranFrom, fx.deps.Geom.WorktreeRoot)
		}
		if got := len(fx.runner.specs); got != 0 {
			t.Errorf("strands started = %d; want 0, since the check refuses before the first attempt", got)
		}
	})

	t.Run("ThreeCardPlanRunsTwoBatchesInOrderAndIsDone", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 2, "one", "two", "three")
		fx.deps.Gate = shuttleengine.GateSpec{{Name: "drift", Attempts: 1, Gate: func() (shuttleengine.GateResult, error) {
			return shuttleengine.GateResult{Passed: true}, nil
		}}}
		fx.runner.scripts = []attemptScript{{commit: true}, {commit: true}}

		result := mustRun(t, fx)

		requireDone(t, fx, result, 2)
		if got := len(fx.runner.specs); got != 2 {
			t.Fatalf("strands started = %d; want 2", got)
		}
		for i, spec := range fx.runner.specs {
			if spec.Model != "model-a" || spec.Role != weaverengine.BatchStrandRole || spec.PromptEngine != "claude" || spec.Timeout != 45*time.Minute {
				t.Errorf("strand %d = model %q role %q prompt engine %q timeout %v; want the first rung under role %q rendered for claude, bounded by attempt_timeout_min",
					i, spec.Model, spec.Role, spec.PromptEngine, spec.Timeout, weaverengine.BatchStrandRole)
			}
		}
		if got, want := spanKinds(result), []shuttleengine.GateSpanKind{shuttleengine.GateSpanGate}; !slices.Equal(got, want) {
			t.Errorf("verify spans = %v; want %v, one for the verify's one run", got, want)
		}
		for i := range 2 {
			if got, want := fx.runner.gateNames(i), []string{"batch", "drift"}; !slices.Equal(got, want) {
				t.Errorf("batch %d's gates = %v; want %v", i+1, got, want)
			}
		}
		if !strings.Contains(fx.runner.specs[0].Prompt, "`lym gate test --gate card --card 1-one --card 2-two`") {
			t.Errorf("the first batch's prompt lacks its gate call over its cards' own packages")
		}
		for i, spec := range fx.runner.specs {
			if strings.Contains(spec.Prompt, "--main-packages") {
				t.Errorf("batch %d's prompt names the main packages; only the plan-level verify runs them", i+1)
			}
		}

		wantCommits := []string{"weaver: batch 01-one", "weaver: batch 03-three", "weaver: run record"}
		if got := fx.commitMessages(); !slices.Equal(got, wantCommits) {
			t.Errorf("commits = %v; want %v", got, wantCommits)
		}
		st := fx.loadState()
		if st.PlanRecordsCommit != "records-head" {
			t.Errorf("PlanRecordsCommit = %q; want the first begin's records head", st.PlanRecordsCommit)
		}
		if st.Stop != nil {
			t.Errorf("Stop = %+v; want none after Done", st.Stop)
		}
		if outcome := readFile(t, weaverengine.OutcomePath(fx.deps.Geom.RunDir)); !strings.Contains(outcome, "outcome: done") {
			t.Errorf("outcome.yaml does not say done:\n%s", outcome)
		}
		summary := readFile(t, filepath.Join(fx.deps.Geom.RunDir, "summary.md"))
		if !strings.HasPrefix(summary, "# ") || strings.Contains(summary, "## Integration suite triage") || strings.Contains(summary, "## Verify gate fixes") {
			t.Errorf("summary.md = %q; want a title and no triage or fix section", summary)
		}
	})

	summaries := []struct {
		name string
		// outsideTargets lists the batch's findings of files changed outside its targets.
		outsideTargets []planindex.Finding
		// script is the batch's one attempt.
		script attemptScript
		// want is the batch's lines in summary.md.
		want string
	}{
		{
			name:   "NoneWhenTheBatchHasNone",
			script: attemptScript{commit: true},
			want:   "- `01-one`: done after 1 attempt(s)\n  - Files changed outside its targets: none\n  - Pattern departures: none\n",
		},
		{
			name:           "TheBatchsOwn",
			outsideTargets: []planindex.Finding{{File: "internal/y/extra.go"}, {File: "internal/y/more.go"}},
			script:         attemptScript{departure: "PATTERN-code-conventions — the literal is the test's own"},
			want: "- `01-one`: done after 1 attempt(s)\n" +
				"  - Files changed outside its targets: `internal/y/extra.go`, `internal/y/more.go`\n" +
				"  - Pattern departures: the attempt's work: PATTERN-code-conventions — the literal is the test's own\n",
		},
	}
	for _, tt := range summaries {
		t.Run("SummaryNamesEachBatchsDeviationsAndDepartures_"+tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRunFixture(t, 1, "one")
			fx.index.outsideTargets = tt.outsideTargets
			fx.runner.scripts = []attemptScript{tt.script}

			requireDone(t, fx, mustRun(t, fx), 1)

			if summary := readFile(t, filepath.Join(fx.deps.Geom.RunDir, "summary.md")); !strings.Contains(summary, tt.want) {
				t.Errorf("summary.md lacks the batch's lines %q:\n%s", tt.want, summary)
			}
		})
	}

	t.Run("SummaryNamesTheSignatureChangesOfEveryAttempt", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		change := func(target string) []runplan.ReportSignatureChange {
			return []runplan.ReportSignatureChange{{Target: target, Declared: "()", Built: "() error", Reason: "can fail"}}
		}
		fx.runner.scripts = []attemptScript{
			{report: runplan.Report{Status: runplan.ReportStatusFailed, SignatureChanges: change("a#F")}},
			{report: runplan.Report{SignatureChanges: change("a#G")}},
		}

		requireDone(t, fx, mustRun(t, fx), 1)

		want := "  - Signature changes: a#F: () -> () error (can fail); a#G: () -> () error (can fail)\n"
		if summary := readFile(t, filepath.Join(fx.deps.Geom.RunDir, "summary.md")); !strings.Contains(summary, want) {
			t.Errorf("summary.md lacks %q:\n%s", want, summary)
		}
	})

	t.Run("DroppedCreateTargetSkipsItsDoneCheck", func(t *testing.T) {
		t.Parallel()
		const target = "internal/x/one.go"
		fx := newRunFixture(t, 1, "one")
		fx.index.notDone = []planindex.Finding{{Check: "create-not-done", Card: "1-one", Severity: planindex.SeverityBlocking, Detail: target + " does not resolve"}}
		fx.index.notDoneTarget = target
		record := "## Decisions\n\n### Added after Discussion (parent, 2026-11-21): Drop it\n\nDecision: drop it.\nRationale: unneeded.\nDrops Create: `" + target + "`\n"
		if err := os.WriteFile(fx.deps.Geom.DecisionRecordPath, []byte(record), 0o644); err != nil {
			t.Fatal(err)
		}
		fx.runner.scripts = []attemptScript{{report: runplan.Report{Journal: "tried"}}}

		requireDone(t, fx, mustRun(t, fx), 1)

		if got := len(fx.runner.specs); got != 1 {
			t.Errorf("strands started = %d; want 1, the dropped target blocking no attempt", got)
		}
	})

	t.Run("BeginRecordsAreFixedAndLeaseIsReleased", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		start, _ := fx.git.HeadSHA("")
		fx.runner.scripts = []attemptScript{{report: runplan.Report{Status: runplan.ReportStatusFailed}}, {}}

		requireDone(t, fx, mustRun(t, fx), 1)

		st := fx.loadState()
		if got := st.Batches[1].StartSHA; got != start {
			t.Errorf("batch start = %q; want the HEAD before the first attempt %q", got, start)
		}
		if got := st.Batches[1].Cards; !slices.Equal(got, []string{"01-one"}) {
			t.Errorf("batch cards = %v; want [01-one]", got)
		}
		lease, acquired, err := lock.AcquireWriteLockWithin(filepath.Join(fx.deps.Geom.ScratchDir, "mutate.lock"), time.Second)
		if err != nil || !acquired {
			t.Fatalf("state-mutation lease after Run = acquired %v, %v; want it free", acquired, err)
		}
		_ = lease.Release()
	})

	t.Run("StaleRecordsAreRemovedAndDoneWritesThemAgain", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		geom := fx.deps.Geom
		if err := os.MkdirAll(geom.RunDir, 0o755); err != nil {
			t.Fatal(err)
		}
		outcomePath := weaverengine.OutcomePath(geom.RunDir)
		summaryPath := filepath.Join(geom.RunDir, "summary.md")
		for _, path := range []string{outcomePath, summaryPath} {
			if err := os.WriteFile(path, []byte("outcome: done\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		conflict := &runplan.PlanConflictError{Batch: 1, Cause: runplan.ConflictCausePlanDefect, Findings: []string{"stale"}}
		if err := runplan.WriteConflictRecord(runplan.ConflictDir(geom.AnchorRoot), conflict); err != nil {
			t.Fatal(err)
		}
		fx.runner.scripts = []attemptScript{{report: runplan.Report{Status: runplan.ReportStatusNeedsParent, Need: "grant a permission"}}}

		requireStuck(t, mustRun(t, fx), "grant a permission")

		for _, path := range []string{outcomePath, summaryPath, runplan.ConflictRecordPath(runplan.ConflictDir(geom.AnchorRoot))} {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("stat %s = %v; want it removed by the stuck call", path, err)
			}
		}

		fx.runner.scripts = append(fx.runner.scripts, attemptScript{})
		requireDone(t, fx, mustRun(t, fx), 1)
		for _, path := range []string{outcomePath, summaryPath} {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("stat %s = %v; want the Done return to write it", path, err)
			}
		}
	})

	t.Run("AFaultBeforeTheStrandStartsStopsTheRowAndCountsAsNoAttemptOrFixer", func(t *testing.T) {
		t.Parallel()
		breakGateConfig := func(fx *runFixture, answer func(read int) (gateslot.Config, error)) (repair func()) {
			healthy, reads := fx.deps.Geom.GateConfig, 0
			fx.deps.Geom.GateConfig = func() (gateslot.Config, error) {
				reads++
				return answer(reads)
			}
			return func() { fx.deps.Geom.GateConfig = healthy }
		}
		faults := []struct {
			name string
			// breakRun makes the next run fail before the strand under test starts, until repair is called.
			breakRun func(fx *runFixture) (repair func())
			want     []string
			// wantStarted is how many batch strands the broken run starts.
			wantStarted int
			wantFixers  []string
		}{
			{
				name: "PromptOverAGateConfigWithoutTheCardKey",
				breakRun: func(fx *runFixture) func() {
					return breakGateConfig(fx, func(int) (gateslot.Config, error) {
						cfg := testGateConfig()
						delete(cfg.Gates, "card")
						return cfg, nil
					})
				},
				want: []string{`gates holds no key "card"`, "lym config gate"},
			},
			{
				name: "GateSpecWhoseGateConfigReadFails",
				breakRun: func(fx *runFixture) func() {
					return breakGateConfig(fx, func(read int) (gateslot.Config, error) {
						if read > 1 {
							return gateslot.Config{}, errors.New("the gate config is unreadable")
						}
						return testGateConfig(), nil
					})
				},
				want: []string{"read the gate config for the batch gate", "the gate config is unreadable"},
			},
			{
				name: "VerifyFixerWhoseDecisionRecordIsUnreadable",
				breakRun: func(fx *runFixture) func() {
					for range 4 {
						fx.verify.scripts = append(fx.verify.scripts, verifyScript{failing: "TestBroken"})
					}
					healthy, record := fx.deps.Verify, fx.deps.Geom.DecisionRecordPath
					// The batch prompt reads the record too, so it breaks only once the verify runs.
					fx.deps.Verify = func(site verifytree.Site, command string) (verifytree.Result, error) {
						if err := os.MkdirAll(record, 0o755); err != nil {
							t.Errorf("make the decision record a directory: %v", err)
						}
						return healthy(site, command)
					}
					return func() {
						fx.deps.Verify = healthy
						if err := os.Remove(record); err != nil {
							t.Errorf("remove the unreadable decision record: %v", err)
						}
					}
				},
				want:        []string{"read the declared PATTERN changes for fixer 1"},
				wantStarted: 1,
				wantFixers:  []string{"done"},
			},
		}
		for _, tt := range faults {
			fx := newRunFixture(t, 1, "one")
			repair := tt.breakRun(fx)
			requireStuck(t, mustRun(t, fx), tt.want...)
			if len(fx.runner.specs) != tt.wantStarted || len(fx.fixer.specs) != 0 {
				t.Errorf("%s: %d batch strand(s) and %d fixer(s) started; want %d and none", tt.name, len(fx.runner.specs), len(fx.fixer.specs), tt.wantStarted)
			}

			repair()
			requireDone(t, fx, mustRun(t, fx), 1)
			st := fx.loadState()
			var attempts, fixers []string
			for _, attempt := range st.Attempts {
				attempts = append(attempts, attempt.Outcome)
			}
			for _, fixer := range st.Fixers {
				fixers = append(fixers, fixer.Outcome)
			}
			if !slices.Equal(attempts, []string{"done"}) || !slices.Equal(fixers, tt.wantFixers) {
				t.Errorf("%s: outcomes after the repair = attempts %v, fixers %v; want only started ones, [done] and %v", tt.name, attempts, fixers, tt.wantFixers)
			}
		}
	})

	t.Run("BuildSkewInABatchIsAnErrorCarryingTheSkew", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		skew := &configengine.NewerBuildError{ReconciledBy: "newer", Running: "running", Err: errors.New(`config key "gate.gates.card": unknown`)}
		fx.deps.Geom.GateConfig = func() (gateslot.Config, error) { return gateslot.Config{}, skew }

		result, err := weaverengine.Run(fx.deps)

		var newer *configengine.NewerBuildError
		if !errors.Is(err, weaverengine.ErrBuildSkew) || !errors.As(err, &newer) || result.Outcome != "" {
			t.Fatalf("Run() = %+v, %v; want no result and an error wrapping ErrBuildSkew and the config refusal", result, err)
		}
		if msg := err.Error(); !strings.Contains(msg, "batch 01-one stopped") || strings.Contains(msg, "fix what the stop names") {
			t.Errorf("Run() error = %q; want it to name the batch and carry no way forward but the skew's own", msg)
		}
		if got := len(fx.runner.specs); got != 0 {
			t.Errorf("strands started = %d; want none", got)
		}
	})

	failures := []struct {
		name string
		// first scripts the failing first attempt.
		first attemptScript
		// setup prepares the fixture's fakes, nil for a case that needs none prepared.
		setup func(fx *runFixture)
		// cause is what the failed attempt's recorded cause holds.
		cause string
		// journaled reports whether the first attempt's report parsed, so its journal entry is appended.
		journaled bool
		// journalReads is the reads list the journal holds, empty when the report lists none.
		journalReads string
	}{
		{
			name: "FailedReport",
			first: attemptScript{report: runplan.Report{
				Status:  runplan.ReportStatusFailed,
				Journal: "tried",
				Reads:   []runplan.ReportRead{{Path: "internal/a/a.go", Lines: "1-9", Holds: "the entry point"}},
			}},
			cause:        "reported status FAILED",
			journaled:    true,
			journalReads: "Reads:\n- `internal/a/a.go` lines 1-9: the entry point",
		},
		{name: "FailingGate", first: attemptScript{failGate: "batch", report: runplan.Report{Journal: "tried"}}, cause: "batch gate still failed", journaled: true},
		{name: "UncleanTree", first: attemptScript{dirty: []string{"x.go"}, report: runplan.Report{Journal: "tried"}}, cause: "uncommitted paths", journaled: true},
		{name: "TimeoutWithNoReport", first: attemptScript{noReport: true}, cause: "timed out"},
		{name: "UnparseableReport", first: attemptScript{rawReport: "status: [\n"}, cause: "does not parse"},
		{name: "HeadThatIsNotHEAD", first: attemptScript{commit: true, report: runplan.Report{HeadSHA: strings.Repeat("ab", 20), Journal: "tried"}}, cause: "is not the worktree's HEAD", journaled: true},
		{
			name:      "RejectedMerge",
			first:     attemptScript{commit: true, mergeOnTop: true, report: runplan.Report{Journal: "tried"}},
			setup:     func(fx *runFixture) { fx.git.rejection = "it adds content of its own" },
			cause:     "it adds content of its own",
			journaled: true,
		},
		{
			name:  "DoneCheckFinding",
			first: attemptScript{report: runplan.Report{Journal: "tried"}},
			setup: func(fx *runFixture) {
				finding := planindex.Finding{Check: "create-not-done", Card: "1-one", Severity: planindex.SeverityBlocking, Detail: "internal/x/one.go does not resolve"}
				fx.runner.onStart = func(index int) {
					fx.index.notDone = nil
					if index == 0 {
						fx.index.notDone = []planindex.Finding{finding}
					}
				}
			},
			cause:     "internal/x/one.go does not resolve",
			journaled: true,
		},
		{
			name:  "RemovedLaterTarget",
			first: attemptScript{report: runplan.Report{Journal: "tried"}},
			setup: func(fx *runFixture) {
				fx.index.removed = []planindex.Finding{{Check: "removed-target", Card: "2-two", Severity: planindex.SeverityBlocking, Detail: "pkg#Gone is removed"}}
			},
			cause:     "pkg#Gone is removed",
			journaled: true,
		},
	}
	for _, tt := range failures {
		t.Run("FailedAttemptClimbs_"+tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRunFixture(t, 1, "one")
			fx.deps.Ladder[1].Engine = shuttlefake.EngineName
			stencilkit.SeedEngineBlockCopies(t, fx.deps.Geom.StencilsDir, shuttlefake.EngineName)
			fx.runner.scripts = []attemptScript{tt.first, {}}
			if tt.setup != nil {
				tt.setup(fx)
			}

			requireDone(t, fx, mustRun(t, fx), 1)

			if got := len(fx.runner.specs); got != 2 {
				t.Fatalf("strands started = %d; want 2", got)
			}
			if fx.runner.specs[0].Model != "model-a" || fx.runner.specs[1].Model != "model-b" {
				t.Errorf("models = %q then %q; want the next rung's model for the second attempt", fx.runner.specs[0].Model, fx.runner.specs[1].Model)
			}
			if fx.runner.specs[0].PromptEngine != "claude" || fx.runner.specs[1].PromptEngine != shuttlefake.EngineName {
				t.Errorf("prompt engines = %q then %q; want %q then %q, each rung's own engine", fx.runner.specs[0].PromptEngine, fx.runner.specs[1].PromptEngine, "claude", shuttlefake.EngineName)
			}
			st := fx.loadState()
			first, second := st.Attempts[0], st.Attempts[1]
			if first.Outcome != "failed" || !strings.Contains(first.Cause, tt.cause) {
				t.Errorf("first attempt = %q %q; want failed with a cause holding %q", first.Outcome, first.Cause, tt.cause)
			}
			if second.Outcome != "done" || second.Number != 2 {
				t.Errorf("second attempt = %q number %d; want done, number 2", second.Outcome, second.Number)
			}
			if head, _ := fx.git.HeadSHA(""); st.LastEnd == "" || st.LastEnd != head {
				t.Errorf("last end = %q, HEAD = %q; want the end commit recorded", st.LastEnd, head)
			}
			if strings.Contains(fx.runner.specs[1].Prompt, "## Why this attempt exists\n\nnone") {
				t.Errorf("the second attempt's prompt tells it nothing of the failure")
			}
			if tt.name == "UncleanTree" {
				if !slices.Equal(first.Uncommitted, []string{"x.go"}) || !strings.Contains(fx.runner.specs[1].Prompt, "x.go") {
					t.Errorf("uncommitted paths = %v, second prompt lacks them: %v; want them recorded and told", first.Uncommitted, !strings.Contains(fx.runner.specs[1].Prompt, "x.go"))
				}
			}
			journal, _ := os.ReadFile(weaverengine.JournalPath(fx.deps.Geom.RunDir))
			if got := strings.Contains(string(journal), "## Batch 01-one, attempt 1"); got != tt.journaled {
				t.Errorf("journal holds attempt 1's entry = %v; want %v", got, tt.journaled)
			}
			if !strings.Contains(string(journal), tt.journalReads) {
				t.Errorf("journal = %q; want it to hold the reads list %q", journal, tt.journalReads)
			}
			wantCommits := []string{"weaver: batch 01-one", "weaver: batch 01-one", "weaver: run record"}
			if got := fx.commitMessages(); !slices.Equal(got, wantCommits) {
				t.Errorf("commits = %v; want each attempt's end committed: %v", got, wantCommits)
			}
			if !slices.Equal(fx.runner.stops, []string{first.StrandGUID}) {
				t.Errorf("stopped strands = %v; want the failed attempt's strand %q alone", fx.runner.stops, first.StrandGUID)
			}
		})
	}

	t.Run("AbbreviatedHeadAndCleanParentMergeAreRecordedDone", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one", "two")
		fx.runner.scripts = []attemptScript{{commit: true, abbreviate: true}, {commit: true, mergeOnTop: true}}

		requireDone(t, fx, mustRun(t, fx), 2)

		if got := len(fx.runner.specs); got != 2 {
			t.Errorf("strands started = %d; want each batch recorded by its first attempt", got)
		}
	})

	t.Run("ExhaustedLadderStopsNamingTheBatchAndAResetDiscardsTheAttemptsEdits", func(t *testing.T) {
		t.Parallel()
		h := newResetHarness(t)
		fx := h.fx
		// other.go is uncommitted before the run, so no attempt owns it.
		fx.git.dirty = []string{"other.go"}
		fx.runner.scripts = []attemptScript{
			{dirty: []string{"failed.go", "other.go"}, report: runplan.Report{Status: runplan.ReportStatusFailed, Journal: "tried"}},
			{dirty: []string{"gate.go", "other.go"}, failGate: "batch", report: runplan.Report{Journal: "tried"}},
			{dirty: []string{"timeout.go", "other.go"}, lateDirty: []string{"late.go"}, noReport: true},
		}

		result := mustRun(t, fx)

		geom := fx.deps.Geom
		requireStuck(t, result, "batch 01-one", filepath.Join(geom.RunDir, "state.json"), "01-one-a3.yaml", weaverengine.JournalPath(geom.RunDir), "re-step the row")
		if result.VerifySpans != nil {
			t.Errorf("verify spans = %v; want none for a call that stopped before the verify", result.VerifySpans)
		}
		if got := len(fx.runner.specs); got != 3 {
			t.Errorf("strands started = %d; want one per rung", got)
		}
		st := fx.loadState()
		if st.Stop == nil || st.Stop.Kind != "batch" || st.Stop.Batch != 1 || st.Stop.Rung != 2 {
			t.Errorf("Stop = %+v; want a batch stop on batch 1 at rung 2", st.Stop)
		}
		if _, err := os.Stat(weaverengine.OutcomePath(geom.RunDir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat outcome.yaml = %v; want none for a stuck run", err)
		}

		h.dirty = []string{"failed.go", "gate.go", "late.go", "timeout.go"}
		if _, err := weaverengine.Reset(h.deps, false); err != nil {
			t.Fatalf("Reset() error = %v; want the attempts' own edits accepted", err)
		}
		if len(h.moves) != 1 || !slices.Equal(h.moves[0].own, h.dirty) {
			t.Errorf("moves = %v; want one that owns %v", h.moves, h.dirty)
		}
	})

	t.Run("FailedAttemptsClimbToTheThirdRungWhichRecordsTheBatchDone", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		failed := attemptScript{report: runplan.Report{Status: runplan.ReportStatusFailed, Journal: "tried"}}
		fx.runner.scripts = []attemptScript{failed, failed, {commit: true}}

		requireDone(t, fx, mustRun(t, fx), 1)

		var models []string
		for _, spec := range fx.runner.specs {
			models = append(models, spec.Model)
		}
		if want := []string{"model-a", "model-b", "model-c"}; !slices.Equal(models, want) {
			t.Fatalf("models = %v; want one attempt per rung %v", models, want)
		}
		if want := "Attempt 2, on rung 2, ended failed: the attempt reported status FAILED"; !strings.Contains(fx.runner.specs[2].Prompt, want) {
			t.Errorf("the third attempt's prompt lacks the second attempt's failure %q", want)
		}
		st := fx.loadState()
		if third := st.Attempts[2]; third.Number != 3 || third.Rung != 2 || third.Outcome != "done" {
			t.Errorf("third attempt = number %d rung %d %q; want number 3 on rung 2, done", third.Number, third.Rung, third.Outcome)
		}
		if st.Stop != nil || st.Batches[1].Status != runplan.DigestStatusDone {
			t.Errorf("Stop = %+v, batch status %q; want no stop and the batch done", st.Stop, st.Batches[1].Status)
		}
	})

	losses := []struct {
		name string
		// script is each lost attempt.
		script attemptScript
		// cause is what each lost attempt's recorded cause holds.
		cause string
	}{
		{"WaitError", attemptScript{dirty: []string{"x.go"}, dieAfterStart: true}, "waiting on the strand failed"},
		{"StrandDiedBeforeItsReport", attemptScript{dirty: []string{"x.go"}, paneDies: true}, "the strand died before it wrote its report"},
	}
	for _, tt := range losses {
		t.Run("LostStrandRetriesOnceOnTheSameRungThenClimbs_"+tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRunFixture(t, 1, "one")
			fx.runner.scripts = []attemptScript{tt.script, tt.script, {}}

			requireDone(t, fx, mustRun(t, fx), 1)

			var models []string
			for _, spec := range fx.runner.specs {
				models = append(models, spec.Model)
			}
			if want := []string{"model-a", "model-a", "model-b"}; !slices.Equal(models, want) {
				t.Errorf("models = %v; want the loss retried on its rung, then the second loss climbed: %v", models, want)
			}
			st := fx.loadState()
			for i, attempt := range st.Attempts[:2] {
				if attempt.Outcome != "lost" || attempt.Number != i+1 || !strings.Contains(attempt.Cause, tt.cause) {
					t.Errorf("attempt %d = number %d %q %q; want lost with its own number and a cause holding %q", i+1, attempt.Number, attempt.Outcome, attempt.Cause, tt.cause)
				}
				if !slices.Equal(attempt.Uncommitted, tt.script.dirty) {
					t.Errorf("attempt %d uncommitted paths = %v; want %v", i+1, attempt.Uncommitted, tt.script.dirty)
				}
			}
		})
	}

	t.Run("StartFailureIsALoss", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.runner.scripts = []attemptScript{{startErr: errors.New("no pane")}, {}}
		fx.git.dirty = []string{"other.go"}

		requireDone(t, fx, mustRun(t, fx), 1)

		st := fx.loadState()
		if got := st.Attempts[0].Uncommitted; len(got) != 0 {
			t.Errorf("uncommitted paths = %v; want none, since no strand ran to leave them", got)
		}
		if st.Attempts[0].Outcome != "lost" || !strings.Contains(st.Attempts[0].Cause, "no pane") || fx.runner.specs[1].Model != "model-a" {
			t.Errorf("first attempt = %q %q, second model %q; want a lost start retried on the same rung", st.Attempts[0].Outcome, st.Attempts[0].Cause, fx.runner.specs[1].Model)
		}
	})

	t.Run("DeliveredHeadingWrittenDuringAnAttemptSurvivesItsEnd", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.runner.scripts = []attemptScript{{}}
		geom := fx.deps.Geom
		fx.runner.onStart = func(int) {
			st, err := weaverengine.LoadState(geom.RunDir, geom.ScratchDir)
			if err != nil || st == nil {
				t.Errorf("LoadState() = %v, %v; want the attempt in flight", st, err)
				return
			}
			st.Attempts[0].Delivered = []string{"## a decision"}
			if err := weaverengine.SaveState(geom.RunDir, geom.ScratchDir, st); err != nil {
				t.Errorf("SaveState() error = %v", err)
			}
		}

		requireDone(t, fx, mustRun(t, fx), 1)

		if got := fx.loadState().Attempts[0].Delivered; !slices.Equal(got, []string{"## a decision"}) {
			t.Errorf("delivered = %v; want the heading another process recorded kept", got)
		}
	})

	t.Run("NeedsParentStopsAtOnceWithItsNeed", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.runner.scripts = []attemptScript{{dirty: []string{"x.go"}, report: runplan.Report{Status: runplan.ReportStatusNeedsParent, Need: "run lym fabric merge"}}}

		requireStuck(t, mustRun(t, fx), "run lym fabric merge")

		if got := fx.loadState().Attempts[0].Uncommitted; !slices.Equal(got, []string{"x.go"}) {
			t.Errorf("uncommitted paths = %v; want the asking attempt's x.go", got)
		}
		if len(fx.runner.specs) != 1 || len(fx.runner.stops) != 1 {
			t.Errorf("strands started = %d, stopped = %d; want one each and no climb", len(fx.runner.specs), len(fx.runner.stops))
		}
		if st := fx.loadState(); st.Stop == nil || st.Stop.Kind != "needs_parent" {
			t.Errorf("Stop = %+v; want a needs_parent stop", st.Stop)
		}
		if got := fx.loadState().Batches[1].Status; got != runplan.DigestStatusWaiting {
			t.Errorf("batch status = %q; want %q", got, runplan.DigestStatusWaiting)
		}
	})

	t.Run("FailedStopStartsNothingAndNamesTheGUID", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		// The overlong cause is clipped in its middle, so the error's own ending survives.
		fx.runner.stopErr = errors.New(strings.Repeat("reed is gone ", 100) + "socket closed")
		fx.runner.scripts = []attemptScript{{report: runplan.Report{Status: runplan.ReportStatusFailed}}}

		result := mustRun(t, fx)

		st := fx.loadState()
		requireStuck(t, result, st.Attempts[0].StrandGUID, "lym reed remove "+st.Attempts[0].StrandGUID, "...", "reed is gone socket closed")
		if len(fx.runner.specs) != 1 {
			t.Errorf("strands started = %d; want no next attempt after a failed stop", len(fx.runner.specs))
		}
	})

	t.Run("FailedStopOfANeedsParentAttemptStillRecordsANeedsParentStop", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.runner.stopErr = errors.New("reed is gone")
		fx.runner.scripts = []attemptScript{{dirty: []string{"x.go"}, report: runplan.Report{Status: runplan.ReportStatusNeedsParent, Need: "run lym fabric merge"}}, {commit: true}}

		requireStuck(t, mustRun(t, fx), "lym reed remove", "run lym fabric merge")

		if st := fx.loadState(); st.Stop == nil || st.Stop.Kind != "needs_parent" || st.Stop.Rung != 0 {
			t.Fatalf("Stop = %+v; want a needs_parent stop on rung 0", st.Stop)
		}
		fx.runner.stopErr = nil

		requireDone(t, fx, mustRun(t, fx), 1)

		if len(fx.runner.specs) != 2 || fx.runner.specs[1].Model != "model-a" {
			t.Fatalf("started = %d strand(s); want a second attempt on the asking rung", len(fx.runner.specs))
		}
		if !strings.Contains(fx.runner.specs[1].Prompt, "x.go") {
			t.Errorf("the second attempt's prompt lacks the asking attempt's uncommitted x.go")
		}
		if len(fx.verify.calls) != 1 {
			t.Errorf("verify calls = %d; want the plan-level verify alone, with no re-entry gate run", len(fx.verify.calls))
		}
	})

	stateWriteFailures := []struct {
		name   string
		report runplan.Report
	}{
		{"FailedAttempt", runplan.Report{Status: runplan.ReportStatusFailed}},
		{"DoneAttempt", runplan.Report{}},
	}
	for _, tt := range stateWriteFailures {
		t.Run("FailedStateWriteAfterAnOutcomeStopsTheStrandAndNamesTheFault_"+tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRunFixture(t, 1, "one")
			statePath := filepath.Join(fx.deps.Geom.RunDir, "state.json")
			fx.runner.scripts = []attemptScript{{
				report: tt.report,
				onGate: func() {
					if err := os.Remove(statePath); err != nil {
						t.Errorf("remove the state file: %v", err)
					}
					if err := os.MkdirAll(filepath.Join(statePath, "held"), 0o755); err != nil {
						t.Errorf("replace the state file with a directory: %v", err)
					}
				},
			}}

			requireStuck(t, mustRun(t, fx), "weaver: load state")

			if len(fx.runner.stops) != 1 {
				t.Errorf("stopped strands = %v; want the attempt's strand stopped all the same", fx.runner.stops)
			}
			if len(fx.runner.specs) != 1 {
				t.Errorf("strands started = %d; want no next attempt", len(fx.runner.specs))
			}
		})
	}

	t.Run("ReportedRenameRewritesAPendingCardAndTheNextBatchIsBegunFromIt", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one", "two")
		fx.index.rewriteRenames = true
		card := filepath.Join(fx.deps.Geom.PlanDir, "02-two.md")
		pending, err := os.OpenFile(card, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pending.WriteString("\nThis card calls internal/x#Old.\n"); err != nil {
			t.Fatal(err)
		}
		_ = pending.Close()
		// The plan is approved with the call in it.
		if err := planparser.RecordApproval(fx.deps.Geom.PlanDir); err != nil {
			t.Fatal(err)
		}
		rename := runplan.ReportRename{Old: "internal/x#Old", New: "internal/x#New", Reason: "the old name collides"}
		fx.runner.scripts = []attemptScript{{report: runplan.Report{Renames: []runplan.ReportRename{rename}}}, {}}

		requireDone(t, fx, mustRun(t, fx), 2)

		text := readFile(t, card)
		if !strings.Contains(text, "internal/x#New") || strings.Contains(text, "internal/x#Old") {
			t.Errorf("pending card = %q; want the rename rewritten into it", text)
		}
		sum := sha256.Sum256([]byte(text))
		if got := fx.loadState().Batches[2].CardHashes["02-two"]; got != hex.EncodeToString(sum[:]) {
			t.Errorf("batch 2 card hash = %q; want the hash of the rewritten card", got)
		}
	})

	t.Run("TheFirstBatchRefusesARemovedLaterTarget", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one", "two")
		fx.index.removedOnlyWithLaterCards = true
		fx.index.removed = []planindex.Finding{{Check: "removed-target", Card: "2-two", Severity: planindex.SeverityBlocking, Detail: "pkg#Gone is removed"}}
		fx.runner.scripts = []attemptScript{{}, {}, {}}

		requireDone(t, fx, mustRun(t, fx), 2)

		st := fx.loadState()
		if first := st.Attempts[0]; first.Batch != 1 || first.Outcome != "failed" || !strings.Contains(first.Cause, "pkg#Gone is removed") {
			t.Errorf("first attempt = batch %d %q %q; want batch 1 refused for the removed later target", first.Batch, first.Outcome, first.Cause)
		}
		if got := len(fx.runner.specs); got != 3 {
			t.Errorf("strands started = %d; want the first batch's two attempts and the last batch's one", got)
		}
	})

	t.Run("FailedBatchCommitStopsTheStrandAndNamesTheReStep", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.commitErr = func(string) error { return errors.New("the records repository is locked") }
		fx.runner.scripts = []attemptScript{{report: runplan.Report{Status: runplan.ReportStatusFailed}}}

		requireStuck(t, mustRun(t, fx), "the records repository is locked", "transient", "re-step the row")

		if len(fx.runner.stops) != 1 {
			t.Errorf("stopped strands = %v; want the failed attempt's strand stopped despite the commit failure", fx.runner.stops)
		}
	})

	t.Run("PlanConflictAtBeginWritesTheRecordAndRecordsNoStop", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.index.dispatch = []planindex.Finding{{Check: "glyph-not-found", Card: "1-one", Severity: planindex.SeverityBlocking, Detail: "pkg#Missing does not resolve"}}

		result := mustRun(t, fx)

		requireStuck(t, result, "pkg#Missing does not resolve", "plan review", "re-step the row")
		route, err := runplan.ClaimConflictRoute(runplan.ConflictDir(fx.deps.Geom.AnchorRoot))
		if err != nil || !route.Found || len(route.Findings) == 0 {
			t.Errorf("conflict route = %+v, %v; want the findings written", route, err)
		}
		if len(fx.runner.specs) != 0 {
			t.Errorf("strands started = %d; want none", len(fx.runner.specs))
		}
		if st, _ := weaverengine.LoadState(fx.deps.Geom.RunDir, fx.deps.Geom.ScratchDir); st != nil && st.Stop != nil {
			t.Errorf("Stop = %+v; want none for a plan conflict", st.Stop)
		}
	})

	t.Run("VerifyFailureSpawnsOneFixerAndRunsTheVerifyAgain", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		ranOne := "--- PASS: TestLate (0.00s)\nok  \texample.test/lib\t0.01s\n"
		fx.verify.scripts = []verifyScript{{failing: "TestBroken"}, {failing: "TestBroken"}, {status: verifytree.StatusPassed, rawLog: ranOne}}
		const fixerStrand, decision = "hub:task:verify-fixer", "## a decision"
		fx.reed.Strands = append(fx.reed.Strands, reedengine.StrandStatus{GUID: "fixer-1", Name: fixerStrand, Live: true})
		fx.fixer.scripts = []fixerScript{{commit: "fix: repair the broken test", onAwait: func() {
			if err := weaverengine.RecordDelivery(fx.anchor, fixerStrand, []string{decision}); err != nil {
				t.Errorf("RecordDelivery() error = %v", err)
			}
		}}}
		if err := os.WriteFile(filepath.Join(fx.deps.Geom.WorktreeRoot, "go.mod"), []byte("module example.test\n"), 0o644); err != nil {
			t.Fatalf("write go.mod: %v", err)
		}
		earlierLog := filepath.Join(t.TempDir(), "earlier.log")
		if err := os.WriteFile(earlierLog, []byte("gate test: the change adds or edits tier2 tests in lib that this call does not run: TestLate, TestLater\n"), 0o644); err != nil {
			t.Fatalf("write the earlier verify log: %v", err)
		}
		if err := verifytree.RecordUnrunTests(fx.deps.Geom.VerifyDir, earlierLog); err != nil {
			t.Fatalf("RecordUnrunTests() error = %v; want nil", err)
		}

		result := mustRun(t, fx)

		requireDone(t, fx, result, 1)
		wantUnrun := "gate test: the change adds or edits tier2 tests in lib that this call does not run: TestLater"
		if unrun, err := verifytree.ReadUnrunTests(fx.deps.Geom.VerifyDir); err != nil || unrun != wantUnrun {
			t.Errorf("ReadUnrunTests() after a pass naming none = %q, %v; want %q", unrun, err, wantUnrun)
		}
		if len(fx.fixer.specs) != 1 {
			t.Fatalf("fixers spawned = %d; want 1", len(fx.fixer.specs))
		}
		if got := fx.loadState().Fixers[0].Delivered; !slices.Equal(got, []string{decision}) {
			t.Errorf("fixer Delivered = %v; want the decision sent to the fresh fixer's strand, %q", got, decision)
		}
		gate, rework := shuttleengine.GateSpanGate, shuttleengine.GateSpanRework
		wantSpans := []shuttleengine.GateSpan{spanAt(gate, 0, 1), spanAt(gate, 1, 2), spanAt(rework, 2, 7), spanAt(gate, 7, 8)}
		if got := result.VerifySpans; !slices.Equal(got, wantSpans) {
			t.Errorf("verify spans = %v; want the run, its rerun, the fixer and the run after it: %v", got, wantSpans)
		}
		spec := fx.fixer.specs[0]
		if spec.Timeout != 7*time.Minute || spec.ModelChoice.Model != "model-a" || spec.PromptEngine != "claude" || len(spec.Prompt) == 0 || !strings.Contains(string(spec.Prompt), "TestBroken") {
			t.Errorf("fixer spec = timeout %v, model %q, prompt engine %q, prompt names the failure %v; want fixer_timeout_min, the first rung, claude and the findings",
				spec.Timeout, spec.ModelChoice.Model, spec.PromptEngine, strings.Contains(string(spec.Prompt), "TestBroken"))
		}
		if len(fx.verify.calls) != 3 {
			t.Errorf("verify calls = %d; want the run, its rerun and the run after the fixer", len(fx.verify.calls))
		}
		if _, err := os.Stat(filepath.Join(fx.deps.Geom.RunDir, "verify-gate.yaml")); err != nil {
			t.Errorf("verify-failure record: %v", err)
		}
		summary := readFile(t, filepath.Join(fx.deps.Geom.RunDir, "summary.md"))
		for _, want := range []string{"## Verify gate fixes", "TestBroken", "fix: repair the broken test"} {
			if !strings.Contains(summary, want) {
				t.Errorf("summary.md lacks %q:\n%s", want, summary)
			}
		}
	})

	t.Run("VerifyThatPassesOnRerunIsDoneWithFlakyIdentitiesAndNoFixer", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		rerunLine := "gate test: the change adds or edits tier2 tests in lib that this call does not run: TestLater"
		fx.verify.scripts = []verifyScript{{failing: "TestFlaky"}, {status: verifytree.StatusPassed, rawLog: rerunLine + "\n"}}
		earlierLog := filepath.Join(t.TempDir(), "earlier.log")
		if err := os.WriteFile(earlierLog, []byte("gate test: the change adds or edits tier2 tests in lib that this call does not run: TestLate\n"), 0o644); err != nil {
			t.Fatalf("write the earlier verify log: %v", err)
		}
		if err := verifytree.RecordUnrunTests(fx.deps.Geom.VerifyDir, earlierLog); err != nil {
			t.Fatalf("RecordUnrunTests() error = %v; want nil", err)
		}

		requireDone(t, fx, mustRun(t, fx), 1)

		if unrun, err := verifytree.ReadUnrunTests(fx.deps.Geom.VerifyDir); err != nil || unrun != rerunLine {
			t.Errorf("ReadUnrunTests() after the pass = %q, %v; want the rerun's list %q", unrun, err, rerunLine)
		}
		if len(fx.fixer.specs) != 0 {
			t.Errorf("fixers spawned = %d; want none for a flaky pass", len(fx.fixer.specs))
		}
		summary := readFile(t, filepath.Join(fx.deps.Geom.RunDir, "summary.md"))
		if !strings.Contains(summary, "## Integration suite triage") || !strings.Contains(summary, "example.test/pkg.TestFlaky") {
			t.Errorf("summary.md lacks the flaky identity under its triage section:\n%s", summary)
		}
	})

	t.Run("VerifyTimeoutAndDirtyTreeAreNotRerunAndGoToTheFixer", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.verify.scripts = []verifyScript{{timedOut: true}, {status: verifytree.StatusDirty, dirty: []string{"left-over.go"}}}

		requireDone(t, fx, mustRun(t, fx), 1)

		if len(fx.verify.calls) != 3 {
			t.Errorf("verify calls = %d; want one per evaluation and no rerun of a timeout or a dirty tree", len(fx.verify.calls))
		}
		if len(fx.fixer.specs) != 2 || !strings.Contains(string(fx.fixer.specs[1].Prompt), "left-over.go") {
			t.Errorf("fixers = %d, second prompt names the dirty path: want 2 and yes", len(fx.fixer.specs))
		}
	})

	t.Run("VerifyNoSourceEditCanFixStopsTheRowWithNoFixerAndNoRecord_RunnerCrash", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.verify.scripts = []verifyScript{{crash: true}}

		requireStuck(t, mustRun(t, fx), "test runner crashed")

		if len(fx.fixer.specs) != 0 {
			t.Errorf("fixers spawned = %d; want none", len(fx.fixer.specs))
		}
		if _, err := os.Stat(filepath.Join(fx.deps.Geom.RunDir, "verify-gate.yaml")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat verify-failure record = %v; want none", err)
		}
		if st := fx.loadState(); st.Stop == nil || st.Stop.Kind != "verify" {
			t.Errorf("Stop = %+v; want a verify stop", st.Stop)
		}
	})

	for _, tt := range []struct {
		name   string
		script verifyScript
		// wantCalls is the verify calls the evaluation makes;
		// a rerun's pass also drops the call's entry.
		wantCalls int
	}{
		{name: "BudgetOnlyVerifyStopsTheRowWithNoRerunOrFixer", script: verifyScript{budget: "example.test/slow"}, wantCalls: 1},
		{name: "BudgetOnlyVerifyThatAlsoTimedOutStopsTheRowWithNoRerunOrFixer", script: verifyScript{timedOut: true, budget: "example.test/slow"}, wantCalls: 1},
		{name: "BudgetFindingsBesideAFailureWhoseRerunPassesStopTheRowAndDropTheEntry", script: verifyScript{failing: "TestFlaky", budget: "example.test/slow", othersStand: true}, wantCalls: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRunFixture(t, 1, "one")
			fx.verify.scripts = []verifyScript{tt.script}

			requireStuck(t, mustRun(t, fx), "over their time budget, their cost baseline or their merge base's test count: example.test/slow")

			if len(fx.verify.calls) != tt.wantCalls {
				t.Errorf("verify calls = %d; want %d", len(fx.verify.calls), tt.wantCalls)
			}
			var wantDropped []string
			if tt.wantCalls == 2 {
				wantDropped = fx.verify.calls[:1]
			}
			if !slices.Equal(fx.verify.dropped, wantDropped) {
				t.Errorf("dropped entries = %q; want %q", fx.verify.dropped, wantDropped)
			}
			if len(fx.fixer.specs) != 0 {
				t.Errorf("fixers spawned = %d; want none for budget findings", len(fx.fixer.specs))
			}
			if st := fx.loadState(); st.Stop == nil || st.Stop.Kind != "verify" {
				t.Errorf("Stop = %+v; want a verify stop", st.Stop)
			}
		})
	}

	t.Run("FailureNamingNoTestIsNamedToTheFixerWithNoBudgetFindingsAndInTheStop", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		const want = "build failed: boom"
		log := strings.Repeat("a line of the build\n", 100) + want + "\n"
		noTest := verifyScript{rawLog: log + gateslot.BudgetLine([]string{"example.test/slow"}, nil, nil, true) + "\n"}
		fx.verify.scripts = []verifyScript{{failing: "TestFlaky", budget: "example.test/slow", othersStand: true}}
		for range 7 {
			fx.verify.scripts = append(fx.verify.scripts, noTest)
		}

		lastLog := filepath.Join(fx.verify.dir, "verify-7.log")
		requireStuck(t, mustRun(t, fx), "every verify fixer is spent (3 ran)", "Full log: "+lastLog, want)

		if len(fx.fixer.specs) != 3 {
			t.Fatalf("fixers spawned = %d; want one per rung, 3", len(fx.fixer.specs))
		}
		report := readFile(t, filepath.Join(fx.deps.Geom.RunDir, "verify-gate.yaml"))
		for name, text := range map[string]string{"report": report, "fixer prompt": string(fx.fixer.specs[0].Prompt)} {
			if !strings.Contains(text, want) || strings.Contains(text, "budget findings: ") {
				t.Errorf("%s = %q; want %q and no budget line", name, text, want)
			}
		}
	})

	t.Run("FixerLadderClimbsAndAFailureAfterTheLastRungStops", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.deps.Ladder[1].Engine = shuttlefake.EngineName
		stencilkit.SeedEngineBlockCopies(t, fx.deps.Geom.StencilsDir, shuttlefake.EngineName)
		// The failing test's output is longer than a stop's cause may be, so the reason must leave it out to keep the log path.
		longOutput := "--- FAIL: TestBroken (0.00s)\n" + strings.Repeat("    a line of the test's output\n", 100) + "FAIL\nFAIL\texample.test/pkg\t0.01s\n"
		for range 8 {
			fx.verify.scripts = append(fx.verify.scripts, verifyScript{rawLog: longOutput})
		}

		result := mustRun(t, fx)

		requireSpentFixersStop(t, fx, result, "every verify fixer is spent (3 ran)")
		gate, rework := shuttleengine.GateSpanGate, shuttleengine.GateSpanRework
		wantSpans := []shuttleengine.GateSpan{
			spanAt(gate, 0, 1), spanAt(gate, 1, 2), spanAt(rework, 2, 7),
			spanAt(gate, 7, 8), spanAt(gate, 8, 9), spanAt(rework, 9, 14),
			spanAt(gate, 14, 15), spanAt(gate, 15, 16), spanAt(rework, 16, 21),
			spanAt(gate, 21, 22), spanAt(gate, 22, 23),
		}
		if got := result.VerifySpans; !slices.Equal(got, wantSpans) {
			t.Errorf("verify spans = %v; want each run and rerun and each fixer, up to the stop: %v", got, wantSpans)
		}
		var models, promptEngines []string
		for _, spec := range fx.fixer.specs {
			models = append(models, spec.ModelChoice.Model)
			promptEngines = append(promptEngines, spec.PromptEngine)
		}
		if want := []string{"model-a", "model-b", "model-c"}; !slices.Equal(models, want) {
			t.Errorf("fixer models = %v; want one fixer per rung %v", models, want)
		}
		if want := []string{"claude", shuttlefake.EngineName, "claude"}; !slices.Equal(promptEngines, want) {
			t.Errorf("fixer prompt engines = %v; want each rung's own engine %v", promptEngines, want)
		}
		if st := fx.loadState(); st.Stop == nil || st.Stop.Kind != "verify" {
			t.Errorf("Stop = %+v; want a verify stop", st.Stop)
		}
	})

	t.Run("LostFixerIsRetriedOnItsRungWithItsRecordSavedTerminal", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.verify.scripts = []verifyScript{{failing: "TestBroken"}, {failing: "TestBroken"}, {failing: "TestBroken"}, {failing: "TestBroken"}}
		fx.fixer.scripts = []fixerScript{{dead: true}, {}}

		requireDone(t, fx, mustRun(t, fx), 1)

		st := fx.loadState()
		if len(st.Fixers) != 2 || st.Fixers[0].Outcome != "lost" || st.Fixers[0].Record == nil || st.Fixers[0].Record.Status != "dead" {
			t.Fatalf("fixers = %+v; want a first fixer lost with its record saved dead", st.Fixers)
		}
		if st.Fixers[1].Rung != 0 || st.Fixers[1].Outcome != "done" {
			t.Errorf("second fixer = rung %d, %q; want the same rung and done", st.Fixers[1].Rung, st.Fixers[1].Outcome)
		}
	})

	t.Run("FixerWhoseStopFailedStartsNoNextFixer", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.verify.scripts = []verifyScript{{failing: "TestBroken"}, {failing: "TestBroken"}}
		fx.fixer.scripts = []fixerScript{{warnings: []string{"stop strand fixer-1: reed is gone"}}}

		requireStuck(t, mustRun(t, fx), "fixer-1", "lym reed remove fixer-1")

		if len(fx.fixer.specs) != 1 {
			t.Errorf("fixers spawned = %d; want no next fixer after a failed stop", len(fx.fixer.specs))
		}
	})

	t.Run("FailedCommitOfTheRunRecordStopsNamingTheReStep", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.commitErr = func(msg string) error {
			if msg == "weaver: run record" {
				return errors.New("the records repository is locked")
			}
			return nil
		}

		requireStuck(t, mustRun(t, fx), "the records repository is locked", "re-step the row")
	})

	t.Run("HeldRunLockReturnsErrRunBusyNamingTheReStep", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		if err := os.MkdirAll(fx.deps.Geom.ScratchDir, 0o755); err != nil {
			t.Fatal(err)
		}
		held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(fx.deps.Geom.ScratchDir, "run.lock"))
		if err != nil || !acquired {
			t.Fatalf("acquire the run lock = %v, %v", acquired, err)
		}
		defer func() { _ = held.Release() }()

		_, err = weaverengine.Run(fx.deps)

		if !errors.Is(err, weaverengine.ErrRunBusy) || !strings.Contains(err.Error(), "re-step the row") {
			t.Errorf("Run() error = %v; want ErrRunBusy naming the re-step", err)
		}
	})

	t.Run("ResetPendingMarkerGoesWithAFreshRunsFirstBatchAndStopsARunWithBegunBatches", func(t *testing.T) {
		t.Parallel()
		h := newResetHarness(t)
		h.fx.runner.scripts = []attemptScript{{commit: true}, {commit: true}, {commit: true}, {commit: true}}
		if err := os.MkdirAll(h.deps.Geom.ScratchDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(h.marker(), []byte("sha\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		requireDone(t, h.fx, mustRun(t, h.fx), 2)

		if _, err := os.Stat(h.marker()); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stat reset-pending = %v; want the stale marker removed", err)
		}

		// The reset dies right after it moved the branch, with both batches still recorded done.
		readPlanAt := h.deps.ReadPlanAt
		h.deps.ReadPlanAt = func(string, string) ([]byte, bool, error) { return nil, false, errors.New("killed here") }
		if _, err := weaverengine.Reset(h.deps, false); err == nil || len(h.moves) != 1 {
			t.Fatalf("Reset() = %v after %d branch moves; want it stopped after the one move", err, len(h.moves))
		}

		requireStuck(t, mustRun(t, h.fx), "an earlier reset did not finish", "way forward: re-run `lym weaver reset`")

		h.deps.ReadPlanAt = readPlanAt
		if _, err := weaverengine.Reset(h.deps, false); err != nil {
			t.Fatalf("Reset() again = %v; want the interrupted reset finished", err)
		}
		requireDone(t, h.fx, mustRun(t, h.fx), 2)
		if got := len(h.fx.runner.specs); got != 4 {
			t.Errorf("attempts started = %d; want both batches built again after the reset", got)
		}
	})

	t.Run("UntoldSeamIsAWiringErrorNamingTheField", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.deps.Runner = nil

		if _, err := weaverengine.Run(fx.deps); err == nil || !strings.Contains(err.Error(), "RunDeps.Runner") {
			t.Errorf("Run() error = %v; want one naming RunDeps.Runner", err)
		}
	})
}
