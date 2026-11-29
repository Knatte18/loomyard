// taskpatch_test.go tests the skip list of the task patch and the merge-only history test.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSkippedPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		path string
		skip []string
		want bool
	}{
		{"ExactEntry", "skipme.txt", []string{"skipme.txt"}, true},
		{"DirectoryEntry", "gen/out.txt", []string{"gen/"}, true},
		{"NearMiss", "genuine.txt", []string{"gen/", "genuine"}, false},
		{"EmptyList", "skipme.txt", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.SkippedPath(tt.path, tt.skip); got != tt.want {
				t.Errorf("SkippedPath(%q, %v) = %v; want %v", tt.path, tt.skip, got, tt.want)
			}
		})
	}
}

func TestJudgeMergeInOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	base := fabriccore.FirstParentCommit{SHA: "base"}
	merge := fabriccore.FirstParentCommit{SHA: "merge", Parents: []string{"base", "parent"}}
	outside := fabriccore.FirstParentCommit{SHA: "merge", Parents: []string{"base", "other"}}
	forwarded := fabriccore.FirstParentCommit{SHA: "parent", Parents: []string{"base"}}
	task := fabriccore.FirstParentCommit{SHA: "task", Parents: []string{"base"}}
	facts := func(since string, fromParent []bool, commits ...fabriccore.FirstParentCommit) fabriccore.MergeInOnlyFacts {
		return fabriccore.MergeInOnlyFacts{Commits: commits, Since: since, FromParent: fromParent}
	}

	tests := []struct {
		name                 string
		facts                fabriccore.MergeInOnlyFacts
		wantDecided, wantYes bool
		wantAsk              string
	}{
		{"SinceAtHead", facts("base", nil, base), true, true, ""},
		{"AMergeAsksItsSecondParent", facts("base", nil, merge, base), false, false, "parent"},
		{"AMergeOfTheParentBackToSince", facts("base", []bool{true}, merge, base), true, true, ""},
		{"AFastForwardAsksTheCommit", facts("base", nil, forwarded, base), false, false, "parent"},
		{"AFastForwardBackToSince", facts("base", []bool{true}, forwarded, base), true, true, ""},
		{"ATaskCommitAsksItself", facts("base", nil, task, base), false, false, "task"},
		{"ATaskCommit", facts("base", []bool{false}, task, base), true, false, ""},
		{"AMergeOfASecondParentOutsideTheParent", facts("base", []bool{false}, outside, base), true, false, ""},
		{"TheNextCommitIsAskedAfterAYes", facts("parent", []bool{true}, merge, base), false, false, "base"},
		{"SinceOffTheFirstParentLine", facts("parent", []bool{true, true}, merge, base), true, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decided, yes, ask := fabriccore.JudgeMergeInOnly(tt.facts)
			if decided != tt.wantDecided || yes != tt.wantYes || ask != tt.wantAsk {
				t.Errorf("JudgeMergeInOnly() = %v, %v, %q; want %v, %v, %q", decided, yes, ask, tt.wantDecided, tt.wantYes, tt.wantAsk)
			}
		})
	}
}
