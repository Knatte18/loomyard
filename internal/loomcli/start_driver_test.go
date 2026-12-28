// start_driver_test.go tests the start of a run's driver: the spawn, a driver left at work, and the refusals.
// It also tests the end of the driver sessions an earlier lym left in reed.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// acquireTestBootstrapLock acquires the bootstrap lock at path and returns it held.
func acquireTestBootstrapLock(t *testing.T, path string) *lock.FileLock {
	t.Helper()
	l, err := lock.AcquireWriteLock(path)
	if err != nil {
		t.Fatalf("acquire test bootstrap lock: %v", err)
	}
	return l
}

// assertBootstrapLockReleased asserts that the bootstrap lock at path has been released.
// A leaked bootstrap lock wedges every later start in that worktree and shows up only on the second invocation.
func assertBootstrapLockReleased(t *testing.T, path string) {
	t.Helper()
	fl, ok, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		t.Fatalf("re-acquire bootstrap lock at %q: %v", path, err)
	}
	if !ok {
		t.Errorf("bootstrap lock at %q was not released", path)
		return
	}
	_ = fl.Release()
}

// driverLockTaken reports the driver lock held, as the wait for a spawned driver reads it once the driver is up.
func driverLockTaken() (bool, error) { return true, nil }

// markerExists reports whether the file at marker exists.
func markerExists(marker string) bool {
	_, err := os.Stat(marker)
	return err == nil
}

// voucherOnDisk reads the handoff voucher the receiver's location names, reporting whether one exists.
func voucherOnDisk(t *testing.T, c *loomCLI) (handoffVoucher, bool) {
	t.Helper()
	if _, err := os.Stat(loomengine.LoomHandoffVoucher(c.location)); errors.Is(err, os.ErrNotExist) {
		return handoffVoucher{}, false
	}
	voucher, found, err := state.ReadJSON[handoffVoucher](loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location))
	if err != nil {
		t.Fatalf("read handoff voucher: %v", err)
	}
	return voucher, found
}

func TestRunDriverSpawnAndWait_ReleasesLockOnFailure(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// rerunStart is the retry clause as the JSON envelope escapes it.
	const rerunStart = `re-run \"lym loom start\"`
	tests := []struct {
		name string
		// mutate breaks the receiver, or the disk it works on, before the call.
		mutate     func(t *testing.T, c *loomCLI)
		spawnErr   error
		wantSpawns int
		wantOutput string
	}{
		{
			// A directory where the lock file belongs makes the probe fail.
			name:       "run-lock probe",
			mutate:     func(t *testing.T, c *loomCLI) { c.shedPaths.LockPath = t.TempDir() },
			wantOutput: rerunStart,
		},
		{
			name: "the end of a leftover driver session",
			mutate: func(_ *testing.T, c *loomCLI) {
				c.endLeftoverDrivers = func() error { return errors.New("remove failed") }
			},
			wantOutput: rerunStart,
		},
		{
			// A non-empty directory where the park marker belongs makes its removal fail.
			name: "stale park marker removal",
			mutate: func(t *testing.T, c *loomCLI) {
				marker := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
				if err := os.MkdirAll(filepath.Join(marker, "blocker"), 0o755); err != nil {
					t.Fatalf("mkdir blocker under the marker path: %v", err)
				}
			},
			wantOutput: rerunStart,
		},
		{name: "the spawn", spawnErr: errors.New("no such binary"), wantSpawns: 1, wantOutput: "no such binary"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, bootstrapLockPath := newDriverReceiver(t)
			spawns := 0
			c.spawnGoDriver = func() (int, error) {
				spawns++
				return os.Getpid(), tt.spawnErr
			}
			if tt.mutate != nil {
				tt.mutate(t, c)
			}

			bootstrapLock := acquireTestBootstrapLock(t, bootstrapLockPath)
			var out bytes.Buffer
			ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &out, bootstrapLock, driverLockTaken, nil)

			if ok {
				t.Error("runDriverSpawnAndWait() = true; want false")
			}
			if spawns != tt.wantSpawns {
				t.Errorf("driver spawns = %d; want %d", spawns, tt.wantSpawns)
			}
			if !strings.Contains(out.String(), tt.wantOutput) {
				t.Errorf("envelope output = %q; want it to contain %q", out.String(), tt.wantOutput)
			}
			assertBootstrapLockReleased(t, bootstrapLockPath)
		})
	}
}

func TestRunDriverSpawnAndWait_PutsADriverToWork(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	running := shedengine.Status{State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: "plan"}, {Producer: "implement"}}}
	tests := []struct {
		name string
		// tierTwoOn sets a friction directory, and priorVouch records an earlier voucher before the call.
		tierTwoOn, priorVouch bool
		// status, when set, is the persisted run status.
		status *shedengine.Status
		// marker leaves the park marker on disk.
		marker bool
		// wantVoucher wants a voucher of the running status's history length.
		wantVoucher bool
	}{
		{name: "nothing alive starts a driver"},
		{name: "tier 2 on writes the voucher", tierTwoOn: true, status: &running, wantVoucher: true},
		{name: "tier 2 on replaces an earlier voucher", tierTwoOn: true, priorVouch: true, status: &running, wantVoucher: true},
		{name: "tier 2 off writes none", status: &running},
		{name: "a stale marker is removed", marker: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var order []string
			c, lockPath := newDriverReceiver(t)
			c.endLeftoverDrivers = func() error {
				order = append(order, "end leftovers")
				return nil
			}
			c.spawnGoDriver = func() (int, error) {
				order = append(order, "spawn")
				holdTestLock(t, shedrun.DriverLock(c.location, c.runID))
				return os.Getpid(), nil
			}
			if tt.tierTwoOn {
				c.frictionDir = t.TempDir()
			}
			if tt.status != nil {
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, *tt.status)
			}
			if tt.priorVouch {
				recordHandoffVoucher(loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location), 99, shedengine.StateFailed)
			}
			marker := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
			if tt.marker {
				writeConfigFile(t, marker, "")
			}

			var out bytes.Buffer
			bootstrapLock := acquireTestBootstrapLock(t, lockPath)
			ok, putToWork, _ := c.runDriverSpawnAndWait(context.Background(), &out, bootstrapLock, c.driverLockHeld, nil)
			_ = bootstrapLock.Release()

			if !ok || !putToWork || out.Len() != 0 {
				t.Fatalf("runDriverSpawnAndWait() = %v, %v, output %q; want a driver put to work and no output", ok, putToWork, out.String())
			}
			if want := []string{"end leftovers", "spawn"}; !slices.Equal(order, want) {
				t.Errorf("call order = %v; want %v", order, want)
			}
			voucher, found := voucherOnDisk(t, c)
			if found != tt.wantVoucher {
				t.Fatalf("voucher present = %v; want %v", found, tt.wantVoucher)
			}
			if tt.wantVoucher && (voucher.HistoryLength != len(running.History) || voucher.State != string(shedengine.StateRunning)) {
				t.Errorf("voucher = %+v; want history length %d, state %q", voucher, len(running.History), shedengine.StateRunning)
			}
			if markerExists(marker) {
				t.Errorf("%s still on disk after the driver was put to work", marker)
			}
		})
	}
}

//testtiming:keep pins a working driver, over a running run or one halted at hand-back, never reaching the mid-merge probe
func TestRunDriverSpawnAndWait_LeavesAWorkingDriverAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	notParked := []string{"not parked yet", "lym loom start"}
	tests := []struct {
		name string
		// runState is the persisted run state; empty writes no status file.
		runState shedengine.State
		// statusBody, when set, is written verbatim as the status file instead.
		statusBody string
		// statusUnreadable puts a directory where the status file belongs, so reading it fails without a decode failure.
		statusUnreadable bool
		// wantKind and wantIn are the refusal's kind and message substrings; a nil wantIn wants a silent success.
		wantKind string
		wantIn   []string
	}{
		{name: "no status file"},
		{name: "running run is a no-op", runState: shedengine.StateRunning},
		{name: "undecodable status file is a no-op", statusBody: malformedStatusBody},
		// The driver of an awaiting, blocked, paused or failed run settles the stop:
		// the call is refused retryably until the driver parks.
		{name: "awaiting run refuses retryably", runState: shedengine.StateAwaiting, wantKind: shedrun.StartNotParkedKind, wantIn: notParked},
		{name: "blocked run refuses retryably", runState: shedengine.StateBlocked, wantKind: shedrun.StartNotParkedKind, wantIn: notParked},
		{name: "paused run refuses retryably", runState: shedengine.StatePaused, wantKind: shedrun.StartNotParkedKind, wantIn: notParked},
		{name: "failed run refuses retryably", runState: shedengine.StateFailed, wantKind: shedrun.StartNotParkedKind, wantIn: notParked},
		{name: "unreadable status file names the failure and the retry", statusUnreadable: true, wantIn: []string{state.ErrRead.Error(), `re-run "lym loom start"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, lockPath := newDriverReceiver(t)
			spawns := countDriverSpawns(c)
			midMerge := &fakeMidMerge{state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked}}
			c.midMerge = midMerge.probe
			holdTestLock(t, shedrun.DriverLock(c.location, c.runID))
			if tt.runState != "" {
				c.frictionDir = t.TempDir()
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: tt.runState})
			}
			if tt.statusBody != "" {
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, tt.statusBody)
			}
			if tt.statusUnreadable {
				if err := os.MkdirAll(c.shedPaths.StatusPath, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			var out bytes.Buffer
			bootstrapLock := acquireTestBootstrapLock(t, lockPath)
			ok, putToWork, _ := c.runDriverSpawnAndWait(context.Background(), &out, bootstrapLock, driverLockTaken, nil)

			if *spawns != 0 {
				t.Errorf("driver spawns = %d; want none", *spawns)
			}
			if midMerge.calls != 0 {
				t.Errorf("mid-merge probe calls = %d; want 0", midMerge.calls)
			}
			if _, found := voucherOnDisk(t, c); found {
				t.Error("the call over a working driver wrote a handoff voucher")
			}
			if tt.wantIn == nil {
				if !ok || putToWork || out.Len() != 0 {
					t.Errorf("runDriverSpawnAndWait() = %v, %v, output %q; want true, false and no output", ok, putToWork, out.String())
				}
				_ = bootstrapLock.Release()
				return
			}
			if ok {
				t.Fatal("runDriverSpawnAndWait() = true; want a refusal while the driver has not parked")
			}
			var envelope struct {
				OK    bool   `json:"ok"`
				Kind  string `json:"kind"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("envelope %q: %v", out.String(), err)
			}
			if envelope.OK || envelope.Kind != tt.wantKind {
				t.Errorf("envelope = %+v; want ok=false kind=%q", envelope, tt.wantKind)
			}
			for _, want := range tt.wantIn {
				if !strings.Contains(envelope.Error, want) {
					t.Errorf("error = %q; want substring %q", envelope.Error, want)
				}
			}
			assertBootstrapLockReleased(t, lockPath)
		})
	}
}

func TestEndDriverStrands(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boom := errors.New("boom")
	live := reedengine.DirectoryRow{Name: loomengine.LoomDriverStrandName, GUID: "g-live", Live: true}
	dead := reedengine.DirectoryRow{Name: loomengine.LoomDriverStrandName, GUID: "g-dead"}
	other := reedengine.DirectoryRow{Name: "ly:task:plan", GUID: "g-other", Live: true}
	tests := []struct {
		name                          string
		directoryErr, stopErr, remErr error
		rows                          []reedengine.DirectoryRow
		// want is the calls made, in order.
		want    []string
		wantErr error
	}{
		{name: "no driver strand ends nothing", rows: []reedengine.DirectoryRow{other}},
		// The fake stop takes a live strand out of the directory and leaves a dead one, as reed's does.
		{name: "a live and a dead one both end", rows: []reedengine.DirectoryRow{other, live, dead}, want: []string{"stop g-live", "stop g-dead", "remove g-dead"}},
		{name: "a directory failure is passed through", directoryErr: boom, wantErr: boom},
		{name: "a stop failure is passed through", rows: []reedengine.DirectoryRow{live}, stopErr: boom, want: []string{"stop g-live"}, wantErr: boom},
		{name: "a removal failure is passed through", rows: []reedengine.DirectoryRow{dead}, remErr: boom, want: []string{"stop g-dead", "remove g-dead"}, wantErr: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rows := tt.rows
			var calls []string

			err := endDriverStrands(
				func() ([]reedengine.DirectoryRow, error) { return slices.Clone(rows), tt.directoryErr },
				func(guid string) error {
					calls = append(calls, "stop "+guid)
					rows = slices.DeleteFunc(slices.Clone(rows), func(row reedengine.DirectoryRow) bool { return row.GUID == guid && row.Live })
					return tt.stopErr
				},
				func(guid string) error {
					calls = append(calls, "remove "+guid)
					return tt.remErr
				},
			)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("endDriverStrands() error = %v; want %v", err, tt.wantErr)
			}
			if !slices.Equal(calls, tt.want) {
				t.Errorf("calls = %q; want %q", calls, tt.want)
			}
		})
	}
}
