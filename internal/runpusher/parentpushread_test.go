// parentpushread_test.go pins how a landing reads its parent's push over hand-built tips and failed-push records.

package runpusher

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDecideParentPushRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		parent Target
		tips   []string
		want   ParentPushRead
	}{
		{"ThePrimeWithNoTipOwedOwesNothingAndReadsItsOwnRefusal", Target{Kind: KindLanding}, nil, ParentPushRead{}},
		{"AnOwedTipMakesThePushOwed", Target{Kind: KindLanding}, []string{"tip-one"}, ParentPushRead{Owed: true}},
		{"ABeamPairsParentCountsARefusalOfAnyClass", Target{Slug: "beam", Pair: true}, []string{"tip-one", "tip-two"}, ParentPushRead{Owed: true, AnyRefusal: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := DecideParentPushRead(tt.parent, tt.tips); got != tt.want {
				t.Errorf("DecideParentPushRead(%+v, %q) = %+v; want %+v", tt.parent, tt.tips, got, tt.want)
			}
		})
	}
}

func TestStandingFailedPush(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	codeHeldBack := fabriclayout.FailedPush{Repo: fabriclayout.RepoCode, Branch: "main", Class: fabriclayout.PushFailureHeldBack, WayForward: "code held back"}
	codeOwed := fabriclayout.FailedPush{Repo: fabriclayout.RepoCode, Branch: "main", Class: fabriclayout.PushFailureTransport, WayForward: "code owed"}
	recordsHeldBack := fabriclayout.FailedPush{Repo: fabriclayout.RepoRecords, Branch: "beam-records", Class: fabriclayout.PushFailureHeldBack, WayForward: "records held back"}
	otherBranch := fabriclayout.FailedPush{Repo: fabriclayout.RepoCode, Branch: "other", Class: fabriclayout.PushFailureHeldBack, WayForward: "other branch"}
	tests := []struct {
		name          string
		records       []fabriclayout.FailedPush
		recordsBranch string
		owed          bool
		want          string
	}{
		{"ARefusedPushOfTheCodeBranchStands", []fabriclayout.FailedPush{otherBranch, codeHeldBack}, "", false, "code held back"},
		{"AnOwedPushIsNoRefusal", []fabriclayout.FailedPush{codeOwed}, "", false, ""},
		{"AnOwedReadTakesTheOwedRecordAlone", []fabriclayout.FailedPush{codeHeldBack, codeOwed}, "", true, "code owed"},
		{"ThePrimeReadsNoRecordOfARecordsBranch", []fabriclayout.FailedPush{recordsHeldBack}, "", false, ""},
		{"ABeamPairReadsItsRecordsBranchsRecord", []fabriclayout.FailedPush{recordsHeldBack}, "beam-records", false, "records held back"},
		{"TheFirstStandingRecordWins", []fabriclayout.FailedPush{recordsHeldBack, codeHeldBack}, "beam-records", false, "records held back"},
		{"ARecordOfAnotherBranchStandsForNoParent", []fabriclayout.FailedPush{otherBranch}, "beam-records", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			record, found := StandingFailedPush(tt.records, "main", tt.recordsBranch, tt.owed)
			if found != (tt.want != "") || record.WayForward != tt.want {
				t.Errorf("StandingFailedPush() = %+v, %v; want the record whose way forward is %q", record, found, tt.want)
			}
		})
	}
}
