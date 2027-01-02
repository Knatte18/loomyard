// handback_test.go pins the landing-halt kind of each gate result a landing row halts on with no fixer,
// which kinds are transient,
// and which blocked stops are hand-backs to the orch or escalate halts.

package landingshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestGateHaltKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name          string
		result        verifytree.Result
		want          HaltKind
		wantTransient bool
	}{
		{"MemoryPressure", verifytree.Result{Cause: gateslot.CauseMemoryPressure}, HaltMemoryPressure, true},
		{"MemoryPressureBesideBudget", verifytree.Result{Cause: gateslot.CauseMemoryPressure, BudgetFindings: "pkg over budget"}, HaltMemoryPressure, true},
		{"TempSpace", verifytree.Result{Cause: gateslot.CauseTempSpace}, HaltTempSpace, true},
		{"ConfigRefused", verifytree.Result{Cause: gateslot.CauseConfigRefused}, HaltConfigRefused, false},
		{"RunnerCrash", verifytree.Result{Cause: gateslot.CauseRunnerCrash}, HaltRunnerCrash, false},
		{"RunnerCrashBesideBudget", verifytree.Result{Cause: gateslot.CauseRunnerCrash, BudgetFindings: "pkg over budget"}, HaltRunnerCrash, false},
		{"PrebuiltLost", verifytree.Result{Cause: gateslot.CausePrebuiltLost}, HaltPrebuiltLost, true},
		{"FarmFault", verifytree.Result{Cause: gateslot.CauseFarmFault}, HaltNoFailingRun, true},
		{"FarmLack", verifytree.Result{Cause: gateslot.CauseFarmLack}, HaltFarmLack, false},
		{"MissingToolchain", verifytree.Result{Cause: gateslot.CauseMissingToolchain}, HaltMissingToolchain, false},
		{"TentRefused", verifytree.Result{Cause: gateslot.CauseTentRefused}, HaltTentRefused, false},
		{"QuotaUsedUp", verifytree.Result{Cause: gateslot.CauseQuotaUsedUp}, HaltQuotaUsedUp, true},
		{"ServiceDown", verifytree.Result{Cause: gateslot.CauseServiceDown}, HaltServiceDown, true},
		{"BudgetOnly", verifytree.Result{BudgetFindings: "pkg over budget"}, HaltBudgetOnly, true},
		{"BudgetOnlyBesideATimeout", verifytree.Result{TimedOut: true, BudgetFindings: "pkg over budget"}, HaltBudgetOnly, true},
		{"BudgetBesideOtherFailures", verifytree.Result{BudgetFindings: "pkg over budget", OtherFailuresStand: true}, "", false},
		{"TimedOut", verifytree.Result{TimedOut: true}, "", false},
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
	if !TransientHalt(string(HaltNoFailingRun)) {
		t.Errorf("TransientHalt(%q) = false; want true", HaltNoFailingRun)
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
		{"LandingStopAtFinalize", "Finalize", LandingStopPrefix + "the fixer's change is over the caps; way forward: review it", true, false},
		{"UndecodableAttemptRecordAtFinalize", "Finalize", LandingStopPrefix + "the fixer attempt record of Finalize does not decode: p; way forward: remove p", true, false},
		{"LockRecheckAtFinalize", "Finalize", LandingStopPrefix + "the parent lock on \"main\" no longer names this run; nothing was landed", true, false},
		{"RerouteCapAtFinalize", "Finalize", shedengine.ReasonRerouteCapReached + ": Finalize rerouted to Weave 3 times since its last done; way forward: x", false, false},
		{"RerouteCapAtWeave", "Weave", shedengine.ReasonRerouteCapReached + ": Weave rerouted to Plan-Write 3 times since its last done; way forward: x", false, false},
		{"LandingStopPrefixAtOtherRow", "Describe", LandingStopPrefix + "the fixer escalated", false, false},
		{"UnrelatedReasonAtFinalize", "Finalize", "dirty parent: the parent's code checkout has tracked changes", false, false},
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
