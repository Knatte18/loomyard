// placer.go places a process of the hub in its strand for a host service other than the broker.
// It also gathers the panes, identity records and worktrees that placement reads.

package strandbroker

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// Placer places a process in the strand whose pane on the hub's reed server holds it.
// A host service that a tented session reaches uses it to learn whose call it serves.
type Placer struct {
	// HubPath is the path of the hub whose reed server and identity records place the process.
	HubPath string
	// ParentPID answers the parent of a process, and false when it has none or cannot be read.
	ParentPID func(pid int) (int, bool)
}

// Worktree returns the root of the worktree of the strand whose pane holds the process pid.
// It places the process by its ancestry and the identity records alone, which lie where no tent writes.
// It never places it by a name, a worktree or an environment value the process holds.
// An error refuses a process in no pane, or in a pane that no single record binds, with the way forward.
func (p Placer) Worktree(pid int) (string, error) {
	prime, err := primeLocation(p.HubPath)
	if err != nil {
		return "", err
	}
	engine, err := hostReed(prime)
	if err != nil {
		return "", fmt.Errorf("strand broker: wire the prime's reed engine: %w", err)
	}
	found, err := gatherPlacement(prime, engine)
	if err != nil {
		return "", err
	}
	record, err := Place(ancestryOf(pid, p.ParentPID), found.panes, found.records, found.socket)
	if err != nil {
		return "", err
	}
	return record.Worktree, nil
}

// hostReed builds the reed engine of the worktree at location from its reed config, over the real tmux.
func hostReed(location *lymcwd.Location) (*reedengine.Engine, error) {
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(location), reedengine.ConfigSpec().Name)
	if err != nil {
		return nil, err
	}
	geom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return nil, err
	}
	return reedengine.New(cfg, geom, shuttleengines.EnvScrub()), nil
}

// placement is what Place reads: the live panes of the reed server at socket, the identity records and the worktrees.
type placement struct {
	socket    string
	panes     []Pane
	records   []Record
	worktrees []Worktree
}

// gatherPlacement reads the live panes and identity records of engine's server, the prime's,
// and the hub's worktrees, by which each record names its worktree's root.
func gatherPlacement(prime *lymcwd.Location, engine *reedengine.Engine) (placement, error) {
	serverPanes, err := engine.ListServerPanes()
	if err != nil {
		return placement{}, fmt.Errorf("strand broker: list the panes of reed's server: %w", err)
	}
	socket := reedengine.ServerSocketPath(engine.Socket())
	identities, err := reedengine.ScanStrandIdentities(socket)
	if err != nil {
		return placement{}, err
	}
	worktrees, err := hubWorktrees(prime)
	if err != nil {
		return placement{}, err
	}
	found := placement{socket: socket, records: recordsOf(identities, worktrees), worktrees: worktrees}
	for _, binding := range serverPanes.Bindings() {
		found.panes = append(found.panes, Pane{ID: binding.PaneID, PID: binding.PanePID})
	}
	return found, nil
}

// ancestryOf lists pid and its parents, pid first, up to the first process with no readable parent.
func ancestryOf(pid int, parentPID func(int) (int, bool)) []int {
	seen := map[int]bool{}
	var ancestry []int
	for pid > 0 && !seen[pid] {
		seen[pid] = true
		ancestry = append(ancestry, pid)
		parent, ok := parentPID(pid)
		if !ok {
			break
		}
		pid = parent
	}
	return ancestry
}
