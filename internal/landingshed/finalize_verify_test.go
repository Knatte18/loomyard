// finalize_verify_test.go tests the clean-tree checks Finalize makes around each merge of the parent.
// It also tests the failure record its landing gate leaves for the fixer.

package landingshed

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestFinalizeVerify_DirtyTreeHalts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// check is the zero-based clean-tree check that finds the tree dirty.
		// The merge made with no lock has two checks and each gated pass three.
		check int
		// retried makes the first parent-side merge ask for another merge of the parent.
		retried   bool
		wantPoint string
		// wantMerges, wantVerifies and wantLandings count what ran before the halt.
		wantMerges, wantVerifies, wantLandings int
	}{
		{name: "before the merge-in", check: 0, wantPoint: "before the merge-in"},
		{name: "after the merge-in", check: 1, wantPoint: "after the merge-in", wantMerges: 1},
		{name: "after the retry's merge-in", check: 6, retried: true, wantPoint: "after the merge-in", wantMerges: 3, wantVerifies: 1, wantLandings: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFinalizeGateFixture(t)
			resolver := &countingResolver{}
			fx.fz.resolver = resolver
			if tt.retried {
				fx.merger.results = []mergeCallResult{{err: &fabricengine.ErrMergeInRequired{}}}
			}
			fx.gate.fake.dirtyAt(tt.check, "stray.txt")

			outcome, ptr := fx.call(t)

			if outcome != shedengine.Stuck || !strings.Contains(ptr.Reason, tt.wantPoint) || !strings.Contains(ptr.Reason, "stray.txt") {
				t.Errorf("Call() = %q, %+v; want Stuck naming stray.txt %s", outcome, ptr, tt.wantPoint)
			}
			if resolver.calls != tt.wantMerges || fx.gate.fake.verifyCalls != tt.wantVerifies || len(fx.merger.calls) != tt.wantLandings {
				t.Errorf("merges of the parent = %d, verify calls = %d, parent-side merges = %d; want %d, %d and %d",
					resolver.calls, fx.gate.fake.verifyCalls, len(fx.merger.calls), tt.wantMerges, tt.wantVerifies, tt.wantLandings)
			}
		})
	}
}

func TestFinalizeVerify_FailureRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failed := []verifytree.FailedTest{{Package: "example.com/p", Test: "TestX"}}
	traced := verifytree.FailureTrace{
		Cards:    []verifytree.TracedCard{{Number: 3, Glyphs: []string{"internal/a#Run"}, Locations: []string{"internal/a/a.go:3"}, Range: verifytree.CommitRange{From: "aaa", To: "bbb"}}},
		Untraced: []string{"internal/z/z.go:1"},
	}
	tests := []struct {
		name      string
		log       string
		wantBuild bool
		wantTier  int
		wantTests []verifytree.FailedTest
		wantTrace verifytree.FailureTrace
	}{
		{
			name:      "a failed test is recorded with its trace",
			log:       gateslot.TierSummaryLine(gateslot.RunRecord{Tier: 0, ScopeForm: "all", Discovered: 1, Failed: 1, ExitCode: 1}, "/runs/a.log") + "\n",
			wantTests: failed, wantTrace: traced,
		},
		{
			name:      "a failed build is recorded with the tier it blocked and no tests",
			log:       gateslot.BuildSummaryLine(gateslot.RunRecord{Tier: 1, Build: true, ExitCode: 1}, "/runs/b.log") + "\n",
			wantBuild: true, wantTier: 1, wantTrace: traced,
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
			recorder.failingTests = func(string) []verifytree.FailedTest { return failed }
			recorder.traceFailure = func(log, head string) (verifytree.FailureTrace, error) {
				if log != tt.log || head == "" {
					t.Errorf("trace asked for log %q at head %q; want the failed verify's log and a head", log, head)
				}
				return traced, nil
			}

			fx.call(t)

			got, found, err := verifytree.ReadLandingFailure(fx.gate.paths)
			if err != nil || !found {
				t.Fatalf("ReadLandingFailure() = _, %v, %v; want a record", found, err)
			}
			if got.Build != tt.wantBuild || got.Tier != tt.wantTier || len(got.Tests) != len(tt.wantTests) {
				t.Errorf("failure record = %+v; want build %v, tier %d and tests %v", got, tt.wantBuild, tt.wantTier, tt.wantTests)
			}
			if trace := (verifytree.FailureTrace{Cards: got.Cards, LaterRange: got.LaterRange, Untraced: got.Untraced}); !reflect.DeepEqual(trace, tt.wantTrace) {
				t.Errorf("failure record trace = %+v; want %+v", trace, tt.wantTrace)
			}
		})
	}
}
