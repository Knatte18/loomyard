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

	got := fabriccore.JudgeBoltWrittenPaths([]fabriccore.BoltWrittenPath{
		{Path: "notes/gone.md"},
		{Path: "notes/new.md", OnDisk: true},
		{Path: "notes/old.md", InHead: true},
	})
	wantStage, wantWritten := []string{"notes/new.md", "notes/old.md"}, []string{"notes/new.md"}
	if !slices.Equal(got.Stage, wantStage) || !slices.Equal(got.Written, wantWritten) {
		t.Errorf("JudgeBoltWrittenPaths() = stage %v, written %v; want stage %v, written %v", got.Stage, got.Written, wantStage, wantWritten)
	}
}
