// cleanreason_test.go tests the reason a pair of worktrees is not clean.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCleanReason(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                string
		codeDirty, recDirty string
		want                string
	}{
		{"BothCleanGivesNoReason", "", "", ""},
		{"CodeSideOnly", "?? untracked.txt", "", "uncommitted code changes: ?? untracked.txt"},
		{"StateSideOnly", "", "?? untracked.txt", "uncommitted state changes under `_lym`: ?? untracked.txt"},
		{
			"BothJoinCodeFirst",
			"?? a.txt", "?? b.txt",
			"uncommitted code changes: ?? a.txt; uncommitted state changes under `_lym`: ?? b.txt",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.CleanReason(tt.codeDirty, tt.recDirty); got != tt.want {
				t.Errorf("CleanReason(%q, %q) = %q; want %q", tt.codeDirty, tt.recDirty, got, tt.want)
			}
		})
	}
}
