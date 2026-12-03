// list.go exposes the worktree listing as the Topology method List.

package fabricengine

import "github.com/Knatte18/loomyard/internal/fabriclayout"

// List returns every git worktree of the repository sourceDir belongs to.
func (t *Topology) List(sourceDir string) ([]fabriclayout.WorktreeEntry, error) {
	return List(sourceDir)
}
