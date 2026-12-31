// tentoutside.go tells which agents of a worktree run outside a tent, and why.

package shuttleengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/tentconfig"
)

// OutsideAgent is an agent whose session is in no tent.
type OutsideAgent struct {
	StrandGUID string
	// Kind is the kind of agent, as the tent switch names it, empty when its run's record holds none.
	Kind agentconfig.Role
	// Why says what keeps the agent outside a tent.
	Why string
}

// ReadOutsideAgents returns the agents outside a tent among the running runs under the run-directory root of anchorPath.
// They come in directory order, and an agent whose pane is gone may be among them.
// recorded holds the strand GUID of every run whose record was read, in a tent or not and whatever its outcome.
// known reports whether an agent of a kind can start in a tent.
// A run whose record cannot be read is left out of both, and an absent root returns nothing and no error.
func ReadOutsideAgents(cfg Config, anchorPath string, known func(agentconfig.Role) bool) (agents []OutsideAgent, recorded []string, err error) {
	runDirs, err := RunDirs(runDirRoot(cfg, anchorPath))
	if err != nil {
		return nil, nil, err
	}
	for _, runDir := range runDirs {
		rs, found, err := loadRunStateLogged(runDir)
		if err != nil || !found {
			continue
		}
		recorded = append(recorded, rs.StrandGUID)
		if rs.Outcome != runOutcomeRunning || rs.InTent {
			continue
		}
		agents = append(agents, OutsideAgent{StrandGUID: rs.StrandGUID, Kind: rs.TentKind, Why: whyOutside(rs.TentKind, cfg.TentAgents, known)})
	}
	return agents, recorded, nil
}

// whyOutside says why an agent of kind runs outside a tent while the tent switch names the kinds listed.
func whyOutside(kind agentconfig.Role, listed []agentconfig.Role, known func(agentconfig.Role) bool) string {
	key := configengine.KeyName(tentconfig.ModuleName, tentconfig.AgentsKey)
	switch {
	case kind == "":
		return "its run's record names no kind of agent: it was started with none, or by an earlier lym, and then its next start records one"
	case !known(kind):
		return "lym cannot start an agent of this kind in a tent"
	case slices.Contains(listed, kind):
		return fmt.Sprintf("it started before %s named its kind; its next session starts in a tent", key)
	}
	return fmt.Sprintf("%s does not name its kind", key)
}
