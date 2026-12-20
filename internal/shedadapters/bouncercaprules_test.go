// bouncercaprules_test.go tables the steps of the Bouncer's unconverged, undecided and soft-cap rules.

package shedadapters

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDecideUnconverged covers how a round that has not converged maps onto its recorded decision.
func TestDecideUnconverged(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	recordedContinue := unconvergedFacts{exists: true, decision: CirclingContinue}
	tests := []struct {
		name  string
		facts unconvergedFacts
		want  unconvergedStep
	}{
		{"UnreadableDecision", unconvergedFacts{exists: true, decisionErr: errors.New("bad")}, unconvergedDegradeUnreadable},
		{"NoDecision", unconvergedFacts{}, unconvergedUndecided},
		{"ContinueBeforeCapRead", recordedContinue, unconvergedReadHardCap},
		{"ContinueAtCap", unconvergedFacts{exists: true, decision: CirclingContinue, capRead: true, atHardCap: true}, unconvergedRetire},
		{"ContinueBelowCap", unconvergedFacts{exists: true, decision: CirclingContinue, capRead: true}, unconvergedStuck},
		{"SettledAccept", unconvergedFacts{exists: true, decision: CirclingAccept, settled: true}, unconvergedDegradeSettled},
		{"PendingAccept", unconvergedFacts{exists: true, decision: CirclingAccept}, unconvergedAccept},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideUnconverged(tt.facts); got != tt.want {
				t.Errorf("decideUnconverged(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

// TestDecideUndecided covers how each state of a round with no decision file settles.
func TestDecideUndecided(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// base is a harvested CONTINUE round with every read made and nothing found.
	base := func(change func(*undecidedFacts)) undecidedFacts {
		facts := undecidedFacts{
			verdict: verdictContinue, spawned: true, autoAccept: true,
			blockingRead: true, liveRead: true, stalemateRead: true, redeferredRead: true,
		}
		change(&facts)
		return facts
	}
	badRecord := errors.New("bad record")
	tests := []struct {
		name  string
		facts undecidedFacts
		want  undecidedStep
	}{
		{"HardCapAloneOpensTheWindow", base(func(f *undecidedFacts) { f.atHardCap, f.blockingRead = true, false }), undecidedReadBlocking},
		{"BlockingDetail", base(func(f *undecidedFacts) { f.softCapReached, f.blockingDetail = true, "open" }), undecidedEscalateBlocking},
		{"HarvestAtSoftCapReadsLiveRed", base(func(f *undecidedFacts) { f.softCapReached, f.liveRead = true, false }), undecidedReadLiveRed},
		{"RedLiveState", base(func(f *undecidedFacts) { f.softCapReached, f.liveDetail = true, "red" }), undecidedEscalateLiveRed},
		{"HarvestAtSoftCapAccepts", base(func(f *undecidedFacts) { f.softCapReached = true }), undecidedAutoAccept},
		{"ReplayAtSoftCap", base(func(f *undecidedFacts) { f.softCapReached, f.spawned = true, false }), undecidedSoftCap},
		{"UnreadableRecordSkipsAutoAccept", base(func(f *undecidedFacts) { f.softCapReached, f.escalationErr = true, badRecord }), undecidedEscalateRecorded},
		{"UnreadStalemate", base(func(f *undecidedFacts) { f.stalemateRead = false }), undecidedReadStalemate},
		{"Stalemate", base(func(f *undecidedFacts) { f.stalemated = true }), undecidedEscalateStalemate},
		{"UnreadRedeferred", base(func(f *undecidedFacts) { f.redeferredRead = false }), undecidedReadRedeferred},
		{"RedeferredFinding", base(func(f *undecidedFacts) { f.redeferredDetail = "again" }), undecidedEscalateRedeferred},
		{"UnreadableRecordSkipsRedeferred", base(func(f *undecidedFacts) { f.redeferredDetail, f.escalationErr = "again", badRecord }), undecidedContinue},
		{"RecordedCircling", base(func(f *undecidedFacts) { f.verdict, f.escalated = verdictCircling, true }), undecidedEscalateRecorded},
		{"Circling", base(func(f *undecidedFacts) { f.verdict = verdictCircling }), undecidedEscalateCircling},
		{"Continue", base(func(*undecidedFacts) {}), undecidedContinue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideUndecided(tt.facts); got != tt.want {
				t.Errorf("decideUndecided(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

// TestDecideSoftCap covers each step of the soft-cap rule.
func TestDecideSoftCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// base is a round-2 CONTINUE with one design-wrong key, every read made, after a recorded continue.
	base := func(change func(*softCapFacts)) softCapFacts {
		facts := softCapFacts{
			round: 2, verdict: verdictContinue,
			reviewRead: true, ledgerRead: true, keys: map[string]bool{"a": true},
			liveRead: true, capRead: true,
			previousDecisionRead: true, previousExists: true, previousDecision: CirclingContinue,
			previousLedgerRead: true,
		}
		change(&facts)
		return facts
	}
	bad := errors.New("bad")
	tests := []struct {
		name  string
		facts softCapFacts
		want  softCapStep
	}{
		{"NothingRead", softCapFacts{}, softCapReadReview},
		{"UnreadLedger", base(func(f *softCapFacts) { f.ledgerRead = false }), softCapReadLedger},
		{"UnreadableReview", base(func(f *softCapFacts) { f.reviewErr, f.ledgerRead = "bad", false }), softCapEscalateUnreadable},
		{"UnreadableLedger", base(func(f *softCapFacts) { f.ledgerErr = bad }), softCapEscalateUnreadable},
		{"NoKeyReadsLiveRed", base(func(f *softCapFacts) { f.keys, f.liveRead = nil, false }), softCapReadLiveRed},
		{"NoKeyRedLiveState", base(func(f *softCapFacts) { f.keys, f.liveDetail = nil, "red" }), softCapEscalateLiveRed},
		{"NoKeyAccepts", base(func(f *softCapFacts) { f.keys = nil }), softCapAutoAccept},
		{"UnreadHardCap", base(func(f *softCapFacts) { f.capRead = false }), softCapReadHardCap},
		{"AtHardCap", base(func(f *softCapFacts) { f.atHardCap, f.verdict = true, verdictCircling }), softCapEscalateHardCap},
		{"CirclingVerdict", base(func(f *softCapFacts) { f.verdict = verdictCircling }), softCapEscalateCircling},
		{"KeyOpenInBothRounds", base(func(f *softCapFacts) { f.previousKeys = map[string]bool{"a": true} }), softCapEscalateCircling},
		{"UnreadPreviousDecision", base(func(f *softCapFacts) { f.previousDecisionRead = false }), softCapReadPreviousDecision},
		{"UnreadablePreviousDecision", base(func(f *softCapFacts) { f.previousDecisionErr = bad }), softCapEscalateUnreadable},
		{"UnreadPreviousLedger", base(func(f *softCapFacts) { f.previousLedgerRead = false }), softCapReadPreviousLedger},
		{"UnreadablePreviousLedger", base(func(f *softCapFacts) { f.previousLedgerErr = bad }), softCapEscalateUnreadable},
		{"FirstRound", base(func(f *softCapFacts) { f.round, f.previousDecisionRead = 1, false }), softCapAutoContinue},
		{"NewKeyContinues", base(func(*softCapFacts) {}), softCapAutoContinue},
		{"NoPreviousContinue", base(func(f *softCapFacts) { f.previousExists, f.previousKeys = false, map[string]bool{"a": true} }), softCapAutoContinue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideSoftCap(tt.facts); got != tt.want {
				t.Errorf("decideSoftCap(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
