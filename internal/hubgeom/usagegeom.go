// usagegeom.go names the hub's session history, which every worktree of the hub reaches by path.

package hubgeom

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// UsageHistoryPath returns the path of the session history of l's hub, in the usage directory under the board-level .lym.
// The history is a cache a fresh machine starts without, so every hub on a machine keeps its own.
func UsageHistoryPath(l *lymcwd.Location) string {
	return filepath.Join(fabriclayout.HubScratchDir(l.HubPath), lymdirs.UsageDirName, shedrun.UsageHistoryFileName)
}
