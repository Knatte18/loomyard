// tented.go is the orch verbs' path inside a tent:
// the verbs refused there, and the wiring that answers status and stop through the strand broker.

package orchcli

import (
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// tentedRestartHint is the status envelope's hint for a live strand whose dead watcher a tent cannot restart.
const tentedRestartHint = "the watcher is dead and a tented status cannot restart it; run lym beam start from a host shell"

// tentedRefusedVerbs are the verbs whose work no broker request covers.
// Run from a tented pane, each is refused before it wires anything.
var tentedRefusedVerbs = map[string]bool{
	"watch":             true,
	"move-account":      true,
	remoteControlOnVerb: true,
}

// wireTented replaces c's reed access, wired in-process by wireCLI, with the strand broker's.
// c.runner becomes the brokered runner and c.strands a listing over it, so status and stop reach no tmux socket.
// It leaves c.recordStop as wireCLI set it, since recording a stop reads and writes the run record only.
// The watcher spawn refuses: a watcher started in the tent would run `lym orch watch`, which a tent refuses.
func wireTented(c *orchCLI, location *lymcwd.Location) error {
	dirs := fabricengine.ConfigDirs(location)
	reedCfg, err := reedengine.LoadConfig(dirs, "reed")
	if err != nil {
		return err
	}
	reedGeom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return err
	}
	access, err := shuttleengines.Access(shuttleengines.AccessSpec{
		ReedConfig:    reedCfg,
		ReedGeometry:  reedGeom,
		ShuttleConfig: c.shuttleCfg,
		Dirs:          dirs,
		Worktree:      hubgeom.EngineWorktree(location),
		Broker:        creelcli.BrokerDial(location),
	})
	if err != nil {
		return err
	}
	c.runner = access.Runner
	c.strands = brokeredOrchStrands{runner: access.Runner, reed: access.Reed}
	c.spawnWatcher = func() error {
		return shuttleengine.NoBrokerRequest("restarting the orch watcher")
	}
	return nil
}

// brokeredOrchStrands adapts a brokered runner and reed to the strand operations the orch verbs read.
type brokeredOrchStrands struct {
	runner *shuttleengine.Runner
	reed   shuttleengines.Reed
}

// Strands answers the broker's listing of the caller's scope.
// The broker's liveness is its pane's, so a strand that is not live carries reedengine.DownPaneDead.
func (o brokeredOrchStrands) Strands() ([]reedengine.StrandStatus, error) {
	status, err := o.reed.Status()
	if err != nil {
		return nil, err
	}
	for i := range status.Strands {
		if !status.Strands[i].Live {
			status.Strands[i].Down = reedengine.DownPaneDead
		}
	}
	return status.Strands, nil
}

// RemoveStrand ends the strand guid through the broker's end.
func (o brokeredOrchStrands) RemoveStrand(guid string) error {
	return o.runner.StopStrand(guid)
}

// AddStrand refuses: no broker request adds a strand.
func (o brokeredOrchStrands) AddStrand(reedengine.AddSpec) (reedengine.Strand, error) {
	return reedengine.Strand{}, shuttleengine.NoBrokerRequest("adding a strand")
}

// ReplaceStrand refuses: no broker request replaces a strand.
func (o brokeredOrchStrands) ReplaceStrand(string, reedengine.AddSpec) (reedengine.Strand, error) {
	return reedengine.Strand{}, shuttleengine.NoBrokerRequest("replacing a strand")
}
