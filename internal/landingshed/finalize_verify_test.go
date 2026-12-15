// finalize_verify_test.go tests the clean-tree checks and the post-merge verify gate.
// Finalize.mergeAndGate wires both around every merge of the parent.
// The tests run them against fake verifytree seams, a scripted resolver and the package's fake merger.

package landingshed

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/google/go-cmp/cmp"
)

// The clean-tree checks one mergeAndGate pass makes, by their zero-based position within it.
const (
	finalizeCleanBeforeMergeIn = iota
	finalizeCleanAfterMergeIn
	finalizeCleanAfterVerify
	finalizeChecksPerMergeIn
)

// finalizeLockFreeChecks counts the clean-tree checks of the merge-in with no lock.
// They come before the first mergeAndGate pass.
// That merge-in runs no verify, so it checks before and after itself alone.
const finalizeLockFreeChecks = 2

// scriptedResolver returns results[i] on the i-th Resolve call, clamped to the last entry.
type scriptedResolver struct {
	results []mergeresolve.Result
	calls   int
	sources []string
	tips    []string
}

func (r *scriptedResolver) Resolve(ctx context.Context, source, tip string) (mergeresolve.Result, error) {
	idx := r.calls
	r.calls++
	r.sources = append(r.sources, source)
	r.tips = append(r.tips, tip)
	if idx >= len(r.results) {
		idx = len(r.results) - 1
	}
	return r.results[idx], nil
}

// finalizeVerifyFixture is a Finalize over a real gate with fake verifytree seams.
type finalizeVerifyFixture struct {
	fz         *Finalize
	gate       *gateFixture
	merger     *recordingParentMerger
	markedDone int
}

func newFinalizeVerifyFixture(t *testing.T, res resolver, results ...mergeCallResult) *finalizeVerifyFixture {
	t.Helper()
	fx := &finalizeVerifyFixture{gate: newGateFixture(t, "finalize", "go test ./...", nil)}
	deps := newTestDeps(t)
	deps.MarkTaskDone = func() error { fx.markedDone++; return nil }
	if len(results) == 0 {
		results = []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}}}
	}
	fx.merger = &recordingParentMerger{results: results}
	fx.fz = &Finalize{
		deps:         deps,
		resolver:     res,
		gate:         fx.gate.gate,
		parentOpener: func() (parentMerger, error) { return fx.merger, nil },
	}
	return fx
}

func resolved(alreadyUpToDate bool) mergeresolve.Result {
	return mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved, AlreadyUpToDate: alreadyUpToDate}
}

// requireNotLanded fails the test when the parent-side merge or the board update ran.
func (fx *finalizeVerifyFixture) requireNotLanded(t *testing.T) {
	t.Helper()
	if len(fx.merger.calls) != 0 {
		t.Errorf("merge calls = %d; want none after a halted gate", len(fx.merger.calls))
	}
	if fx.markedDone != 0 {
		t.Errorf("MarkTaskDone called %d time(s); want never", fx.markedDone)
	}
}

// TestFinalizeVerify_Lands pins that a passing verify, or one the verified-tree record skips, lets the landing proceed:
// the merge runs once, the verify is asked once at site Finalize, and each merge-in's clean-tree checks are made.
//
//testtiming:keep pins the verify call count, the Finalize site label and the clean-tree check count on the landing path, which its covering tests do not assert
func TestFinalizeVerify_Lands(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name            string
		alreadyUpToDate bool
		result          verifytree.Result
	}{
		{"pass", false, verifytree.Result{Status: verifytree.StatusPassed}},
		{"verified tree skips", true, verifytree.Result{Status: verifytree.StatusSkipped}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFinalizeVerifyFixture(t, &recordingResolver{result: resolved(tt.alreadyUpToDate)})
			fx.gate.fake.result = tt.result
			shedfake.RequireOutcome(t, fx.fz, shedengine.Done)
			if len(fx.merger.calls) != 1 {
				t.Errorf("merge calls = %d; want 1", len(fx.merger.calls))
			}
			if fx.gate.fake.verifyCalls != 1 || fx.gate.fake.site.Label != "Finalize" {
				t.Errorf("verify calls = %d, site = %+v; want 1 call at site Finalize", fx.gate.fake.verifyCalls, fx.gate.fake.site)
			}
			if want := finalizeLockFreeChecks + finalizeChecksPerMergeIn; fx.gate.fake.dirtyCalls != want {
				t.Errorf("clean-tree checks = %d; want %d", fx.gate.fake.dirtyCalls, want)
			}
		})
	}
}

// TestFinalizeVerify_Fail pins that a failed verify spawns the finalize fixer and writes the landing failure record.
// It also pins that a fixer which spends its attempt without a fix halts naming the log and lands nothing.
//
//testtiming:keep pins the landing failure record's gate kind and row, which TestFinalize_GateAndFixer does not assert
func TestFinalizeVerify_Fail(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newFinalizeGateFixture(t)
	fx.fz.deps.Config.FinalizeFixAttempts = 1
	fx.scriptGate(verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1})
	fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}

	outcome, ptr := fx.call(t)

	// The record names the run of the fixer's own turn, the last verify that failed.
	log := filepath.Join(fx.gate.paths.Dir, "verify-2.log")
	requireHalt(t, outcome, ptr, "spent every attempt", log)
	if len(fx.seats.tables) != 1 {
		t.Errorf("fixer sessions = %d; want 1", len(fx.seats.tables))
	}
	failure, found, err := verifytree.ReadLandingFailure(fx.gate.paths)
	if err != nil || !found || failure.Kind != "finalize" || failure.LogPath != log {
		t.Errorf("landing failure record = %+v, %v, %v; want kind finalize naming %s", failure, found, err, log)
	}
	if len(fx.merger.calls) != 0 {
		t.Errorf("merge calls = %d; want none after a halted gate", len(fx.merger.calls))
	}
}

// TestFinalizeVerify_FailureRecord pins what the landing failure record keeps of a failed verify.
// A told trace is copied onto it, and a trace error leaves the trace fields empty.
// An empty HEAD asks for no trace, and a build failure line writes a build record with the blocked tier and no tests.
func TestFinalizeVerify_FailureRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	traced := verifytree.FailureTrace{
		Cards: []verifytree.TracedCard{{
			Number: 3, Glyphs: []string{"internal/a#Run"}, Locations: []string{"internal/a/a.go:3"}, Batch: 2,
			Range: verifytree.CommitRange{From: "aaa", To: "bbb"},
		}},
		LaterRange: verifytree.CommitRange{From: "bbb", To: "ccc"},
		Untraced:   []string{"internal/z/z.go:1"},
	}
	tierLog := gateslot.TierSummaryLine(gateslot.RunRecord{Tier: 0, ScopeForm: "all", Discovered: 1, Failed: 1, ExitCode: 1}, "/runs/a.log") + "\n"
	buildLog := gateslot.BuildSummaryLine(gateslot.RunRecord{Tier: 1, Build: true, ExitCode: 1}, "/runs/b.log") + "\n"
	tests := []struct {
		name string
		log  string
		// trace is the told trace seam; nil leaves it unwired.
		trace func(log, head string) (verifytree.FailureTrace, error)
		// head overrides the recorder's HEAD read when non-nil.
		head       func() (string, error)
		wantBuild  bool
		wantTier   int
		wantTests  int
		wantTrace  verifytree.FailureTrace
		wantCalled bool
	}{
		{
			name:  "a told trace is copied onto the record",
			log:   tierLog,
			trace: func(string, string) (verifytree.FailureTrace, error) { return traced, nil },

			wantTests: 1, wantTrace: traced, wantCalled: true,
		},
		{
			name: "a trace error writes the record without the trace",
			log:  tierLog,
			trace: func(string, string) (verifytree.FailureTrace, error) {
				return traced, errors.New("no webster state")
			},
			wantTests: 1, wantCalled: true,
		},
		{
			name:      "an empty HEAD asks for no trace",
			log:       tierLog,
			trace:     func(string, string) (verifytree.FailureTrace, error) { return traced, nil },
			head:      func() (string, error) { return "", nil },
			wantTests: 1,
		},
		{
			name:      "a build failure line writes a build record with the blocked tier and no tests",
			log:       buildLog,
			wantBuild: true, wantTier: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFinalizeGateFixture(t)
			fx.fz.deps.Config.FinalizeFixAttempts = 1
			fx.scriptGate(verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1})
			fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
			writeVerifyLog(t, fx.gate, tt.log)
			recorder := fx.gate.gate.recorder
			recorder.failingTests = func(string) []verifytree.FailedTest {
				return []verifytree.FailedTest{{Package: "example.com/p", Test: "TestX"}}
			}
			called := false
			if tt.trace != nil {
				recorder.traceFailure = func(log, head string) (verifytree.FailureTrace, error) {
					called = true
					if log != tt.log || head == "" {
						t.Errorf("traceFailure(%q, %q); want the verify log and a HEAD", log, head)
					}
					return tt.trace(log, head)
				}
			}
			if tt.head != nil {
				recorder.head = tt.head
			}

			fx.call(t)

			failure, found, err := verifytree.ReadLandingFailure(fx.gate.paths)
			if err != nil || !found {
				t.Fatalf("ReadLandingFailure() = _, %v, %v; want a record", found, err)
			}
			if failure.Build != tt.wantBuild || failure.Tier != tt.wantTier || len(failure.Tests) != tt.wantTests {
				t.Errorf("failure record build/tier/tests = %v/%d/%d; want %v/%d/%d", failure.Build, failure.Tier, len(failure.Tests), tt.wantBuild, tt.wantTier, tt.wantTests)
			}
			got := verifytree.FailureTrace{Cards: failure.Cards, LaterRange: failure.LaterRange, Untraced: failure.Untraced}
			if diff := cmp.Diff(tt.wantTrace, got); diff != "" {
				t.Errorf("record trace fields mismatch (-want +got):\n%s", diff)
			}
			if called != tt.wantCalled {
				t.Errorf("traceFailure called = %v; want %v", called, tt.wantCalled)
			}
		})
	}
}

// TestFinalizeVerify_RunnerCrashHaltsWithoutFixer pins a halt when every failed run crashed its test runner.
// The halt names the crashed runs; no fixer session, landing failure record or landing follows.
func TestFinalizeVerify_RunnerCrashHaltsWithoutFixer(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newFinalizeGateFixture(t)
	fx.scriptGate(verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 134, RunnerCrash: true, Detail: "gate test runner crashed with no failing test: tier1 (exit 134, SIGABRT)"})

	outcome, ptr := fx.call(t)

	requireHalt(t, outcome, ptr, "test runner crashed", "tier1 (exit 134, SIGABRT)", "no fixer runs")
	if len(fx.seats.tables) != 0 {
		t.Errorf("fixer sessions = %d; want none after a runner crash", len(fx.seats.tables))
	}
	if _, found, err := verifytree.ReadLandingFailure(fx.gate.paths); err != nil || found {
		t.Errorf("ReadLandingFailure() = (_, %v, %v); want no record for a runner crash", found, err)
	}
	if len(fx.merger.calls) != 0 {
		t.Errorf("merge calls = %d; want none after a halted gate", len(fx.merger.calls))
	}
}

// TestFinalizeVerify_DirtyTreeHalts pins that a dirty tree at any of the three points ends Stuck, naming the paths.
// The halt comes before the parent-side merge.
func TestFinalizeVerify_DirtyTreeHalts(t *testing.T) {
	tiergate.Require(t, 0)
	cases := []struct {
		name       string
		point      int
		wantPoint  string
		wantResolv int
		wantVerify int
	}{
		{"before the merge-in", finalizeCleanBeforeMergeIn, "before the merge-in", 0, 0},
		{"after the merge-in", finalizeCleanAfterMergeIn, "after the merge-in", 1, 0},
		{"after the verify", finalizeLockFreeChecks + finalizeCleanAfterVerify, "after the verify", 2, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := &scriptedResolver{results: []mergeresolve.Result{resolved(false)}}
			fx := newFinalizeVerifyFixture(t, res)
			fx.gate.fake.dirtyAt(tc.point, "stray.txt", "gen/out.go")

			reason := requireFinalizeReason(t, shedfake.RequireOutcome(t, fx.fz, shedengine.Stuck))
			for _, want := range []string{tc.wantPoint, "stray.txt", "gen/out.go"} {
				if !strings.Contains(reason, want) {
					t.Errorf("reason %q lacks %q", reason, want)
				}
			}
			fx.requireNotLanded(t)
			if res.calls != tc.wantResolv {
				t.Errorf("resolver calls = %d; want %d", res.calls, tc.wantResolv)
			}
			if fx.gate.fake.verifyCalls != tc.wantVerify {
				t.Errorf("verify calls = %d; want %d", fx.gate.fake.verifyCalls, tc.wantVerify)
			}
		})
	}
}

// TestFinalizeVerify_RetryMergeInIsBracketedAgain pins that the retry's second merge-in is verified and clean-checked.
// A second verify that fails, or a dirty tree after that merge-in, ends Stuck and nothing lands.
func TestFinalizeVerify_RetryMergeInIsBracketedAgain(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		setup func(fx *finalizeVerifyFixture)
		check func(t *testing.T, fx *finalizeVerifyFixture, reason string)
	}{
		{
			name: "second verify fails",
			setup: func(fx *finalizeVerifyFixture) {
				fx.gate.fake.onVerify = func() {
					if fx.gate.fake.verifyCalls == 2 {
						fx.gate.fake.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
					}
				}
			},
			check: func(t *testing.T, fx *finalizeVerifyFixture, _ string) {
				if fx.gate.fake.verifyCalls != 2 {
					t.Errorf("verify calls = %d; want 2", fx.gate.fake.verifyCalls)
				}
			},
		},
		{
			name: "retry's clean-tree checks run again",
			setup: func(fx *finalizeVerifyFixture) {
				fx.gate.fake.dirtyAt(finalizeLockFreeChecks+finalizeChecksPerMergeIn+finalizeCleanAfterMergeIn, "retry-stray.txt")
			},
			check: func(t *testing.T, _ *finalizeVerifyFixture, reason string) {
				if !strings.Contains(reason, "retry-stray.txt") || !strings.Contains(reason, "after the merge-in") {
					t.Errorf("reason %q lacks the retry's dirty path or point", reason)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := &scriptedResolver{results: []mergeresolve.Result{resolved(false), resolved(false)}}
			fx := newFinalizeVerifyFixture(t, res, mergeCallResult{err: &fabricengine.ErrMergeInRequired{}})
			tt.setup(fx)

			reason := requireFinalizeReason(t, shedfake.RequireOutcome(t, fx.fz, shedengine.Stuck))
			tt.check(t, fx, reason)
			if res.calls != 3 || len(fx.merger.calls) != 1 || fx.markedDone != 0 {
				t.Errorf("resolver calls = %d, merge calls = %d, marked done = %d; want 3, 1, 0", res.calls, len(fx.merger.calls), fx.markedDone)
			}
		})
	}
}
