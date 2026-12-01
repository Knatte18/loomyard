// rewrite_test.go tests the judgment of how origin moved a branch past this machine's tip.

package fabriccore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeHistory is a commit graph given as each commit's parents.
type fakeHistory map[string][]string

// reachable returns the commits reachable from tip, tip first and each commit's parents after it.
func (h fakeHistory) reachable(tip string) []string {
	var order []string
	var visit func(commit string)
	visit = func(commit string) {
		if slices.Contains(order, commit) {
			return
		}
		order = append(order, commit)
		for _, parent := range h[commit] {
			visit(parent)
		}
	}
	visit(tip)
	return order
}

func (h fakeHistory) isAncestor(commit, of string) (bool, error) {
	return slices.Contains(h.reachable(of), commit), nil
}

func (h fakeHistory) commitsNotIn(tip, base string) ([]string, error) {
	held := h.reachable(base)
	var only []string
	for _, commit := range h.reachable(tip) {
		if !slices.Contains(held, commit) {
			only = append(only, commit)
		}
	}
	return only, nil
}

func TestClassifyRewrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	linear := fakeHistory{"base": nil, "first": {"base"}, "second": {"first"}, "local": {"second"}}
	tests := []struct {
		name        string
		history     fakeHistory
		localTip    string
		originHead  string
		earlier     []string
		want        fabriccore.RewriteKind
		wantDropped []string
	}{
		{"NoEarlierValueIsNone", linear, "local", "base", nil, fabriccore.RewriteNone, nil},
		{"OnlyOriginHeadAsEarlierValueIsNone", linear, "local", "base", []string{"base"}, fabriccore.RewriteNone, nil},
		{
			"OriginResetBelowPushedCommitsHeldLocallyIsRewound",
			linear, "local", "base", []string{"base", "second"},
			fabriccore.RewriteRewound, []string{"second", "first"},
		},
		{
			"OriginResetBelowPushedCommitsNotHeldLocallyIsNone",
			fakeHistory{"parent": nil, "kept": {"parent"}, "earlier": {"kept"}, "local": {"parent"}},
			"local", "kept", []string{"earlier", "kept"},
			fabriccore.RewriteNone, nil,
		},
		{
			"OnlyTheDroppedCommitsTheTipHoldsAreReturned",
			fakeHistory{"base": nil, "first": {"base"}, "second": {"first"}, "local": {"first"}},
			"local", "base", []string{"base", "second"},
			fabriccore.RewriteRewound, []string{"first"},
		},
		{
			"OriginHistoryReplacedByOneSharingNothingIsRewritten",
			fakeHistory{"root": nil, "moved": {"root"}, "replaced": nil},
			"root", "replaced", []string{"root", "moved"},
			fabriccore.RewriteRewritten, nil,
		},
		{
			"ALocalCommitNoEarlierValueReachesIsNone",
			fakeHistory{"root": nil, "moved": {"root"}, "replaced": nil, "local": {"root"}},
			"local", "replaced", []string{"root", "moved"},
			fabriccore.RewriteNone, nil,
		},
		{
			"OriginHeadContainingTheLocalTipIsNone",
			linear, "second", "local", []string{"first", "second"},
			fabriccore.RewriteNone, nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, dropped, err := fabriccore.ClassifyRewrite(tt.localTip, tt.originHead, tt.earlier, tt.history.isAncestor, tt.history.commitsNotIn)
			if err != nil {
				t.Fatalf("ClassifyRewrite() error = %v; want nil", err)
			}
			if got != tt.want || !slices.Equal(dropped, tt.wantDropped) {
				t.Errorf("ClassifyRewrite() = %v, %v; want %v, %v", got, dropped, tt.want, tt.wantDropped)
			}
		})
	}
}

func TestClassifyRewrite_ReturnsAnAncestryError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("ancestry unreadable")
	history := fakeHistory{"base": nil, "first": {"base"}}
	failing := func(string, string) (bool, error) { return false, failure }

	_, _, err := fabriccore.ClassifyRewrite("first", "base", []string{"first"}, failing, history.commitsNotIn)

	if !errors.Is(err, failure) {
		t.Errorf("ClassifyRewrite() error = %v; want %v", err, failure)
	}
}

func TestFirstUnreached(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	history := fakeHistory{"base": nil, "one": {"base"}, "two": {"one"}, "stray": nil}
	tests := []struct {
		name      string
		localOnly []string
		earlier   []string
		want      string
	}{
		{"EveryCommitReachedReturnsNone", []string{"two", "one"}, []string{"two"}, ""},
		{"TheFirstUnreachedCommitIsReturned", []string{"two", "stray", "one"}, []string{"two"}, "stray"},
		{"NoEarlierValueLeavesTheFirstUnreached", []string{"one"}, nil, "one"},
		{"NoLocalCommitReturnsNone", nil, []string{"two"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := fabriccore.FirstUnreached(tt.localOnly, tt.earlier, history.isAncestor)
			if err != nil {
				t.Fatalf("FirstUnreached() error = %v; want nil", err)
			}
			if got != tt.want {
				t.Errorf("FirstUnreached(%v, %v) = %q; want %q", tt.localOnly, tt.earlier, got, tt.want)
			}
		})
	}
}

func TestTrackingValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		listing string
		want    []string
	}{
		{"EmptyListingHasNoValues", "", nil},
		{
			"ValuesRunOldestFirstFromTheLastPushEntry",
			"c\tfetch: fast-forward\nb\tupdate by push\na\tupdate by push\n",
			[]string{"b", "c"},
		},
		{
			"WithoutAPushEntryEveryValueIsKept",
			"c\tfetch: fast-forward\nb\tfetch: fast-forward\na\tstoring head\n",
			[]string{"a", "b", "c"},
		},
		{"ConsecutiveEqualValuesCollapse", "b\tfetch: forced-update\nb\tfetch: fast-forward\na\tupdate by push\n", []string{"a", "b"}},
		{"LinesWithoutATabAreSkipped", "garbage\nb\tupdate by push\n", []string{"b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.TrackingValues(tt.listing, "update by push"); !slices.Equal(got, tt.want) {
				t.Errorf("TrackingValues(%q) = %v; want %v", tt.listing, got, tt.want)
			}
		})
	}
}
