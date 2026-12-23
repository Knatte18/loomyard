// parentreceiver.go resolves the receiver of `lym creel post --parent`.
// That is the parent orch, or the run relay standing for it.

package creelcli

import (
	"context"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/preflight"
)

// parentReceiver resolves the receiver of a post to the parent of the worktree of the cwd ctx carries.
// The run is the task slug of the caller's strand, and the worktree's name when the caller claims no strand.
// A worktree whose orch state records no strand is refused with the way forward.
func parentReceiver(ctx context.Context) (orchroute.Receiver, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return orchroute.Receiver{}, err
	}
	location, _, err := preflight.ResolveMode(cwd)
	if err != nil {
		return orchroute.Receiver{}, err
	}
	return orchroute.ParentOf(location, os.Getenv(agentname.StrandNameEnv), seam.live, time.Now())
}
