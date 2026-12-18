// commitpathspecs_test.go covers which record paths a loom commit stages.

package loomcore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStatusCommitPathspec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	base := func(change func(*loomcore.StatusPathspecFacts)) loomcore.StatusPathspecFacts {
		facts := loomcore.StatusPathspecFacts{
			StatusRel:   "status.json",
			Reviews:     loomcore.RecordPresence{Rel: "reviews"},
			Durable:     loomcore.RecordPresence{Rel: "durable"},
			Settle:      loomcore.RecordPresence{Rel: "settle.json"},
			Stop:        loomcore.RecordPresence{Rel: "stop.json"},
			Usage:       loomcore.RecordPresence{Rel: "usage"},
			Kept:        loomcore.RecordPresence{Rel: "kept"},
			PullRequest: loomcore.RecordPresence{Rel: "pr.json"},
		}
		change(&facts)
		return facts
	}
	tests := []struct {
		name  string
		facts loomcore.StatusPathspecFacts
		want  []string
	}{
		{"OnlyTheStatusFileWhenNothingIsPresent", base(func(*loomcore.StatusPathspecFacts) {}), []string{"status.json"}},
		{"AReviewsDirectoryHoldingAFileJoins", base(func(f *loomcore.StatusPathspecFacts) { f.Reviews.Present = true }), []string{"status.json", "reviews"}},
		{"ADurableDirectoryHoldingAFileJoins", base(func(f *loomcore.StatusPathspecFacts) { f.Durable.Present = true }), []string{"status.json", "durable"}},
		{"TheDriverRecordsJoinAsGiven", base(func(f *loomcore.StatusPathspecFacts) { f.DriverRecords = []string{"drive", "arbiter"} }), []string{"status.json", "drive", "arbiter"}},
		{"TheSettleRecordsJoin", base(func(f *loomcore.StatusPathspecFacts) { f.Settle.Present = true }), []string{"status.json", "settle.json"}},
		{"TheStopRecordJoins", base(func(f *loomcore.StatusPathspecFacts) { f.Stop.Present = true }), []string{"status.json", "stop.json"}},
		{"AUsageDirectoryHoldingAFileJoins", base(func(f *loomcore.StatusPathspecFacts) { f.Usage.Present = true }), []string{"status.json", "usage"}},
		{"AKeptDirectoryHoldingAFileJoins", base(func(f *loomcore.StatusPathspecFacts) { f.Kept.Present = true }), []string{"status.json", "kept"}},
		{"ThePullRequestRecordJoins", base(func(f *loomcore.StatusPathspecFacts) { f.PullRequest.Present = true }), []string{"status.json", "pr.json"}},
		{
			"EveryPresentRecordJoinsInAFixedOrder",
			base(func(f *loomcore.StatusPathspecFacts) {
				f.Reviews.Present, f.Durable.Present, f.Settle.Present, f.Stop.Present = true, true, true, true
				f.Usage.Present, f.Kept.Present, f.PullRequest.Present = true, true, true
				f.DriverRecords = []string{"drive"}
			}),
			[]string{"status.json", "reviews", "durable", "drive", "settle.json", "stop.json", "usage", "kept", "pr.json"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.StatusCommitPathspec(tt.facts); !slices.Equal(got, tt.want) {
				t.Errorf("StatusCommitPathspec() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestStatusWithKeptPathspec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		kept loomcore.RecordPresence
		want []string
	}{
		{"AKeptDirectoryHoldingAFileJoinsTheStatusFile", loomcore.RecordPresence{Rel: "kept", Present: true}, []string{"status.json", "kept"}},
		{"AKeptDirectoryWithNoFileIsLeftOut", loomcore.RecordPresence{Rel: "kept"}, []string{"status.json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.StatusWithKeptPathspec("status.json", tt.kept); !slices.Equal(got, tt.want) {
				t.Errorf("StatusWithKeptPathspec() = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestStagesImplementerDirectory pins that a directory with no file still stages while git tracks a path under it.
func TestStagesImplementerDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		holdsFile  bool
		tracked    bool
		trackedErr error
		want       bool
		wantAsked  bool
	}{
		{"ADirectoryHoldingAFileStagesWithoutAskingGit", true, false, nil, true, false},
		{"AnEmptyDirectoryGitTracksAPathUnderStages", false, true, nil, true, true},
		{"AnEmptyUntrackedDirectoryIsLeftOut", false, false, nil, false, true},
		{"AFailedTrackedCheckKeepsThePath", false, false, errors.New("git failed"), true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			asked := false
			tracked := func() (bool, error) {
				asked = true
				return tt.tracked, tt.trackedErr
			}
			if got := loomcore.StagesImplementerDirectory(tt.holdsFile, tracked); got != tt.want {
				t.Errorf("StagesImplementerDirectory(%t) = %t; want %t", tt.holdsFile, got, tt.want)
			}
			if asked != tt.wantAsked {
				t.Errorf("StagesImplementerDirectory(%t) asked git = %t; want %t", tt.holdsFile, asked, tt.wantAsked)
			}
		})
	}
}

// TestStagesAmendmentRecord pins that an absent record stages only while git tracks it, as a deletion.
func TestStagesAmendmentRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		exists     bool
		tracked    bool
		trackedErr error
		want       bool
		wantAsked  bool
	}{
		{"ARecordThatExistsStagesWithoutAskingGit", true, false, nil, true, false},
		{"AnAbsentRecordGitTracksStagesItsDeletion", false, true, nil, true, true},
		{"AnAbsentUntrackedRecordIsLeftOut", false, false, nil, false, true},
		{"AFailedTrackedCheckAddsNothing", false, true, errors.New("git failed"), false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			asked := false
			tracked := func() (bool, error) {
				asked = true
				return tt.tracked, tt.trackedErr
			}
			if got := loomcore.StagesAmendmentRecord(tt.exists, tracked); got != tt.want {
				t.Errorf("StagesAmendmentRecord(%t) = %t; want %t", tt.exists, got, tt.want)
			}
			if asked != tt.wantAsked {
				t.Errorf("StagesAmendmentRecord(%t) asked git = %t; want %t", tt.exists, asked, tt.wantAsked)
			}
		})
	}
}
