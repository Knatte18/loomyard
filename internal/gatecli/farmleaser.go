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
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

// farmLeaser asks for slots on the farm.
type farmLeaser interface {
	// Farm returns the farm a request would wait for.
	Farm() (farmView, error)
	// Request waits for the slots request names and returns their lease.
	Request(ctx context.Context, request farmwire.LeaseRequest) (farmLease, error)
}

// farmView is the connected farm as a caller sees it.
type farmView struct {
	machine string
	queue   farmwire.QueueReport
	// threads is the farm machine's hardware thread count, 0 when the farm names none.
	threads int
	// since is when the farm's held connection was made.
	since time.Time
}

// errFarmExpected says no farm is connected but one is expected to connect to the listener soon.
var errFarmExpected = errors.New("a farm is expected to connect to the listener soon")

// errListenerPending says the hub's farm listener is draining or not running.
// A farm of the hub connects again once a new listener has started.
var errListenerPending = errors.New("the farm listener is to be replaced by a new one")

// listenerLeaser is the farmLeaser of the farm listener of the hub of location.
type listenerLeaser struct {
	location *lymcwd.Location
	// peer is the name of the live peer whose farm the leaser asks.
	peer string
	// row is the language row of the run's tier, whose refusal by the farm counts beside one of the whole hub.
	row string
	// asksForFarm says the call expects the farm, so it also waits for the farm awaitedFarm names.
	asksForFarm bool
	// deployLock is the lock a deploy here holds while it installs and signs, empty when the call could not name it.
	deployLock string
	now        func() time.Time
	// relayAway returns why the peer is out of reach while the relays that lead to it are away, "" when none is.
	// A nil relayAway names none.
	relayAway func(peer string) string
	// hubUnrecorded returns why the peer service knows nothing of the hub at hubPath, "" when it knows the hub.
	// A nil hubUnrecorded names nothing.
	hubUnrecorded func(hubPath string) string
}

// notConnected returns cause, why the peer's farm is not connected, with what keeps the connection from opening.
// That is a hub the peer service does not know, or else the relays that are away.
func (l listenerLeaser) notConnected(cause string) string {
	if l.hubUnrecorded != nil {
		if unrecorded := l.hubUnrecorded(l.location.HubPath); unrecorded != "" {
			return cause + ", and " + unrecorded
		}
	}
	if l.relayAway == nil {
		return cause
	}
	if away := l.relayAway(l.peer); away != "" {
		return cause + ", and " + away
	}
	return cause
}

// Farm returns the connected farm of the peer asked for, as a caller sees it:
// its machine, its queue report, its thread count and when its connection was made.
// A farm that has sent no queue report yet reads as its slot count with nothing held.
// A farm may take no run of the hub for another build or a cause of its own, such as an update it takes.
// The result is then a refusal naming that cause and dated from when the cause was set.
// A record that dates no cause dates it from the connection.
// A farm whose last queue report names a refusal is a refusal naming that refusal and when it was first reported.
// One that names a refusal of the leaser's language row is a refusal naming that one, ahead of the whole hub's.
// It has no date, so no run waits for it to clear: only the farm machine's operator lifts it.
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
		lost := fmt.Sprintf("the connection to the farm on %s was lost at %s", record.Lost.Machine, record.Lost.At.Format(time.RFC3339))
		return farmView{}, fmt.Errorf("%s: %w", l.notConnected(lost), errFarmExpected)
	case len(record.Farms) == 0:
		if l.asksForFarm {
			if awaited := awaitedFarm(record, now); awaited != "" {
				return farmView{}, fmt.Errorf("%s: %w", l.notConnected(awaited), errFarmExpected)
			}
		}
		return farmView{}, errors.New(l.notConnected("no farm is connected to the farm listener: " +
			"this machine's peer service holds no farm connection for this hub; " +
			"for a hub in this machine's record of hubs it opens one by itself " +
			"while `lym peer list` shows an open link to the peer, " +
			"so one only now asked for may still be opening, " +
			"and when none comes to such a hub, `lym gate status` names what to check on the farm machine"))
	case record.Farms[0].Peer == "" && l.peer != "":
		return farmView{}, fmt.Errorf("the farm connected on %s names no peer, as one of an earlier build does; "+
			"way forward: it takes runs once it runs this hub's build, which happens when %s",
			record.Farms[0].Machine, farmlisten.LymWaysForward)
	case record.Farms[0].Peer != l.peer:
		machine := record.Farms[0].Machine
		return farmView{}, fmt.Errorf("the farm connected on %s was started as peer %q, and the run asks the peer %s; "+
			"way forward: a later call reaches %s once the listener has drained; when it stays, stop the farm server on %s as the farm user",
			machine, record.Farms[0].Peer, l.peer, l.peer, machine)
	// Ahead of a farm that is down: one that keeps off every row of the hub is down for its first row's cause.
	case record.Queue != nil && record.Queue.RowRefusals[l.row] != "":
		return farmView{}, &farmRefusal{cause: record.Queue.RowRefusals[l.row]}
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
	// Until the farm's first queue report, its slot count stands for both its slots and its pool.
	view := farmView{machine: farm.Machine, queue: farmwire.QueueReport{Slots: farm.Slots, Pool: farm.Slots}, threads: farm.Threads, since: farm.Since}
	if record.Queue != nil {
		view.queue = *record.Queue
	}
	return view, nil
}

// awaitedFarm returns why a farm is expected to connect soon to the listener whose state is record, or "" when none is.
// A listener that has held no farm since it started less than farmlisten.FirstDialGrace before now awaits its first one.
// A farm whose earlier listener ended connects to the new one.
func awaitedFarm(record farmlisten.State, now time.Time) string {
	if record.AwaitsFirstDial(now) {
		return fmt.Sprintf("the farm listener started at %s, and no farm has connected to it yet", record.Started.Format(time.RFC3339))
	}
	return ""
}

// Request implements farmLeaser.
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
