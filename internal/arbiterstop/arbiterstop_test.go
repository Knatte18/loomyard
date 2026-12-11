// arbiterstop_test.go pins the eligibility answer the Go driver's escalation fact takes.

package arbiterstop

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCheck_RefusesLandingHalts pins Check's refusal of a blocked landing halt, ending in HandBackWayForward.
// It also pins that Check admits a Webster reroute-cap halt and an ordinary blocked halt.
func TestCheck_RefusesLandingHalts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		producer string
		reason   string
		wantErr  bool
		// wantHandsBack is HandsBack's answer over producer and reason.
		wantHandsBack bool
	}{
		{name: "landing halt at Finalize", producer: "Finalize", reason: landingshed.LandingStopPrefix + "the fixer escalated; way forward: resolve it, then `lym loom resume`", wantErr: true, wantHandsBack: true},
		{name: "decision halt at Discussion-Bouncer", producer: "Discussion-Bouncer", reason: shedadapters.DecisionHaltPrefix + "bouncer Discussion-Bouncer: round 2's recorded accept is held by a refusal; way forward: x", wantErr: true, wantHandsBack: true},
		{name: "blocked halt at Discussion-Bouncer without the prefix", producer: "Discussion-Bouncer", reason: "a plain halt"},
		{name: "reroute-cap halt at Webster", producer: "Webster", reason: shedengine.ReasonRerouteCapReached + ": Webster rerouted to Plan-Write 3 times; way forward: x"},
		{name: "ordinary blocked halt", producer: "Plan-Write", reason: "a plain halt"},
		{name: "escalate halt at Finalize", producer: "Finalize", reason: landingshed.EscalateStopPrefix + "the fixer of Finalize found a parent change that conflicts with a decision of the record; way forward: record the deciding decision, then `lym loom resume`"},
		{name: "escalate halt at Parent-Align", producer: "Parent-Align", reason: landingshed.EscalateStopPrefix + "the fixer of Parent-Align found a parent change that conflicts with a decision of the record; way forward: record the deciding decision, then `lym loom resume`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			readers := Readers{
				PendingEscalation: func(string) (shedadapters.EscalationCause, string, bool, error) { return "", "", false, nil },
				InterruptPolicy:   func(string) string { return "" },
			}
			status := shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: tt.producer, Error: tt.reason}

			_, err := Check(status, "", "", readers)

			if (err != nil) != tt.wantErr {
				t.Fatalf("Check() error = %v; want an error: %v", err, tt.wantErr)
			}
			if tt.wantErr && !strings.HasSuffix(err.Error(), HandBackWayForward) {
				t.Errorf("Check() error = %q; want it to end with %q", err, HandBackWayForward)
			}
			if got := HandsBack(tt.producer, tt.reason); got != tt.wantHandsBack {
				t.Errorf("HandsBack(%q, %q) = %v; want %v", tt.producer, tt.reason, got, tt.wantHandsBack)
			}
		})
	}
}

// TestEligibility_BattenRule pins batten's rule through Check:
// a tackler-escalated stop is eligible unless it is a spent budget, an unmet precondition or a pause-honoured Land stop.
// Those refusals end in BattenHandBackWayForward.
// Loom-shaped readers keep loom's answer for the budget and precondition stops.
func TestEligibility_BattenRule(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	loomReaders := Readers{
		PendingEscalation: func(string) (shedadapters.EscalationCause, string, bool, error) { return "", "", false, nil },
		InterruptPolicy:   func(string) string { return "" },
	}
	tests := []struct {
		name     string
		readers  Readers
		status   shedengine.Status
		kind     string
		wantErr  bool
		wantWays string
	}{
		{name: "blocked Land with a deploy error", readers: NewBattenReaders(), status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: battenrecipe.NameLand, Error: "deploy failed"}},
		{name: "failed Worktree-Teardown of kind producer", readers: NewBattenReaders(), status: shedengine.Status{State: shedengine.StateFailed, CurrentProducer: battenrecipe.NameWorktreeTeardown, Error: "teardown failed"}, kind: shedverbs.KindProducer},
		{name: "spent budget", readers: NewBattenReaders(), status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Write", Error: shedengine.ReasonBounceBudgetExhausted + ": x"}, wantErr: true, wantWays: BattenHandBackWayForward},
		{name: "unmet precondition", readers: NewBattenReaders(), status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Write", Error: shedengine.ReasonPreconditionUnmet + ": x"}, wantErr: true, wantWays: BattenHandBackWayForward},
		{name: "pause-honoured Land stop", readers: NewBattenReaders(), status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: battenrecipe.NameLand, Error: battenshed.PauseHonouredPrefix + ": a pause was requested"}, wantErr: true, wantWays: BattenHandBackWayForward},
		{name: "loom keeps a spent budget eligible", readers: loomReaders, status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Write", Error: shedengine.ReasonBounceBudgetExhausted + ": x"}},
		{name: "loom keeps an unmet precondition eligible", readers: loomReaders, status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Write", Error: shedengine.ReasonPreconditionUnmet + ": x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := Check(tt.status, tt.kind, "", tt.readers)

			if (err != nil) != tt.wantErr {
				t.Fatalf("Check() error = %v; want an error: %v", err, tt.wantErr)
			}
			if tt.wantErr && !strings.HasSuffix(err.Error(), tt.wantWays) {
				t.Errorf("Check() error = %q; want it to end with %q", err, tt.wantWays)
			}
		})
	}
}

// TestEligibility_InterruptedPawlRows pins that an interrupted stop is eligible at Beam-Up, Beam-Await and Beam-Down:
// each row's stop carries the interrupt policy that loomshed looks up for it,
// so the arbiter admits an interrupted stop the driver re-stepped past its repair cap.
func TestEligibility_InterruptedPawlRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, row := range []string{pawlengine.NameBeamUp, pawlengine.NameBeamAwait, pawlengine.NameBeamDown} {
		t.Run(row, func(t *testing.T) {
			t.Parallel()
			stop := Stop{State: shedengine.StateFailed, Producer: row, Kind: shedverbs.KindInterrupted, InterruptPolicy: loomshed.InterruptPolicyFor(row)}

			if err := Eligibility(stop); err != nil {
				t.Errorf("Eligibility(interrupted at %s) = %v; want nil", row, err)
			}
		})
	}
}

// TestCheckStop_CarriesAutonomy pins the level on the Stop CheckStop returns for an admitted budget escalation.
// The level is the Autonomy reader's answer, or AutonomyOff when no reader is set.
func TestCheckStop_CarriesAutonomy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		autonomy func() dobbyengine.AutonomyLevel
		want     dobbyengine.AutonomyLevel
	}{
		{name: "full", autonomy: func() dobbyengine.AutonomyLevel { return dobbyengine.AutonomyFull }, want: dobbyengine.AutonomyFull},
		{name: "halts", autonomy: func() dobbyengine.AutonomyLevel { return dobbyengine.AutonomyHalts }, want: dobbyengine.AutonomyHalts},
		{name: "nil reader reads off", want: dobbyengine.AutonomyOff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			readers := Readers{
				PendingEscalation: func(string) (shedadapters.EscalationCause, string, bool, error) {
					return shedadapters.EscalationBudget, "brief.md", true, nil
				},
				InterruptPolicy: func(string) string { return "" },
				Autonomy:        tt.autonomy,
			}
			status := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: "Plan-Bouncer"}

			stop, briefPath, err := CheckStop(status, "", "", false, readers)

			if err != nil {
				t.Fatalf("CheckStop() error = %v; want nil", err)
			}
			if briefPath != "brief.md" {
				t.Errorf("CheckStop() briefPath = %q; want %q", briefPath, "brief.md")
			}
			if stop.Autonomy != tt.want {
				t.Errorf("CheckStop() Stop.Autonomy = %q; want %q", stop.Autonomy, tt.want)
			}
		})
	}
}

// TestCheckStop_TacklerHandBack pins that a tackler's hand-back to the arbiter is eligible at full autonomy alone.
// At every other level, an unset reader reading off, the refusal ends with HandBackWayForward.
func TestCheckStop_TacklerHandBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		autonomy func() dobbyengine.AutonomyLevel
		wantErr  bool
	}{
		{name: "full", autonomy: func() dobbyengine.AutonomyLevel { return dobbyengine.AutonomyFull }},
		{name: "halts", autonomy: func() dobbyengine.AutonomyLevel { return dobbyengine.AutonomyHalts }, wantErr: true},
		{name: "nil reader reads off", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			readers := Readers{InterruptPolicy: func(string) string { return "" }, Autonomy: tt.autonomy}
			status := shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Darn-Write", Error: "the writer asks which restore the farm run takes"}

			stop, _, err := CheckStop(status, "", "", true, readers)

			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckStop(hand-back) error = %v; want an error: %v", err, tt.wantErr)
			}
			if tt.wantErr && !strings.HasSuffix(err.Error(), HandBackWayForward) {
				t.Errorf("CheckStop(hand-back) error = %q; want it to end with %q", err, HandBackWayForward)
			}
			if !stop.TacklerHandBack {
				t.Error("CheckStop(hand-back) Stop.TacklerHandBack = false; want true")
			}
		})
	}
}

// TestEscalationEligible pins EscalationEligible over fake readers:
// only a pending hard-cap, circling, budget, decision or stalemate escalation is eligible.
// An escalation only the operator settles is not, unless its segment's extra round is open or granted at it.
// Every refused row also runs Check over an awaiting status and wants the refusal to end with HandBackWayForward.
func TestEscalationEligible(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// operatorAlone is a round at full autonomy the Bouncer left to the operator at the hard cap, its grant at grantRound.
	operatorAlone := func(grantRound int) *shedadapters.EscalationFacts {
		return &shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, AtHardCap: true, AwaitsOperator: true, OpenBlocking: []string{"F1"}, GrantRound: grantRound}
	}
	tests := []struct {
		name string
		// producer is the awaiting row; empty means a Bouncer row.
		producer string
		cause    shedadapters.EscalationCause
		pending  bool
		err      error
		// facts is what the facts reader finds, at autonomy full; nil leaves the reader unset.
		facts *shedadapters.EscalationFacts
		want  bool
	}{
		{name: "pending budget at the hard cap with the extra round open", cause: shedadapters.EscalationBudget, pending: true, facts: operatorAlone(0), want: true},
		{name: "pending budget at the hard cap granted at this round", cause: shedadapters.EscalationBudget, pending: true, facts: operatorAlone(4), want: true},
		{name: "pending budget at the raised hard cap after the grant", cause: shedadapters.EscalationBudget, pending: true, facts: operatorAlone(3)},
		{
			name: "pending budget whose grant at the same round number was carried from an earlier generation", cause: shedadapters.EscalationBudget, pending: true,
			facts: &shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, AtHardCap: true, AwaitsOperator: true, OpenBlocking: []string{"F1"}, GrantRound: 4, GrantCarried: true},
		},
		{
			name: "pending budget at the hard cap left to the orch has its extra round open", cause: shedadapters.EscalationBudget, pending: true,
			facts: &shedadapters.EscalationFacts{Round: 4, Cause: shedadapters.EscalationBudget, AtHardCap: true, OpenBlocking: []string{"F1"}},
			want:  true,
		},
		{name: "pending hard-cap", cause: shedadapters.EscalationHardCap, pending: true, want: true},
		{name: "pending circling", cause: shedadapters.EscalationCircling, pending: true, want: true},
		{name: "pending budget", cause: shedadapters.EscalationBudget, pending: true, want: true},
		{name: "pending decision", cause: shedadapters.EscalationDecision, pending: true, want: true},
		{name: "pending stalemate", cause: shedadapters.EscalationStalemate, pending: true, want: true},
		{name: "malformed record", err: fmt.Errorf("record: %w", shedadapters.ErrEscalationMalformed)},
		{name: "plain read failure", err: errors.New("disk gone")},
		{name: "nothing pending at a Bouncer"},
		{name: "non-Bouncer row", producer: "Plan-Write"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			readers := Readers{
				PendingEscalation: func(string) (shedadapters.EscalationCause, string, bool, error) {
					return tt.cause, "brief.md", tt.pending, tt.err
				},
				InterruptPolicy: func(string) string { return "" },
			}
			if tt.facts != nil {
				readers.Autonomy = func() dobbyengine.AutonomyLevel { return dobbyengine.AutonomyFull }
				readers.EscalationFacts = func(string) (shedadapters.EscalationFacts, bool, error) { return *tt.facts, true, nil }
			}
			producer := tt.producer
			if producer == "" {
				producer = "Plan-Bouncer"
			}
			if got := EscalationEligible(producer, readers); got != tt.want {
				t.Errorf("EscalationEligible = %v; want %v", got, tt.want)
			}
			if !tt.want {
				status := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: producer}
				_, err := Check(status, "", "", readers)
				if err == nil || !strings.HasSuffix(err.Error(), HandBackWayForward) {
					t.Errorf("Check(awaiting) error = %v; want a refusal ending with %q", err, HandBackWayForward)
				}
			}
		})
	}
}
