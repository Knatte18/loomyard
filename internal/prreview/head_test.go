// head_test.go covers the mapping of a pull request GitHub returns.
// It also covers the dobby's read of which review pairs serve an open one.

package prreview_test

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/prreview"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHeadOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	repository := func(name string) *github.Repository { return &github.Repository{FullName: github.Ptr(name)} }
	tests := []struct {
		name string
		pull *github.PullRequest
		want prreview.Head
	}{
		{
			name: "OpenFromTheSameRepository",
			pull: &github.PullRequest{State: github.Ptr("open"), HTMLURL: github.Ptr("https://github.com/owner/repo/pull/7"),
				Head: &github.PullRequestBranch{Ref: github.Ptr("feature/x"), Repo: repository("Owner/Repo")}},
			want: prreview.Head{State: prreview.StateOpen, Branch: "feature/x", Repository: "Owner/Repo", URL: "https://github.com/owner/repo/pull/7"},
		},
		{
			name: "FromAFork",
			pull: &github.PullRequest{State: github.Ptr("open"), Head: &github.PullRequestBranch{Ref: github.Ptr("main"), Repo: repository("someone/repo")}},
			want: prreview.Head{State: prreview.StateOpen, Branch: "main", FromFork: true, Repository: "someone/repo"},
		},
		{
			name: "MergedWithItsRepositoryGone",
			pull: &github.PullRequest{State: github.Ptr("closed"), Merged: github.Ptr(true), Head: &github.PullRequestBranch{Ref: github.Ptr("gone")}},
			want: prreview.Head{State: prreview.StateMerged, Branch: "gone", FromFork: true},
		},
		{
			name: "Closed",
			pull: &github.PullRequest{State: github.Ptr("closed"), Head: &github.PullRequestBranch{Ref: github.Ptr("x"), Repo: repository("owner/repo")}},
			want: prreview.Head{State: prreview.StateClosed, Branch: "x", Repository: "owner/repo"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := prreview.HeadOf(tt.pull, "owner", "repo"); got != tt.want {
				t.Errorf("HeadOf() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// fakeHeads answers each pull request's read from a map, failing for a number it lacks.
type fakeHeads map[int]prreview.State

func (f fakeHeads) Head(_ context.Context, number int) (prreview.Head, error) {
	state, ok := f[number]
	if !ok {
		return prreview.Head{}, errors.New("not found")
	}
	return prreview.Head{State: state}, nil
}

func TestOpenReviews(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	rec := prreview.Record{Pairs: map[string]prreview.Pair{
		"pr-1": {Number: 1}, "pr-2": {Number: 2}, "pr-3": {Number: 3}, "pr-4": {Number: 4},
	}}
	heads := fakeHeads{1: prreview.StateOpen, 2: prreview.StateClosed, 3: prreview.StateMerged}
	tests := []struct {
		name  string
		rec   prreview.Record
		heads func() (prreview.HeadReader, error)
		want  map[string]bool
	}{
		{
			name:  "OpenAndUnreadableKeptClosedAndMergedLeft",
			rec:   rec,
			heads: func() (prreview.HeadReader, error) { return heads, nil },
			want:  map[string]bool{"pr-1": true, "pr-4": true},
		},
		{
			name:  "AFailedOpenKeepsEveryPair",
			rec:   rec,
			heads: func() (prreview.HeadReader, error) { return nil, errors.New("no token") },
			want:  map[string]bool{"pr-1": true, "pr-2": true, "pr-3": true, "pr-4": true},
		},
		{
			name: "NoPairsOpensNoReader",
			rec:  prreview.Record{},
			heads: func() (prreview.HeadReader, error) {
				t.Error("OpenReviews opened a reader for a record with no pairs")
				return heads, nil
			},
			want: map[string]bool{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := prreview.OpenReviews(t.Context(), tt.rec, tt.heads); !maps.Equal(got, tt.want) {
				t.Errorf("OpenReviews() = %v; want %v", got, tt.want)
			}
		})
	}
}
