// burlerfix_test.go tests BurlerFixProducer over shedfake.BurlerHalfRunner.
// It covers the refusal of a round with no accepted review and the hand-on of an unjudged round.
// It also covers the fix a finished round carries and records, and the decision findings it sends to the parent.
// It also covers the gate-failed and changed-review exits with their archive sets, and the row's next call after each.
// It also covers every other failure exit and the reason a fixer that runs again is told.
// It also covers cancellation, and probe and resume.

package shedadapters

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newFixProducer builds a BurlerFixProducer over runDir, with its review row named "burler-review".
// It fails the test on a constructor error.
func newFixProducer(t *testing.T, runDir string, runner *shedfake.BurlerHalfRunner, spec halfProducerSpec) *BurlerFixProducer {
	t.Helper()
	p, err := NewBurlerFixProducer("burler-fix", "burler-review", BurlerHalfDeps{Runner: runner, Models: spec.models, Fans: spec.fans, RequiresFans: spec.requiresFans, GateFindingsPath: spec.gateFindingsPath, NotifyParent: spec.notifyParent, DecisionsEscalated: spec.decisionsEscalated, Assist: spec.assist, Parent: spec.parent, Snapshot: spec.snapshot, DecisionRecordPath: spec.decisionRecordPath, GotoVerb: spec.gotoVerb, ResumeVerb: spec.resumeVerb}, spec.profile, spec.opts, runDir, spec.now)
	if err != nil {
		t.Fatalf("NewBurlerFixProducer() error = %v; want nil", err)
	}
	return p
}

var fixDone = burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone}

// wayForwardToReview is the way forward every refusal that needs the round reviewed again ends with.
const wayForwardToReview = `way forward: run "lym loom goto --to burler-review", then "lym loom resume", in the task worktree`

// TestBurlerFixProducer_Call_RefusesARoundWithNoAcceptedReview proves that the call is a hard error.
// It covers a round with no acceptance record, and one whose record has no review beside it.
// The error names the way forward back to the review row, with nothing spawned and nothing archived.
func TestBurlerFixProducer_Call_RefusesARoundWithNoAcceptedReview(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, runDir string)
		// gotoVerb and resumeVerb are the told verbs of a driver other than loom; wantWayForward is the clause they give.
		gotoVerb, resumeVerb, wantWayForward string
	}{
		{name: "an empty run directory", setup: func(t *testing.T, runDir string) {}},
		{name: "a batten-driven run names the verbs that serve it", setup: func(t *testing.T, runDir string) {}, gotoVerb: "lym shed goto my-run", resumeVerb: "lym batten run my-run", wantWayForward: `way forward: run "lym shed goto my-run --to burler-review", then "lym batten run my-run"`},
		{name: "a review with no record", setup: func(t *testing.T, runDir string) { writeRoundFile(t, roundReviewPath(runDir, 1)) }},
		{name: "a record with no review", setup: func(t *testing.T, runDir string) {
			if err := writeAcceptance(runDir, 1, "d1"); err != nil {
				t.Fatalf("writeAcceptance: %v", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			tt.setup(t, runDir)
			runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{fixDone}}
			spec := newHalfSpec()
			spec.gotoVerb, spec.resumeVerb = tt.gotoVerb, tt.resumeVerb
			p := newFixProducer(t, runDir, runner, spec)

			_, _, err := p.Call(context.Background())

			wayForward := wayForwardToReview
			if tt.wantWayForward != "" {
				wayForward = tt.wantWayForward
			}
			want := "round 1 has no accepted review; " + wayForward
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Call() error = %v; want one containing %q", err, want)
			}
			if runner.FixCalls != 0 || runner.ProbeFixCalls != 0 {
				t.Errorf("Fix calls %d, ProbeFix calls %d; want none", runner.FixCalls, runner.ProbeFixCalls)
			}
			requireArchived(t, runDir, "round-1-review.md", 0)
			requireArchived(t, runDir, "round-1-acceptance.md", 0)
		})
	}

	// On a row told to require fans, an accepted round whose record holds no usable names is refused.
	// The refusal comes only once no live fixer is found.
	live := burlerengine.LiveHalf{State: burlerengine.HalfLive}
	unrecorded := []struct {
		name      string
		usage     string
		liveFixer bool
	}{
		{name: "a record lacking the flag", usage: "round: 1\nfan: \"\"\nfix_fan: \"\"\n"},
		{name: "a record that does not decode", usage: "round: [unterminated\n"},
		{name: "a missing record"},
		{name: "a flagless record with a live fixer resumes it", usage: "round: 1\nfan: \"\"\n", liveFixer: true},
	}
	for _, tt := range unrecorded {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			// Round 1 is judged, so the accepted round 2 is the one the fix row works on.
			writeJudgedRound(t, runDir, 1)
			writeAcceptedRound(t, runDir, 2, "d2")
			if tt.usage != "" {
				writeRoundFileWith(t, roundUsagePath(runDir, 2), tt.usage)
			}
			runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{fixDone}}
			if tt.liveFixer {
				runner.LiveFixes = []burlerengine.LiveHalf{live}
				runner.ResumeFixResults = []burlerengine.FixResult{fixDone}
			}
			spec := newHalfSpec()
			spec.requiresFans = true
			spec.opts.FixFanKey = "motif.discussion.fixer_fan"
			p := newFixProducer(t, runDir, runner, spec)

			_, _, err := p.Call(context.Background())

			if tt.liveFixer {
				if err != nil || runner.ResumeFixCalls != 1 || runner.FixCalls != 0 {
					t.Errorf("Call() error = %v with %d Resume and %d Fix calls; want the live fixer resumed", err, runner.ResumeFixCalls, runner.FixCalls)
				}
				requireArchived(t, runDir, "round-2-review.md", 0)
				return
			}
			want := "round 2's usage record holds no recorded fan names ("
			source := "the row's fixer fan comes from motif.discussion.fixer_fan"
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), source) || !strings.HasSuffix(err.Error(), wayForwardToReview) {
				t.Fatalf("Call() error = %v; want one containing %q and %q and ending with %q", err, want, source, wayForwardToReview)
			}
			if runner.FixCalls != 0 {
				t.Errorf("Fix calls = %d; want none", runner.FixCalls)
			}
			for _, base := range []string{"round-2-review.md", "round-2-acceptance.md"} {
				requireArchived(t, runDir, base, 1)
			}
		})
	}
}

// TestBurlerFixProducer_Call_HandsOnAnUnjudgedRound proves the highest complete round with no verdict is handed on;
// it is returned BudgetExempt with its review as Path.
// It spawns, probes and archives nothing, so a fixer report already on disk is passed through to the Bouncer.
func TestBurlerFixProducer_Call_HandsOnAnUnjudgedRound(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	runDir := t.TempDir()
	writeRoundPair(t, runDir, 1)
	runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{fixDone}}
	p := newFixProducer(t, runDir, runner, newHalfSpec())

	ptr := shedfake.RequireOutcome(t, p, shedengine.Stuck)

	if ptr.Path != roundReviewPath(runDir, 1) || ptr.Reason != "round 1 is complete but unjudged; handing on for judgment" || !ptr.BudgetExempt {
		t.Errorf("Call() pointer = %+v; want round 1's review, the unjudged reason and BudgetExempt", ptr)
	}
	if runner.FixCalls != 0 || runner.ProbeFixCalls != 0 {
		t.Errorf("Fix calls %d, ProbeFix calls %d; want none", runner.FixCalls, runner.ProbeFixCalls)
	}
	requireArchived(t, runDir, "round-1-review.md", 0)
	requireArchived(t, runDir, "round-1-fixer-report.md", 0)
}

// TestBurlerFixProducer_Call_FinishedFixIsRecorded proves a finished fix hands on as a BudgetExempt Stuck, never Done.
// A skipped empty review is included; the review is the Path, with gate attempts when the fix was gated.
// It also proves the fix runs under the recorded digest, round token, picked fix model and friction note id;
// the template's gate applies, and the fix half's usage is merged beside the review half's.
func TestBurlerFixProducer_Call_FinishedFixIsRecorded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	started := time.Date(2026, 8, 16, 15, 0, 0, 0, time.UTC)
	two, zero := 2, 0
	tests := []struct {
		name      string
		result    burlerengine.FixResult
		wantSpans []shedengine.GateSpan
		// recorded says the round's record carries fans_recorded with recordedFixFan; requiresFans is the row's deps flag.
		recorded       bool
		recordedFixFan string
		requiresFans   bool
		wantFixFan     string
		wantForks      *int
		// notifier and escalated set the spec's decision routing; wantRouted is the flag the round's snapshot record holds.
		notifier   bool
		escalated  bool
		wantRouted bool
	}{
		{name: "a row with a notifier records decisions routed", result: burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone}, notifier: true, wantRouted: true},
		{name: "a row with neither notifier nor escalated decisions records them not routed", result: burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone}},
		{
			name: "a spawned fixer",
			result: burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Fix: burlerengine.Half{Engine: "claude", StartedAt: started, EndedAt: started.Add(time.Minute)}, Gate: &shuttleengine.GateOutcome{Passed: true, Attempts: 2, Entries: []shuttleengine.GateEntryOutcome{
				{Name: "verify", Spans: []shuttleengine.GateSpan{{Kind: shuttleengine.GateSpanRework, Start: started, End: started.Add(2 * time.Second)}}},
			}}},
			wantSpans: []shedengine.GateSpan{{Gate: "verify", Kind: shedengine.GateSpanKindRework, Start: "2026-08-16T15:00:00Z", End: "2026-08-16T15:00:02Z"}},
		},
		{name: "a skipped empty review", result: burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Skipped: true}},
		{
			name:     "a row requiring fans passes the recorded fixer fan and records a twill fix",
			result:   burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Lenses: []string{"correctness", "scope"}, Forks: 2},
			recorded: true, recordedFixFan: "fix-a", requiresFans: true, wantFixFan: "fix-a", wantForks: &two,
		},
		{
			name:     "a twill fix whose audit counted no forks records zero",
			result:   burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Lenses: []string{"correctness"}},
			recorded: true, recordedFixFan: "fix-a", requiresFans: true, wantFixFan: "fix-a", wantForks: &zero,
		},
		{
			name:           "a row not requiring fans runs the single fixer over a flagless record",
			result:         burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone},
			recordedFixFan: "ignored",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := filepath.Join(t.TempDir(), "plan")
			writeJudgedRound(t, runDir, 1)
			writeAcceptedRound(t, runDir, 2, "digest-2")
			if err := writeRoundUsage(runDir, 2, roundUsage{Fan: "fanX", FixFan: tt.recordedFixFan, FansRecorded: tt.recorded, Review: &halfUsage{Model: "reviewer"}}); err != nil {
				t.Fatalf("writeRoundUsage: %v", err)
			}
			spec := newHalfSpec()
			spec.requiresFans = tt.requiresFans
			spec.decisionsEscalated = tt.escalated
			if tt.notifier {
				spec.notifyParent = func(string) error { return nil }
			}
			spec.opts = burlerengine.RunOpts{Timeout: 3 * time.Minute, Gate: shuttleengine.GateSpec{{Name: "verify", Attempts: 1}}}
			spec.models = burlerengine.RoundModels{Fix: []shuttleengine.ModelChoice{{Model: "f1"}, {Model: "f2"}}}
			runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{tt.result}}
			p := newFixProducer(t, runDir, runner, spec)

			ptr := shedfake.RequireOutcome(t, p, shedengine.Stuck)

			if ptr.Path != roundReviewPath(runDir, 2) || !ptr.BudgetExempt || (ptr.GateAttempts != nil) != (tt.result.Gate != nil) {
				t.Errorf("Call() pointer = %+v; want round 2's review, BudgetExempt and gate attempts iff the fix was gated", ptr)
			}
			if !reflect.DeepEqual(ptr.GateSpans, tt.wantSpans) {
				t.Errorf("Call() pointer spans = %+v; want %+v", ptr.GateSpans, tt.wantSpans)
			}
			if runner.FixCalls != 1 || runner.GotFixDigests[0] != "digest-2" {
				t.Fatalf("Fix calls %d with digests %v; want one call under the recorded digest", runner.FixCalls, runner.GotFixDigests)
			}
			profile, opts := runner.GotFixProfiles[0], runner.GotFixOpts[0]
			if profile.ReviewPath != roundReviewPath(runDir, 2) || profile.FixerReportPath != roundFixerReportPath(runDir, 2) {
				t.Errorf("profile paths = %q, %q; want round 2's review and fixer report", profile.ReviewPath, profile.FixerReportPath)
			}
			if opts.Round != "2" || opts.Fix.Model != "f2" || opts.NoteID != "burler-plan-r2" || opts.Timeout != 3*time.Minute || len(opts.Gate) != 1 {
				t.Errorf("opts = %+v; want round 2, f2, note id burler-plan-r2 and the template's timeout and gate", opts)
			}
			usage, err := readCompletedRoundUsage(runDir, 2)
			if err != nil || usage.Review.Model != "reviewer" || usage.Fix == nil || usage.Fix.Model != "f2" {
				t.Errorf("usage record = %+v, %v; want the fix half merged beside the review half", usage, err)
			}
			if tt.result.Fix.Engine != "" && usage.Fix.Engine != tt.result.Fix.Engine {
				t.Errorf("fix usage engine = %q; want %q", usage.Fix.Engine, tt.result.Fix.Engine)
			}
			if profile.FixFan != tt.wantFixFan {
				t.Errorf("profile FixFan = %q; want %q", profile.FixFan, tt.wantFixFan)
			}
			if !stringSlicesEqual(usage.FixLenses, tt.result.Lenses) || (usage.FixForks == nil) != (tt.wantForks == nil) || (usage.FixForks != nil && *usage.FixForks != *tt.wantForks) {
				t.Errorf("fix_lenses %v and fix_forks %v; want %v and %v", usage.FixLenses, usage.FixForks, tt.result.Lenses, tt.wantForks)
			}
			requireArchived(t, runDir, "round-2-review.md", 0)
			requireArchived(t, runDir, "round-2-acceptance.md", 0)
			snapshot, found, err := readRoundSnapshot(runDir, 2)
			if err != nil || !found || snapshot.DecisionsRouted == nil || *snapshot.DecisionsRouted != tt.wantRouted {
				t.Errorf("round 2 snapshot record = %+v, %v, %v; want decisions_routed %v", snapshot, found, err, tt.wantRouted)
			}
		})
	}
}

// TestBurlerFixProducer_Call_SendsDecisionFindingsToTheParent proves a notifier gets one line.
// The line carries the decision findings and the review path; DecisionsRouted takes them out of the fixer's work.
// A review with no decision finding, or one that does not parse, sends nothing.
// A failed post leaves the round's outcome as it is, and a row told no notifier routes nothing.
func TestBurlerFixProducer_Call_SendsDecisionFindingsToTheParent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const decisionFinding = "  - id: D1\n    severity: LOW\n    class: decision\n    location: plan.md:4\n    summary: cache scope left open\n    fix: ask the parent to record the cache scope\n"
	const nitFinding = "  - id: N1\n    severity: NIT\n    class: consistency\n    location: plan.md:9\n    summary: naming\n    fix: rename x to y\n"
	const decisionProse, nitProse = "### [LOW] cache scope left open\n", "### [NIT] naming\n"
	tests := []struct {
		name       string
		review     string
		notify     bool
		notifyErr  error
		escalated  bool
		wantLines  int
		wantRouted bool
	}{
		{name: "a decision finding is sent once and routed", review: "---\nverdict: APPROVED\nfindings:\n" + decisionFinding + nitFinding + "---\n" + decisionProse + nitProse, notify: true, wantLines: 1, wantRouted: true},
		{name: "a review with no decision finding sends nothing", review: "---\nverdict: APPROVED\nfindings:\n" + nitFinding + "---\n" + nitProse, notify: true, wantRouted: true},
		{name: "a review that does not parse sends nothing", review: "no frontmatter\n", notify: true, wantRouted: true},
		{name: "a failed post leaves the round's outcome", review: "---\nverdict: APPROVED\nfindings:\n" + decisionFinding + "---\n" + decisionProse, notify: true, notifyErr: errors.New("creel down"), wantRouted: true},
		{name: "a row told no notifier routes nothing", review: "---\nverdict: APPROVED\nfindings:\n" + decisionFinding + "---\n" + decisionProse},
		{name: "a row whose Bouncer escalates the decisions sends nothing and routes them", review: "---\nverdict: APPROVED\nfindings:\n" + decisionFinding + "---\n" + decisionProse, notify: true, escalated: true, wantRouted: true},
		{name: "a row whose Bouncer escalates the decisions routes them with no notifier", review: "---\nverdict: APPROVED\nfindings:\n" + decisionFinding + "---\n" + decisionProse, escalated: true, wantRouted: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := filepath.Join(t.TempDir(), "plan")
			writeAcceptedRound(t, runDir, 1, "digest-1")
			if err := os.WriteFile(roundReviewPath(runDir, 1), []byte(tt.review), 0o644); err != nil {
				t.Fatalf("WriteFile(review): %v", err)
			}
			var lines []string
			spec := newHalfSpec()
			if tt.notify {
				spec.notifyParent = func(line string) error {
					if tt.notifyErr != nil {
						return tt.notifyErr
					}
					lines = append(lines, line)
					return nil
				}
			}
			runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{fixDone}}
			p := newFixProducer(t, runDir, runner, spec)
			if tt.escalated {
				var err error
				p, err = NewBurlerFixProducer("burler-fix", "burler-review", BurlerHalfDeps{Runner: runner, Models: spec.models, NotifyParent: spec.notifyParent, DecisionsEscalated: true}, spec.profile, spec.opts, runDir, spec.now)
				if err != nil {
					t.Fatalf("NewBurlerFixProducer() error = %v; want nil", err)
				}
			}

			ptr := shedfake.RequireOutcome(t, p, shedengine.Stuck)

			if ptr.Path != roundReviewPath(runDir, 1) || runner.FixCalls != 1 {
				t.Errorf("Call() pointer %+v after %d Fix calls; want round 1's review after one", ptr, runner.FixCalls)
			}
			if got := runner.GotFixOpts[0].DecisionsRouted; got != tt.wantRouted {
				t.Errorf("Fix opts DecisionsRouted = %v; want %v", got, tt.wantRouted)
			}
			if len(lines) != tt.wantLines {
				t.Fatalf("parent lines = %q; want %d", lines, tt.wantLines)
			}
			for _, line := range lines {
				for _, want := range []string{"burler-fix round 1", "D1: cache scope left open Fix: ask the parent to record the cache scope", roundReviewPath(runDir, 1), "lym loom decision add"} {
					if !strings.Contains(line, want) {
						t.Errorf("parent line = %q; want it to carry %q", line, want)
					}
				}
				if strings.Contains(line, "N1") {
					t.Errorf("parent line = %q; want no finding of another class", line)
				}
			}
		})
	}

	t.Run("the design findings a fixer handed to the parent are sent once it finishes", func(t *testing.T) {
		t.Parallel()
		const designFinding = "  - id: F1\n    severity: BLOCKING\n    class: design\n    location: plan.md:2\n    summary: port the reference's hoisting limit\n    fix: add the limit at the string top\n"
		const reason = "the reference's limit lives in solver cells this codebase lacks"
		runDir := filepath.Join(t.TempDir(), "plan")
		writeAcceptedRound(t, runDir, 1, "digest-1")
		review := "---\nverdict: BLOCKING\nfindings:\n" + designFinding + nitFinding + "---\n### [BLOCKING] port the reference's hoisting limit\n" + nitProse
		report := "---\ndispositions:\n  - id: F1\n    disposition: to-parent\n    reason: " + reason + "\n  - id: N1\n    disposition: fixed\n---\n"
		writeRoundFileWith(t, roundReviewPath(runDir, 1), review)
		var lines []string
		spec := newHalfSpec()
		spec.notifyParent = func(line string) error {
			lines = append(lines, line)
			return nil
		}
		runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{fixDone}}
		runner.DuringFix = func(int) { writeRoundFileWith(t, roundFixerReportPath(runDir, 1), report) }
		p := newFixProducer(t, runDir, runner, spec)

		shedfake.RequireOutcome(t, p, shedengine.Stuck)

		if len(lines) != 1 {
			t.Fatalf("parent lines = %q; want one", lines)
		}
		for _, want := range []string{"burler-fix round 1", "F1: port the reference's hoisting limit The fixer's reason: " + reason, roundFixerReportPath(runDir, 1), "lym loom decision add"} {
			if !strings.Contains(lines[0], want) {
				t.Errorf("parent line = %q; want it to carry %q", lines[0], want)
			}
		}
		if strings.Contains(lines[0], "N1") {
			t.Errorf("parent line = %q; want no finding the fixer kept", lines[0])
		}
	})
}

// TestBurlerFixProducer_Call_GateFailedAndChangedReviewArchiveTheWholeRound proves a finished fixer whose gate failed:
// a counted Stuck with an empty Path, the gate's reason and attempts.
// A changed review is a hard error ending with the way forward;
// both exits archive the review, fixer report and acceptance record together and drop the round's rerun record.
// A resume makes the row's next call once the gate-failed exit's counted Stuck blocked the run.
// That call hands on BudgetExempt with an empty Path and spawns nothing; after a changed review it still refuses.
// A gate that failed terminally halts the run with the gate's stop and log path instead.
// A budget stop over a fixer report that parses archives nothing.
// The row's next call then hands the kept round on for judgment.
// Any other stop, or a report that does not parse, archives the fixer report alone, so a resume runs the fixer again.
func TestBurlerFixProducer_Call_GateFailedAndChangedReviewArchiveTheWholeRound(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const budgetStopClause = "The verify command's only failures are test packages over their time budget, their cost baseline or their merge base's test count: " +
		"github.com/Knatte18/loomyard/internal/landingshed; tier0 github.com/Knatte18/loomyard/internal/landingshed rose past its cost baseline on host-a: " +
		"git calls 2845 over a baseline of 2194 and 2400 allowed. No rerun or fixer mends it, so the run stops here; " +
		"way forward: send the run back to cut each named package's tests to a few broad ones under PATTERN-test-speed, " +
		"to make a new test a row or an assertion of an existing table-driven test or flow, " +
		"or, for a cost or a test count the change must raise, to state it with \"lym gate baseline raise <package> --reason <why>\", " +
		"then resume it; each package's budget finding line in the output names what rose"
	const unjudgedStopClause = "The verify command's test runner crashed in its run and its one rerun, so no test judged the code: tier1 (exit 134, SIGABRT). " +
		"No change to the code mends it, so the run stops here; resuming it runs the gate again, " +
		"and when the runner crashes again, find the runtime's own fault in the output"
	const parsableReport = "---\nspawned: false\ndispositions: []\n---\n\n# Fixer report\n\n## Changes\n\nNothing fixed.\n"
	const haltPrefix = "burler-fix round 1's gate stopped on a failure that no fix or review round mends: "
	const haltMiddle = "; full log: /logs/verify.log; the accepted review is kept, so a resume with \"lym loom resume\" once that is settled "
	terminalGate := func(stop string) burlerengine.FixResult {
		return burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Attempts: 3, Reason: stop + ".\n\nFull log: /logs/verify.log\n", Entries: []shuttleengine.GateEntryOutcome{
			{Name: "verify", Spans: []shuttleengine.GateSpan{{Kind: shuttleengine.GateSpanGate, Start: time.Date(2026, 8, 16, 15, 0, 0, 0, time.UTC), End: time.Date(2026, 8, 16, 15, 0, 3, 0, time.UTC)}}},
		}}}
	}
	tests := []struct {
		name   string
		result burlerengine.FixResult
		err    error
		// wantHalt marks a terminal gate: a Halt over the kept round, whose reason is wantReason.
		wantHalt   bool
		wantStuck  bool
		wantErrIs  error
		wantErrEnd string
		// wantReason may hold {path}, which stands for the told findings path.
		wantReason string
		// keepFindings tells the producer a findings path through BurlerHalfDeps.GateFindingsPath.
		keepFindings bool
		// preWritten plants a file at the findings path before the call.
		preWritten bool
		// wantFindings is the findings file's wanted text, and "" means no file is left.
		wantFindings string
		// finished marks a fix whose gate passed: a hand-on that archives nothing.
		finished bool
		// report is what the fixer writes as its fixer report, "x" when empty.
		report string
		// review replaces the accepted review's stub text when set, so a report is checked against a review that parses.
		review string
		// wantReportArchived marks a halt that archives the fixer report alone, so a resume runs the fixer again.
		wantReportArchived bool
	}{
		{
			name:         "a terminal budget stop halts with its counts and log path and keeps the round",
			result:       terminalGate(budgetStopClause),
			report:       parsableReport,
			review:       "---\nverdict: APPROVED\n---\nlooks good\n",
			wantHalt:     true,
			wantReason:   haltPrefix + budgetStopClause + haltMiddle + "hands the finished fix to judgment",
			keepFindings: true,
		},
		{
			name:               "a terminal stop no test judged halts and archives the fixer report so a resume runs the fixer again",
			result:             terminalGate(unjudgedStopClause),
			report:             parsableReport,
			wantHalt:           true,
			wantReportArchived: true,
			wantReason:         haltPrefix + unjudgedStopClause + haltMiddle + "runs the fixer again over the same review, and its gate runs again",
		},
		{
			name:               "a terminal budget stop over a fixer report that does not parse archives the report",
			result:             terminalGate(budgetStopClause),
			wantHalt:           true,
			wantReportArchived: true,
			wantReason:         haltPrefix + budgetStopClause + haltMiddle + "runs the fixer again over the same review, and its gate runs again",
		},
		{
			name:         "a failed non-terminal gate keeps its findings in the told file",
			result:       burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Attempts: 3, Findings: "the gate's findings", Entries: []shuttleengine.GateEntryOutcome{{Name: "verify"}}}},
			wantStuck:    true,
			wantReason:   "gate did not pass after 3 attempts; findings: {path}",
			keepFindings: true,
			wantFindings: "the gate's findings",
		},
		{
			name:         "a passed gate keeps the findings file an earlier halt names",
			result:       burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: true, Attempts: 1}},
			keepFindings: true,
			preWritten:   true,
			wantFindings: "x",
			finished:     true,
		},
		{name: "a changed review", err: burlerengine.ErrReviewChanged, wantErrIs: burlerengine.ErrReviewChanged, wantErrEnd: wayForwardToReview},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			writeAcceptedRound(t, runDir, 1, "d1")
			if tt.review != "" {
				writeRoundFileWith(t, roundReviewPath(runDir, 1), tt.review)
			}
			runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{tt.result}, FixErrs: []error{tt.err}}
			report := tt.report
			if report == "" {
				report = "x"
			}
			runner.DuringFix = func(int) { writeRoundFileWith(t, roundFixerReportPath(runDir, 1), report) }
			planted := &fixerRerunRecord{ReviewDigest: "d1", Reason: "the round halted: x", Report: "old.md"}
			if err := updateRoundSnapshot(runDir, 1, func(rec *roundSnapshot, _ bool) { rec.FixerRerun = planted }); err != nil {
				t.Fatalf("updateRoundSnapshot: %v", err)
			}
			spec := newHalfSpec()
			findingsPath := filepath.Join(t.TempDir(), "gate-findings", "burler-fix.md")
			if tt.keepFindings {
				spec.gateFindingsPath = findingsPath
			}
			if tt.preWritten {
				writeRoundFile(t, findingsPath)
			}
			p := newFixProducer(t, runDir, runner, spec)

			outcome, ptr, err := p.Call(context.Background())

			got, readErr := os.ReadFile(findingsPath)
			switch {
			case tt.wantFindings == "" && readErr == nil:
				t.Errorf("findings file holds %q; want none", got)
			case tt.wantFindings != "" && string(got) != tt.wantFindings:
				t.Errorf("findings file = %q (%v); want %q", got, readErr, tt.wantFindings)
			}
			if tt.finished {
				if err != nil || outcome != shedengine.Stuck || ptr.Path != roundReviewPath(runDir, 1) || !ptr.BudgetExempt {
					t.Errorf("Call() = %q, %+v, %v; want the BudgetExempt hand-on with round 1's review", outcome, ptr, err)
				}
				return
			}
			if tt.wantHalt {
				if err != nil || outcome != shedengine.Stuck || !ptr.Halt || ptr.BudgetExempt || ptr.Path != roundReviewPath(runDir, 1) || ptr.Reason != tt.wantReason || ptr.GateAttempts == nil || *ptr.GateAttempts != 3 {
					t.Errorf("Call() = %q, %+v, %v; want a Halt over round 1's review, reason %q and 3 attempts", outcome, ptr, err, tt.wantReason)
				}
				if ptr.StuckCause != "" {
					t.Errorf("Call() pointer StuckCause = %q; want none, since no fresh review round settles the stop", ptr.StuckCause)
				}
				wantSpans := []shedengine.GateSpan{{Gate: "verify", Kind: shedengine.GateSpanKindGate, Start: "2026-08-16T15:00:00Z", End: "2026-08-16T15:00:03Z"}}
				if !reflect.DeepEqual(ptr.GateSpans, wantSpans) {
					t.Errorf("Call() pointer spans = %+v; want %+v", ptr.GateSpans, wantSpans)
				}
				for _, base := range []string{"round-1-review.md", "round-1-acceptance.md"} {
					requireArchived(t, runDir, base, 0)
				}
				if tt.wantReportArchived {
					requireArchived(t, runDir, "round-1-fixer-report.md", 1)
					return
				}
				requireArchived(t, runDir, "round-1-fixer-report.md", 0)
				resumed := shedfake.RequireOutcome(t, p, shedengine.Stuck)
				if resumed.Path != roundReviewPath(runDir, 1) || !resumed.BudgetExempt || resumed.Halt || runner.FixCalls != 1 {
					t.Errorf("resumed Call() pointer = %+v after %d Fix calls; want round 1 handed on for judgment with no new fixer", resumed, runner.FixCalls)
				}
				return
			}
			if tt.wantStuck {
				wantReason := strings.ReplaceAll(tt.wantReason, "{path}", findingsPath)
				if err != nil || outcome != shedengine.Stuck || ptr.Path != "" || ptr.BudgetExempt || ptr.Reason != wantReason || ptr.GateAttempts == nil || *ptr.GateAttempts != 3 {
					t.Errorf("Call() = %q, %+v, %v; want a counted Stuck with an empty Path, reason %q and 3 attempts", outcome, ptr, err, wantReason)
				}
				if ptr.StuckCause != shedengine.StuckGateAttempts {
					t.Errorf("Call() pointer StuckCause = %q; want %q", ptr.StuckCause, shedengine.StuckGateAttempts)
				}
			} else if !errors.Is(err, tt.wantErrIs) || !strings.HasSuffix(err.Error(), tt.wantErrEnd) {
				t.Errorf("Call() error = %v; want it to wrap %v and end with %q", err, tt.wantErrIs, tt.wantErrEnd)
			}
			for _, base := range []string{"round-1-review.md", "round-1-fixer-report.md", "round-1-acceptance.md"} {
				requireArchived(t, runDir, base, 1)
			}
			if snapshot, _, snapErr := readRoundSnapshot(runDir, 1); snapErr != nil || snapshot.FixerRerun != nil {
				t.Errorf("round 1 snapshot rerun = %+v, %v; want none once the round is retired", snapshot.FixerRerun, snapErr)
			}
			outcome, ptr, err = p.Call(context.Background())
			if tt.wantStuck {
				const wantReason = "round 1 was retired after its fixer's gate failed; handing on for a fresh review"
				if err != nil || outcome != shedengine.Stuck || ptr.Path != "" || !ptr.BudgetExempt || ptr.Reason != wantReason || ptr.StuckCause != "" {
					t.Errorf("next Call() = %q, %+v, %v; want a BudgetExempt hand-on with an empty Path and reason %q", outcome, ptr, err, wantReason)
				}
			} else if err == nil || !strings.Contains(err.Error(), "round 1 has no accepted review; "+wayForwardToReview) {
				t.Errorf("next Call() error = %v; want the refusal of a round with no accepted review", err)
			}
			if runner.FixCalls != 1 {
				t.Errorf("Fix calls = %d; want 1, since neither exit is retried", runner.FixCalls)
			}
		})
	}
}

// TestBurlerFixProducer_Call_FailureExits table-drives every other way a fix ends without finishing:
// a died/timeout attempt is retried under the token <n>b.
// Two in a row, a runner error and an unrecognized outcome are hard errors;
// each archives the fixer report alone and keeps the accepted review and its record.
// A fixer that could not be stopped returns bare with nothing archived and no retry.
func TestBurlerFixProducer_Call_FailureExits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	died := burlerengine.FixResult{Outcome: shuttleengine.OutcomeDied}
	timeout := burlerengine.FixResult{Outcome: shuttleengine.OutcomeTimeout}
	notStarted := burlerengine.FixResult{Outcome: shuttleengine.OutcomeDied, NotStarted: true}
	stalled := burlerengine.FixResult{Outcome: shuttleengine.OutcomeAPIError, Fix: burlerengine.Half{DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded"}}

	tests := []struct {
		name         string
		results      []burlerengine.FixResult
		errs         []error
		wantErr      string
		wantErrIs    error
		wantCalls    int
		wantArchived int
	}{
		{name: "died then done is retried", results: []burlerengine.FixResult{died, fixDone}, wantCalls: 2, wantArchived: 1},
		// Each attempt leaves a report: the first is archived before the second, the second on the failure exit.
		{name: "two died/timeout outcomes in a row", results: []burlerengine.FixResult{died, timeout}, wantErr: "two consecutive died/timeout outcomes", wantCalls: 2, wantArchived: 2},
		{name: "two not-started deaths wrap ErrNotStarted", results: []burlerengine.FixResult{notStarted, notStarted}, wantErr: "two consecutive", wantErrIs: shuttleengine.ErrNotStarted, wantCalls: 2, wantArchived: 2},
		{name: "an API-error stall then done is retried", results: []burlerengine.FixResult{stalled, fixDone}, wantCalls: 2, wantArchived: 1},
		{name: "two API-error stalls in a row name the stall", results: []burlerengine.FixResult{stalled, stalled}, wantErr: "two consecutive", wantErrIs: shuttleengine.ErrAgentDiedOnAPIError, wantCalls: 2, wantArchived: 2},
		{name: "a runner error is not retried", errs: []error{errors.New("gate closure failed")}, wantErr: "gate closure failed", wantCalls: 1, wantArchived: 1},
		{name: "an unrecognized outcome", results: []burlerengine.FixResult{{Outcome: "weird"}}, wantErr: `unrecognized burler outcome "weird"`, wantCalls: 1, wantArchived: 1},
		{name: "a fixer that could not be stopped", errs: []error{burlerengine.ErrHalfNotStopped}, wantErrIs: burlerengine.ErrHalfNotStopped, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			writeAcceptedRound(t, runDir, 1, "d1")
			runner := &shedfake.BurlerHalfRunner{FixResults: tt.results, FixErrs: tt.errs}
			runner.DuringFix = func(int) { writeRoundFile(t, roundFixerReportPath(runDir, 1)) }
			p := newFixProducer(t, runDir, runner, newHalfSpec())

			outcome, _, err := p.Call(context.Background())

			wantErr := tt.wantErr != "" || tt.wantErrIs != nil
			if (err != nil) != wantErr {
				t.Fatalf("Call() = %q, %v; want an error: %v", outcome, err, wantErr)
			}
			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Call() error = %q; want it to contain %q", err, tt.wantErr)
			}
			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Errorf("Call() error = %v; want it to wrap %v", err, tt.wantErrIs)
			}
			if outcome == shedengine.Done {
				t.Error("Call() outcome = Done; the fix row never returns Done")
			}
			if runner.FixCalls != tt.wantCalls {
				t.Errorf("Fix calls = %d; want %d", runner.FixCalls, tt.wantCalls)
			}
			if tt.name == "died then done is retried" {
				if runner.GotFixOpts[0].Round != "1" || runner.GotFixOpts[1].Round != "1b" {
					t.Errorf("round tokens = %q, %q; want 1 then 1b", runner.GotFixOpts[0].Round, runner.GotFixOpts[1].Round)
				}
			}
			requireArchived(t, runDir, "round-1-fixer-report.md", tt.wantArchived)
			requireArchived(t, runDir, "round-1-review.md", 0)
			requireArchived(t, runDir, "round-1-acceptance.md", 0)
		})
	}
}

// TestBurlerFixProducer_Call_TellsARerunFixerWhy proves a fixer that runs again over a worked review is told why.
// The reason and the archived report reach it after a halted call and after a died attempt that left a report;
// a died attempt that left none gives the reason alone.
// A halt that archived no report is the reason the next call is told, with the report an earlier call archived.
// The record written before an attempt survives an exit that records nothing.
// A first fixer, and a fixer over a review other than the one a recorded rerun answered, are told nothing.
func TestBurlerFixProducer_Call_TellsARerunFixerWhy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const stamped = "{stamped}"
	died := burlerengine.FixResult{Outcome: shuttleengine.OutcomeDied}
	tests := []struct {
		name    string
		results []burlerengine.FixResult
		errs    []error
		calls   int
		// reportOnFix holds the zero-based Fix calls that leave a fixer report behind.
		reportOnFix []int
		// recorded plants a rerun record in round 1's snapshot before the first call.
		recorded *fixerRerunRecord
		// want holds the rerun each Fix call is given; a Report of stamped stands for the archived report's path.
		want []burlerengine.FixRerun
	}{
		{
			name:        "a call after a halted fix names the archived report and the halt",
			results:     []burlerengine.FixResult{{}, fixDone},
			errs:        []error{errors.New("gate closure failed")},
			calls:       2,
			reportOnFix: []int{0},
			want:        []burlerengine.FixRerun{{}, {Reason: "the round halted: shedadapters: burler-fix (burler-fix): round 1 attempt 1: fix: gate closure failed", Report: stamped}},
		},
		{
			name:        "a retry after a died attempt that wrote its report names that report",
			results:     []burlerengine.FixResult{died, fixDone},
			calls:       1,
			reportOnFix: []int{0},
			want:        []burlerengine.FixRerun{{}, {Reason: `attempt 1's session ended with outcome "died" before the round finished`, Report: stamped}},
		},
		{
			name:    "a retry after a died attempt that left no report gives the reason alone",
			results: []burlerengine.FixResult{died, fixDone},
			calls:   1,
			want:    []burlerengine.FixRerun{{}, {Reason: `attempt 1's session ended with outcome "died"`}},
		},
		{
			name:     "a rerun recorded for another review is not told",
			results:  []burlerengine.FixResult{fixDone},
			calls:    1,
			recorded: &fixerRerunRecord{ReviewDigest: "an earlier review", Reason: "the round halted: x", Report: "old.md"},
			want:     []burlerengine.FixRerun{{}},
		},
		{
			name:    "a call after two died attempts that wrote no report is told both outcomes",
			results: []burlerengine.FixResult{died, died, fixDone},
			calls:   2,
			want: []burlerengine.FixRerun{
				{},
				{Reason: `attempt 1's session ended with outcome "died"`},
				{Reason: "the round halted: shedadapters: burler-fix (burler-fix): round 1: two consecutive died/timeout outcomes (attempt 1 outcome died fix not started; attempt 1b outcome died fix not started)"},
			},
		},
		{
			name:        "a call after a halt with a report and a halt without one is told the later halt and the earlier report",
			results:     []burlerengine.FixResult{{}, {}, fixDone},
			errs:        []error{errors.New("first failure"), errors.New("second failure"), nil},
			calls:       3,
			reportOnFix: []int{0},
			want: []burlerengine.FixRerun{
				{},
				{Reason: "the round halted: shedadapters: burler-fix (burler-fix): round 1 attempt 1: fix: first failure", Report: stamped},
				{Reason: "the round halted: shedadapters: burler-fix (burler-fix): round 1 attempt 1: fix: second failure", Report: stamped},
			},
		},
		{
			name:        "a call after a fixer that could not be stopped is told why the first attempt's report was set aside",
			results:     []burlerengine.FixResult{died, {}, fixDone},
			errs:        []error{nil, burlerengine.ErrHalfNotStopped, nil},
			calls:       2,
			reportOnFix: []int{0},
			want: []burlerengine.FixRerun{
				{},
				{Reason: `attempt 1's session ended with outcome "died" before the round finished`, Report: stamped},
				{Reason: `attempt 1's session ended with outcome "died" before the round finished`, Report: stamped},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			writeAcceptedRound(t, runDir, 1, "d1")
			if tt.recorded != nil {
				if err := updateRoundSnapshot(runDir, 1, func(rec *roundSnapshot, _ bool) { rec.FixerRerun = tt.recorded }); err != nil {
					t.Fatalf("updateRoundSnapshot: %v", err)
				}
			}
			runner := &shedfake.BurlerHalfRunner{FixResults: tt.results, FixErrs: tt.errs}
			runner.DuringFix = func(call int) {
				if slices.Contains(tt.reportOnFix, call) {
					writeRoundFile(t, roundFixerReportPath(runDir, 1))
				}
			}
			p := newFixProducer(t, runDir, runner, newHalfSpec())

			for range tt.calls {
				_, _, _ = p.Call(context.Background())
			}

			if len(runner.GotFixOpts) != len(tt.want) {
				t.Fatalf("Fix calls = %d; want %d", len(runner.GotFixOpts), len(tt.want))
			}
			for i, want := range tt.want {
				if want.Report == stamped {
					want.Report = filepath.Join(runDir, "round-1-fixer-report-20260816T151326Z.md")
				}
				if got := runner.GotFixOpts[i].Rerun; got != want {
					t.Errorf("Fix call %d rerun = %+v; want %+v", i, got, want)
				}
			}
		})
	}
}

// resumeWritingRunner is a BurlerHalfRunner whose ResumeFix first runs before.
// That stands in for a resumed fixer that wrote a file.
type resumeWritingRunner struct {
	*shedfake.BurlerHalfRunner
	before func()
}

func (r resumeWritingRunner) ResumeFix(p burlerengine.Profile, opts burlerengine.RunOpts, digest string, live burlerengine.LiveHalf) (burlerengine.FixResult, error) {
	r.before()
	return r.BurlerHalfRunner.ResumeFix(p, opts, digest, live)
}

// TestBurlerFixProducer_Call_TellsAFixerOverAResumedSessionsReportWhy proves a fixer is told why.
// It is the fixer that follows a resumed session.
// The resumed session wrote the round's fixer report and died, so the report is archived before the fresh attempt.
func TestBurlerFixProducer_Call_TellsAFixerOverAResumedSessionsReportWhy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	runDir := t.TempDir()
	writeAcceptedRound(t, runDir, 1, "d1")
	fake := &shedfake.BurlerHalfRunner{
		LiveFixes:        []burlerengine.LiveHalf{{State: burlerengine.HalfLive}},
		ResumeFixResults: []burlerengine.FixResult{{Outcome: shuttleengine.OutcomeDied}},
		FixResults:       []burlerengine.FixResult{fixDone},
	}
	runner := resumeWritingRunner{BurlerHalfRunner: fake, before: func() { writeRoundFile(t, roundFixerReportPath(runDir, 1)) }}
	spec := newHalfSpec()
	p, err := NewBurlerFixProducer("burler-fix", "burler-review", BurlerHalfDeps{Runner: runner, Models: spec.models}, spec.profile, spec.opts, runDir, spec.now)
	if err != nil {
		t.Fatalf("NewBurlerFixProducer() error = %v; want nil", err)
	}

	shedfake.RequireOutcome(t, p, shedengine.Stuck)

	want := burlerengine.FixRerun{Reason: "that session never finished the round", Report: filepath.Join(runDir, "round-1-fixer-report-20260816T151326Z.md")}
	if len(fake.GotFixOpts) != 1 || fake.GotFixOpts[0].Rerun != want {
		t.Errorf("Fix opts = %+v; want one call given the rerun %+v", fake.GotFixOpts, want)
	}
}

// TestBurlerFixProducer_Call_Cancellation proves a cancelled context returns the cancellation error.
// That holds before the call and during a failing attempt.
// After a finished fix it still holds, and the finished round's artifacts survive.
func TestBurlerFixProducer_Call_Cancellation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("before the call nothing runs", func(t *testing.T) {
		t.Parallel()
		runner := &shedfake.BurlerHalfRunner{}
		p := newFixProducer(t, t.TempDir(), runner, newHalfSpec())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, _, err := p.Call(ctx); !errors.Is(err, context.Canceled) || runner.FixCalls != 0 {
			t.Errorf("Call() error = %v with %d Fix calls; want context.Canceled and none", err, runner.FixCalls)
		}
	})

	t.Run("during a failing attempt the report is archived", func(t *testing.T) {
		t.Parallel()
		runDir := t.TempDir()
		writeAcceptedRound(t, runDir, 1, "d1")
		ctx, cancel := context.WithCancel(context.Background())
		runner := &shedfake.BurlerHalfRunner{FixErrs: []error{errors.New("boom")}}
		runner.DuringFix = func(int) { writeRoundFile(t, roundFixerReportPath(runDir, 1)); cancel() }
		p := newFixProducer(t, runDir, runner, newHalfSpec())

		if _, _, err := p.Call(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("Call() error = %v; want context.Canceled over the runner's error", err)
		}
		requireArchived(t, runDir, "round-1-fixer-report.md", 1)
		snapshot, _, err := readRoundSnapshot(runDir, 1)
		want := fixerRerunRecord{ReviewDigest: "d1", Reason: "the run was cancelled while the fixer ran", Report: filepath.Join(runDir, "round-1-fixer-report-20260816T151326Z.md")}
		if err != nil || snapshot.FixerRerun == nil || *snapshot.FixerRerun != want {
			t.Errorf("round 1 snapshot rerun = %+v, %v; want %+v", snapshot.FixerRerun, err, want)
		}
	})

	t.Run("after a finished fix its artifacts survive", func(t *testing.T) {
		t.Parallel()
		runDir := t.TempDir()
		writeAcceptedRound(t, runDir, 1, "d1")
		ctx, cancel := context.WithCancel(context.Background())
		runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{fixDone}}
		runner.DuringFix = func(int) { writeRoundFile(t, roundFixerReportPath(runDir, 1)); cancel() }
		p := newFixProducer(t, runDir, runner, newHalfSpec())

		if _, _, err := p.Call(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("Call() error = %v; want context.Canceled", err)
		}
		for _, base := range []string{"round-1-review.md", "round-1-fixer-report.md", "round-1-acceptance.md"} {
			requireArchived(t, runDir, base, 0)
		}
	})
}

// TestBurlerFixProducer_Call_ProbeAndResume proves a live fixer is probed before anything is archived;
// it is resumed under the recorded digest, not respawned.
// A resumed finished fix is mapped like a spawned one;
// a resumed death falls through to a fresh attempt, and a half that is not live proceeds to the spawn.
// A probe error or an unstoppable fixer returns bare, and a resumed changed review archives the whole round.
func TestBurlerFixProducer_Call_ProbeAndResume(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	live := burlerengine.LiveHalf{State: burlerengine.HalfLive}

	tests := []struct {
		name          string
		probe         []burlerengine.LiveHalf
		probeErr      error
		resume        burlerengine.FixResult
		resumeErr     error
		wantErr       string
		wantErrIs     error
		wantFixes     int
		wantResumes   int
		wantReviewArc int
		// decisionReview makes the accepted review hold a decision-class finding and the row told a notifier.
		decisionReview bool
	}{
		{name: "not live proceeds to the spawn", wantFixes: 1},
		{name: "a live fixer is resumed without a decision notice", probe: []burlerengine.LiveHalf{live}, resume: fixDone, wantResumes: 1, decisionReview: true},
		{name: "a live fixer is resumed and finishes", probe: []burlerengine.LiveHalf{live}, resume: fixDone, wantResumes: 1},
		{name: "a resumed death falls through to a fresh attempt", probe: []burlerengine.LiveHalf{live}, resume: burlerengine.FixResult{Outcome: shuttleengine.OutcomeTimeout}, wantResumes: 1, wantFixes: 1},
		{name: "a resumed API-error stall falls through to a fresh attempt", probe: []burlerengine.LiveHalf{live}, resume: burlerengine.FixResult{Outcome: shuttleengine.OutcomeAPIError, Fix: burlerengine.Half{DeathCause: shuttleengine.SessionCauseAPIError}}, wantResumes: 1, wantFixes: 1},
		{name: "a resumed unrecognized outcome is a hard error", probe: []burlerengine.LiveHalf{live}, resume: burlerengine.FixResult{Outcome: "weird"}, wantErr: "unrecognized outcome", wantResumes: 1},
		{name: "a probe error returns bare", probeErr: errors.New("reed unreadable"), wantErr: "probe the fixer"},
		{name: "an unstoppable fixer returns bare", probe: []burlerengine.LiveHalf{live}, resumeErr: burlerengine.ErrHalfNotStopped, wantErrIs: burlerengine.ErrHalfNotStopped, wantResumes: 1},
		{name: "a resumed changed review archives the whole round", probe: []burlerengine.LiveHalf{live}, resumeErr: burlerengine.ErrReviewChanged, wantErrIs: burlerengine.ErrReviewChanged, wantResumes: 1, wantReviewArc: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			writeAcceptedRound(t, runDir, 1, "recorded")
			spec := newHalfSpec()
			var lines []string
			if tt.decisionReview {
				review := "---\nverdict: APPROVED\nfindings:\n  - id: D1\n    severity: LOW\n    class: decision\n    location: plan.md:4\n    summary: cache scope left open\n    fix: ask the parent to record the cache scope\n---\n### [LOW] cache scope left open\n"
				if err := os.WriteFile(roundReviewPath(runDir, 1), []byte(review), 0o644); err != nil {
					t.Fatalf("WriteFile(review): %v", err)
				}
				spec.notifyParent = func(line string) error {
					lines = append(lines, line)
					return nil
				}
			}
			runner := &shedfake.BurlerHalfRunner{
				LiveFixes: tt.probe, ProbeFixErrs: []error{tt.probeErr},
				ResumeFixResults: []burlerengine.FixResult{tt.resume}, ResumeFixErrs: []error{tt.resumeErr},
				FixResults: []burlerengine.FixResult{fixDone},
			}
			runner.DuringFix = func(int) { writeRoundFile(t, roundFixerReportPath(runDir, 1)) }
			p := newFixProducer(t, runDir, runner, spec)

			_, ptr, err := p.Call(context.Background())

			if len(lines) != 0 {
				t.Errorf("parent lines = %q; want none on the resume of a live fixer", lines)
			}
			wantErr := tt.wantErr != "" || tt.wantErrIs != nil
			if (err != nil) != wantErr {
				t.Fatalf("Call() error = %v; want an error: %v", err, wantErr)
			}
			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Call() error = %q; want it to contain %q", err, tt.wantErr)
			}
			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Errorf("Call() error = %v; want it to wrap %v", err, tt.wantErrIs)
			}
			if runner.FixCalls != tt.wantFixes || runner.ResumeFixCalls != tt.wantResumes {
				t.Errorf("Fix calls %d, ResumeFix calls %d; want %d and %d", runner.FixCalls, runner.ResumeFixCalls, tt.wantFixes, tt.wantResumes)
			}
			if tt.wantResumes > 0 && (runner.GotResumeFixDigests[0] != "recorded" || runner.GotLiveFixes[0] != live) {
				t.Errorf("ResumeFix digests %v live %+v; want the recorded digest and the probed half", runner.GotResumeFixDigests, runner.GotLiveFixes)
			}
			requireArchived(t, runDir, "round-1-review.md", tt.wantReviewArc)
			requireArchived(t, runDir, "round-1-acceptance.md", tt.wantReviewArc)
			if !wantErr && ptr.Path != roundReviewPath(runDir, 1) {
				t.Errorf("Call() Path = %q; want round 1's review", ptr.Path)
			}
			if len(runner.GotProbeFixOpts) != 1 || runner.GotProbeFixOpts[0].Round != "1" {
				t.Errorf("probe opts = %+v; want one probe under round token 1", runner.GotProbeFixOpts)
			}
		})
	}
}
