// leftovers_test.go tests the rules of merge leftovers and changed config files.
// It also tests the rules of pair completeness and skipped code worktrees.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEngineReadRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	skips := func(prunable, dirGone, siblingMissing bool) [2]bool {
		skip, warn := fabriccore.CodeWorktreeSkip(prunable, dirGone, siblingMissing)
		return [2]bool{skip, warn}
	}
	rels := []string{"a.yaml"}
	tests := []struct {
		name      string
		got, want any
	}{
		{"ConfigChangedOnBothSides", fabriccore.ChangedConfigFiles(rels, []string{"a", "b"}, []string{"b", "c"}), []string{"b"}},
		{"ConfigWithoutPaths", fabriccore.ChangedConfigFiles(nil, []string{"a"}, []string{"a"}), []string(nil)},
		{"EmptiedTopmostDirs", fabriccore.EmptiedDirs(
			[]string{"gone/deep/a", "gone/b", "kept/emptied/c", "kept/d", "root"},
			[]string{"kept/e"}), []string{"gone", "kept/emptied"}},
		{"IgnoreFileAtRoot", fabriccore.LeftoverIgnoreFile(".gitignore", "100644", []string{"a/b"}), true},
		{"IgnoreFileAboveEmptied", fabriccore.LeftoverIgnoreFile("a/.gitignore", "100755", []string{"a/b"}), true},
		{"IgnoreFileUnderEmptied", fabriccore.LeftoverIgnoreFile("a/b/c/.gitignore", "100644", []string{"a/b"}), true},
		{"IgnoreFileBesideEmptied", fabriccore.LeftoverIgnoreFile("a/bc/.gitignore", "100644", []string{"a/b"}), false},
		{"SymlinkedIgnoreFile", fabriccore.LeftoverIgnoreFile(".gitignore", "120000", []string{"a"}), false},
		{"OtherFile", fabriccore.LeftoverIgnoreFile("a/file", "100644", []string{"a"}), false},
		{"SiblingMissingFirst", fabriccore.PairIncompleteReason(fabriccore.PairCompleteFacts{SiblingMissing: true, JunctionReason: "junction"}),
			"the pair's other-side worktree is missing"},
		{"JunctionBeforeOrigin", fabriccore.PairIncompleteReason(fabriccore.PairCompleteFacts{JunctionReason: "junction", OriginRead: true}),
			"junction"},
		{"NoParentBranch", fabriccore.PairIncompleteReason(fabriccore.PairCompleteFacts{OriginRead: true}),
			"the pair's origin record is missing"},
		{"OriginUnread", fabriccore.PairIncompleteReason(fabriccore.PairCompleteFacts{}), ""},
		{"Complete", fabriccore.PairIncompleteReason(fabriccore.PairCompleteFacts{OriginRead: true, ParentBranch: "main"}), ""},
		{"Prunable", skips(true, false, false), [2]bool{true, false}},
		{"GoneDirectory", skips(false, true, false), [2]bool{true, false}},
		{"NoRecordsSibling", skips(false, false, true), [2]bool{true, true}},
		{"Listed", skips(false, false, false), [2]bool{false, false}},
	}
	for _, tt := range tests {
		if !reflect.DeepEqual(tt.got, tt.want) {
			t.Errorf("%s = %v; want %v", tt.name, tt.got, tt.want)
		}
	}
}
