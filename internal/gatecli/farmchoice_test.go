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
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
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
func redialSignal(t *testing.T) (lineSignal, <-chan struct{}) {
	t.Helper()
	lines := make(lineSignal, 4)
	back := make(chan struct{})
	ended := make(chan struct{})
	t.Cleanup(func() { close(ended) })
	go func() {
		select {
		case <-lines:
			close(back)
		case <-ended:
		}
	}()
	return lines, back
}

func TestAwaitExpectedFarm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// redialing says the farm is expected to dial again until the run has said that it waits.
		redialing   bool
		wantWaited  bool
		wantMachine string
		// wantErr is what the error holds; empty means none.
		wantErr string
	}{
		{"AFarmRedialingIsWaitedForUntilItIsBack", true, true, "septim", ""},
		{"AFarmWithNoRedialExpectedIsNotWaitedFor", false, false, "", "no farm is connected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines, back := redialSignal(t)
			leaser := scriptedLeaser{farm: func() (farmView, error) {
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
			e := &execution{ctx: context.Background(), request: testRequest{stderr: lines}, choicePeriod: time.Millisecond}

			view, waited, err := e.awaitExpectedFarm(tierRun{number: 1}, leaser)

			if waited != tt.wantWaited || view.machine != tt.wantMachine || (err == nil) != (tt.wantErr == "") ||
				(err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("awaitExpectedFarm() = farm %q, waited %v, %v; want farm %q, waited %v and an error holding %q",
					view.machine, waited, err, tt.wantMachine, tt.wantWaited, tt.wantErr)
			}
		})
	}
}

func TestPlaceTier_FarmRequestLostWithTheFarm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		redialing = "redialing"
		newer     = "newer"
		unchanged = "unchanged"
	)
	tests := []struct {
		name string
		// farmAfter is the farm once the first request failed:
		// redialing until the run says that it waits, back on a newer connection, or on the connection the request was made on.
		farmAfter string
		// failure is the error the first request fails with.
		failure      string
		wantRequests int32
		// wantFarm says the run ends holding a farm lease; otherwise its cause is the failure.
		wantFarm bool
	}{
		{"AFarmRedialingIsWaitedForAndAskedAgain", redialing, "the connection to the farm on septim was lost", 2, true},
		{"AFarmAlreadyBackOnANewerConnectionIsAskedAgain", newer, "the connection to the farm on septim was lost", 2, true},
		{"AFarmOnTheSameConnectionKeepsTheFailureAsTheCause", unchanged, "the farm is busy", 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines, back := redialSignal(t)
			var requests atomic.Int32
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
			e := &execution{
				ctx:      context.Background(),
				cfg:      gateslot.Config{Scoper: "go", Languages: langtable.Shipped()},
				location: &lymcwd.Location{HubPath: t.TempDir()},
				request:  testRequest{root: t.TempDir(), stderr: lines},
				// An unreadable pool sends a run that waits nowhere yet to the farm.
				pool:         &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) { return gateslot.Limits{}, errors.New("unreadable pool") }},
				runLogDir:    t.TempDir(),
				choicePeriod: time.Millisecond,
				farmLeaser:   leaser,
			}

			placed := e.placeTier(tierRun{number: 1, tier: gateslot.Tier{Slots: 1}})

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

	placed := e.placeTier(tierRun{number: 1, tier: gateslot.Tier{Slots: 1}})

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
	}{
		{"AWeighingThatPickedThisMachineWithTheFarmUpHasNoCause", "local", true, ""},
		{"AWeighingThatPickedTheFarmGivesTheFarmGoingDownAsTheCause", "farm", true, "the farm is no longer up"},
		{"AWeighingThatPickedThisMachineWithTheFarmDownGivesTheFarmGoingDownAsTheCause", "local", false, "the farm is no longer up"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := &execution{ctx: context.Background()}
			choice := &gateslot.ChoiceRecord{Machine: tt.picked}

			got := e.placed(machineGrant{local: &gateslot.Lease{}}, farmView{}, choice, tt.farmUp)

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
