// farmserver.go is the step of `lym machine start` that starts the peer service and the own-user farm server.

package machinecli

import (
	"context"
	"fmt"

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
// It returns nil for a machine that does not serve so, or whose serving is off.
// A server that serves already is left alone, and one that serves outside its unit is reported running.
func startOwnUserServer(d deps, lymPath string) *startFarmServer {
	record, starts, failure := unitStartsOf(d, lymPath)
	if failure != nil {
		return failure
	}
	if record.Mode != peerengine.ModeOwnUser || record.ServingOff {
		return nil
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

// startPeerService starts the peer service through lymPath when a `lym peer start` started it.
// It returns nil for a record that holds no start.
// A service that runs already is left alone, and one that runs outside its unit is reported running.
func startPeerService(d deps, lymPath string) *startFarmServer {
	record, starts, failure := unitStartsOf(d, lymPath)
	if failure != nil {
		return failure
	}
	if !record.PeerService {
		return nil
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

// unitStartsOf reads the peer record and returns it with the starts of lymPath's processes over the machine's units.
// A failure to read either is returned as the failed outcome of the step.
func unitStartsOf(d deps, lymPath string) (peerengine.Record, farmserve.UnitStarts, *startFarmServer) {
	failed := func(err error) *startFarmServer {
		return &startFarmServer{Outcome: startFailed, Detail: err.Error()}
	}
	record, err := d.peerRecord()
	if err != nil {
		return peerengine.Record{}, farmserve.UnitStarts{}, failed(fmt.Errorf("%w; way forward: fix the record it names, then run lym machine start again", err))
	}
	units, err := d.units()
	if err != nil {
		return peerengine.Record{}, farmserve.UnitStarts{}, failed(err)
	}
	stateDir, err := d.stateDir()
	if err != nil {
		return peerengine.Record{}, farmserve.UnitStarts{}, failed(err)
	}
	return record, farmserve.UnitStarts{Units: units, Lym: lymPath, StateDir: stateDir}, nil
}

// readPeerRecord reads this machine's peer record.
func readPeerRecord() (peerengine.Record, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return peerengine.Record{}, err
	}
	return peerengine.ReadRecord(dirs)
}
