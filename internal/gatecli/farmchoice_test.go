// farmchoice_test.go covers the modules a farm request carries and the wait for a farm expected to dial.
// It also covers the second request of a tier run whose farm was lost while its request waited.
// It covers what a run kept on this machine prints and records.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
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
		// redialing says the farm is expected to dial again until the run has said that it waits.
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
				startListener: func(*lymcwd.Location) error { restarted.Store(true); return nil },
			}
			farms := []peerFarm{{leaser: leaser}}

			spent := tt.spentBefore

			decision, waited := e.awaitPeers(tierRun{number: 1}, farms, map[string]string{}, &spent)

			if (spent > tt.spentBefore) != tt.wantWaited {
				t.Errorf("awaitPeers() left %v spent of %v before; want it to grow: %v", spent, tt.spentBefore, tt.wantWaited)
			}
			err := farms[0].err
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
		startListener: func(*lymcwd.Location) error { return errors.New("the bind failed; way forward: free the port") },
	}
	farms := []peerFarm{{peer: "septim", leaser: leaser}}

	decision, _ := e.awaitPeers(tierRun{number: 1}, farms, map[string]string{}, new(time.Duration))

	if decision.Route != farmcore.RouteFail || farms[0].err == nil || !strings.Contains(farms[0].err.Error(), "free the port") {
		t.Errorf("awaitPeers() = route %d, farm error %v; want the run failed with the start's cause", decision.Route, farms[0].err)
	}
}

func TestPlaceTier_FarmRequestLostWithTheFarm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		redialing = "redialing"
		newer     = "newer"
		unchanged = "unchanged"
		refusing  = "refusing"
	)
	tests := []struct {
		name string
		// keptOff keeps the run off this machine, so a farm that is down is waited for and a refusal is read again.
		keptOff []string
		// farmAfter is the farm once the first request failed.
		// It is redialing until the run says that it waits.
		// It is back on a newer connection, or on the connection the request was made on.
		// It is refusing when its queue report shows a refusal later than its lease answer:
		// up on its first reading, refusing on its second, and up on the connection the request was made on from its third on.
		farmAfter string
		// failure is the error the first request fails with.
		failure      string
		wantRequests int32
		// wantFarm says the run ends holding a farm lease; otherwise its cause is the failure.
		wantFarm bool
	}{
		{"AKeptOffRunWaitsForAFarmRedialingAndAsksAgain", []string{"go"}, redialing, "the connection to the farm on septim was lost", 2, true},
		{"AFarmAlreadyBackOnANewerConnectionIsAskedAgain", nil, newer, "the connection to the farm on septim was lost", 2, true},
		{"AFarmOnTheSameConnectionKeepsTheFailureAsTheCause", nil, unchanged, "the farm is busy", 1, false},
		{"AKeptOffRunKeepsAPeerWhoseRefusalReachesTheReportLate", []string{"go"}, refusing, "septim takes no new lease from any peer", 2, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines, back := redialSignal(t)
			var requests, readsAfterFailure atomic.Int32
			var failed atomic.Bool
			var askedAt time.Time
			leaser := scriptedLeaser{
				farm: func() (farmView, error) {
					up := farmView{machine: "septim"}
					if !failed.Load() {
						return up, nil
					}
					switch tt.farmAfter {
					case redialing:
						select {
						case <-back:
						default:
							return farmView{}, fmt.Errorf("the connection to the farm on septim was lost: %w", errFarmExpected)
						}
					case newer:
						up.since = askedAt.Add(time.Millisecond)
					case refusing:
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
					if requests.Add(1) == 1 {
						askedAt = time.Now()
						failed.Store(true)
						return nil, errors.New(tt.failure)
					}
					return heldLease{}, nil
				},
			}
			// A missed event ends the wait at this bound, so the test fails instead of hanging.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			e := &execution{
				ctx:      ctx,
				cfg:      gateslot.Config{Scoper: "go", Languages: langtable.Shipped()},
				location: &lymcwd.Location{HubPath: t.TempDir()},
				request:  testRequest{root: t.TempDir(), stderr: lines},
				// An unreadable pool sends a run that waits nowhere yet to the farm.
				pool:      &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) { return gateslot.Limits{}, errors.New("unreadable pool") }},
				runLogDir: t.TempDir(),
				// The first request fails at once, so a long period mostly keeps a periodic read from coming before the failure's.
				// The refusing farm's late refusal then reaches the run's reread of the farms after the failure.
				choicePeriod: 200 * time.Millisecond,
				reportLag:    time.Millisecond,
				keptOff:      tt.keptOff,
				farmLeaser:   leaser,
			}

			placed := e.placeTier(tierRun{number: 1, tier: gateslot.Tier{Slots: 1}}, map[string]string{}, new(time.Duration))

			if got := requests.Load(); got != tt.wantRequests {
				t.Errorf("requests made = %d; want %d", got, tt.wantRequests)
			}
			if tt.wantFarm && (placed.farm == nil || placed.cause != "" || placed.code != 0) {
				t.Errorf("placeTier() = %+v; want a farm lease and no cause", placed)
			}
			if !tt.wantFarm && (placed.farm != nil || placed.cause != tt.failure) {
				t.Errorf("placeTier() = %+v; want no lease and the cause %q", placed, tt.failure)
			}
		})
	}
}

func TestPlaceTier_AcrossPeers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	up := func(machine string) func() (farmView, error) {
		return func() (farmView, error) {
			return farmView{machine: machine, queue: farmwire.QueueReport{Slots: 1}}, nil
		}
	}
	refusing := func() (farmView, error) {
		return farmView{}, &farmRefusal{since: time.Now().Add(-time.Hour), cause: "the farm on septim takes no run: its serving is off"}
	}
	granted := func() (farmLease, error) { return heldLease{}, nil }
	busy := func() (farmLease, error) { return nil, errors.New("the farm is busy") }
	tests := []struct {
		name    string
		keptOff []string
		// septim and osl46 are the two live peers, septim listed first.
		septim, osl46 farmLeaser
		// wantPeer is the peer whose lease the run ends holding, empty for a run that halts.
		wantPeer string
		// wantOut is what the halting run's error holds.
		wantOut []string
		// placeOn is where the call's beam.gate_host places its tier runs, and tier the run's tier number.
		placeOn string
		tier    int
		// wantFarmFirst says the peer's free slots placed the run, not the finishes.
		wantFarmFirst bool
	}{
		{"AFailedRequestTriesTheNextConnectedPeerBeforeThisMachine", nil,
			scriptedLeaser{farm: up("septim"), request: busy}, scriptedLeaser{farm: up("osl46"), request: granted}, "osl46", nil, "", 1, false},
		{"AKeptOffRowRunsOnAPeerThoughThisMachineIsFree", []string{"go"},
			scriptedLeaser{farm: up("septim"), request: granted}, scriptedLeaser{farm: up("osl46"), request: granted}, "septim", nil, "", 1, false},
		{"AKeptOffRowFailsWithItsWayForwardWhenEveryPeerRefusedPastTheRedialGrace", []string{"go"},
			scriptedLeaser{farm: refusing}, scriptedLeaser{farm: refusing}, "",
			[]string{"keeps the go language row off itself", "the peer septim: the farm on septim takes no run", "the peer osl46", "`lym peer keep-off --remove go`"},
			"", 1, false},
		{"ARowAndEveryRowKeptOffNameBothRemovalsInTheWayForward", []string{"go", farmcore.KeepOffAll},
			scriptedLeaser{farm: refusing}, scriptedLeaser{farm: refusing}, "",
			[]string{"`lym peer keep-off --remove go`", "`lym peer keep-off --remove all`"}, "", 1, false},
		{"AFarmFirstTier0RunTakesAPeersFreeSlotWithNoWeighing", nil,
			scriptedLeaser{farm: up("septim"), request: granted}, scriptedLeaser{farm: up("osl46"), request: granted}, "septim", nil,
			beamsetting.GateHostFarmFirst, 0, true},
		{"AFarmFirstWaitOnAPeerWhoseListenerDrainsIsKept", nil,
			&drainingLeaser{granted: make(chan struct{})},
			scriptedLeaser{farm: func() (farmView, error) { return farmView{}, errors.New("no farm is connected") }}, "septim", nil,
			beamsetting.GateHostFarmFirst, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			e := &execution{
				ctx:      context.Background(),
				out:      &out,
				cfg:      gateslot.Config{Scoper: "go", Languages: langtable.Shipped()},
				location: &lymcwd.Location{HubPath: t.TempDir()},
				request:  testRequest{root: t.TempDir(), stderr: &strings.Builder{}},
				pool:     &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil }},
				peer: farmcore.PeerChoice{Name: "septim", OwnUser: true,
					Live: []farmcore.PeerEntry{{Name: "septim", OwnUser: true}, {Name: "osl46", OwnUser: true}}},
				peerLeasers:  map[string]farmLeaser{"septim": tt.septim, "osl46": tt.osl46},
				keptOff:      tt.keptOff,
				placeOn:      tt.placeOn,
				runLogDir:    t.TempDir(),
				choicePeriod: time.Millisecond,
				reportLag:    time.Millisecond,
				// A draining row would otherwise start a real listener.
				startListener: func(*lymcwd.Location) error { return nil },
			}

			placed := e.placeTier(tierRun{number: tt.tier, tier: gateslot.Tier{Slots: 1}}, map[string]string{}, new(time.Duration))

			if placed.local != nil {
				releaseSlot(placed.local, "")
				t.Fatalf("placeTier() = %+v; want no slots on this machine", placed)
			}
			if tt.wantPeer != "" && (placed.farm == nil || placed.choice == nil || placed.choice.Peer != tt.wantPeer || placed.choice.FarmFirst != tt.wantFarmFirst) {
				t.Errorf("placeTier() = %+v, choice %+v; want a farm lease on %s, placed by free slots %v", placed, placed.choice, tt.wantPeer, tt.wantFarmFirst)
			}
			if tt.wantPeer == "" && placed.code == 0 {
				t.Errorf("placeTier() = %+v; want the run halted", placed)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Errorf("placeTier() printed %q; want it to hold %q", out.String(), want)
				}
			}
		})
	}
}

func TestPlaceTier_AKeptOffRunTriesAPeerBackFromARedialAgain(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	lines, back := redialSignal(t)
	var septimRequests, osl46Requests atomic.Int32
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
			return farmView{machine: "septim", queue: farmwire.QueueReport{Slots: 1}}, nil
		},
		request: func() (farmLease, error) {
			if septimRequests.Add(1) == 1 {
				septimLost.Store(true)
				return nil, errors.New("the connection to the farm on septim was lost")
			}
			return heldLease{}, nil
		},
	}
	osl46 := scriptedLeaser{
		farm: func() (farmView, error) {
			return farmView{machine: "osl46", queue: farmwire.QueueReport{Slots: 1}}, nil
		},
		request: func() (farmLease, error) { osl46Requests.Add(1); return nil, errors.New("the farm is busy") },
	}
	e := &execution{
		ctx:      context.Background(),
		out:      &strings.Builder{},
		cfg:      gateslot.Config{Scoper: "go", Languages: langtable.Shipped()},
		location: &lymcwd.Location{HubPath: t.TempDir()},
		request:  testRequest{root: t.TempDir(), stderr: lines},
		pool:     &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil }},
		peer: farmcore.PeerChoice{Name: "septim", OwnUser: true,
			Live: []farmcore.PeerEntry{{Name: "septim", OwnUser: true}, {Name: "osl46", OwnUser: true}}},
		peerLeasers:  map[string]farmLeaser{"septim": septim, "osl46": osl46},
		keptOff:      []string{"go"},
		runLogDir:    t.TempDir(),
		choicePeriod: time.Millisecond,
		reportLag:    time.Millisecond,
	}

	placed := e.placeTier(tierRun{number: 1, tier: gateslot.Tier{Slots: 1}}, map[string]string{}, new(time.Duration))

	if placed.farm == nil || placed.farmPeer != "septim" || septimRequests.Load() != 2 || osl46Requests.Load() != 1 {
		t.Errorf("placeTier() = %+v after %d requests to septim and %d to osl46; want septim's lease on its second request, after one to osl46",
			placed, septimRequests.Load(), osl46Requests.Load())
	}
}

// droppedLease is a farm lease whose farm withdrew it before a run could start: it answers a grant and runs nothing.
type droppedLease struct{ heldLease }

// Answer implements farmLease.
func (droppedLease) Answer() farmwire.LeaseAnswer { return farmwire.LeaseAnswer{} }

func TestPlaceRun_AKeptOffRunWhoseLeaseRanNothingIsPlacedOnTheNextPeerAndNeverHere(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var septimRequests, osl46Requests atomic.Int32
	granted := func(requests *atomic.Int32) func() (farmLease, error) {
		return func() (farmLease, error) {
			requests.Add(1)
			return droppedLease{}, nil
		}
	}
	up := func(machine string) func() (farmView, error) {
		return func() (farmView, error) {
			return farmView{machine: machine, queue: farmwire.QueueReport{Slots: 1}}, nil
		}
	}
	var out strings.Builder
	e := &execution{
		ctx:      context.Background(),
		out:      &out,
		cfg:      gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Enabled: true, Listen: "127.0.0.1:1"}},
		location: &lymcwd.Location{HubPath: t.TempDir()},
		// A directory outside any repository gives a lease that ran nothing: its commit cannot be read.
		request: testRequest{root: t.TempDir(), stderr: &strings.Builder{}},
		pool:    &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil }},
		peer: farmcore.PeerChoice{Name: "septim", OwnUser: true,
			Live: []farmcore.PeerEntry{{Name: "septim", OwnUser: true}, {Name: "osl46", OwnUser: true}}},
		peerLeasers: map[string]farmLeaser{
			"septim": scriptedLeaser{farm: up("septim"), request: granted(&septimRequests)},
			"osl46":  scriptedLeaser{farm: up("osl46"), request: granted(&osl46Requests)},
		},
		keptOff:      []string{"go"},
		runLogDir:    t.TempDir(),
		choicePeriod: time.Millisecond,
		reportLag:    time.Millisecond,
	}

	end, done, held := e.placeRun(tierRun{number: 1, tier: gateslot.Tier{Slots: 1}})

	if held != nil {
		releaseSlot(held.lease, "")
		t.Fatalf("placeRun() held slots on this machine; want none")
	}
	if !done || !end.halt || end.code == 0 || septimRequests.Load() != 1 || osl46Requests.Load() != 1 {
		t.Errorf("placeRun() = %+v, done %v after %d requests to septim and %d to osl46; want the run halted after one request to each peer",
			end, done, septimRequests.Load(), osl46Requests.Load())
	}
	for _, want := range []string{"the peer septim", "the peer osl46", "`lym peer keep-off --remove go`"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("placeRun() printed %q; want it to hold %q", out.String(), want)
		}
	}
}

// The state directory comes from the environment, so this test does not run in parallel.
func TestPlaceTier_AThrottleSetDuringAFarmWaitAsksAgainUnderIt(t *testing.T) {
	tiergate.Require(t, 0)
	home := t.TempDir()
	t.Setenv(standalonestate.StateHomeEnv, home)
	t.Setenv("LOCALAPPDATA", home)
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatal(err)
	}
	hub := t.TempDir()
	writeFarmMachineRecord(t, stateDir, "septim-2222", hub)
	var requests atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e := &execution{
		ctx:          ctx,
		cfg:          gateslot.Config{Scoper: "go", Languages: langtable.Shipped()},
		location:     &lymcwd.Location{HubPath: hub},
		request:      testRequest{root: t.TempDir(), stderr: &strings.Builder{}},
		pool:         &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil }},
		runLogDir:    t.TempDir(),
		choicePeriod: time.Millisecond,
		placeOn:      beamsetting.GateHostFarm,
		peer: farmcore.PeerChoice{Name: "septim", Live: []farmcore.PeerEntry{
			{Name: "septim", Destination: "ssh://" + lymdirs.FarmUserName + "@septim:2222"},
		}},
		// The first request sets a throttle and is granted nothing, so only a second request ends the wait.
		farmLeaser: waitingLeaser(func(waiting context.Context) (farmLease, error) {
			if requests.Add(1) > 1 {
				return heldLease{}, nil
			}
			if _, err := setFarmThrottle(stateDir, hub, "", time.Now().Add(time.Hour)); err != nil {
				return nil, err
			}
			<-waiting.Done()
			return nil, waiting.Err()
		}),
	}

	placed := e.placeTier(tierRun{number: 1, tier: gateslot.Tier{Slots: 1}}, map[string]string{}, new(time.Duration))

	lease, underSlot := placed.farm.(throttledLease)
	if !underSlot || requests.Load() != 2 {
		t.Fatalf("placeTier() = %+v after %d requests; want a lease holding this machine's slot after 2", placed, requests.Load())
	}
	if err := lease.Release(); err != nil {
		t.Errorf("Release() = %v", err)
	}
}

func TestPlaceRun_ARunKeptOnThisMachineSaysWhy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const wantLine = "gate test: tier1 runs on this machine, not the farm: the machine choice expects it to finish here in 0s and on the farm septim in 10m0s, " +
		"from a run of 0s after a wait of 0s here and a run of 0s after a wait of 10m0s there\n"
	weighedAt := time.Unix(1_700_000_000, 0)
	var stderr strings.Builder
	// The farm's one slot is held for ten more minutes, and this machine's slot is free.
	busy := farmwire.QueueReport{Slots: 1, Holders: []farmwire.QueueHolder{{Tier: "tier2", Slots: 1, Since: weighedAt, ExpectedSeconds: 600}}}
	e := &execution{
		ctx:         context.Background(),
		cfg:         gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Enabled: true, Listen: "127.0.0.1:1"}},
		location:    &lymcwd.Location{HubPath: t.TempDir()},
		request:     testRequest{root: t.TempDir(), stderr: &stderr},
		pool:        &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil }},
		runLogDir:   t.TempDir(),
		choiceClock: func() time.Time { return weighedAt },
		farmLeaser: scriptedLeaser{
			farm:    func() (farmView, error) { return farmView{machine: "septim", queue: busy}, nil },
			request: func() (farmLease, error) { return nil, errors.New("the run never asks the farm") },
		},
	}

	_, done, held := e.placeRun(tierRun{number: 1, tier: gateslot.Tier{Slots: 1}})
	if held != nil {
		t.Cleanup(func() { releaseSlot(held.lease, "") })
	}

	if got := stderr.String(); got != wantLine {
		t.Errorf("placeRun() printed %q; want %q", got, wantLine)
	}
	if done || held == nil {
		t.Errorf("placeRun() = done %v, held %v; want the run left to this machine, holding slots", done, held != nil)
	}
	got := e.placement
	if got == nil || got.Machine != "local" || got.Cause != "" || got.Choice == nil {
		t.Fatalf("placement = %+v; want machine local, no cause and a weighing", got)
	}
	choice := got.Choice
	if choice.Machine != "local" || choice.FarmWaitSec != 600 || choice.FarmHost != "septim" ||
		choice.FarmQueue == nil || len(choice.FarmQueue.Holders) != 1 || choice.LocalSlots != 1 {
		t.Errorf("placement choice = %+v; want a local pick over a farm wait of 600 s on septim, its one holder and one local slot", choice)
	}
}

func TestPlaceRun_ABarredRunSaysWhyOnlyWhenTheCallAsksForTheFarm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		farmDisabled bool
		keptOffFarm  bool
		// placeOn is where the call's beam.gate_host places its tier runs, and hostFlag its --host value.
		placeOn, hostFlag string
		wantCause         string
		wantPrinted       bool
	}{
		{"ATierKeptOffTheFarmUnderAFarmHostSaysWhy", false, true, beamsetting.GateHostFarm, "", "gate.tiers.tier6.farm is false", true},
		{"AHostFarmCallWithTheFarmDisabledSaysWhy", true, false, "", beamsetting.GateHostFarm, "gate.farm.enabled is false", true},
		{"ATierKeptOffTheFarmUnderAnAutoHostStaysSilent", false, true, beamsetting.GateHostAuto, "", "gate.tiers.tier6.farm is false", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stderr strings.Builder
			e := &execution{
				ctx:     context.Background(),
				cfg:     gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Enabled: !tt.farmDisabled, Listen: "127.0.0.1:1"}},
				request: testRequest{root: t.TempDir(), stderr: &stderr, host: tt.hostFlag},
				pool:    &gateslot.Pool{},
				placeOn: tt.placeOn,
			}

			_, done, held := e.placeRun(tierRun{number: 6, tier: gateslot.Tier{Slots: 1, NoFarm: tt.keptOffFarm}})

			if done || held != nil {
				t.Errorf("placeRun() = done %v, held %v; want the run left to this machine, holding no slots", done, held != nil)
			}
			if got := e.placement; got == nil || got.Machine != "local" || !strings.Contains(got.Cause, tt.wantCause) {
				t.Errorf("placement = %+v; want machine local and a cause holding %q", got, tt.wantCause)
			}
			want := "runs on this machine, not the farm: " + tt.wantCause
			if got := stderr.String(); tt.wantPrinted != strings.Contains(got, want) || !tt.wantPrinted && got != "" {
				t.Errorf("placeRun() printed %q; want a line holding %q: %v", got, want, tt.wantPrinted)
			}
		})
	}
}

func TestPlaced_ALocalGrantWithTheFarmGoneSaysTheFarmWentDown(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// picked is the machine the kept weighing picked, and farmUp says the farm was up when the grant arrived.
		picked    string
		farmUp    bool
		wantCause string
		// placeOn is where the call's beam.gate_host places its tier runs.
		placeOn string
	}{
		{"AWeighingThatPickedThisMachineWithTheFarmUpHasNoCause", "local", true, "", ""},
		{"AWeighingThatPickedTheFarmGivesTheFarmGoingDownAsTheCause", "farm", true, "the farm is no longer up", ""},
		{"AWeighingThatPickedThisMachineWithTheFarmDownGivesTheFarmGoingDownAsTheCause", "local", false, "the farm is no longer up", ""},
		{"AFarmFirstWeighingThatPickedThisMachineNamesTheFiguresAsItsCause", "local", true,
			"no connected peer has free slots for it, and the machine choice expects it to finish here in 0s and on the farm septim in 0s, " +
				"from a run of 0s after a wait of 0s here and a run of 0s after a wait of 0s there",
			beamsetting.GateHostFarmFirst},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := &execution{ctx: context.Background(), placeOn: tt.placeOn}
			choice := &gateslot.ChoiceRecord{Machine: tt.picked, FarmHost: "septim"}

			got := e.placed(machineGrant{local: &gateslot.Lease{}}, peerFarm{}, choice, tt.farmUp)

			if got.local == nil || got.cause != tt.wantCause || got.choice != choice {
				t.Errorf("placed() = %+v; want the local lease, cause %q and the weighing kept", got, tt.wantCause)
			}
		})
	}
}

// The logger's output and verbosity are process-global, so this test does not run in parallel.
func TestNotePlacement_LogsTheMachineAndCause(t *testing.T) {
	tiergate.Require(t, 0)
	var captured bytes.Buffer
	logger.SetOutput(&captured)
	logger.SetVerbosity(1)
	t.Cleanup(func() {
		logger.SetOutput(logger.DefaultOutput())
		logger.SetVerbosity(0)
	})
	e := &execution{}

	e.notePlacement(tierRun{number: 1}, gateslot.PlacementRecord{Machine: "local", Cause: "the farm is busy"})

	for _, want := range []string{"tier run placed", "machine=local", `cause="the farm is busy"`} {
		if !strings.Contains(captured.String(), want) {
			t.Errorf("trace = %q; want it to hold %q", captured.String(), want)
		}
	}
}

func TestFarmDependencies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		scoper string
		// moduleLines is the number of go.sum lines the worktree holds; zero writes no go.sum.
		moduleLines int
		// packagesLock is the content of the packages.lock.json the worktree holds; empty writes none.
		packagesLock string
		wantModules  int
		// wantCause is what the cause holds; empty means the run may go to the farm.
		wantCause string
	}{
		{"AGoSumThatFitsOneFrameIsSent", "go", 3, "", 3, ""},
		{"AGoSumPastTheFrameCapKeepsTheRunLocal", "go", 4000, "", 0, "over the farm's cap of " + strconv.Itoa(farmwire.MaxFrameBytes) + " bytes"},
		{"ADotnetHubSendsTheNuGetPackagesOfItsLockFile", "dotnet", 0,
			`{"version":1,"dependencies":{"net8.0":{"Serilog":{"type":"Direct","resolved":"2.0.0"}}}}`, 1, ""},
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
			if tt.packagesLock != "" {
				if err := os.WriteFile(filepath.Join(root, "packages.lock.json"), []byte(tt.packagesLock), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			e := &execution{request: testRequest{root: root}, cfg: gateslot.Config{Scoper: tt.scoper, Languages: langtable.Shipped()}}

			dependencies, cause := e.farmDependencies(tierRun{number: 1})

			if len(dependencies) != tt.wantModules || (tt.wantCause == "") != (cause == "") || !strings.Contains(cause, tt.wantCause) {
				t.Errorf("farmDependencies() = %d dependencies, cause %q; want %d dependencies and a cause holding %q",
					len(dependencies), cause, tt.wantModules, tt.wantCause)
			}
		})
	}
}
