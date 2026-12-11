// parentreceiver.go resolves the receiver of `lym creel post --parent`.
// That is the parent orch, or the autonomy module standing for it.
// Inside a tent the daemon resolves it, and outside one the client does.

package creelcli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/tenting"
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

// parentPostRouting answers how a `post --parent` finds its receiver.
// Inside a tent it answers no receiver and no fallback with daemonResolves true.
// The daemon resolves the parent there, and the client reads no reed.
// Outside a tent it answers the receiver and fallback parentReceiver resolves, with daemonResolves false.
func parentPostRouting(ctx context.Context) (receiver, fallback string, daemonResolves bool, err error) {
	if tenting.Inside() {
		return "", "", true, nil
	}
	routed, err := parentReceiver(ctx)
	if err != nil {
		return "", "", false, err
	}
	return routed.Name, routed.Fallback, false, nil
}

// daemonParentReceiver builds the daemon's resolver of a post to its sender's parent, reading liveness through live.
// A strand sender's worktree is the one reed's state holds the strand in;
// an EXTERNAL sender's is the worktree of its claimed working directory.
// A program sender never posts to a parent, so it is refused naming the program.
func daemonParentReceiver(hubPath string, live func(worktree *lymcwd.Location) (bool, error)) func(sender creelengine.Sender) (string, string, error) {
	delivery := NewHubDelivery(hubPath, reedengine.Outside{})
	return func(sender creelengine.Sender) (string, string, error) {
		var worktree, strand string
		switch sender.Kind {
		case creelengine.KindStrand:
			strands, err := delivery.Strands()
			if err != nil {
				return "", "", err
			}
			for _, listed := range strands {
				if listed.Name == sender.Name {
					worktree, strand = listed.Worktree, sender.Name
				}
			}
			if worktree == "" {
				return "", "", fmt.Errorf("creel: post --parent found no worktree for the strand %s", sender.Name)
			}
		case creelengine.KindExternal:
			worktree = sender.WorkingDir
		default:
			return "", "", fmt.Errorf("creel: post --parent is not a verb of the program %s", sender.Name)
		}
		location, err := lymcwd.ResolveWorktree(worktree)
		if err != nil {
			return "", "", err
		}
		routed, err := orchroute.ParentOf(location, strand, live, time.Now())
		if err != nil {
			return "", "", err
		}
		return routed.Name, routed.Fallback, nil
	}
}
