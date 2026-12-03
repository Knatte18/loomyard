// finalize_batch_test.go covers the rules that leave a queued run out of a landing batch.

package landingshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMemberMayLand_LeavesOutEveryCause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entry := func(state fabriclayout.EntryState) fabriclayout.OriginReport {
		return fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "two", State: state}}}
	}
	tests := []struct {
		name  string
		facts memberFacts
		want  bool
	}{
		{"FixerChange", memberFacts{fixerChange: true}, false},
		{"OriginUnreachable", memberFacts{origin: fabriclayout.OriginReport{Unreachable: true}}, false},
		{"EntryEnded", memberFacts{origin: entry(fabriclayout.EntryEnded)}, false},
		{"EntryStopped", memberFacts{origin: entry(fabriclayout.EntryStopped)}, false},
		{"EntryOwnedElsewhere", memberFacts{origin: entry(fabriclayout.EntryOwnedElsewhere)}, false},
		{"TaskBranchBehindOrigin", memberFacts{origin: fabriclayout.OriginReport{Branches: []fabriclayout.BranchOutcome{
			{Slug: "two", Repo: fabriclayout.RepoCode, State: fabriclayout.BranchFastForward},
		}}}, false},
		{"ParentOwnedElsewhere", memberFacts{parentElsewhere: true}, false},
		{"LandBlocker", memberFacts{landBlockers: 1}, false},
		{"RunOwnedElsewhere", memberFacts{ownedElsewhere: true}, false},
		{"NeedsGitHubOnDisk", memberFacts{needsGitHub: true}, false},
		{"PullRequestOpens", memberFacts{pullRequest: PullRequestDecision{Open: true}}, false},
		{"PullRequestHalts", memberFacts{pullRequest: PullRequestDecision{Halt: "a pull request is required"}}, false},
		{"NoCause", memberFacts{
			origin: fabriclayout.OriginReport{
				Entries: []fabriclayout.EntryOutcome{{Slug: "two", State: fabriclayout.EntryActive}},
				Branches: []fabriclayout.BranchOutcome{
					{Slug: "two", Repo: fabriclayout.RepoRecords, State: fabriclayout.BranchFastForward},
					{Slug: "other", Repo: fabriclayout.RepoCode, State: fabriclayout.BranchFastForward},
					{Slug: "two", Repo: fabriclayout.RepoCode, State: fabriclayout.BranchAhead},
				},
			},
			pullRequest: PullRequestDecision{Reason: "pull request off"},
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.facts.slug = "two"
			if got := memberMayLand(tt.facts); got != tt.want {
				t.Errorf("memberMayLand(%+v) = %v; want %v", tt.facts, got, tt.want)
			}
		})
	}
}
