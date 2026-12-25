// cellnames.go marks a config dir whose beam.yaml names the autonomy cells by the current level names.
// A cell at off in a dir without the mark is one of an earlier level off that is gone.

package hubreconcile

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// CellNamesCurrent reports whether the beam.yaml under dir, a board dir or a worktree's anchor, is marked.
// The mark says that its beam.autonomy_cells entries use the current level names.
func CellNamesCurrent(dir string) bool {
	return fileExists(configengine.ReinterpretedMarker(dir, dobbyengine.AutonomyOffOnReinterpretationID))
}

// markCellNames marks the beam.yaml of the worktree w, whose cells must already be carried to the current level names.
// It returns the marker relative to the worktree's anchor, or "" when it wrote none.
// It writes none while the board is unmarked, since a worktree's cells are carried only after the board's.
// The prime gets none: it keeps no beam.yaml, and one that comes back holds the names an older build wrote.
func markCellNames(boardDir string, w fabriclayout.CodeWorktree) (markerRel string, err error) {
	if w.Main || !CellNamesCurrent(boardDir) || CellNamesCurrent(w.Anchor) {
		return "", nil
	}
	return writeReinterpretedMarker(w.Anchor, dobbyengine.AutonomyOffOnReinterpretationID)
}
