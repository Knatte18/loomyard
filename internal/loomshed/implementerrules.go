// implementerrules.go decides whether the run's recorded implementer keeps a row from running.

package loomshed

import "github.com/Knatte18/loomyard/internal/weaverengine"

// implementerBlocks reports whether the run's active implementer keeps the row of implementer this from running.
// It does only when active is another implementer that holds at least one begun batch.
func implementerBlocks(this, active weaverengine.Implementer, begunBatches int) bool {
	return active != this && begunBatches > 0
}
