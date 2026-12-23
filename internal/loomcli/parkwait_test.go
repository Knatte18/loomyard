// parkwait_test.go pins the wait `lym loom start` and `lym loom resume` make for a driver over a halted run to park.
// It runs on a fake clock whose pauses change the run as a parking or settling driver would.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// parkWaitStart is the time the fake park-wait clock starts at.
var parkWaitStart = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

// fakeParkClock runs the park wait on a fake clock.
// Each pause advances the clock by its length, records it, and then runs atPause with the pause's index.
type fakeParkClock struct {
	now     time.Time
	pauses  []time.Duration
	atPause func(index int)
	// sleepErr is what every pause returns, as a pause the context cut short returns its error.
	sleepErr error
}

// seams returns the park wait's seams over the fake clock, capped at waitCap.
func (f *fakeParkClock) seams(waitCap time.Duration) parkWaitSeams {
	return parkWaitSeams{
		cap: func() time.Duration { return waitCap },
		now: func() time.Time { return f.now },
		sleep: func(_ context.Context, d time.Duration) error {
			f.pauses = append(f.pauses, d)
			f.now = f.now.Add(d)
			if f.atPause != nil {
				f.atPause(len(f.pauses) - 1)
			}
			return f.sleepErr
		},
	}
}

// holdTestLock takes the write lock at path, creating its directory, and releases it at cleanup.
func holdTestLock(t *testing.T, path string) *lock.FileLock {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil || !acquired {
		t.Fatalf("test could not take the lock %s: acquired %t, %v", path, acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
	return held
}

// writeTestDriveWait writes the wait record of the run's Go driver, waiting out a network failure at Finalize.
func writeTestDriveWait(t *testing.T, c *loomCLI) sheddriver.DriveWait {
	t.Helper()
	wait := sheddriver.DriveWait{Producer: loomshed.NameFinalize, Class: "network", Since: parkWaitStart.Add(-time.Minute)}
	record := shedrun.DriveWaitRecord(c.location, c.runID)
	if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON(record, record+".lock", wait); err != nil {
		t.Fatalf("write wait record: %v", err)
	}
	return wait
}

// sameDriveWait reports whether got is the wait record want, its time compared as an instant.
func sameDriveWait(got *sheddriver.DriveWait, want sheddriver.DriveWait) bool {
	return got != nil && got.Producer == want.Producer && got.Class == want.Class && got.Since.Equal(want.Since)
}

// parkWaitTestCap is the cap of the park wait in these tests.
const parkWaitTestCap = 10 * time.Second

// pausesToTheCap are the pauses of a wait capped at parkWaitTestCap that never sees the park:
// each doubles from one second, and the last is cut to what is left of the cap.
var pausesToTheCap = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 3 * time.Second}

// TestResumeVerb_WaitsForThePark asserts that resume waits for a driver over a halted run to park and then acts.
// It waits for a live driver to write its park marker, and for a run lock or a Go driver's lock to be released.
// Past the cap, at once under --no-wait, or after a pause the context cuts short, it refuses with driver_not_parked.
// A Go driver waiting out a network failure is answered at once, naming the wait, and nothing changes.
// An unreadable wait record reads as none.
// A pause that comes to cover the run during the wait refuses it.
// Every pause runs with the bootstrap lock released.
func TestResumeVerb_WaitsForThePark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	liveDriver := fakeDriverDirectory{found: true, row: reedengine.DirectoryRow{Name: driverStrandDisplayName, GUID: "g-drv", Live: true}}
	noDriver := fakeDriverDirectory{}

	tests := []struct {
		name      string
		directory fakeDriverDirectory
		// marker, runLock and driverLock lay out the park marker and hold the run and driver locks before the call.
		marker, runLock, driverLock bool
		// seedGo records a Go-driver seed, so a halted run with no driver gets a spawned one.
		seedGo bool
		// waitRecord writes a standing wait record of the Go driver.
		waitRecord bool
		// corruptRecord writes a wait record that does not decode.
		corruptRecord bool
		noWait        bool
		// sleepErr is what each pause returns.
		sleepErr error
		// atFirstPause is what the first pause changes.
		// "park" writes the marker.
		// "run lock" and "driver lock" release that lock.
		// "cover" writes the marker and records a pause covering the run.
		// Empty changes nothing.
		atFirstPause string
		wantOK       bool
		wantKind     string
		wantIn       []string
		wantPauses   []time.Duration
		wantWoken    bool
		wantSpawns   int
	}{
		{name: "a live driver that parks during the wait is woken", directory: liveDriver, atFirstPause: "park",
			wantOK: true, wantIn: []string{"woken"}, wantPauses: []time.Duration{time.Second}, wantWoken: true},
		{name: "a run lock released during the wait lets the parked driver be woken", directory: liveDriver, marker: true, runLock: true, atFirstPause: "run lock",
			wantOK: true, wantIn: []string{"woken"}, wantPauses: []time.Duration{time.Second}, wantWoken: true},
		{name: "a Go driver lock released during the wait gives way to a spawned Go driver", directory: noDriver, driverLock: true, seedGo: true, atFirstPause: "driver lock",
			wantOK: true, wantIn: []string{"a Go driver was spawned"}, wantPauses: []time.Duration{time.Second}, wantSpawns: 1},
		{name: "a driver that never parks is refused once the cap passes", directory: liveDriver,
			wantKind: shedrun.StartNotParkedKind, wantIn: []string{"has not parked yet", "`lym loom resume`"}, wantPauses: pausesToTheCap},
		{name: "a run lock held past the cap is refused naming the retry", directory: liveDriver, marker: true, runLock: true,
			wantKind: shedrun.StartNotParkedKind, wantIn: []string{"post-run work", `"lym loom resume" again`}, wantPauses: pausesToTheCap},
		{name: "no-wait refuses at once", directory: liveDriver, noWait: true,
			wantKind: shedrun.StartNotParkedKind, wantIn: []string{"has not parked yet"}},
		{name: "a Go driver waiting out a network failure is answered at once", directory: noDriver, driverLock: true, seedGo: true, waitRecord: true,
			wantOK: true, wantIn: []string{"drives the run", "network", loomshed.NameFinalize, "nothing was changed"}},
		{name: "an unreadable wait record is waited past as none", directory: noDriver, driverLock: true, seedGo: true, corruptRecord: true, atFirstPause: "driver lock",
			wantOK: true, wantIn: []string{"a Go driver was spawned"}, wantPauses: []time.Duration{time.Second}, wantSpawns: 1},
		{name: "a pause the context cuts short ends the wait", directory: liveDriver, sleepErr: context.Canceled,
			wantKind: shedrun.StartNotParkedKind, wantIn: []string{"has not parked yet"}, wantPauses: []time.Duration{time.Second}},
		{name: "a pause set during the wait refuses before the wake", directory: liveDriver, atFirstPause: "cover",
			wantKind: shedrun.StartPausedKind, wantIn: []string{"lym tender resume"}, wantPauses: []time.Duration{time.Second}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sender := &fakeDriverSender{}
			c, _ := newDriverReceiver(t, &fakeDriverStarter{}, &fakeDriverPaneProbe{})
			c.driverSender, c.driverDirectory, c.bouncerSubdir = sender, tt.directory, fakeBouncerSubdir
			spawns := 0
			c.spawnGoDriver = func() (int, error) {
				spawns++
				return 4242, nil
			}
			clock := &fakeParkClock{now: parkWaitStart, sleepErr: tt.sleepErr}
			c.parkWait = clock.seams(parkWaitTestCap)
			writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: shedengine.StateBlocked})
			if tt.seedGo {
				if err := shedrun.WriteSeed(c.location, c.runID, shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo}); err != nil {
					t.Fatalf("write seed: %v", err)
				}
			}
			if tt.marker {
				putParkMarker(t, c)
			}
			var runLock, driverLock *lock.FileLock
			if tt.runLock {
				runLock = holdTestLock(t, c.shedPaths.LockPath)
			}
			if tt.driverLock {
				driverLock = holdTestLock(t, shedrun.DriverLock(c.location, c.runID))
			}
			var wait sheddriver.DriveWait
			if tt.waitRecord {
				wait = writeTestDriveWait(t, c)
			}
			if tt.corruptRecord {
				record := shedrun.DriveWaitRecord(c.location, c.runID)
				if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(record, []byte("not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			bootstrapLockPath := loomengine.LoomBootstrapLock(c.location)
			clock.atPause = func(index int) {
				assertBootstrapLockReleased(t, bootstrapLockPath)
				if index != 0 {
					return
				}
				switch tt.atFirstPause {
				case "park":
					putParkMarker(t, c)
				case "run lock":
					_ = runLock.Release()
				case "driver lock":
					_ = driverLock.Release()
				case "cover":
					putParkMarker(t, c)
					coverRun(t, c)
				}
			}
			var flags []string
			if tt.noWait {
				flags = []string{"--" + shedrun.NoWaitFlag}
			}

			env, code := runResume(t, c, flags...)

			if env.OK != tt.wantOK || (code == 0) != tt.wantOK {
				t.Fatalf("envelope = %+v, exit code = %d; want ok = %v", env, code, tt.wantOK)
			}
			if env.Kind != tt.wantKind {
				t.Errorf("kind = %q; want %q", env.Kind, tt.wantKind)
			}
			message := env.Message + env.Error
			for _, want := range tt.wantIn {
				if !strings.Contains(message, want) {
					t.Errorf("message %q lacks %q", message, want)
				}
			}
			if !slices.Equal(clock.pauses, tt.wantPauses) {
				t.Errorf("pauses = %v; want %v", clock.pauses, tt.wantPauses)
			}
			if woken := len(sender.texts) > 0; woken != tt.wantWoken {
				t.Errorf("driver woken = %v; want %v", woken, tt.wantWoken)
			}
			if spawns != tt.wantSpawns {
				t.Errorf("Go driver spawns = %d; want %d", spawns, tt.wantSpawns)
			}
			if tt.waitRecord && !sameDriveWait(env.Waiting, wait) {
				t.Errorf("waiting = %+v; want %+v", env.Waiting, wait)
			}
			assertBootstrapLockReleased(t, bootstrapLockPath)
		})
	}
}

// TestStartParkWaiter_FollowsTheNoWaitFlag asserts that start's wait may wait by default and never under --no-wait.
// It also asserts that the start command's name is BootstrapVerb.
// A rename of the verb therefore cannot leave the constant behind.
//
//testtiming:keep pins BootstrapVerb being exactly start and equal to the Use of the command startCmd builds
func TestStartParkWaiter_FollowsTheNoWaitFlag(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		flags []string
		want  bool
	}{
		{"waits by default", nil, true},
		{"no-wait never waits", []string{"--" + shedrun.NoWaitFlag}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			clock := &fakeParkClock{now: parkWaitStart}
			c := &loomCLI{parkWait: clock.seams(parkWaitTestCap)}
			cmd := c.startCmd()
			if cmd.Use != BootstrapVerb || BootstrapVerb != "start" {
				t.Errorf("startCmd().Use = %q, BootstrapVerb = %q; want both %q", cmd.Use, BootstrapVerb, "start")
			}
			if err := cmd.ParseFlags(tt.flags); err != nil {
				t.Fatal(err)
			}
			if got := c.startParkWaiter(cmd).mayWait(); got != tt.want {
				t.Errorf("startParkWaiter(%q).mayWait() = %v; want %v", tt.flags, got, tt.want)
			}
		})
	}
}

// TestPlanSlotWait_OnAnEngineKeepingNothingWarm asserts two things for a caller whose keep-warm cap is zero.
// A plan check still waits for a gate slot, and the loads of one verb call share that wait.
// It is not parallel, since it sets the strand name in the environment.
func TestPlanSlotWait_OnAnEngineKeepingNothingWarm(t *testing.T) {
	tiergate.Require(t, 0)
	anchor := filepath.Join(t.TempDir(), "wt")
	location := hubLocationAt(t, anchor, "")
	hubConfig := configengine.ConfigFile(fabriclayout.BoltDir(location.HubPath), "shuttle")
	for _, dir := range []string{anchor, filepath.Dir(hubConfig)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(hubConfig, []byte("engine: codex\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(agentname.StrandNameEnv, "sh:slug:implementer")
	c := &loomCLI{location: location}
	// The fallback cap would pass the assertions below without the engine's zero one ever being read.
	answer := shuttleengines.KeepWarm(fabricengine.ConfigDirs(location), "sh:slug:implementer")
	if answer.Cap != 0 || answer.Fallback != nil {
		t.Fatalf("KeepWarm() = %+v; want the zero cap of the codex engine", answer)
	}

	if got := c.planSlotWait(); got != 250*time.Second {
		t.Errorf("planSlotWait() = %s; want 4m10s", got)
	}
	if got := c.sharedPlanSlotWait(); got != 250*time.Second {
		t.Errorf("first sharedPlanSlotWait() = %s; want 4m10s", got)
	}
	c.planSlotDeadline = time.Now().Add(-time.Minute)
	if got := c.sharedPlanSlotWait(); got != time.Second {
		t.Errorf("sharedPlanSlotWait() past its deadline = %s; want 1s", got)
	}
}

// TestSpawnOrAwaitPark asserts that start waits for a driver over a halted run to park and then acts.
// It waits for a live driver to write its park marker, then resumes it.
// It waits for a run lock or a Go driver's lock to be released, then spawns the run's driver.
// Past the cap, or at once under --no-wait, it refuses with driver_not_parked.
// A run lock held over a running run is left alone.
// A Go driver waiting out a network failure is answered at once with a success envelope naming the wait.
// A pause that comes to cover the run during the wait refuses it.
// The bootstrap lock is released during every pause and on every path out.
func TestSpawnOrAwaitPark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// liveStrand reports a live driver strand; otherwise reed reports none.
		liveStrand bool
		// running persists a running run; otherwise the run is blocked.
		running bool
		// marker leaves the park marker on disk before the call.
		marker              bool
		runLock, driverLock bool
		waitRecord          bool
		noWait              bool
		// atFirstPause is what the first pause changes.
		// "park" writes the marker.
		// "run lock" and "driver lock" release that lock.
		// "cover" writes the marker and records a pause covering the run.
		atFirstPause  string
		wantProceeded bool
		wantPutToWork bool
		// wantOK, wantKind and wantIn are the written envelope's fields when the start did not proceed.
		wantOK      bool
		wantKind    string
		wantIn      []string
		wantPauses  []time.Duration
		wantResumed bool
		wantSpawned bool
	}{
		{name: "a live driver that parks during the wait is resumed", liveStrand: true, atFirstPause: "park",
			wantProceeded: true, wantPutToWork: true, wantPauses: []time.Duration{time.Second}, wantResumed: true},
		{name: "a Go driver lock released during the wait gives way to a spawn", driverLock: true, atFirstPause: "driver lock",
			wantProceeded: true, wantPutToWork: true, wantPauses: []time.Duration{time.Second}, wantSpawned: true},
		{name: "a driver that never parks is refused once the cap passes", liveStrand: true,
			wantKind: shedrun.StartNotParkedKind, wantIn: []string{"not parked yet", "lym loom start"}, wantPauses: pausesToTheCap},
		{name: "no-wait refuses at once", liveStrand: true, noWait: true,
			wantKind: shedrun.StartNotParkedKind, wantIn: []string{"not parked yet"}},
		{name: "a Go driver waiting out a network failure is answered at once", driverLock: true, waitRecord: true,
			wantOK: true, wantIn: []string{"drives the run", "network", loomshed.NameFinalize, "put no driver to work"}},
		{name: "a run lock released during the wait gives way to a spawn", runLock: true, atFirstPause: "run lock",
			wantProceeded: true, wantPutToWork: true, wantPauses: []time.Duration{time.Second}, wantSpawned: true},
		{name: "a run lock released during the wait lets the parked driver be resumed", liveStrand: true, marker: true, runLock: true, atFirstPause: "run lock",
			wantProceeded: true, wantPutToWork: true, wantPauses: []time.Duration{time.Second}, wantResumed: true},
		{name: "a run lock held past the cap is refused naming the retry", runLock: true,
			wantKind: shedrun.StartNotParkedKind, wantIn: []string{"post-run work", "`lym loom start`"}, wantPauses: pausesToTheCap},
		{name: "a run lock held over a running run is left alone", running: true, runLock: true,
			wantProceeded: true},
		{name: "a pause set during the wait refuses before the resume", liveStrand: true, atFirstPause: "cover",
			wantKind: shedrun.StartPausedKind, wantIn: []string{"lym tender resume"}, wantPauses: []time.Duration{time.Second}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
			sender := &fakeDriverSender{}
			probe := &fakeDriverPaneProbe{strandsFn: noStrands}
			if tt.liveStrand {
				probe.strandsFn = parkedStrands(true)
			}
			c, bootstrapLockPath := newDriverReceiver(t, starter, probe)
			c.driverSender = sender
			marker := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
			if tt.marker {
				putParkMarker(t, c)
			}
			runState := shedengine.StateBlocked
			if tt.running {
				runState = shedengine.StateRunning
			}
			writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: runState})
			var runLock, driverLock *lock.FileLock
			if tt.runLock {
				runLock = holdTestLock(t, c.shedPaths.LockPath)
			}
			if tt.driverLock {
				driverLock = holdTestLock(t, shedrun.DriverLock(c.location, c.runID))
			}
			var wait sheddriver.DriveWait
			if tt.waitRecord {
				wait = writeTestDriveWait(t, c)
			}
			clock := &fakeParkClock{now: parkWaitStart}
			clock.atPause = func(index int) {
				assertBootstrapLockReleased(t, bootstrapLockPath)
				if index != 0 {
					return
				}
				switch tt.atFirstPause {
				case "park":
					if err := os.WriteFile(marker, nil, 0o644); err != nil {
						t.Errorf("write marker: %v", err)
					}
				case "run lock":
					_ = runLock.Release()
				case "driver lock":
					_ = driverLock.Release()
				case "cover":
					if err := os.WriteFile(marker, nil, 0o644); err != nil {
						t.Errorf("write marker: %v", err)
					}
					coverRun(t, c)
				}
			}

			var out bytes.Buffer
			bootstrapLock := acquireTestBootstrapLock(t, bootstrapLockPath)
			proceeded, putToWork := c.spawnOrAwaitPark(context.Background(), &out, shedrun.DriverLLM, bootstrapLockPath, bootstrapLock, newParkWaiter(clock.seams(parkWaitTestCap), tt.noWait))

			if proceeded != tt.wantProceeded || putToWork != tt.wantPutToWork {
				t.Fatalf("spawnOrAwaitPark() = %v, %v, output %q; want %v, %v", proceeded, putToWork, out.String(), tt.wantProceeded, tt.wantPutToWork)
			}
			if !slices.Equal(clock.pauses, tt.wantPauses) {
				t.Errorf("pauses = %v; want %v", clock.pauses, tt.wantPauses)
			}
			if resumed := len(sender.texts) > 0; resumed != tt.wantResumed {
				t.Errorf("resume line typed = %v; want %v", resumed, tt.wantResumed)
			}
			if starter.called != tt.wantSpawned {
				t.Errorf("driver started = %v; want %v", starter.called, tt.wantSpawned)
			}
			assertBootstrapLockReleased(t, bootstrapLockPath)
			if tt.wantProceeded {
				if out.Len() != 0 {
					t.Errorf("output %q; want none from a start that proceeded", out.String())
				}
				return
			}
			var envelope struct {
				OK      bool                  `json:"ok"`
				Kind    string                `json:"kind"`
				Error   string                `json:"error"`
				Message string                `json:"message"`
				Slug    string                `json:"slug"`
				Waiting *sheddriver.DriveWait `json:"waiting"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("envelope %q: %v", out.String(), err)
			}
			if envelope.OK != tt.wantOK || envelope.Kind != tt.wantKind {
				t.Errorf("envelope = %+v; want ok=%v kind=%q", envelope, tt.wantOK, tt.wantKind)
			}
			for _, want := range tt.wantIn {
				if !strings.Contains(envelope.Message+envelope.Error, want) {
					t.Errorf("envelope %+v lacks %q", envelope, want)
				}
			}
			if tt.waitRecord {
				if !sameDriveWait(envelope.Waiting, wait) {
					t.Errorf("waiting = %+v; want %+v", envelope.Waiting, wait)
				}
				if envelope.Slug != seedSlug(c.location.WorktreeName) {
					t.Errorf("slug = %q; want the start envelope's slug %q", envelope.Slug, seedSlug(c.location.WorktreeName))
				}
			}
		})
	}
}
