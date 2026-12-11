// handback_test.go pins which blocked stops HandsBack hands to the orch.

package landingshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// TestGateHaltKind pins the landing-halt kind of each gate result a landing row halts on with no fixer,
// and that only a budget-only result, a memory pressure stop and a lost prebuilt binary are transient.
func TestGateHaltKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name          string
		result        verifytree.Result
		want          HaltKind
		wantTransient bool
	}{
		{"MemoryPressure", verifytree.Result{MemoryPressure: true}, HaltMemoryPressure, true},
		{"MemoryPressureBesideBudget", verifytree.Result{MemoryPressure: true, BudgetFindings: "pkg over budget"}, HaltMemoryPressure, true},
		{"ConfigRefused", verifytree.Result{ConfigRefused: true}, HaltConfigRefused, false},
		{"RunnerCrash", verifytree.Result{RunnerCrash: true}, HaltRunnerCrash, false},
		{"RunnerCrashBesideBudget", verifytree.Result{RunnerCrash: true, BudgetFindings: "pkg over budget"}, HaltRunnerCrash, false},
		{"PrebuiltLost", verifytree.Result{PrebuiltLost: true}, HaltPrebuiltLost, true},
		{"BudgetOnly", verifytree.Result{BudgetFindings: "pkg over budget"}, HaltBudgetOnly, true},
		{"BudgetBesideOtherFailures", verifytree.Result{BudgetFindings: "pkg over budget", OtherFailuresStand: true}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := gateHaltKind(tt.result)
			if got != tt.want {
				t.Errorf("gateHaltKind(%+v) = %q; want %q", tt.result, got, tt.want)
			}
			if transient := TransientHalt(string(got)); transient != tt.wantTransient {
				t.Errorf("TransientHalt(%q) = %v; want %v", got, transient, tt.wantTransient)
			}
		})
	}
	if TransientHalt(string(HaltFixerSpent)) {
		t.Errorf("TransientHalt(%q) = true; want false", HaltFixerSpent)
	}
}

func TestHandsBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		producer     string
		reason       string
		want         bool
		wantEscalate bool
	}{
		{"LandingStopAtParentAlign", "Parent-Align", LandingStopPrefix + "the fixer escalated; way forward: resolve it, then `lym loom resume`", true, false},
		{"LandingStopAtFinalize", "Finalize", LandingStopPrefix + "the fixer's change is over the caps; way forward: review it", true, false},
		{"UndecodableAttemptRecordAtParentAlign", "Parent-Align", LandingStopPrefix + "the fixer attempt record of Parent-Align does not decode: p; way forward: remove p", true, false},
		{"UndecodableAttemptRecordAtFinalize", "Finalize", LandingStopPrefix + "the fixer attempt record of Finalize does not decode: p; way forward: remove p", true, false},
		{"LockRecheckAtFinalize", "Finalize", LandingStopPrefix + "the parent lock on \"main\" no longer names this run; nothing was landed", true, false},
		{"RerouteCapAtFinalize", "Finalize", shedengine.ReasonRerouteCapReached + ": Finalize rerouted to Parent-Align 3 times since its last done; way forward: x", false, false},
		{"RerouteCapAtWebster", "Webster", shedengine.ReasonRerouteCapReached + ": Webster rerouted to Plan-Write 3 times since its last done; way forward: x", false, false},
		{"RerouteCapAtParentAlign", "Parent-Align", shedengine.ReasonRerouteCapReached + ": Parent-Align rerouted to Webster 3 times since its last done; way forward: x", false, false},
		{"LandingStopPrefixAtOtherRow", "Describe", LandingStopPrefix + "the fixer escalated", false, false},
		{"UnrelatedReasonAtFinalize", "Finalize", "dirty parent: the parent's code checkout has tracked changes", false, false},
		{"EscalateAtParentAlign", "Parent-Align", EscalateStopPrefix + "the fixer escalated; way forward: record the decision", false, true},
		{"EscalateAtFinalize", "Finalize", EscalateStopPrefix + "the fixer escalated; way forward: record the decision", false, true},
		{"EscalateAtOtherRow", "Describe", EscalateStopPrefix + "the fixer escalated", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := HandsBack(tt.producer, tt.reason); got != tt.want {
				t.Errorf("HandsBack(%q, %q) = %v; want %v", tt.producer, tt.reason, got, tt.want)
			}
			if got := EscalateHalt(tt.producer, tt.reason); got != tt.wantEscalate {
				t.Errorf("EscalateHalt(%q, %q) = %v; want %v", tt.producer, tt.reason, got, tt.wantEscalate)
			}
		})
	}
}
