// finalize_queue_test.go covers the decisions a queued Finalize takes from plain facts:
// what a run does with its queue entry, whether it leads a batch and how a built chain marks its runs.
// It also covers what follows a bisection and how often a chain is built again.
// It covers which records commit a move mark holds and how a landed run hands its landing on.
// It pins the order of the queue upkeep a parent lock holder makes.

package landingshed

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDecideQueueAction_PicksWhatTheRunDoesWithItsEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name           string
		facts          outcomeFacts
		want           queueAction
		wantClear      bool
		wantAsksCommit bool
	}{
		{name: "NoQueueEntry", facts: outcomeFacts{}, want: queueOff},
		{name: "NoQueueEntryIgnoresAStrayOutcome", facts: outcomeFacts{outcome: landingqueue.OutcomeLanded}, want: queueOff},
		{name: "ParentHoldsTheWorkWithNoOutcome", facts: outcomeFacts{found: true, held: true}, want: queueHeld},
		{
			name:  "ParentHoldsTheWorkOfAFailedRun",
			facts: outcomeFacts{found: true, held: true, outcome: landingqueue.OutcomeFailed}, want: queueHeld,
		},
		{
			name:  "ParentHoldsTheWorkOfALandedRun",
			facts: outcomeFacts{found: true, held: true, outcome: landingqueue.OutcomeLanded}, want: queueHeld,
		},
		{name: "NoOutcomeLeads", facts: outcomeFacts{found: true}, want: queueLead},
		{
			name:  "FailedRunLandsAlone",
			facts: outcomeFacts{found: true, outcome: landingqueue.OutcomeFailed}, want: queueAlone,
		},
		{
			name:  "ConflictRunMergesFirst",
			facts: outcomeFacts{found: true, outcome: landingqueue.OutcomeConflict}, want: queueMergeFirst,
		},
		{
			name:  "LandedRunWhoseCommitTheParentHoldsIsHeld",
			facts: outcomeFacts{found: true, outcome: landingqueue.OutcomeLanded, commitOnParent: true}, want: queueHeld,
			wantAsksCommit: true,
		},
		{
			name:  "LandedRunWhoseCommitTheParentDroppedLeadsWithItsOutcomeCleared",
			facts: outcomeFacts{found: true, outcome: landingqueue.OutcomeLanded}, want: queueLead, wantClear: true,
			wantAsksCommit: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			action, cleared := decideQueueAction(tt.facts)
			if action != tt.want || cleared != tt.wantClear {
				t.Errorf("decideQueueAction(%+v) = %v, %v; want %v, %v", tt.facts, action, cleared, tt.want, tt.wantClear)
			}
			if got := tt.facts.asksCommitOnParent(); got != tt.wantAsksCommit {
				t.Errorf("%+v.asksCommitOnParent() = %v; want %v", tt.facts, got, tt.wantAsksCommit)
			}
		})
	}
}

func TestQueueUpkeepOrder_BackstopsBeforeItPrunes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	want := []queueUpkeep{upkeepBackstop, upkeepPrune}
	if got := queueUpkeepOrder(); !slices.Equal(got, want) {
		t.Errorf("queueUpkeepOrder() = %v; want %v", got, want)
	}
}

func TestLeadDecision_RunLeadsABatchOnlyWhenNothingBarsIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	ready := leadFacts{action: queueLead, memberSeams: true, lockHeld: true}
	with := func(change func(*leadFacts)) leadFacts {
		facts := ready
		change(&facts)
		return facts
	}
	tests := []struct {
		name string
		// facts are read before the fixer record.
		facts leadFacts
		// fixerChange and judged are read after it, and only for a run the facts let lead.
		fixerChange, judged bool
		wantLeads           bool
		wantClears          bool
	}{
		{name: "NoOutcomeLeads", facts: ready, wantLeads: true},
		{name: "FailedRunLandsAloneWithNoFixerChange", facts: with(func(f *leadFacts) { f.action = queueAlone })},
		{name: "ConflictRunLeadsNoBatch", facts: with(func(f *leadFacts) { f.action = queueMergeFirst })},
		{name: "HeldRunLeadsNoBatch", facts: with(func(f *leadFacts) { f.action = queueHeld })},
		{name: "RunWithNoQueueEntryLeadsNoBatch", facts: with(func(f *leadFacts) { f.action = queueOff })},
		{name: "NoMemberSeams", facts: with(func(f *leadFacts) { f.memberSeams = false })},
		{name: "NoLockHeld", facts: with(func(f *leadFacts) { f.lockHeld = false })},
		{name: "PullRequestLandingAtOnce", facts: with(func(f *leadFacts) { f.landsAtOnce = true })},
		{name: "LandingThatDropsAPullRequest", facts: with(func(f *leadFacts) { f.dropsBeamRecord = true })},
		{name: "PreVerifyStillStands", facts: with(func(f *leadFacts) { f.preVerifyStands = true })},
		{name: "PreVerifyStandsWithOthersWaitingLeads", facts: with(func(f *leadFacts) { f.preVerifyStands, f.othersWait = true, true }), wantLeads: true},
		{name: "FixerChangeNotJudgedLeadsNoBatch", facts: ready, fixerChange: true},
		{
			name:  "FixerChangeOfAFailedRunNotJudgedLeadsNoBatch",
			facts: with(func(f *leadFacts) { f.action = queueAlone }), fixerChange: true,
		},
		{name: "FixerChangeJudgedAtTheTaskHeadLeadsAndClearsItsOutcome", facts: ready, fixerChange: true, judged: true, wantLeads: true, wantClears: true},
		{
			name:  "FailedRunWhoseFixerChangeWasJudgedLeadsAndClearsItsOutcome",
			facts: with(func(f *leadFacts) { f.action = queueAlone }), fixerChange: true, judged: true, wantLeads: true, wantClears: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			leads, clears := false, false
			if tt.facts.mayLead() {
				decision := decideLead(tt.facts.action, tt.fixerChange, tt.judged)
				leads, clears = decision.leads, decision.clearsOutcome
			}
			if leads != tt.wantLeads || clears != tt.wantClears {
				t.Errorf("%+v with fixer change %v, judged %v: leads = %v, clears = %v; want %v, %v",
					tt.facts, tt.fixerChange, tt.judged, leads, clears, tt.wantLeads, tt.wantClears)
			}
		})
	}
}

func TestChainFacts_MarkEachRunTheChainLeavesOut(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	chain := chainFacts{conflicted: []string{"clash", "lead-clash"}, held: []string{"echo", "lead-held"}}
	t.Run("LeaderFate", func(t *testing.T) {
		t.Parallel()
		for leader, want := range map[string]chainLeaderFate{
			"one":        chainLeaderLeads,
			"lead-clash": chainLeaderConflicted,
			"lead-held":  chainLeaderHeld,
		} {
			if got := chain.leaderFate(leader); got != want {
				t.Errorf("leaderFate(%q) = %v; want %v", leader, got, want)
			}
		}
		both := chainFacts{conflicted: []string{"x"}, held: []string{"x"}}
		if got := both.leaderFate("x"); got != chainLeaderConflicted {
			t.Errorf("leaderFate of a run both conflicted and held = %v; want conflicted", got)
		}
	})
	t.Run("MemberFate", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			slug                      string
			wantConflict, wantLeftOut bool
		}{
			{"two", false, false},
			{"clash", true, true},
			{"echo", false, true},
		}
		for _, tt := range tests {
			if conflict, leftOut := chain.memberFate(tt.slug); conflict != tt.wantConflict || leftOut != tt.wantLeftOut {
				t.Errorf("memberFate(%q) = %v, %v; want %v, %v", tt.slug, conflict, leftOut, tt.wantConflict, tt.wantLeftOut)
			}
		}
	})
}

func TestStepAfterBisection_PicksWhatLeadBatchDoesNext(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                      string
		givenUp, ended, lockFreed bool
		want                      batchStep
	}{
		{"GivenUpForABudgetOnlyPrefix", true, false, false, batchStepGiveUp},
		{"GivenUpBeatsAnEnding", true, true, true, batchStepGiveUp},
		{"EndedByTheBisection", false, true, false, batchStepEnd},
		{"LockFreedByTheBisection", false, false, true, batchStepEnd},
		{"NothingMovedBuildsTheChainAgain", false, false, false, batchStepRebuild},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := stepAfterBisection(tt.givenUp, tt.ended, tt.lockFreed); got != tt.want {
				t.Errorf("stepAfterBisection(%v, %v, %v) = %v; want %v", tt.givenUp, tt.ended, tt.lockFreed, got, tt.want)
			}
		})
	}
}

func TestMayBuildChain_GivesTheBatchUpAfterItsRebuilds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name              string
		builds, batchSize int
		want              bool
	}{
		{"FirstBuild", 0, 2, true},
		{"Rebuild", 1, 2, true},
		{"LastRebuild", 2, 2, true},
		{"PastTheRebuildsTheLeaderLandsAlone", 3, 2, false},
		{"ABatchOfOneRebuildsOnce", 1, 1, true},
		{"ABatchOfOneGivesUpAfterOneRebuild", 2, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := mayBuildChain(tt.builds, tt.batchSize); got != tt.want {
				t.Errorf("mayBuildChain(%d, %d) = %v; want %v", tt.builds, tt.batchSize, got, tt.want)
			}
		})
	}
}

func TestDecideHandOff_SkipsTheLedgerWhenPushesAreSkipped(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                     string
		pushSkipped, ledgerWired bool
		want                     landingHandOff
	}{
		{"LedgerWiredRecordsTheLanding", false, true, landingHandOff{ledger: true}},
		{"NoLedgerSeamCommitsTheRecords", false, false, landingHandOff{}},
		{"PushesSkippedWriteNoLedgerLandingAndMarkDone", true, true, landingHandOff{writesDone: true}},
		{"PushesSkippedWithNoLedgerSeamMarkDone", true, false, landingHandOff{writesDone: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideHandOff(tt.pushSkipped, tt.ledgerWired); got != tt.want {
				t.Errorf("decideHandOff(%v, %v) = %+v; want %+v", tt.pushSkipped, tt.ledgerWired, got, tt.want)
			}
		})
	}
}

func TestMarkRecords_HoldsTheEntrysRecordsWhenTheReadFailed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		read         string
		readFailed   bool
		entryRecords string
		want         string
	}{
		{"ReadRecordsToHold", "held", false, "entry", "held"},
		{"ReadFailedHoldsTheEntrys", "", true, "entry", "entry"},
		{"ReadFailedWithPartialValueHoldsTheEntrys", "partial", true, "entry", "entry"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := markRecords(tt.read, tt.readFailed, tt.entryRecords); got != tt.want {
				t.Errorf("markRecords(%q, %v, %q) = %q; want %q", tt.read, tt.readFailed, tt.entryRecords, got, tt.want)
			}
		})
	}
}
