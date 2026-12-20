// verifygate_test.go tables what the verify gate does at each arrival, run, failure and pass.

package webstercore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

func TestVerifyGateRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	yes, no := true, false
	noCommit, badCommit := "", "c3"

	arrive := webstercore.StepVerifyArrival
	arrived := func(dirty []string, preFix string, rejected *string) webstercore.VerifyArrivalStep {
		return arrive(webstercore.VerifyArrivalFacts{Done: true, EarlierRead: true, DirtyRead: true, Dirty: dirty, PreFixHead: preFix, Rejected: rejected})
	}
	first := func(f webstercore.VerifyRunFacts) webstercore.VerifyRunChoice {
		return webstercore.ChooseAfterVerifyRun(f, false, false)
	}
	rerun := func(f webstercore.VerifyRunFacts, firstBudget bool) webstercore.VerifyRunChoice {
		return webstercore.ChooseAfterVerifyRun(f, true, firstBudget)
	}
	earlier := webstercore.StepEarlierPreFix
	recorded := func(edit func(*webstercore.EarlierPreFixFacts)) webstercore.EarlierPreFixStep {
		f := webstercore.EarlierPreFixFacts{Recorded: true, Exists: &yes, OnHead: &yes, Missing: &no, HasLastBatch: true, AboveLastBatch: &yes, Rejected: &no}
		edit(&f)
		return earlier(f)
	}
	passed := func(walk webstercore.GatePassWalk) webstercore.GatePassRecord {
		return webstercore.RecordGatePass(webstercore.GatePassFacts{
			RecordedPreFixHead: "pre", RecordedFixedHead: "old-head", RecordedFixedBase: "old-base",
			FixedBase: "pre", FixedHead: "new-head", Walk: walk,
		})
	}

	tests := []struct {
		name string
		got  any
		want any
	}{
		{"OutcomeNotDoneOrUnreadable", arrive(webstercore.VerifyArrivalFacts{}), webstercore.ArrivalPassUnverified},
		{"EarlierPreFixIsReadFirst", arrive(webstercore.VerifyArrivalFacts{Done: true}), webstercore.ArrivalReadEarlierPreFix},
		{"DirtyPathsAreReadNext", arrive(webstercore.VerifyArrivalFacts{Done: true, EarlierRead: true}), webstercore.ArrivalReadDirtyPaths},
		{"DirtyTree", arrived([]string{"a.go"}, "pre", nil), webstercore.ArrivalFailDirtyPaths},
		{"PreFixHeadAsksForTheRejection", arrived(nil, "pre", nil), webstercore.ArrivalReadRejection},
		{"RejectedFixCommit", arrived(nil, "pre", &badCommit), webstercore.ArrivalFailRejectedCommit},
		{"AcceptedFixCommits", arrived(nil, "pre", &noCommit), webstercore.ArrivalRunVerify},
		{"NoPreFixHead", arrived(nil, "", nil), webstercore.ArrivalRunVerify},

		{"CleanFirstPass", first(webstercore.VerifyRunFacts{Passed: true}), webstercore.RunPass},
		{"SkippedRun", first(webstercore.VerifyRunFacts{Skipped: true}), webstercore.RunPass},
		{"DirtyRun", first(webstercore.VerifyRunFacts{Dirty: true}), webstercore.RunFailDirty},
		{"Timeout", first(webstercore.VerifyRunFacts{TimedOut: true}), webstercore.RunFailTimedOut},
		{"Unjudged", first(webstercore.VerifyRunFacts{Unjudged: true}), webstercore.RunFailUnjudged},
		{"BudgetOnly", first(webstercore.VerifyRunFacts{BudgetOnly: true}), webstercore.RunFailBudget},
		{"LogNotReadYet", first(webstercore.VerifyRunFacts{}), webstercore.RunReadLog},
		{"Hang", first(webstercore.VerifyRunFacts{Hung: &yes}), webstercore.RunFailHung},
		{"FailureReruns", first(webstercore.VerifyRunFacts{Hung: &no}), webstercore.RunRerun},
		{"RerunPassIsFlaky", rerun(webstercore.VerifyRunFacts{Passed: true}, false), webstercore.RunFlakyPass},
		{"RerunPassAfterBudgetFindings", rerun(webstercore.VerifyRunFacts{Passed: true}, true), webstercore.RunFailFirstBudget},
		{"RerunFailure", rerun(webstercore.VerifyRunFacts{Hung: &no}, false), webstercore.RunFail},

		{"FirstFailureGoesToTheFork", webstercore.RouteFailure(false, 1, 3, 0, 0), false},
		{"ColdAtTheCap", webstercore.RouteFailure(false, 3, 3, 2, 1), true},
		{"ColdAfterACommitlessFixer", webstercore.RouteFailure(false, 2, 5, 1, 1), true},
		{"ForkAfterAFixerThatCommitted", webstercore.RouteFailure(false, 2, 5, 2, 1), false},
		{"ColdStaysCold", webstercore.RouteFailure(true, 2, 5, 2, 1), true},

		{"FixedHeadOnPass", webstercore.FixedHeadOnPass("pre", "head"), "head"},
		{"NoCommitAboveThePreFixHead", webstercore.FixedHeadOnPass("pre", "pre"), ""},
		{"NothingFixed", webstercore.FixedHeadOnPass("", "head"), ""},

		{"NoEarlierPreFix", earlier(webstercore.EarlierPreFixFacts{}), webstercore.EarlierStartWithNone},
		{"EarlierUnread", earlier(webstercore.EarlierPreFixFacts{Recorded: true}), webstercore.EarlierReadExists},
		{"EarlierKept", recorded(func(*webstercore.EarlierPreFixFacts) {}), webstercore.EarlierTakeOver},
		{"EarlierKeptWithNoBatchHead", recorded(func(f *webstercore.EarlierPreFixFacts) { f.HasLastBatch, f.AboveLastBatch = false, nil }), webstercore.EarlierTakeOver},
		{"EarlierGone", recorded(func(f *webstercore.EarlierPreFixFacts) { f.Exists = &no }), webstercore.EarlierStartWithNone},
		{"EarlierOffHead", recorded(func(f *webstercore.EarlierPreFixFacts) { f.OnHead = &no }), webstercore.EarlierStartWithNone},
		{"EarlierMissingBatchCommit", recorded(func(f *webstercore.EarlierPreFixFacts) { f.Missing = &yes }), webstercore.EarlierStartWithNone},
		{"EarlierStaleBelowABatchHead", recorded(func(f *webstercore.EarlierPreFixFacts) { f.AboveLastBatch = &no }), webstercore.EarlierStartWithNone},
		{"EarlierBelowARejectedMerge", recorded(func(f *webstercore.EarlierPreFixFacts) { f.Rejected = &yes }), webstercore.EarlierStartWithNone},

		{"PassAsksForTheWalk", passed(webstercore.GatePassUnwalked), webstercore.GatePassRecord{WalkDue: true, FixedBase: "old-base", FixedHead: "old-head", Changed: true}},
		{"PassKeepsTheFixedBase", passed(webstercore.GatePassWalkClean), webstercore.GatePassRecord{FixedBase: "old-base", FixedHead: "new-head", Changed: true}},
		{"PassReplacesTheFixedBase", passed(webstercore.GatePassWalkMismatch), webstercore.GatePassRecord{FixedBase: "pre", FixedHead: "new-head", Changed: true}},
		{"UnreadableWalkChangesNothing", passed(webstercore.GatePassWalkFailed), webstercore.GatePassRecord{FixedBase: "old-base", FixedHead: "old-head"}},
		{"PassWithNothingRecordedOrFixed", webstercore.RecordGatePass(webstercore.GatePassFacts{}), webstercore.GatePassRecord{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("got %v; want %v", tt.got, tt.want)
			}
		})
	}
}
