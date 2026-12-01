// boltstage_test.go tests which paths of a board write are staged and which are recorded as written.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJudgeBoltWrittenPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		paths       []fabriccore.BoltWrittenPath
		wantStage   []string
		wantWritten []string
	}{
		{"NoPathsStageNothing", nil, nil, nil},
		{
			"APathOnDiskIsStagedAndWritten",
			[]fabriccore.BoltWrittenPath{{Path: "notes/new.md", OnDisk: true}},
			[]string{"notes/new.md"}, []string{"notes/new.md"},
		},
		{
			"ADeletedPathHeadHoldsIsStagedButNotWritten",
			[]fabriccore.BoltWrittenPath{{Path: "notes/old.md", InHead: true}},
			[]string{"notes/old.md"}, nil,
		},
		{
			"APathNeitherOnDiskNorInHeadIsLeftOut",
			[]fabriccore.BoltWrittenPath{{Path: "notes/ghost.md"}},
			nil, nil,
		},
		{
			"AMixKeepsTheOrderGiven",
			[]fabriccore.BoltWrittenPath{
				{Path: "notes/gone.md"},
				{Path: "notes/new.md", OnDisk: true},
				{Path: "notes/old.md", InHead: true},
			},
			[]string{"notes/new.md", "notes/old.md"}, []string{"notes/new.md"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := fabriccore.JudgeBoltWrittenPaths(tt.paths)
			if !slices.Equal(got.Stage, tt.wantStage) || !slices.Equal(got.Written, tt.wantWritten) {
				t.Errorf("JudgeBoltWrittenPaths(%+v) = stage %v, written %v; want stage %v, written %v",
					tt.paths, got.Stage, got.Written, tt.wantStage, tt.wantWritten)
			}
		})
	}
}
