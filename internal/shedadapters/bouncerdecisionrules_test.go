// bouncerdecisionrules_test.go tables the steps of the Bouncer's decision routing, accept and continue rules.

package shedadapters

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDecideDecisionRoute covers where each state of a judged round's routing leads.
func TestDecideDecisionRoute(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// base is a round with one finding, an escalation record of cause decision and a recorded pending accept.
	base := func(change func(*decisionRouteFacts)) decisionRouteFacts {
		facts := decisionRouteFacts{
			escalateDecisions: true,
			findingsRead:      true, findingCount: 1,
			escalationRead: true, escalated: true, cause: EscalationDecision,
			decisionRead: true, decided: true, decision: CirclingAccept, decisionCause: EscalationDecision,
		}
		change(&facts)
		return facts
	}
	tests := []struct {
		name  string
		facts decisionRouteFacts
		want  decisionRouteStep
	}{
		{"EscalationOff", base(func(f *decisionRouteFacts) { f.escalateDecisions = false }), decisionRoutePass},
		{"UnreadFindings", base(func(f *decisionRouteFacts) { f.findingsRead = false }), decisionRouteReadFindings},
		{"UnreadEscalation", base(func(f *decisionRouteFacts) { f.escalationRead = false }), decisionRouteReadEscalation},
		{"UnreadDecision", base(func(f *decisionRouteFacts) { f.decisionRead = false }), decisionRouteReadDecision},
		{"UnreadableDecision", base(func(f *decisionRouteFacts) { f.decisionErr = errors.New("bad") }), decisionRouteDegradeUnreadable},
		{"Undecided", base(func(f *decisionRouteFacts) { f.decided = false }), decisionRouteEscalate},
		{"RecordedContinue", base(func(f *decisionRouteFacts) { f.decision = CirclingContinue }), decisionRouteContinue},
		{"PendingAccept", base(func(*decisionRouteFacts) {}), decisionRouteAccept},
		{"NoFinding", base(func(f *decisionRouteFacts) { f.findingCount = 0 }), decisionRoutePass},
		{"RecordOfAnotherCause", base(func(f *decisionRouteFacts) { f.cause = EscalationBudget }), decisionRoutePass},
		{"UnreadableDecisionWithoutARecord", base(func(f *decisionRouteFacts) { f.escalated, f.decisionErr = false, errors.New("bad") }), decisionRoutePass},
		{"SettledAccept", base(func(f *decisionRouteFacts) { f.settled = true }), decisionRoutePass},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideDecisionRoute(tt.facts); got != tt.want {
				t.Errorf("decideDecisionRoute(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

// TestDecideDecisionAccept covers how each state of a recorded accept settles.
func TestDecideDecisionAccept(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// base is a refused accept of a CONTINUE round, at the budget and the hard cap.
	base := func(change func(*decisionAcceptFacts)) decisionAcceptFacts {
		facts := decisionAcceptFacts{
			refusal: "held", verdict: verdictContinue,
			budgetRead: true, budgetReached: true, capRead: true, atHardCap: true,
		}
		change(&facts)
		return facts
	}
	tests := []struct {
		name  string
		facts decisionAcceptFacts
		want  decisionAcceptStep
	}{
		{"OpenKeysHold", base(func(f *decisionAcceptFacts) { f.refusal, f.openKeys = "", []string{"a"} }), decisionAcceptHold},
		{"Admitted", base(func(f *decisionAcceptFacts) { f.refusal = "" }), decisionAcceptPass},
		{"UnreadBudget", base(func(f *decisionAcceptFacts) { f.budgetRead = false }), decisionAcceptReadBudget},
		{"BelowBudget", base(func(f *decisionAcceptFacts) { f.budgetReached = false }), decisionAcceptRejudge},
		{"UnreadHardCap", base(func(f *decisionAcceptFacts) { f.capRead = false }), decisionAcceptReadHardCap},
		{"BelowHardCap", base(func(f *decisionAcceptFacts) { f.atHardCap = false }), decisionAcceptRetire},
		{"AtHardCap", base(func(*decisionAcceptFacts) {}), decisionAcceptHalt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideDecisionAccept(tt.facts); got != tt.want {
				t.Errorf("decideDecisionAccept(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

// TestDecideDecisionContinue covers how each state of a recorded continue settles.
func TestDecideDecisionContinue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts decisionContinueFacts
		want  decisionContinueStep
	}{
		{"Refused", decisionContinueFacts{refusal: "dropped"}, decisionContinueRejudge},
		{"UnreadHardCap", decisionContinueFacts{}, decisionContinueReadHardCap},
		{"AtHardCap", decisionContinueFacts{capRead: true, atHardCap: true}, decisionContinueRetire},
		{"BelowHardCap", decisionContinueFacts{capRead: true}, decisionContinueNextRound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideDecisionContinue(tt.facts); got != tt.want {
				t.Errorf("decideDecisionContinue(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
