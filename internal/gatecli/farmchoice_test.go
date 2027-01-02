// farmchoice_test.go covers the modules a farm request carries and the wait for a farm expected to connect.
// It also covers where a tier run is placed, and what a run kept on this machine prints and records.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
)

// lineSignal sends each write to it on the channel.
type lineSignal chan string

// Write implements io.Writer.
func (s lineSignal) Write(p []byte) (int, error) {
	s <- string(p)
	return len(p), nil
}

// lineWatch passes each write on to out, and seen holds once a write has held text.
type lineWatch struct {
	out  io.Writer
	text string
	seen atomic.Bool
}

// Write implements io.Writer.
func (w *lineWatch) Write(p []byte) (int, error) {
	if strings.Contains(string(p), w.text) {
		w.seen.Store(true)
	}
	return w.out.Write(p)
}

// scriptedLeaser is a farmLeaser whose answers the test scripts.
type scriptedLeaser struct {
	farm    func() (farmView, error)
	request func() (farmLease, error)
}

// Farm implements farmLeaser.
func (s scriptedLeaser) Farm() (farmView, error) { return s.farm() }

// Request implements farmLeaser.
func (s scriptedLeaser) Request(context.Context, farmwire.LeaseRequest) (farmLease, error) {
	return s.request()
}

// heldLease is a farm lease that runs nothing.
type heldLease struct{ farmLease }

// Release implements farmLease.
func (heldLease) Release() error { return nil }

// drainingLeaser is a farmLeaser of the farm septim whose listener drains once a request is under way.
// The request is granted on the third draining read, unless it is cancelled first.
type drainingLeaser struct {
	requested atomic.Bool
	reads     atomic.Int32
	granted   chan struct{}
}

// Farm implements farmLeaser.
func (l *drainingLeaser) Farm() (farmView, error) {
	if !l.requested.Load() {
		return farmView{machine: "septim", queue: farmwire.QueueReport{Slots: 1}}, nil
	}
	if l.reads.Add(1) == 3 {
		close(l.granted)
	}
	return farmView{}, fmt.Errorf("the farm listener is draining: a peer changed: %w", errListenerPending)
}

// Request implements farmLeaser.
func (l *drainingLeaser) Request(ctx context.Context, _ farmwire.LeaseRequest) (farmLease, error) {
	l.requested.Store(true)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-l.granted:
		return heldLease{}, nil
	}
}

// waitingLeaser is a farmLeaser of the farm septim whose request sees the context it waits under.
type waitingLeaser func(ctx context.Context) (farmLease, error)

// Farm implements farmLeaser.
func (waitingLeaser) Farm() (farmView, error) { return farmView{machine: "septim"}, nil }

// Request implements farmLeaser.
func (l waitingLeaser) Request(ctx context.Context, _ farmwire.LeaseRequest) (farmLease, error) {
	return l(ctx)
}

// redialSignal returns a lineSignal and a channel that is closed once the first line is written to it.
// A run writes that line as it starts to wait for the farm.
// Every later line is read and dropped, so no write blocks the run.
func redialSignal(t *testing.T) (lineSignal, <-chan struct{}) {
	t.Helper()
	lines := make(lineSignal, 4)
	back := make(chan struct{})
	ended := make(chan struct{})
	t.Cleanup(func() { close(ended) })
	go func() {
		first := true
		for {
			select {
			case <-lines:
				if first {
					close(back)
					first = false
				}
			case <-ended:
				return
			}
		}
	}()
	return lines, back
}

func TestAwaitPeers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// keptOff keeps the run off this machine, so only a run with it set waits for a farm that is down.
		keptOff []string
		// redialing says the farm is expected to connect again until the run has said that it waits.
		redialing bool
		// draining says the farm listener drains until the run starts it again.
		draining    bool
		wantWaited  bool
		wantRoute   farmcore.Route
		wantMachine string
		// wantErr is what the farm's error holds; empty means none.
		wantErr string
		// wantRestart says the run starts the listener again.
		wantRestart bool
		// placeOn is where the call's beam.gate_host places its tier runs.
		placeOn string
		// spentBefore is how long the run waited for peers before this wait.
		spentBefore time.Duration
	}{
		{"AKeptOffRunWaitsForAFarmRedialingUntilItIsBack", []string{"go"}, true, false, true, farmcore.RouteWeigh, "septim", "", false, "", 0},
		{"ARunWithThisMachineAsCandidateDoesNotWaitForAFarmRedialing", nil, true, false, false, farmcore.RouteHere, "", "was lost", false, "", 0},
		{"AFarmWithNoRedialExpectedIsNotWaitedFor", nil, false, false, false, farmcore.RouteHere, "", "no farm is connected", false, "", 0},
		{"AKeptOffRunWaitsForADrainingListenerToBeReplaced", []string{"go"}, false, true, true, farmcore.RouteWeigh, "septim", "", true, "", 0},
		{"AFarmFirstRunWaitsForADrainingListenerToBeReplaced", nil, false, true, true, farmcore.RouteWeigh, "septim", "", true,
			beamsetting.GateHostFarmFirst, 0},
		{"AFarmFirstRunWhoseWaitIsSpentDoesNotWaitAgain", nil, false, true, false, farmcore.RouteHere, "", "is draining", false,
			beamsetting.GateHostFarmFirst, farmcore.FarmFirstWait},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines, back := redialSignal(t)
			var restarted atomic.Bool
			// A wait that never ends fails the test at this bound instead of hanging it.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			leaser := scriptedLeaser{farm: func() (farmView, error) {
				if tt.draining {
					if restarted.Load() {
						return farmView{machine: "septim"}, nil
					}
					return farmView{}, fmt.Errorf("the farm listener is draining: a peer changed: %w", errListenerPending)
				}
				if !tt.redialing {
					return farmView{}, errors.New("no farm is connected to the farm listener")
				}
				select {
				case <-back:
					return farmView{machine: "septim"}, nil
				default:
					return farmView{}, fmt.Errorf("the connection to the farm on septim was lost: %w", errFarmExpected)
				}
			}}
			e := &execution{
				ctx: ctx, request: testRequest{stderr: lines}, choicePeriod: time.Millisecond, keptOff: tt.keptOff, placeOn: tt.placeOn,
				cfg:           gateslot.Config{Scoper: "go", Languages: langtable.Shipped()},
				startListener: func(*lymcwd.Location) error { restarted.Store(true); return nil },
			}
			farms := []peerFarm{{leaser: leaser}}

			spent := tt.spentBefore

			decision, waited := e.awaitPeers(tierRun{number: 1}, farms, map[string]string{}, &spent)

			if (spent > tt.spentBefore) != tt.wantWaited {
				t.Errorf("awaitPeers() left %v spent of %v before; want it to grow: %v", spent, tt.spentBefore, tt.wantWaited)
			}
			err := farms[0].err
			if counted := spent - tt.spentBefore; farms[0].waitedBefore != counted {
				t.Errorf("awaitPeers() counted %v against the farm's hold; want the %v it waited", farms[0].waitedBefore, counted)
			}
			if waited != tt.wantWaited || decision.Route != tt.wantRoute || farms[0].view.machine != tt.wantMachine ||
				(err == nil) != (tt.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) || restarted.Load() != tt.wantRestart {
				t.Errorf("awaitPeers() = route %d, farm %q, waited %v, %v, restarted %v; want route %d, farm %q, waited %v, an error holding %q and restarted %v",
					decision.Route, farms[0].view.machine, waited, err, restarted.Load(), tt.wantRoute, tt.wantMachine, tt.wantWaited, tt.wantErr, tt.wantRestart)
			}
		})
	}
}

func TestAwaitPeers_AListenerThatCannotStartEndsTheWaitWithItsCause(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	leaser := scriptedLeaser{farm: func() (farmView, error) {
		return farmView{}, fmt.Errorf("the farm listener is draining: a peer changed: %w", errListenerPending)
	}}
	// A wait that never ends fails the test at this bound instead of hanging it.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e := &execution{
		ctx: ctx, request: testRequest{stderr: &strings.Builder{}}, choicePeriod: time.Millisecond, keptOff: []string{"go"},
		cfg:           gateslot.Config{Scoper: "go", Languages: langtable.Shipped()},
		startListener: func(*lymcwd.Location) error { return errors.New("the bind failed; way forward: free the port") },
	}
	farms := []peerFarm{{peer: "septim", leaser: leaser}}

	decision, _ := e.awaitPeers(tierRun{number: 1}, farms, map[string]string{}, new(time.Duration))

	if decision.Route != farmcore.RouteFail || farms[0].err == nil || !strings.Contains(farms[0].err.Error(), "free the port") {
		t.Errorf("awaitPeers() = route %d, farm error %v; want the run failed with the start's cause", decision.Route, farms[0].err)
	}
}

// droppedLease is a farm lease whose farm withdrew it before a run could start: it answers a grant and runs nothing.
type droppedLease struct{ heldLease }

// Answer implements farmLease.
func (droppedLease) Answer() farmwire.LeaseAnswer { return farmwire.LeaseAnswer{} }

// placementArrange sets up one placement row's execution, counting the lease requests of its first and second leaser.
type placementArrange func(t *testing.T, e *execution, requests *[2]atomic.Int32)

// upFarm returns a farm script that reads as the live farm on machine, with one slot.
func upFarm(machine string) func() (farmView, error) {
	return func() (farmView, error) {
		return farmView{machine: machine, queue: farmwire.QueueReport{Slots: 1}}, nil
	}
}

// onTwoPeers gives the execution the two live peers septim, listed first, and osl46.
func onTwoPeers(e *execution, septim, osl46 farmLeaser) {
	e.peer = farmcore.PeerChoice{Name: "septim", OwnUser: true,
		Live: []farmcore.PeerEntry{{Name: "septim", OwnUser: true}, {Name: "osl46", OwnUser: true}}}
	e.peerLeasers = map[string]farmLeaser{"septim": septim, "osl46": osl46}
}

// acrossPeers arranges two peers with the given scripts, under the kept-off rows.
func acrossPeers(septim, osl46 farmLeaser, keptOff ...string) placementArrange {
	return func(_ *testing.T, e *execution, _ *[2]atomic.Int32) {
		onTwoPeers(e, septim, osl46)
		e.keptOff = keptOff
	}
}

// The farm once a lost request failed.
const (
	// farmRedialing is down until the run says that it waits.
	farmRedialing = "redialing"
	// farmNewer is back on a newer connection.
	farmNewer = "newer"
	// farmUnchanged is up on the connection the request was made on.
	farmUnchanged = "unchanged"
	// farmRefusing has a queue report that shows a refusal later than its lease answer:
	// up on its first reading, refusing on its second, and up on the connection the request was made on from its third on.
	farmRefusing = "refusing"
)

// lostRequest arranges one farm whose first request fails with failure, the farm then being in the state farmAfter.
func lostRequest(farmAfter, failure string, keptOff ...string) placementArrange {
	return func(t *testing.T, e *execution, requests *[2]atomic.Int32) {
		lines, back := redialSignal(t)
		var readsAfterFailure atomic.Int32
		var failed atomic.Bool
		var askedAt time.Time
		e.farmLeaser = scriptedLeaser{
			farm: func() (farmView, error) {
				up := farmView{machine: "septim"}
				if !failed.Load() {
					return up, nil
				}
				switch farmAfter {
				case farmRedialing:
					select {
					case <-back:
					default:
						return farmView{}, fmt.Errorf("the connection to the farm on septim was lost: %w", errFarmExpected)
					}
				case farmNewer:
					up.since = askedAt.Add(time.Millisecond)
				case farmRefusing:
					// A periodic read may come before the run reads the failure.
					// A refusal that stayed would then hold a kept-off run waiting out the redial grace.
					// So the refusal shows on one reading, and the farm is up on the connection the request was made on after it:
					// the run reaches the refusal on its reread and asks again,
					// and a reread that ignored the refusal sees no connection newer than the request and keeps the peer off.
					if readsAfterFailure.Add(1) == 2 {
						return farmView{}, &farmRefusal{since: time.Now(), cause: "septim takes no new lease from any peer"}
					}
				}
				return up, nil
			},
			request: func() (farmLease, error) {
				if requests[0].Add(1) == 1 {
					askedAt = time.Now()
					failed.Store(true)
					return nil, errors.New(failure)
				}
				return heldLease{}, nil
			},
		}
		e.request.stderr = lines
		// An unreadable pool sends a run that waits nowhere yet to the farm.
		e.pool.Limits = func() (gateslot.Limits, error) { return gateslot.Limits{}, errors.New("unreadable pool") }
		// The first request fails at once, so a long period mostly keeps a periodic read from coming before the failure's.
		// The refusing farm's late refusal then reaches the run's reread of the farms after the failure.
		e.choicePeriod = 200 * time.Millisecond
		e.keptOff = keptOff
	}
}

// peerBackFromARedial arranges a kept-off run with two peers.
// The peer septim is lost on its first request and redials, and the peer osl46 is busy.
func peerBackFromARedial(t *testing.T, e *execution, requests *[2]atomic.Int32) {
	lines, back := redialSignal(t)
	var septimLost atomic.Bool
	septim := scriptedLeaser{
		farm: func() (farmView, error) {
			if septimLost.Load() {
				select {
				case <-back:
				default:
					return farmView{}, fmt.Errorf("the connection to the farm on septim was lost: %w", errFarmExpected)
				}
			}
			return upFarm("septim")()
		},
		request: func() (farmLease, error) {
			if requests[0].Add(1) == 1 {
				septimLost.Store(true)
				return nil, errors.New("the connection to the farm on septim was lost")
			}
			return heldLease{}, nil
		},
	}
	osl46 := scriptedLeaser{
		farm:    upFarm("osl46"),
		request: func() (farmLease, error) { requests[1].Add(1); return nil, errors.New("the farm is busy") },
	}
	onTwoPeers(e, septim, osl46)
	e.request.stderr = lines
	e.keptOff = []string{"go"}
}

// leasesThatRunNothing arranges a run under the kept-off rows whose two peers each grant a lease that runs nothing.
// gate is the call's --gate value.
func leasesThatRunNothing(gate string, keptOff ...string) placementArrange {
	return func(_ *testing.T, e *execution, requests *[2]atomic.Int32) {
		granted := func(count *atomic.Int32) func() (farmLease, error) {
			return func() (farmLease, error) {
				count.Add(1)
				return droppedLease{}, nil
			}
		}
		onTwoPeers(e,
			scriptedLeaser{farm: upFarm("septim"), request: granted(&requests[0])},
			scriptedLeaser{farm: upFarm("osl46"), request: granted(&requests[1])})
		// The request's root is a directory outside any repository, so its commit cannot be read.
		// Each granted lease therefore runs nothing.
		e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: true}, true
		e.request.gate = gate
		e.keptOff = keptOff
	}
}

// finalizeWithItsWaitSpent arranges a finalize run whose farm is expected back.
// The call's earlier runs waited for peers as long as the call may.
func finalizeWithItsWaitSpent(_ *testing.T, e *execution, _ *[2]atomic.Int32) {
	e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: true}, true
	e.request.gate = gateslot.FinalizeGateKey
	e.waitedForPeers = 2 * time.Minute
	e.farmLeaser = scriptedLeaser{farm: func() (farmView, error) {
		return farmView{}, fmt.Errorf("the connection to the farm on septim was lost: %w", errFarmExpected)
	}}
}

// throttleDuringAWait arranges a farm wait during which a throttle is set.
// It sets the state directory through the environment.
func throttleDuringAWait(t *testing.T, e *execution, requests *[2]atomic.Int32) {
	home := t.TempDir()
	t.Setenv(standalonestate.StateHomeEnv, home)
	t.Setenv("LOCALAPPDATA", home)
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatal(err)
	}
	const destination = "ssh://" + lymdirs.FarmUserName + "@septim.lan:2222"
	e.location = &lymcwd.Location{HubPath: t.TempDir()}
	e.placeOn = beamsetting.GateHostFarm
	e.peer = farmcore.PeerChoice{Name: "septim", Live: []farmcore.PeerEntry{{Name: "septim", Destination: destination}}}
	// The first request sets a throttle and is granted nothing, so only a second request ends the wait.
	e.farmLeaser = waitingLeaser(func(waiting context.Context) (farmLease, error) {
		if requests[0].Add(1) > 1 {
			return heldLease{}, nil
		}
		machines, err := farmMachinesOf(stateDir, e.peer.Live)
		if err != nil {
			return nil, err
		}
		if _, err := setFarmThrottle(machines, "", time.Now().Add(time.Hour)); err != nil {
			return nil, err
		}
		<-waiting.Done()
		return nil, waiting.Err()
	})
}

// keptHereByTheWeighing arranges a farm whose one slot is held for ten more minutes while this machine's slot is free.
func keptHereByTheWeighing(_ *testing.T, e *execution, _ *[2]atomic.Int32) {
	weighedAt := time.Unix(1_700_000_000, 0)
	busy := farmwire.QueueReport{Slots: 1, Holders: []farmwire.QueueHolder{{Tier: "tier2", Slots: 1, Since: weighedAt, ExpectedSeconds: 600}}}
	e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: true}, true
	e.choiceClock = func() time.Time { return weighedAt }
	e.farmLeaser = scriptedLeaser{
		farm:    func() (farmView, error) { return farmView{machine: "septim", queue: busy}, nil },
		request: func() (farmLease, error) { return nil, errors.New("the run never asks the farm") },
	}
}

// queuedLeaser is a farmLeaser whose request waits until it is cancelled, and whose farm the test scripts.
type queuedLeaser struct {
	farm  func(asked bool) (farmView, error)
	asked atomic.Bool
}

// Farm implements farmLeaser.
func (l *queuedLeaser) Farm() (farmView, error) { return l.farm(l.asked.Load()) }

// Request implements farmLeaser.
func (l *queuedLeaser) Request(ctx context.Context, _ farmwire.LeaseRequest) (farmLease, error) {
	l.asked.Store(true)
	<-ctx.Done()
	return nil, ctx.Err()
}

// downWhileQueued arranges a farm whose one slot is held, and which goes down once the run queues there.
func downWhileQueued(_ *testing.T, e *execution, _ *[2]atomic.Int32) {
	weighedAt := time.Unix(1_700_000_000, 0)
	e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: true}, true
	e.choiceClock = func() time.Time { return weighedAt }
	e.farmLeaser = &queuedLeaser{farm: func(asked bool) (farmView, error) {
		if asked {
			return farmView{}, errors.New("no farm is connected to the farm listener")
		}
		return farmView{machine: "septim", queue: farmwire.QueueReport{Slots: 1, Holders: []farmwire.QueueHolder{{Slots: 1, Since: weighedAt}}}}, nil
	}}
}

// heldWhileQueued arranges an idle farm that holds new runs back without end, on a clock that gains a second a reading.
func heldWhileQueued(_ *testing.T, e *execution, _ *[2]atomic.Int32) {
	var readings atomic.Int64
	e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: true}, true
	e.choiceClock = func() time.Time { return time.Unix(1_700_000_000+readings.Add(1), 0) }
	e.farmLeaser = &queuedLeaser{farm: func(bool) (farmView, error) {
		return farmView{machine: "septim", queue: farmwire.QueueReport{Slots: 1, Hold: "trim"}}, nil
	}}
}

// finalizeOnAHeldFarm arranges a finalize call on the farm of heldWhileQueued.
func finalizeOnAHeldFarm(t *testing.T, e *execution, requests *[2]atomic.Int32) {
	heldWhileQueued(t, e, requests)
	e.request.gate = gateslot.FinalizeGateKey
}

// finalizeOnAHeldFarmWithItsWaitSpent arranges a finalize call on a held farm and a clock that stands still.
// The call's earlier runs waited for peers as long as it may.
func finalizeOnAHeldFarmWithItsWaitSpent(t *testing.T, e *execution, requests *[2]atomic.Int32) {
	finalizeOnAHeldFarm(t, e, requests)
	e.choiceClock = func() time.Time { return time.Unix(1_700_000_000, 0) }
	e.waitedForPeers = farmcore.FarmFirstWait
}

// waitWork counts what a waiting run does, and how often it weighed its wait again.
type waitWork struct {
	recordsRead, farmReads atomic.Int32
}

// longFarmWait arranges a run that waits on septim's farm until it has read that farm 50 times.
// This machine's slot is held by a run of a tier whose only record is two days old.
// It counts in work the run records decoded.
func longFarmWait(work *waitWork) placementArrange {
	return func(t *testing.T, e *execution, requests *[2]atomic.Int32) {
		now := time.Now()
		for _, record := range []gateslot.RunRecord{
			{Tier: 4, Command: "go test", Outcome: "passed", WallSec: 1000, Start: now.Add(-48 * time.Hour)},
			{Tier: 1, Command: "go test", Outcome: "passed", WallSec: 10, Start: now},
		} {
			if _, err := gateslot.WriteRunRecord(e.runLogDir, record, nil, record.Start); err != nil {
				t.Fatal(err)
			}
		}
		holder, err := e.pool.Acquire(e.ctx, gateslot.Holder{Tier: "tier4"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { releaseSlot(holder, "") })
		e.recordReader.Keep = func(record gateslot.RunRecord) gateslot.RunRecord {
			work.recordsRead.Add(1)
			return record
		}
		e.pool.Limits = func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil }
		e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: true}, true
		waited := make(chan struct{})
		e.farmLeaser = scriptedLeaser{
			farm: func() (farmView, error) {
				if work.farmReads.Add(1) == 50 {
					close(waited)
				}
				return upFarm("septim")()
			},
			request: func() (farmLease, error) {
				requests[0].Add(1)
				select {
				case <-waited:
					return heldLease{}, nil
				case <-e.ctx.Done():
					return nil, e.ctx.Err()
				}
			},
		}
	}
}

// barredFromTheFarm arranges a run whose config bars the farm.
// placeOn is where the call's beam.gate_host places its tier runs, and hostFlag its --host value.
func barredFromTheFarm(farmDisabled bool, placeOn, hostFlag string) placementArrange {
	return func(_ *testing.T, e *execution, _ *[2]atomic.Int32) {
		e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: !farmDisabled}, true
		e.location = nil
		e.pool = &gateslot.Pool{}
		e.placeOn = placeOn
		e.request.host = hostFlag
	}
}

// onEnabledFarms arranges two peers with the given scripts on a hub whose farm is enabled.
func onEnabledFarms(septim, osl46 farmLeaser) placementArrange {
	return func(_ *testing.T, e *execution, _ *[2]atomic.Int32) {
		onTwoPeers(e, septim, osl46)
		e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: true}, true
	}
}

// withdrawnByADrain arranges a kept-off run whose one peer grants two leases that run nothing.
// The peer's listener drains from the first grant until the run has printed that it waits for a peer.
func withdrawnByADrain(_ *testing.T, e *execution, requests *[2]atomic.Int32) {
	waits := &lineWatch{out: e.request.stderr, text: "waits for a linked peer that can take it"}
	e.request.stderr = waits
	e.cfg.Farm, e.paired = gateslot.FarmConfig{Enabled: true}, true
	e.keptOff = []string{"go"}
	e.peer = farmcore.PeerChoice{Name: "septim", OwnUser: true, Live: []farmcore.PeerEntry{{Name: "septim", OwnUser: true}}}
	e.farmLeaser = scriptedLeaser{
		farm: func() (farmView, error) {
			if requests[0].Load() > 0 && !waits.seen.Load() {
				return farmView{}, fmt.Errorf("the farm listener is draining: a new binary: %w", errListenerPending)
			}
			return upFarm("septim")()
		},
		request: func() (farmLease, error) {
			requests[0].Add(1)
			return droppedLease{}, nil
		},
	}
}

// backBeforeTheHandOver arranges a kept-off run whose one peer grants two leases that run nothing.
// After the first grant its farm reads up on a newer connection, so no reading finds it down.
func backBeforeTheHandOver(t *testing.T, e *execution, requests *[2]atomic.Int32) {
	withdrawnByADrain(t, e, requests)
	leaser := e.farmLeaser.(scriptedLeaser)
	leaser.farm = func() (farmView, error) {
		view, err := upFarm("septim")()
		if requests[0].Load() > 0 {
			view.since = time.Now().Add(time.Millisecond)
		}
		return view, err
	}
	e.farmLeaser = leaser
}

// The throttle row sets the process's environment, so it and this test do not run in parallel.
func TestPlacement(t *testing.T) {
	tiergate.Require(t, 0)
	const (
		callPlaceTier = "placeTier"
		callPlaceRun  = "placeRun"
		callPlaced    = "placed"
		callAhead     = "awaitPeersAhead"
	)
	granted := func() (farmLease, error) { return heldLease{}, nil }
	busy := func() (farmLease, error) { return nil, errors.New("the farm is busy") }
	refusing := func() (farmView, error) {
		return farmView{}, &farmRefusal{since: time.Now().Add(-time.Hour), cause: "the farm on septim takes no run: it has no farm role"}
	}
	grantingSeptim := scriptedLeaser{farm: upFarm("septim"), request: granted}
	grantingOsl46 := scriptedLeaser{farm: upFarm("osl46"), request: granted}
	refused := scriptedLeaser{farm: refusing}
	const keptHereLine = "gate test: tier1 runs on this machine, not the farm: the machine choice expects it to finish here in 0s and on the farm septim in 10m0s, " +
		"from a run of 0s after a wait of 0s here and a run of 0s after a wait of 10m0s there\n"
	// endsStayingHere checks that the run then reported on this machine ends naming cause as why it stayed off the farm.
	endsStayingHere := func(cause string) func(*testing.T, *execution, placement, string) {
		return func(t *testing.T, e *execution, _ placement, _ string) {
			end := e.report(tierRun{number: 6}, tierResult{record: gateslot.RunRecord{Tier: 6, Command: "go test ./a"}}, slotWait{})
			if end.stayedHere != cause {
				t.Errorf("report() stayed here for %q; want %q", end.stayedHere, cause)
			}
		}
	}

	var work waitWork
	tests := []struct {
		name string
		call string
		// serial says the row sets the process's environment.
		serial bool
		// arrange sets the row's leasers, peers, kept-off rows and throttle; nil leaves the execution as built.
		arrange placementArrange
		// placeOn is where the call's beam.gate_host places its tier runs, unless arrange sets it.
		placeOn string
		// tier is the tier run's number, and keptOffFarm says its tier is kept off the farm.
		tier        int
		keptOffFarm bool
		// scoper is the language row the tier names, empty for the hub's own.
		scoper string
		// guardStep makes the later run of an awaitPeersAhead row the guard step of its tier.
		guardStep bool
		// testless gives the later run of an awaitPeersAhead row a package that holds no test of its tier.
		testless bool
		// faulted is the machine that failed the attempt the run repeats, empty for a first attempt.
		faulted string
		// picked is the machine a placed row's kept weighing picked, and farmUp says the farm was up when the grant arrived.
		picked string
		farmUp bool
		// wantFarm says placeTier ends holding a farm lease, and wantHeld that placeRun leaves the run holding slots here.
		wantFarm, wantHeld bool
		// wantHalt says the run is halted with no slots.
		wantHalt bool
		// wantCause is placeTier's and placed's exact cause, and what the cause placeRun records holds.
		wantCause string
		// wantPeer is the peer of the weighing that placed the run, and wantFarmPeer the peer of its lease.
		// Empty leaves each unchecked.
		wantPeer, wantFarmPeer string
		// wantFarmFirst says the checked peer's free slots placed the run, not the finishes.
		wantFarmFirst bool
		// wantRequests counts the lease requests of the first and second leaser.
		wantRequests [2]int32
		// wantOut is what the run's output holds.
		wantOut []string
		// wantLine is what standard error holds, and wantSilent says it stays empty.
		wantLine   string
		wantSilent bool
		// also checks what only this row wants.
		also func(t *testing.T, e *execution, got placement, stderr string)
	}{
		{name: "AKeptOffRunWaitsForAFarmRedialingAndAsksAgain", call: callPlaceTier, tier: 1,
			arrange:  lostRequest(farmRedialing, "the connection to the farm on septim was lost", "go"),
			wantFarm: true, wantRequests: [2]int32{2, 0}},
		{name: "ALongWaitReadsEachRecordOnce", call: callPlaceTier, tier: 1,
			arrange:  longFarmWait(&work),
			wantFarm: true, wantRequests: [2]int32{1, 0},
			also: func(t *testing.T, _ *execution, _ placement, _ string) {
				if records, reads := work.recordsRead.Load(), work.farmReads.Load(); records != 2 || reads < 50 {
					t.Errorf("a wait of %d readings decoded %d records; want at least 50 readings and 2 records", reads, records)
				}
			}},
		{name: "AFarmAlreadyBackOnANewerConnectionIsAskedAgain", call: callPlaceTier, tier: 1,
			arrange:  lostRequest(farmNewer, "the connection to the farm on septim was lost"),
			wantFarm: true, wantRequests: [2]int32{2, 0}},
		{name: "AFarmOnTheSameConnectionKeepsTheFailureAsTheCause", call: callPlaceTier, tier: 1,
			arrange:   lostRequest(farmUnchanged, "the farm is busy"),
			wantCause: "the farm is busy", wantRequests: [2]int32{1, 0}},
		{name: "AKeptOffRunKeepsAPeerWhoseRefusalReachesTheReportLate", call: callPlaceTier, tier: 1,
			arrange:  lostRequest(farmRefusing, "septim takes no new lease from any peer", "go"),
			wantFarm: true, wantRequests: [2]int32{2, 0}},
		{name: "AFailedRequestTriesTheNextConnectedPeerBeforeThisMachine", call: callPlaceTier, tier: 1,
			arrange:  acrossPeers(scriptedLeaser{farm: upFarm("septim"), request: busy}, grantingOsl46),
			wantFarm: true, wantPeer: "osl46"},
		{name: "AKeptOffRowRunsOnAPeerThoughThisMachineIsFree", call: callPlaceTier, tier: 1,
			arrange:  acrossPeers(grantingSeptim, grantingOsl46, "go"),
			wantFarm: true, wantPeer: "septim"},
		{name: "AKeptOffRowFailsWithItsWayForwardWhenEveryPeerRefusedPastTheRedialGrace", call: callPlaceTier, tier: 1,
			arrange:  acrossPeers(refused, refused, "go"),
			wantHalt: true,
			wantOut:  []string{"keeps the go language row off itself", "the peer septim: the farm on septim takes no run", "the peer osl46", "`lym peer keep-off --remove go`"}},
		{name: "ARowAndEveryRowKeptOffNameBothRemovalsInTheWayForward", call: callPlaceTier, tier: 1,
			arrange:  acrossPeers(refused, refused, "go", farmcore.KeepOffAll),
			wantHalt: true,
			wantOut:  []string{"`lym peer keep-off --remove go`", "`lym peer keep-off --remove all`"}},
		{name: "ATierOfAnotherLanguageWhoseRowIsKeptOffFailsNamingThatRow", call: callPlaceTier, tier: 1, scoper: "python",
			arrange:  acrossPeers(refused, refused, "python"),
			wantHalt: true,
			wantOut:  []string{"keeps the python language row off itself", "`lym peer keep-off --remove python`"}},
		{name: "ATierOfTheHubsOwnLanguageRunsHereWhileOnlyAnotherRowIsKeptOff", call: callPlaceRun, tier: 1,
			arrange:   leasesThatRunNothing("", "python"),
			wantCause: "read the commit of", wantLine: "tier1 runs on this machine, not the farm", wantRequests: [2]int32{1, 0}},
		{name: "AFarmFirstTier0RunTakesAPeersFreeSlotWithNoWeighing", call: callPlaceTier, placeOn: beamsetting.GateHostFarmFirst,
			arrange:  acrossPeers(grantingSeptim, grantingOsl46),
			wantFarm: true, wantPeer: "septim", wantFarmFirst: true},
		{name: "AFarmFirstWaitOnAPeerWhoseListenerDrainsIsKept", call: callPlaceTier, tier: 1, placeOn: beamsetting.GateHostFarmFirst,
			arrange: acrossPeers(&drainingLeaser{granted: make(chan struct{})},
				scriptedLeaser{farm: func() (farmView, error) { return farmView{}, errors.New("no farm is connected") }}),
			wantFarm: true, wantPeer: "septim", wantFarmFirst: true},
		{name: "AKeptOffRunTriesAPeerBackFromARedialAgain", call: callPlaceTier, tier: 1,
			arrange:  peerBackFromARedial,
			wantFarm: true, wantFarmPeer: "septim", wantRequests: [2]int32{2, 1}},
		{name: "AKeptOffRunWhoseLeaseRanNothingIsPlacedOnTheNextPeerAndNeverHere", call: callPlaceRun, tier: 1,
			arrange:  leasesThatRunNothing("", "go"),
			wantHalt: true, wantRequests: [2]int32{1, 1},
			wantOut: []string{"the peer septim", "the peer osl46", "`lym peer keep-off --remove go`"}},
		{name: "AnAutoPlacedFinalizeRunWhoseLeaseRanNothingIsPlacedOnTheNextPeerAndThenHere", call: callPlaceRun, tier: 1,
			arrange: leasesThatRunNothing(gateslot.FinalizeGateKey), placeOn: beamsetting.GateHostAuto,
			wantRequests: [2]int32{1, 1}, wantCause: "after a wait of 0s for a peer: the peer septim",
			wantLine: "tier1 runs on this machine, not the farm: the farm is gone"},
		{name: "AFinalizeRunRunsHereOnceTheCallsEarlierRunsSpentTheWait", call: callPlaceRun, tier: 1,
			arrange: finalizeWithItsWaitSpent, placeOn: beamsetting.GateHostAuto,
			wantCause: "after a wait of 2m0s for a peer: the connection to the farm on septim was lost",
			wantLine:  "tier1 runs on this machine, not the farm: the farm is gone"},
		{name: "AFinalizeRunUnderAFarmHostWhoseLeaseRanNothingNeverRunsHere", call: callPlaceRun, tier: 1,
			arrange: leasesThatRunNothing(gateslot.FinalizeGateKey), placeOn: beamsetting.GateHostFarm,
			wantHalt: true, wantRequests: [2]int32{1, 1},
			wantOut: []string{"the peer septim", "the peer osl46", "wait until `lym gate status` shows"}},
		{name: "ARunPinnedToTheFarmWhoseLeaseRanNothingIsPlacedOnTheNextPeerAndNeverHere", call: callPlaceRun, tier: 1,
			arrange: leasesThatRunNothing(""), placeOn: beamsetting.GateHostFarm,
			wantHalt: true, wantRequests: [2]int32{1, 1},
			wantOut: []string{"the peer septim", "the peer osl46", "wait until `lym gate status` shows"}},
		{name: "ACallWhoseLaterRunNoPeerTakesHaltsBeforeItsFirstRun", call: callAhead, tier: 1, placeOn: beamsetting.GateHostFarm,
			arrange:  onEnabledFarms(refused, refused),
			wantHalt: true,
			wantOut:  []string{"the peer septim: the farm on septim takes no run", "wait until `lym gate status` shows"}},
		{name: "ACallWhoseLaterGuardStepNoPeerTakesHaltsBeforeItsFirstRun", call: callAhead, tier: 1, placeOn: beamsetting.GateHostFarm,
			guardStep: true, arrange: onEnabledFarms(refused, refused),
			wantHalt: true,
			wantOut:  []string{"no linked peer can take guard tier1", "the peer septim: the farm on septim takes no run"}},
		{name: "ACallWhoseLaterRunHoldsNoTestOfItsTierNeedsNoPeer", call: callAhead, tier: 1, placeOn: beamsetting.GateHostFarm,
			testless: true, arrange: onEnabledFarms(refused, refused), wantSilent: true},
		{name: "ARefusingPeerIsNamedAsTheRunGoesToAnother", call: callPlaceTier, tier: 1,
			arrange:  acrossPeers(refused, grantingOsl46, "go"),
			wantFarm: true, wantPeer: "osl46", wantLine: "tier1 passes over the peer septim, which takes no run now: the farm on septim takes no run"},
		{name: "ALeaseADrainingListenerWithdrewIsAskedForAgainOnceTheListenerIsBack", call: callPlaceRun, tier: 1,
			arrange:  withdrawnByADrain,
			wantHalt: true, wantRequests: [2]int32{2, 0},
			wantOut: []string{"the peer septim"}, wantLine: "waits for that peer to take runs again"},
		{name: "ALeaseWithdrawnByAListenerAlreadyReplacedIsAskedForAgain", call: callPlaceRun, tier: 1,
			arrange:  backBeforeTheHandOver,
			wantHalt: true, wantRequests: [2]int32{2, 0},
			wantOut: []string{"the peer septim"}, wantLine: "waits for that peer to take runs again"},
		{name: "ARerunLeavesOutTheMachineThatFailedItsFirstAttempt", call: callPlaceTier, tier: 1, faulted: "septim",
			arrange:  acrossPeers(grantingSeptim, grantingOsl46, "go"),
			wantFarm: true, wantPeer: "osl46"},
		{name: "ARerunTakesTheMachineThatFailedItsFirstAttemptWhenNoOtherIsUp", call: callPlaceTier, tier: 1, faulted: "septim",
			arrange:  acrossPeers(grantingSeptim, refused, "go"),
			wantFarm: true, wantPeer: "septim"},
		{name: "ACallWhoseLaterRunAPeerTakesStarts", call: callAhead, tier: 1, placeOn: beamsetting.GateHostFarm,
			arrange: onEnabledFarms(refused, grantingOsl46), wantSilent: true},
		{name: "AThrottleSetDuringAFarmWaitAsksAgainUnderIt", call: callPlaceTier, serial: true, tier: 1,
			arrange:  throttleDuringAWait,
			wantFarm: true, wantRequests: [2]int32{2, 0},
			also: func(t *testing.T, _ *execution, got placement, _ string) {
				lease, underSlot := got.farm.(throttledLease)
				if !underSlot {
					t.Fatalf("placeTier() = %+v; want a lease holding this machine's slot", got)
				}
				if err := lease.Release(); err != nil {
					t.Errorf("Release() = %v", err)
				}
			}},
		{name: "ARunKeptOnThisMachineSaysWhy", call: callPlaceRun, tier: 1,
			arrange:  keptHereByTheWeighing,
			wantHeld: true,
			also: func(t *testing.T, e *execution, _ placement, stderr string) {
				if stderr != keptHereLine {
					t.Errorf("placeRun() printed %q; want %q", stderr, keptHereLine)
				}
				got := e.placement
				if got == nil || got.Cause != "" || got.Choice == nil {
					t.Fatalf("placement = %+v; want no cause and a weighing", got)
				}
				choice := got.Choice
				if choice.Machine != "local" || choice.FarmWaitSec != 600 || choice.FarmHost != "septim" ||
					choice.FarmQueue == nil || len(choice.FarmQueue.Holders) != 1 || choice.LocalSlots != 1 {
					t.Errorf("placement choice = %+v; want a local pick over a farm wait of 600 s on septim, its one holder and one local slot", choice)
				}
			}},
		{name: "AFarmFirstRunKeptHereNamesItsFinishHereAndItsWaitForASlot", call: callPlaceRun, tier: 1, placeOn: beamsetting.GateHostFarmFirst,
			arrange:  keptHereByTheWeighing,
			wantHeld: true, wantCause: "expects it to finish here in 0s, from a run of 0s after a wait of 0s, and a slot of the farm septim in 10m0s",
			wantLine: "tier1 runs on this machine, not the farm: no connected peer has free slots for it"},
		{name: "AFarmFirstRunQueuedOnAFullFarmRunsHereOnceTheFarmGoesDown", call: callPlaceRun, tier: 1, placeOn: beamsetting.GateHostFarmFirst,
			arrange:  downWhileQueued,
			wantHeld: true, wantCause: "the farm is no longer up",
			wantLine: "tier1 waits for a slot of the farm septim, expected in 0s; it would finish here in 0s"},
		{name: "AFarmFirstRunQueuedOnAHeldFarmRunsHereOnceTheHoldHasLasted", call: callPlaceRun, tier: 1, placeOn: beamsetting.GateHostFarmFirst,
			arrange:  heldWhileQueued,
			wantHeld: true, wantCause: "the farm septim holds new runs back: trim",
			wantLine: "tier1 moves its wait to this machine, since the farm septim holds new runs back: trim",
			also: func(t *testing.T, _ *execution, _ placement, stderr string) {
				const queued = "it would finish here in 0s; the farm holds new runs back: trim"
				if !strings.Contains(stderr, queued) {
					t.Errorf("placeRun() printed %q; want a line holding %q", stderr, queued)
				}
			}},
		{name: "AFinalizeRunCountsItsWaitOnAHeldFarmAgainstTheCallsBound", call: callPlaceRun, tier: 1, placeOn: beamsetting.GateHostAuto,
			arrange:  finalizeOnAHeldFarm,
			wantHeld: true, wantCause: "the farm septim holds new runs back: trim",
			wantLine: "tier1 moves its wait to this machine",
			also: func(t *testing.T, e *execution, _ placement, _ string) {
				if e.waitedForPeers < time.Minute {
					t.Errorf("waitedForPeers = %v; want the wait under the hold counted", e.waitedForPeers)
				}
			}},
		{name: "AFinalizeRunSkipsAHeldFarmOnceTheCallsEarlierRunsSpentTheWait", call: callPlaceRun, tier: 1, placeOn: beamsetting.GateHostAuto,
			arrange:   finalizeOnAHeldFarmWithItsWaitSpent,
			wantCause: "after a wait of 2m0s for a peer: the farm septim holds new runs back: trim",
			wantLine:  "tier1 runs on this machine, not the farm"},
		{name: "ATierKeptOffTheFarmUnderAFarmHostSaysWhy", call: callPlaceRun,
			arrange: barredFromTheFarm(false, beamsetting.GateHostFarm, ""), tier: 6, keptOffFarm: true,
			wantCause: "gate.tiers.tier6.farm is false", wantLine: "runs on this machine, not the farm: gate.tiers.tier6.farm is false"},
		{name: "AHostFarmCallWithTheFarmDisabledSaysWhy", call: callPlaceRun,
			arrange: barredFromTheFarm(true, "", beamsetting.GateHostFarm), tier: 6,
			wantCause: "gate.farm.enabled is false", wantLine: "runs on this machine, not the farm: gate.farm.enabled is false",
			also: endsStayingHere("gate.farm.enabled is false")},
		{name: "ATierKeptOffTheFarmUnderAnAutoHostStaysSilent", call: callPlaceRun,
			arrange: barredFromTheFarm(false, beamsetting.GateHostAuto, ""), tier: 6, keptOffFarm: true,
			wantCause: "gate.tiers.tier6.farm is false", wantSilent: true, also: endsStayingHere("")},
		{name: "AWeighingThatPickedThisMachineWithTheFarmUpHasNoCause", call: callPlaced, picked: "local", farmUp: true},
		{name: "AWeighingThatPickedTheFarmGivesTheFarmGoingDownAsTheCause", call: callPlaced, picked: "farm", farmUp: true,
			wantCause: "the farm is no longer up"},
		{name: "AWeighingThatPickedThisMachineWithTheFarmDownGivesTheFarmGoingDownAsTheCause", call: callPlaced, picked: "local",
			wantCause: "the farm is no longer up"},
		{name: "AFarmFirstWeighingThatPickedThisMachineNamesTheFiguresAsItsCause", call: callPlaced, picked: "local", farmUp: true,
			placeOn: beamsetting.GateHostFarmFirst,
			wantCause: "no connected peer has free slots for it, and the machine choice expects it to finish here in 0s and on the farm septim in 0s, " +
				"from a run of 0s after a wait of 0s here and a run of 0s after a wait of 0s there"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.serial {
				t.Parallel()
			}
			// A missed event ends a wait at this bound, so the row fails instead of hanging.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var out, stderr strings.Builder
			// A farm run reads the hub's fabric config, and a hub without one sends no run.
			hub := t.TempDir()
			filekit.Write(t, configengine.ConfigFile(fabriclayout.BoltDir(hub), "fabric"), fabricengine.ConfigTemplate())
			e := &execution{
				ctx:          ctx,
				out:          &out,
				cfg:          gateslot.Config{Scoper: "go", Languages: langtable.Shipped()},
				location:     &lymcwd.Location{HubPath: hub},
				request:      testRequest{root: t.TempDir(), stderr: &stderr},
				pool:         &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil }},
				placeOn:      tt.placeOn,
				runLogDir:    t.TempDir(),
				choicePeriod: time.Millisecond,
				reportLag:    time.Millisecond,
				// A draining row would otherwise start a real listener.
				startListener:  func(*lymcwd.Location) error { return nil },
				faultedMachine: tt.faulted,
			}
			var requests [2]atomic.Int32
			if tt.arrange != nil {
				tt.arrange(t, e, &requests)
			}
			run := tierRun{number: tt.tier, tier: gateslot.Tier{Slots: 1, NoFarm: tt.keptOffFarm, Scoper: tt.scoper}}

			var got placement
			switch tt.call {
			case callPlaceTier:
				got = e.placeTier(run, map[string]string{}, new(time.Duration))
				if got.local != nil {
					releaseSlot(got.local, "")
					t.Fatalf("placeTier() = %+v; want no slots on this machine", got)
				}
				if (got.farm != nil) != tt.wantFarm || (got.code != 0) != tt.wantHalt || (!tt.wantHalt && got.cause != tt.wantCause) {
					t.Errorf("placeTier() = %+v; want a farm lease %v, halted %v and the cause %q", got, tt.wantFarm, tt.wantHalt, tt.wantCause)
				}
				if tt.wantPeer != "" && (got.choice == nil || got.choice.Peer != tt.wantPeer || got.choice.FarmFirst != tt.wantFarmFirst) {
					t.Errorf("placeTier() choice = %+v; want the peer %s, placed by free slots %v", got.choice, tt.wantPeer, tt.wantFarmFirst)
				}
				if tt.wantFarmPeer != "" && got.farmPeer != tt.wantFarmPeer {
					t.Errorf("placeTier() farm peer = %q; want %q", got.farmPeer, tt.wantFarmPeer)
				}
			case callPlaceRun:
				end, done, held := e.placeRun(run)
				if held != nil {
					t.Cleanup(func() { releaseSlot(held.lease, "") })
				}
				if done != tt.wantHalt || (held != nil) != tt.wantHeld || (tt.wantHalt && (!end.halt || end.code == 0)) {
					t.Errorf("placeRun() = %+v, done %v, held %v; want halted %v and slots held here %v", end, done, held != nil, tt.wantHalt, tt.wantHeld)
				}
				if record := e.placement; !tt.wantHalt && (record == nil || record.Machine != "local" || !strings.Contains(record.Cause, tt.wantCause)) {
					t.Errorf("placement = %+v; want machine local and a cause holding %q", record, tt.wantCause)
				}
			case callAhead:
				run.invocations = []invocation{{dir: "."}}
				if tt.guardStep {
					run.guardStep = true
					e.cfg.Tiers = map[string]gateslot.Tier{"tier1": {Slots: 1, Command: "go test {targets} {args}"}}
					e.guards = map[int]map[string][]string{1: {".": {"TestGuard"}}}
				}
				if tt.testless {
					if err := os.Mkdir(filepath.Join(e.request.root, "a"), 0o755); err != nil {
						t.Fatal(err)
					}
					run.tier.Command = "go test {test_targets} {args}"
					run.invocations = []invocation{{dir: ".", targets: []string{"./a"}}}
				}
				named, end, halted := e.awaitPeersAhead([]tierRun{{number: 0}, run})
				_, faulted := end.unjudgedBy(gateslot.CauseFarmFault)
				if halted != tt.wantHalt || (tt.wantHalt && (named.number != tt.tier || !end.halt || !faulted || end.code == 0)) {
					t.Errorf("awaitPeersAhead() = tier%d, %+v, halted %v; want tier%d halted %v as a farm fault", named.number, end, halted, tt.tier, tt.wantHalt)
				}
			case callPlaced:
				choice := &gateslot.ChoiceRecord{Machine: tt.picked, FarmHost: "septim"}
				got = e.placed(machineGrant{local: &gateslot.Lease{}}, peerFarm{}, choice, tt.farmUp, farmHold{}, 0)
				if got.local == nil || got.cause != tt.wantCause || got.choice != choice {
					t.Errorf("placed() = %+v; want the local lease, cause %q and the weighing kept", got, tt.wantCause)
				}
			}

			if made := [2]int32{requests[0].Load(), requests[1].Load()}; made != tt.wantRequests {
				t.Errorf("requests made = %v; want %v", made, tt.wantRequests)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Errorf("%s() printed %q; want it to hold %q", tt.call, out.String(), want)
				}
			}
			if printed := stderr.String(); !strings.Contains(printed, tt.wantLine) || tt.wantSilent && printed != "" {
				t.Errorf("%s() printed %q to standard error; want a line holding %q, silent %v", tt.call, printed, tt.wantLine, tt.wantSilent)
			}
			if tt.also != nil {
				tt.also(t, e, got, stderr.String())
			}
		})
	}
}

func TestFarmDependencies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// The wheel of this lock fits every CPython and architecture.
	uvLock := `version = 1

[[package]]
name = "app"
version = "0.1.0"
source = { virtual = "." }
dependencies = [{ name = "idna" }]

[[package]]
name = "idna"
version = "3.10"
source = { registry = "https://pypi.example/simple" }
wheels = [{ url = "https://files.example/idna-3.10-py3-none-any.whl", hash = "sha256:` + strings.Repeat("a", 64) + `" }]
`
	pythonTier := map[string]gateslot.Tier{"tier1": {Scoper: "python"}}
	pythonFolders := map[string]gateslot.Tier{"tier1": {Scoper: "python", Dir: "work/api"}, "tier2": {Scoper: "python", Dir: "work/web"}}
	folderLocks := map[string]string{"work/api/uv.lock": uvLock, "work/web/uv.lock": strings.ReplaceAll(uvLock, "idna", "attrs")}
	tests := []struct {
		name   string
		scoper string
		// dir is the directory the run's command runs in, relative to the worktree's root.
		dir string
		// tierScoper is the language row the run's tier names, empty for the hub's own, and tiers are the hub's.
		tierScoper string
		tiers      map[string]gateslot.Tier
		// moduleLines is the number of go.sum lines the worktree holds; zero writes no go.sum.
		moduleLines int
		// lockName names the lock file of another language the worktree holds, with the content lock; empty writes none.
		lockName, lock string
		// files are further files of the worktree, and command is the command of the run's tier.
		files   map[string]string
		command string
		// wantOwn counts the dependencies of the run's own language, and wantOthers those that name another.
		wantOwn, wantOthers int
		// wantCause is what the cause holds; empty means the run may go to the farm.
		wantCause string
		// wantBar is what the cause that keeps the run off every farm holds; empty means none.
		wantBar string
	}{
		{name: "AGoSumThatFitsOneFrameIsSent", scoper: "go", moduleLines: 3, wantOwn: 3},
		{name: "AGoSumPastTheFrameCapKeepsTheRunLocal", scoper: "go", moduleLines: 4000,
			wantCause: "over the farm's cap of " + strconv.Itoa(farmwire.MaxFrameBytes) + " bytes"},
		{name: "ADotnetHubSendsTheNuGetPackagesOfItsLockFile", scoper: "dotnet", lockName: "packages.lock.json",
			lock: `{"version":1,"dependencies":{"net8.0":{"Serilog":{"type":"Direct","resolved":"2.0.0"}}}}`, wantOwn: 1},
		{name: "AnUnrestoredProjectOutsideTheSolutionOfTheCommandIsLeftOut", scoper: "dotnet", command: "dotnet test src/Tests.sln {args}", files: map[string]string{
			"src/Tests.sln":                `Project("{FAE04EC0}") = "Tests", "Tests\Tests.csproj", "{11111111}"` + "\nEndProject\n",
			"src/Tests/Tests.csproj":       `<Project><ItemGroup><PackageReference Include="Serilog" Version="2.0.0" /></ItemGroup></Project>`,
			"src/Tests/packages.lock.json": `{"version":1,"dependencies":{"net8.0":{"Serilog":{"type":"Direct","requested":"[2.0.0, )","resolved":"2.0.0"}}}}`,
			"Outside/Outside.csproj":       "<Project />",
		}, wantOwn: 1},
		{name: "APythonTierOfAGoHubSendsItsWheelsAsItsOwn", scoper: "go", tierScoper: "python", tiers: pythonTier, moduleLines: 3,
			lockName: "uv.lock", lock: uvLock, wantOwn: 1, wantOthers: 3},
		{name: "AGoTierBesideAPythonOneSendsTheWheelsToo", scoper: "go", tiers: pythonTier, moduleLines: 3,
			lockName: "uv.lock", lock: uvLock, wantOwn: 3, wantOthers: 1},
		{name: "AnotherTiersLanguagePastTheFrameCapIsLeftOut", scoper: "go", tierScoper: "python", tiers: pythonTier, moduleLines: 4000,
			lockName: "uv.lock", lock: uvLock, wantOwn: 1},
		{name: "APythonTierInAFolderSendsTheWheelsOfItsOwnLockAlone", scoper: "go", tierScoper: "python", tiers: pythonFolders, dir: "work/api",
			files: folderLocks, wantOwn: 1},
		{name: "AGoTierBesidePythonOnesInFoldersSendsTheWheelsOfEachLock", scoper: "go", tiers: pythonFolders, moduleLines: 3,
			files: folderLocks, wantOwn: 3, wantOthers: 2},
		{name: "AUVRunThatSyncsFromTheLocksAddressesStaysLocal", scoper: "python", lockName: "uv.lock", lock: uvLock, wantOwn: 1,
			command: "uv run --locked pytest {targets} {args}", wantBar: "its `uv run` installs packages from the addresses uv.lock names"},
		{name: "AUVSyncBeforeTheTestsStaysLocal", scoper: "python", lockName: "uv.lock", lock: uvLock, wantOwn: 1,
			command: "uv --color never sync --frozen && .venv/bin/python -m pytest {args}", wantBar: "its `uv sync` installs packages"},
		{name: "AUVRunThatSyncsNothingMayGoToTheFarm", scoper: "python", lockName: "uv.lock", lock: uvLock, wantOwn: 1,
			command: "uv run --no-sync pytest {targets} {args}"},
		{name: "AUVRunThatSyncsAfterAnInstallStaysLocal", scoper: "python", lockName: "uv.lock", lock: uvLock, wantOwn: 1,
			command: "uv export --frozen -o .venv/r.txt && uv pip install -r .venv/r.txt && uv run --locked pytest {args}", wantBar: "its `uv run` installs packages"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			if tt.moduleLines > 0 {
				var goSum strings.Builder
				for i := range tt.moduleLines {
					fmt.Fprintf(&goSum, "example.com/module%d v1.0.0 h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n", i)
				}
				if err := os.WriteFile(filepath.Join(root, "go.sum"), []byte(goSum.String()), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tt.lockName != "" {
				if err := os.WriteFile(filepath.Join(root, tt.lockName), []byte(tt.lock), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for name, content := range tt.files {
				filekit.WriteIn(t, root, name, content)
			}
			e := &execution{ctx: t.Context(), request: testRequest{root: root}, cfg: gateslot.Config{Scoper: tt.scoper, Languages: langtable.Shipped(), Tiers: tt.tiers}}
			// The call's reads of each toolchain are settled here, so no row starts a toolchain program.
			for language, version := range map[farmwire.Language]string{"python": "3.12.7+uv0.13.9", "dotnet": "8.0.420"} {
				e.farmReads.of(language).readToolchain = func(string) (farmwire.Toolchain, error) {
					return farmwire.Toolchain{Language: language, Version: version}, nil
				}
			}

			run := tierRun{number: 1, tier: gateslot.Tier{Scoper: tt.tierScoper, Command: tt.command}, invocations: []invocation{{dir: tt.dir}}}
			dependencies, err := e.farmDependencies(run)

			// An earlier run of the call with another command in the same directory decides nothing for this one.
			earlier := run
			earlier.tier.Command = "true"
			if bar := e.dependencyCause(earlier); bar != "" {
				t.Errorf("dependencyCause() of an earlier run = %q; want none", bar)
			}
			if bar := e.dependencyCause(run); (bar == "") != (tt.wantBar == "") || !strings.Contains(bar, tt.wantBar) {
				t.Errorf("dependencyCause() = %q; want a cause holding %q", bar, tt.wantBar)
			}
			cause := ""
			if err != nil {
				cause = err.Error()
			}
			own := 0
			for _, dep := range dependencies {
				if dep.Language == "" {
					own++
				}
			}
			if own != tt.wantOwn || len(dependencies)-own != tt.wantOthers || (tt.wantCause == "") != (cause == "") || !strings.Contains(cause, tt.wantCause) {
				t.Errorf("farmDependencies() = %d dependencies of the run's language and %d of others, cause %q; want %d, %d and a cause holding %q",
					own, len(dependencies)-own, cause, tt.wantOwn, tt.wantOthers, tt.wantCause)
			}
		})
	}
}
