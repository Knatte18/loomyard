// runpost.go declares the rule that sends a run's post to the autonomy module of the run's own dobby.
// Without the rule the post goes to the orch.

package orchroute

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// Receiver is the agent a post goes to.
type Receiver struct {
	// Name is the receiver's agent name.
	Name string
	// Recorded reports whether an orch strand was recorded for the post.
	Recorded bool
	// Fallback is the orch strand a rerouted post would have reached, empty when the post is not rerouted.
	Fallback string
}

// ParentOf answers the receiver of a post to the parent of location, sent by strand at now.
// That is the orch the agents of location reach as their parent,
// or the autonomy module of the run's dobby while the module tends the run's posts.
// The run is the task slug of strand, and the worktree's name when strand is empty.
// A worktree whose orch state records no strand is refused with the way forward.
func ParentOf(location *lymcwd.Location, strand string, live func(worktree *lymcwd.Location) (bool, error), now time.Time) (Receiver, error) {
	name, recorded, err := Asker(location, live)
	if err != nil {
		return Receiver{}, err
	}
	if !recorded {
		return Receiver{}, errors.New("creel: post --parent found no orch strand recorded for this worktree's parent; way forward: post to a strand by name, as lym reed list lists them")
	}
	run := location.WorktreeName
	if strand != "" {
		run = agentname.TaskSlug(strand)
	}
	return RunPostReceiver(location, run, Receiver{Name: name, Recorded: true}, now), nil
}

// RunPostReceiver answers the receiver of a post that names the run, given orch, the receiver the orch walk resolved.
// It answers the autonomy module of the dobby that drives the run, with orch's name as its fallback.
// That needs all of these:
// the walk recorded an orch strand;
// the run is neither the prime nor a beam;
// the run's parent worktree is the prime or a beam;
// the run's autonomy settles the post at the module;
// the parent worktree's dobby is live;
// and the module's tick record is fresh at now.
// Otherwise it answers orch unchanged.
// A failed read of a precondition answers orch, logged at Debug, so a broken module never blocks a post.
// It changes the receiver only, never the sender or any check of the caller.
func RunPostReceiver(location *lymcwd.Location, run string, orch Receiver, now time.Time) Receiver {
	if !orch.Recorded || run == "" {
		return orch
	}
	module, routed, err := moduleOfRun(location, run, now)
	if err != nil {
		logger.Debug("orchroute: a run's post stays with the orch, since its module could not be read", "run", run, "cause", err)
		return orch
	}
	if !routed {
		return orch
	}
	return Receiver{Name: module, Recorded: true, Fallback: orch.Name}
}

// moduleOfRun answers the sender name of the autonomy module that takes the post of run, and whether it takes it.
func moduleOfRun(location *lymcwd.Location, run string, now time.Time) (module string, routed bool, err error) {
	prime, err := Prime(location)
	if err != nil {
		return "", false, err
	}
	if run == prime.WorktreeName {
		return "", false, nil
	}
	origin, found, err := fabricengine.ReadOriginFor(prime, run)
	if err != nil {
		return "", false, err
	}
	if found && origin.Beam {
		return "", false, nil
	}

	parentSlug, err := hubgeom.DriverOf(prime, run)
	if err != nil {
		return "", false, err
	}
	parent := prime
	if parentSlug != "" {
		parentOrigin, found, err := fabricengine.ReadOriginFor(prime, parentSlug)
		if err != nil {
			return "", false, err
		}
		if !found || !parentOrigin.Beam {
			return "", false, nil
		}
		parent, err = lymcwd.NamedWorktree(prime.HubPath, parentSlug)
		if err != nil {
			return "", false, err
		}
	}

	level, read := hubgeom.AutonomyQuietly(prime, run)
	if stopclass.Decide(stopclass.ActionAutonomyRoute, stopclass.Reading{Level: level, Read: read}) != stopclass.VerdictLym {
		return "", false, nil
	}

	geometry, err := hubgeom.DobbyGeometry(prime, parent.WorktreeName)
	if err != nil {
		return "", false, err
	}
	live, err := dobbyengine.Live(geometry)
	if err != nil || !live {
		return "", false, err
	}

	tick, found, err := autonomyengine.ReadTick(autonomyengine.PathsAt(parent.AnchorPath()))
	if err != nil || !found || !tick.FreshAt(now) {
		return "", false, err
	}

	shortname, found := fabricengine.ReadShortname(fabriclayout.BoltDir(prime.HubPath))
	if !found {
		return "", false, fmt.Errorf("the hub of %s has no usable shortname record", prime.WorktreePath())
	}
	module, err = autonomyengine.Sender(shortname, parentSlug)
	if err != nil {
		return "", false, err
	}
	return module, true, nil
}
