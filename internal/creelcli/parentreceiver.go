// parentreceiver.go resolves the receiver of `lym creel post --parent`.
// That is the parent orch, or the autonomy module standing for it.

package creelcli

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/preflight"
)

// parentReceiver resolves the receiver of a post to the parent of the worktree of the cwd ctx carries.
// That is the orch it reaches as its parent,
// or the autonomy module of the run's dobby while the module tends the run's posts.
// The module's answer carries the orch as its fallback.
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
	name, recorded, err := orchroute.Asker(location, seam.live)
	if err != nil {
		return orchroute.Receiver{}, err
	}
	if !recorded {
		return orchroute.Receiver{}, errors.New("creel: post --parent found no orch strand recorded for this worktree's parent; way forward: post to a strand by name, as lym reed list lists them")
	}
	run := location.WorktreeName
	if strand := os.Getenv(agentname.StrandNameEnv); strand != "" {
		run = agentname.TaskSlug(strand)
	}
	return orchroute.RunPostReceiver(location, run, orchroute.Receiver{Name: name, Recorded: true}, time.Now()), nil
}
