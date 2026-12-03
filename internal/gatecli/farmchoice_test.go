// farmchoice_test.go covers the modules a farm request carries and the wait for a lost farm's redial.
// It also covers the second request of a tier run whose farm was lost while its request waited.

package gatecli

import (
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

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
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

func TestFarmAfterRedial(t *testing.T) {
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
					return farmView{}, fmt.Errorf("the connection to the farm on septim was lost: %w", errFarmRedialing)
				}
			}}
			e := &execution{ctx: context.Background(), request: testRequest{stderr: lines}, choicePeriod: time.Millisecond}

			view, waited, err := e.farmAfterRedial(tierRun{number: 1}, leaser)

			if waited != tt.wantWaited || view.machine != tt.wantMachine || (err == nil) != (tt.wantErr == "") ||
				(err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("farmAfterRedial() = farm %q, waited %v, %v; want farm %q, waited %v and an error holding %q",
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
							return farmView{}, fmt.Errorf("the connection to the farm on septim was lost: %w", errFarmRedialing)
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
		{"AGoSumThatFitsOneFrameIsSent", gateslot.ScoperGo, 3, "", 3, ""},
		{"AGoSumPastTheFrameCapKeepsTheRunLocal", gateslot.ScoperGo, 4000, "", 0, "over the farm's cap of " + strconv.Itoa(farmwire.MaxFrameBytes) + " bytes"},
		{"ADotnetHubSendsTheNuGetPackagesOfItsLockFile", gateslot.ScoperDotnet, 0,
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
			e := &execution{request: testRequest{root: root}, cfg: gateslot.Config{Scoper: tt.scoper}}

			dependencies, cause := e.farmDependencies(tierRun{number: 1})

			if len(dependencies) != tt.wantModules || (tt.wantCause == "") != (cause == "") || !strings.Contains(cause, tt.wantCause) {
				t.Errorf("farmDependencies() = %d dependencies, cause %q; want %d dependencies and a cause holding %q",
					len(dependencies), cause, tt.wantModules, tt.wantCause)
			}
		})
	}
}
