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
		links               []string
		want                string
	}{
		{"BothCleanGivesNoReason", "", "", nil, ""},
		{"CodeSideOnly", "?? untracked.txt", "", nil, "uncommitted code changes: ?? untracked.txt"},
		{"StateSideOnly", "", "?? untracked.txt", nil, "uncommitted state changes under `_lym`: ?? untracked.txt"},
		{
			"BothJoinCodeFirst",
			"?? a.txt", "?? b.txt", nil,
			"uncommitted code changes: ?? a.txt; uncommitted state changes under `_lym`: ?? b.txt",
		},
		{
			"LinksJoinLastWithTheirExcludeLines",
			"?? a.txt", "", []string{"sub/.scratch", "sub/_lym"},
			"uncommitted code changes: ?? a.txt; lym's own links that git does not ignore: sub/.scratch, sub/_lym; " +
				"add the lines /sub/.scratch, /sub/_lym to the repository's info/exclude, neither commit nor delete the links, then re-step",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.CleanReason(tt.codeDirty, tt.recDirty, tt.links); got != tt.want {
				t.Errorf("CleanReason(%q, %q, %q) = %q; want %q", tt.codeDirty, tt.recDirty, tt.links, got, tt.want)
			}
		})
	}
}
