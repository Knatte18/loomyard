// usagegeom.go names the files a hub keeps on its finished sessions, which every worktree of the hub reaches by path.

package hubgeom

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// UsageFiles returns the paths of the session history and the engine versions of l's hub.
// Both lie in the usage directory under the board-level .lym.
// They are caches a fresh machine starts without, so every hub on a machine keeps its own.
func UsageFiles(l *lymcwd.Location) shedrun.HubUsageFiles {
	dir := filepath.Join(fabriclayout.HubScratchDir(l.HubPath), lymdirs.UsageDirName)
	return shedrun.HubUsageFiles{
		SessionHistory: filepath.Join(dir, shedrun.UsageHistoryFileName),
		EngineVersions: filepath.Join(dir, shedrun.EngineVersionsFileName),
	}
}
