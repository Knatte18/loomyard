// outside.go lists the agents of a hub that run outside a tent, for `lym tent status`.

package tentcli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// outsideAgent is one agent that runs outside a tent, or may, as the status prints it.
type outsideAgent struct {
	Agent string `json:"agent"`
	// Kind is the name `tent.agents` takes for the agent, empty when it has none or none is recorded.
	Kind string `json:"kind,omitempty"`
	Why  string `json:"why"`
}

// unrecordedWhy is the reason of an agent that no run record names.
const unrecordedWhy = "it has no readable run record, as a session of `lym shuttle open` has none, " +
	"so lym cannot tell its kind or whether it is in a tent"

// worktreeRuns is what the run records of one worktree tell about its strands, by their guids.
type worktreeRuns struct {
	outside  map[string]shuttleengine.OutsideAgent
	recorded []string
}

// agentsOutside returns the agents that run outside a tent in the hub at hubPath, on this machine.
// An agent that no run record names is among them, with no kind, since it may run outside one.
// An error from listing the hub's strands returns no agents,
// and an error from reading one worktree's runs comes with the agents of the others.
func agentsOutside(hubPath string) ([]outsideAgent, error) {
	listed := []outsideAgent{}
	strands, err := creelcli.HubStrands(hubPath)
	if err != nil {
		return listed, fmt.Errorf("read the hub's strands: %w", err)
	}
	// A worktree whose runs could not be read is held as nil.
	worktrees := map[string]*worktreeRuns{}
	var unread []error
	for _, strand := range strands {
		if !strand.Live {
			continue
		}
		runs, seen := worktrees[strand.Worktree]
		if !seen {
			if runs, err = readWorktreeRuns(strand.Worktree); err != nil {
				unread = append(unread, fmt.Errorf("read the agents of %s: %w", strand.Worktree, err))
			}
			worktrees[strand.Worktree] = runs
		}
		if runs == nil {
			continue
		}
		if agent, outside := runs.outside[strand.GUID]; outside {
			listed = append(listed, outsideAgent{Agent: strand.Name, Kind: string(agent.Kind), Why: agent.Why})
		} else if strand.CreelHooks && !slices.Contains(runs.recorded, strand.GUID) {
			listed = append(listed, outsideAgent{Agent: strand.Name, Why: unrecordedWhy})
		}
	}
	return listed, errors.Join(unread...)
}

// readWorktreeRuns returns what the run records of the worktree at root tell, or nil with an error.
func readWorktreeRuns(root string) (*worktreeRuns, error) {
	location, err := lymcwd.ResolveWorktree(root)
	if err != nil {
		return nil, err
	}
	cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(location), "shuttle")
	if err != nil {
		return nil, err
	}
	agents, recorded, err := shuttleengine.ReadOutsideAgents(cfg, location.AnchorPath(), hubgeom.NewAgentTents(location).Known)
	if err != nil {
		return nil, err
	}
	byStrand := map[string]shuttleengine.OutsideAgent{}
	for _, agent := range agents {
		byStrand[agent.StrandGUID] = agent
	}
	return &worktreeRuns{outside: byStrand, recorded: recorded}, nil
}
