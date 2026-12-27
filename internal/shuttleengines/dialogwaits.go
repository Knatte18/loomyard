// dialogwaits.go reads which sessions of a worktree wait on a dialog, from the worktree's own shuttle config.

package shuttleengines

import (
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ReadDialogWaits returns the session state, read at now, of each running run of a worktree that waits on a dialog.
// dirs are the config layers of the worktree and anchorPath its anchor.
func ReadDialogWaits(dirs configengine.Dirs, anchorPath string, now time.Time) ([]shuttleengine.RunSessionState, error) {
	cfg, err := shuttleengine.LoadConfig(dirs, "shuttle")
	if err != nil {
		return nil, err
	}
	engines, err := New(cfg, dirs)
	if err != nil {
		return nil, err
	}
	return shuttleengine.ReadDialogWaits(cfg, anchorPath, engines, now)
}
