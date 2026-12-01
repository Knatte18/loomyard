// beamline_test.go tests the rules of a beam's first-parent line.

package fabriccore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBeamLineRefusalFor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		parentBranch string
		want         fabriccore.BeamLineRefusal
	}{
		{"ABranchIsMeasurable", "main", fabriccore.BeamLineMeasurable},
		{"NoParentBranchIsRefused", "", fabriccore.BeamLineNoParentBranch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.BeamLineRefusalFor(tt.parentBranch); got != tt.want {
				t.Errorf("BeamLineRefusalFor(%q) = %v; want %v", tt.parentBranch, got, tt.want)
			}
		})
	}
}

func TestCommitRecordsOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		paths []string
		want  bool
	}{
		{"OnlyRecordsPaths", []string{"_lym/landing/beam-ready.json", "_lym/other.json"}, true},
		{"AWorkPathAmongRecords", []string{"_lym/landing/beam-ready.json", "widgets.txt"}, false},
		{"OnlyWorkPaths", []string{"widgets.txt"}, false},
		{"NoPaths", nil, false},
		{"APrefixSiblingIsWork", []string{"_lymx/file"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.CommitRecordsOnly(tt.paths, "_lym/"); got != tt.want {
				t.Errorf("CommitRecordsOnly(%q, %q) = %v; want %v", tt.paths, "_lym/", got, tt.want)
			}
		})
	}
}

func TestCommitsPastMergedHead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	widgets := fabriccore.BeamLineEntry{SHA: "1111111aaaa", Message: "Add widgets", Parents: []string{"base"}}
	mergeParent := fabriccore.BeamLineEntry{SHA: "2222222bbbb", Message: "Merge the parent", Parents: []string{"1111111aaaa", "parenttip"}}
	mergeMember := fabriccore.BeamLineEntry{SHA: "3333333cccc", Message: "Merge the member\n\nbody", Parents: []string{"2222222bbbb", "membertip"}}
	records := fabriccore.BeamLineEntry{SHA: "4444444dddd", Message: "beam: bookkeeping", Parents: []string{"3333333cccc"}, RecordsOnly: true}
	gadgets := fabriccore.BeamLineEntry{SHA: "5555555eeee", Message: "Add gadgets", Parents: []string{"4444444dddd"}}
	holds := func(sha string) (bool, error) { return sha == "parenttip", nil }

	tests := []struct {
		name       string
		line       []fabriccore.BeamLineEntry
		mergedHead string
		holds      func(string) (bool, error)
		want       []string
		wantErr    bool
	}{
		{"ParentMergeAndRecordsAreLeftOut", []fabriccore.BeamLineEntry{widgets, mergeParent, records}, "1111111aaaa", holds, nil, false},
		{"ACommitPastTheHeadIsNamedByItsSubject", []fabriccore.BeamLineEntry{widgets, mergeParent, records, gadgets}, "1111111aaaa", holds, []string{"5555555 Add gadgets"}, false},
		{"AMergeOfAMemberStays", []fabriccore.BeamLineEntry{widgets, mergeMember}, "1111111aaaa", holds, []string{"3333333 Merge the member"}, false},
		{"AHeadOffTheLineMakesTheWholeLineCandidate", []fabriccore.BeamLineEntry{widgets, mergeParent, gadgets}, "elsewhere", holds, []string{"1111111 Add widgets", "5555555 Add gadgets"}, false},
		{"TheLastCommitAsHeadLeavesNothing", []fabriccore.BeamLineEntry{widgets, gadgets}, "5555555eeee", holds, nil, false},
		{"AnEmptyLineLeavesNothing", nil, "head", holds, nil, false},
		{"AMergeBeforeTheHeadIsNotAsked", []fabriccore.BeamLineEntry{mergeParent, gadgets}, "2222222bbbb", func(string) (bool, error) { return false, errors.New("asked") }, []string{"5555555 Add gadgets"}, false},
		{"AnAncestryErrorEndsTheDecision", []fabriccore.BeamLineEntry{widgets, mergeParent}, "1111111aaaa", func(string) (bool, error) { return false, errors.New("git failed") }, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := fabriccore.CommitsPastMergedHead(tt.line, tt.mergedHead, tt.holds)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CommitsPastMergedHead() error = %v; want error %v", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("CommitsPastMergedHead() = %q; want %q", got, tt.want)
			}
		})
	}
}
