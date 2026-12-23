// farmserver.go is the step of `lym machine start` that starts the peer service and the own-user farm server.

package machinecli

import (
	"context"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
)

// startRunning is the outcome of a process that serves already.
const startRunning = "running"

// startFarmServer is the outcome of the own-user farm server or the peer service under `lym machine start`.
type startFarmServer struct {
	// Outcome is startStarted, startRunning or startFailed.
	Outcome string `json:"outcome"`
	// Detail says why the process did not start, or that a running process runs outside its unit, with the way forward.
	Detail string `json:"detail,omitempty"`
}

// startOwnUserServer starts the farm server through lymPath when the peer record serves peers in own-user mode.
// It returns nil for a machine that does not serve so, that has no farm role,
// or that accepts no hub's work from a peer the role covers, so a machine that only uses a farm runs no farm probe.
// A server that serves already is left alone, and one that serves outside its unit is reported running.
func startOwnUserServer(d deps, lymPath string) *startFarmServer {
	record, failure := stepPeerRecord(d)
	if failure != nil {
		return failure
	}
	acceptsWork := slices.ContainsFunc(record.Peers, func(peer peerengine.Peer) bool {
		return record.FarmsFor(peer.Name) && len(peer.Hubs) > 0
	})
	if record.Mode != peerengine.ModeOwnUser || !record.Farms() || !acceptsWork {
		return nil
	}
	starts, failure := unitStartsOf(d, lymPath)
	if failure != nil {
		return failure
	}
	outcome, err := starts.OwnUserServer(context.Background())
	switch {
	case err != nil:
		return &startFarmServer{Outcome: startFailed, Detail: err.Error()}
	case outcome.Outside:
		return &startFarmServer{Outcome: startRunning, Detail: fmt.Sprintf(
			"the farm server runs outside its unit as pid %d, so its unit is enabled and not started; way forward: run `kill %d`, "+
				"and the unit takes over at the next boot or the next `lym machine start` once that server ended", outcome.PID, outcome.PID)}
	case outcome.Running:
		return &startFarmServer{Outcome: startRunning}
	}
	return &startFarmServer{Outcome: startStarted}
}

// startPeerService starts the peer service through lymPath on a machine that has joined.
// It returns nil for one that has not.
// A service that runs already is left alone, and one that runs outside its unit is reported running.
func startPeerService(d deps, lymPath string) *startFarmServer {
	record, failure := stepPeerRecord(d)
	if failure != nil {
		return failure
	}
	if !record.Joined {
		return nil
	}
	starts, failure := unitStartsOf(d, lymPath)
	if failure != nil {
		return failure
	}
	outcome, err := starts.PeerService(context.Background())
	switch {
	case err != nil:
		return &startFarmServer{Outcome: startFailed, Detail: err.Error()}
	case outcome.Outside:
		return &startFarmServer{Outcome: startRunning, Detail: "the peer service runs outside its unit, which takes over at the next boot"}
	case outcome.Running:
		return &startFarmServer{Outcome: startRunning}
	}
	return &startFarmServer{Outcome: startStarted}
}

// stepPeerRecord reads the peer record.
// A failure to read it is returned as the failed outcome of the step.
func stepPeerRecord(d deps) (peerengine.Record, *startFarmServer) {
	record, err := d.peerRecord()
	if err != nil {
		return peerengine.Record{}, &startFarmServer{Outcome: startFailed,
			Detail: fmt.Sprintf("%v; way forward: fix the record it names, then run lym machine start again", err)}
	}
	return record, nil
}

// unitStartsOf returns the starts of lymPath's processes over the machine's units.
// A failure to resolve the units or the state directory is returned as the failed outcome of the step.
func unitStartsOf(d deps, lymPath string) (farmserve.UnitStarts, *startFarmServer) {
	failed := func(err error) *startFarmServer {
		return &startFarmServer{Outcome: startFailed, Detail: err.Error()}
	}
	units, err := d.units()
	if err != nil {
		return farmserve.UnitStarts{}, failed(err)
	}
	stateDir, err := d.stateDir()
	if err != nil {
		return farmserve.UnitStarts{}, failed(err)
	}
	return farmserve.UnitStarts{Units: units, Lym: lymPath, StateDir: stateDir}, nil
}

// readPeerRecord reads this machine's peer record.
func readPeerRecord() (peerengine.Record, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return peerengine.Record{}, err
	}
	return peerengine.ReadRecord(dirs)
}
