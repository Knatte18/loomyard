// farmleaser.go reads a peer's farm from the hub's farm listener and asks it for slots.

package gatecli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

// farmLeaser asks for slots on the farm.
type farmLeaser interface {
	// Farm returns the farm a request would wait for, or why no farm can take one now.
	Farm() (farmView, error)
	// Request waits for the slots request names.
	Request(ctx context.Context, request farmwire.LeaseRequest) (farmLease, error)
}

// farmView is the connected farm as a caller sees it: its machine name, its last queue report and its thread count.
type farmView struct {
	machine string
	queue   farmwire.QueueReport
	// threads is the farm machine's hardware thread count, 0 when the farm names none.
	threads int
	// since is when the farm's held connection was made.
	since time.Time
}

// errFarmExpected says no farm is connected but one is expected to dial the listener soon.
var errFarmExpected = errors.New("a farm is expected to dial the listener soon")

// errListenerPending says the hub's farm listener is draining or not running.
// A farm of the hub dials again once the drain has ended and a new listener has started.
var errListenerPending = errors.New("the farm listener is to be replaced by a new one")

// listenerLeaser is the farmLeaser of the farm listener of the hub of location.
type listenerLeaser struct {
	location *lymcwd.Location
	// peer is the name of the live peer whose farm the leaser asks.
	peer string
	// chosen says peer is the hub's chosen peer, whose server a gate call starts over SSH.
	chosen bool
	// asksForFarm says the call expects the farm, so it also waits for the dial awaitedDial names.
	asksForFarm bool
	// deployLock is the lock a deploy here holds while it installs and signs, empty when the call could not name it.
	deployLock string
	// now is the clock the wait cases read.
	now func() time.Time
}

// Farm implements farmLeaser from the listener's state record.
// A farm that has sent no queue report yet reads as its slot count with nothing held.
// A farm of another peer than the one the leaser asks is an error naming both.
// A farm may take no run of the hub for another build or a cause of its own, such as an update it takes.
// It is then a *farmRefusal naming that cause and dated from when the cause was set.
// A record that dates no cause dates it from the connection.
// A farm whose last queue report names a refusal is a *farmRefusal naming that refusal and when it was first reported.
// A call with this machine as a candidate then places its run here at once, unless its host is farm-first.
// With no farm connected, an error wrapping errFarmExpected says a farm is expected to dial the listener soon:
// the farm lost less than farmlisten.RedialGrace ago, or, for a call that expects the farm, the one awaitedDial names.
// A listener that is draining gives an error wrapping errListenerPending.
// So does one that is not running with no bind failure recorded.
func (l listenerLeaser) Farm() (farmView, error) {
	paths := farmPaths(l.location)
	record, live, err := readListener(paths)
	record = record.For(l.peer)
	now := l.now()
	switch {
	case err != nil:
		return farmView{}, fmt.Errorf("read the farm listener's state: %w", err)
	case !live && record.BindCause != "":
		return farmView{}, errors.New(record.BindCause)
	case !live:
		return farmView{}, fmt.Errorf("no farm listener is running: %w", errListenerPending)
	case record.SocketCause != "":
		return farmView{}, errors.New(record.SocketCause)
	case record.Draining:
		return farmView{}, fmt.Errorf("the farm listener is draining: %s: %w", record.DrainCause, errListenerPending)
	case record.Redialing(now):
		return farmView{}, fmt.Errorf("the connection to the farm on %s was lost at %s: %w",
			record.Lost.Machine, record.Lost.At.Format(time.RFC3339), errFarmExpected)
	case len(record.Farms) == 0:
		if l.asksForFarm {
			if awaited := awaitedDial(paths, record, now, l.chosen); awaited != "" {
				return farmView{}, fmt.Errorf("%s: %w", awaited, errFarmExpected)
			}
		}
		return farmView{}, errors.New("no farm is connected to the farm listener")
	case record.Farms[0].Peer == "" && l.peer != "":
		return farmView{}, fmt.Errorf("the farm connected on %s names no peer, as one of an earlier build does; "+
			"way forward: it takes runs once it runs this hub's build, which happens when %s, and a start hands it its name, which `lym gate farm start` does",
			record.Farms[0].Machine, farmlisten.LymWaysForward)
	case record.Farms[0].Peer != l.peer:
		machine := record.Farms[0].Machine
		return farmView{}, fmt.Errorf("the farm connected on %s was started as peer %q, and the run asks the peer %s; "+
			"way forward: a later call reaches %s once the listener has drained; when it stays, stop the farm server on %s as the farm user",
			machine, record.Farms[0].Peer, l.peer, l.peer, machine)
	case record.Farms[0].ReleaseDown == "" && (record.Farms[0].BuildDown != "" || record.Farms[0].Down != ""):
		since := cmp.Or(record.Farms[0].DownSince, record.Farms[0].Since)
		awaitsRelease := record.Farms[0].AwaitsOwnRelease && record.Farms[0].Down == ""
		deploying := false
		if awaitsRelease {
			if deploying, err = netstate.DeployRunning(l.deployLock); err != nil {
				logger.Warn("gate test: could not read whether a deploy is running, so none counts as running", "cause", err)
			}
		}
		return farmView{}, &farmRefusal{since: since, cause: record.DownReason(live), updating: record.Farms[0].Updating,
			awaitsRelease: awaitsRelease, deploying: deploying}
	case record.Queue != nil && record.Queue.Refusal != "":
		return farmView{}, &farmRefusal{since: record.RefusedSince, cause: record.DownReason(live)}
	}
	farm := record.Farms[0]
	// The Hello's slot count is the farm's pool, which stands for both counts until the farm's first queue report.
	view := farmView{machine: farm.Machine, queue: farmwire.QueueReport{Slots: farm.Slots, Pool: farm.Slots}, threads: farm.Threads, since: farm.Since}
	if record.Queue != nil {
		view.queue = *record.Queue
	}
	return view, nil
}

// awaitedDial returns why a farm is expected to dial the listener of paths soon, or "" when none is.
// record is that listener's state.
// A listener that has held no farm since it started less than farmlisten.FirstDialGrace before now awaits its first dial:
// a farm server whose earlier listener ended, as a replaced lym binary ends it, dials the new one.
// A start of the farm's server over SSH less than the start retry span before now awaits the server it started.
// That counts only when chosen says the peer is the one whose server a call starts.
// That server dials once its start probe passes, and a start that failed leaves the wait to run out.
func awaitedDial(paths farmlisten.Paths, record farmlisten.State, now time.Time, chosen bool) string {
	if record.AwaitsFirstDial(now) {
		return fmt.Sprintf("the farm listener started at %s, and no farm has dialled it yet", record.Started.Format(time.RFC3339))
	}
	if started := lastFarmStart(paths); chosen && now.Sub(started) < farmcore.StartRetry {
		return fmt.Sprintf("a start of the farm's server over SSH began at %s, and no farm has dialled since", started.Format(time.RFC3339))
	}
	return ""
}

// Request implements farmLeaser over the listener's unix socket.
func (l listenerLeaser) Request(ctx context.Context, request farmwire.LeaseRequest) (farmLease, error) {
	request.Peer = l.peer
	lease, err := farmlisten.RequestFarmLease(ctx, farmPaths(l.location).Socket, request)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// readListener returns the state record in paths and whether the listener that wrote it is running and bound.
// With no record it returns the zero State and false.
func readListener(paths farmlisten.Paths) (farmlisten.State, bool, error) {
	record, found, err := farmlisten.ReadState(paths)
	if err != nil || !found {
		return farmlisten.State{}, false, err
	}
	live, err := liveListener(paths, record)
	return record, live, err
}
