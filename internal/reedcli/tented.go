// tented.go is the reed verbs' path inside a tent:
// the list of verbs refused there, and the wiring that lets list, status and remove answer through the strand broker.

package reedcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// tentedRefusedVerbs are the verbs that reach a tmux server or build a reed engine with no broker request behind them.
// Run from a tented pane, each is refused before it resolves anything.
var tentedRefusedVerbs = map[string]bool{
	attachVerb:              true,
	"window":                true,
	"follow":                true,
	kwinplace.ChildVerbName: true,
	kwinplace.ArmVerbName:   true,
	retileVerbName:          true,
	"switch":                true,
	"detach":                true,
	"up":                    true,
	"down":                  true,
	"add":                   true,
	"resume":                true,
	"watchdog":              true,
	"button":                true,
}

// tentedRefusal returns the refusal of the verb named verb inside a tent.
// It wraps shuttleengine.ErrNoBrokerRequest and names the host shell as the way forward.
func tentedRefusal(verb string) error {
	return shuttleengine.NoBrokerRequest("lym reed " + verb + " reaches reed's tmux server")
}

// wireTented takes the reed access of the worktree at location through the strand broker, and keeps it on c.
// It builds no in-process reed engine: c.strands becomes an adapter over the brokered runner and reed,
// so the strand verbs read it with no branch of their own.
func (c *reedCLI) wireTented(location *lymcwd.Location) error {
	dirs := fabricengine.ConfigDirs(location)
	reedCfg, err := reedengine.LoadConfig(dirs, "reed")
	if err != nil {
		return err
	}
	shuttleCfg, err := shuttleengine.LoadConfig(dirs, "shuttle")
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
		ShuttleConfig: shuttleCfg,
		Dirs:          dirs,
		Worktree:      hubgeom.EngineWorktree(location),
		Broker:        creelcli.BrokerDial(location),
	})
	if err != nil {
		return err
	}
	c.tentedRunner, c.tentedReed = access.Runner, access.Reed
	c.strands = brokeredStrandOps{runner: access.Runner, reed: access.Reed}
	c.hubPath = location.HubPath
	c.anchorPath = location.AnchorPath()
	return nil
}

// tentedDirectory answers the name directory a tented list shows: the strands in the caller's scope.
// The broker's listing carries no pane, title or worktree, so those fields stay empty and no strand has drifted.
func (c *reedCLI) tentedDirectory() ([]reedengine.DirectoryRow, error) {
	status, err := c.tentedReed.Status()
	if err != nil {
		return nil, err
	}
	rows := make([]reedengine.DirectoryRow, len(status.Strands))
	for i, strand := range status.Strands {
		rows[i] = reedengine.DirectoryRow{Name: strand.Name, GUID: strand.GUID, Live: strand.Live}
	}
	return rows, nil
}

// tentedRemoveRefusal refuses the remove flags the broker's end cannot serve, on a tented reedCLI; it is nil elsewhere.
func (c *reedCLI) tentedRemoveRefusal(recursive, detach bool) error {
	if c.tentedReed == nil {
		return nil
	}
	return tentedRemoveFlagRefusal(recursive, detach)
}

// tentedRemoveFlagRefusal refuses the remove flags that cannot be served inside a tent, and is nil for no flag.
// The broker's end takes one strand and cascades nothing, and a strand removing itself is no strand its caller started.
// The refusal wraps shuttleengine.ErrNoBrokerRequest, and recursive is refused ahead of detach.
func tentedRemoveFlagRefusal(recursive, detach bool) error {
	if recursive {
		return shuttleengine.NoBrokerRequest("lym reed remove --recursive cascades through a subtree, " +
			"which the broker's end does not; remove each strand you started with one `lym reed remove <guid>`")
	}
	if detach {
		return shuttleengine.NoBrokerRequest("lym reed remove --detach is a strand removing itself, which lies outside the broker's scope; " +
			"the strand's starter or its orch ends it with `lym reed remove <guid>`")
	}
	return nil
}

// brokeredStrandOps adapts a brokered runner and reed to the strand verbs' operations.
// The reed lists the caller's scope, and the runner ends a strand through the broker.
type brokeredStrandOps struct {
	runner *shuttleengine.Runner
	reed   shuttleengines.Reed
}

// Status answers the broker's listing of the caller's scope, with an empty session and socket.
func (o brokeredStrandOps) Status() (reedengine.StatusResult, error) {
	return o.reed.Status()
}

// ResolveStrandGUID answers the GUID of the listed strand named name.
func (o brokeredStrandOps) ResolveStrandGUID(name string) (string, error) {
	return o.reed.ResolveStrandGUID(name)
}

// RemoveStrand ends the listed strand with GUID guid through the broker, and answers it as the one strand removed.
// A GUID the listing lacks lies outside the caller's scope or is gone, and never reaches the broker.
func (o brokeredStrandOps) RemoveStrand(guid string, _ bool) (reedengine.Removed, error) {
	listing, err := o.reed.Status()
	if err != nil {
		return reedengine.Removed{}, err
	}
	for _, strand := range listing.Strands {
		if strand.GUID != guid {
			continue
		}
		if err := o.runner.StopStrand(guid); err != nil {
			return reedengine.Removed{}, err
		}
		return reedengine.Removed{Strands: []struct{ GUID, Name string }{{GUID: guid, Name: strand.Name}}}, nil
	}
	return reedengine.Removed{}, fmt.Errorf("reed: strand %s lies outside this caller's scope or is already gone; "+
		"`lym reed status` lists the strands in scope, and a strand outside it is removed from a host shell, outside the tent", guid)
}

// MarkRetiring refuses: no broker request marks a strand retiring.
func (o brokeredStrandOps) MarkRetiring(string, bool) error {
	return shuttleengine.NoBrokerRequest("marking a strand retiring")
}

// Down refuses: no broker request takes a session down.
func (o brokeredStrandOps) Down() (reedengine.DownResult, error) {
	return reedengine.DownResult{}, shuttleengine.NoBrokerRequest("taking a session down")
}
