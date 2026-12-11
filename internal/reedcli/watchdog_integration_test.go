// watchdog_integration_test.go holds the watchdog daemon's live assertions, run as one TestWatchdogDaemon scenario.
//
// They cover discovery against a real hub with real tmux sessions.
// They cover the boot touch of the discover signal waking a backed-off loop.
// They cover the last down's stop ending the daemon and freeing its lock.
// They cover re-entry re-reading a changed watchdog config value.
// The daemon's pure decisions, its lock contention, its trace file and its idle exits, are pinned in watchdog_test.go.
//
// The hub fixture is built through internal/hubforge per the hubforge Fabric-Fixture Invariant, never hand-assembled.
//
// ensureWatchdogSpawned's os.Executable() re-exec is deliberately not exercised live here.
// Under `go test`, os.Executable() resolves to the test binary itself.
// Re-execing that binary with reed-watchdog-shaped args would recurse through the whole suite.
// suppressWatchdogSpawn exists to prevent that.
// This file drives watchdogCmd()'s RunE in-process, with the durable log sink left alone.

package reedcli

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// watchdogIntegrationTmux resolves the configured multiplexer binary.
// It skips the calling test when the binary is absent, so this file never hard-fails on a machine without tmux.
func watchdogIntegrationTmux(t *testing.T, cfg reedengine.Config) string {
	t.Helper()
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}
	return cfg.Tmux
}

// watchdogIntegrationEngine boots a real engine for worktreeRoot and returns it.
// It registers a cleanup on t that tears the session down.
func watchdogIntegrationEngine(t *testing.T, worktreeRoot string) *reedengine.Engine {
	t.Helper()
	eng := newWatchdogIntegrationEngine(t, worktreeRoot)
	bootWatchdogIntegrationEngine(t, eng)
	return eng
}

// bootWatchdogIntegrationEngine boots eng and registers a cleanup on t that tears its session down.
func bootWatchdogIntegrationEngine(t *testing.T, eng *reedengine.Engine) {
	t.Helper()
	if _, err := eng.Up(); err != nil {
		t.Fatalf("eng.Up(): %v", err)
	}
	t.Cleanup(func() {
		_, _ = eng.Down()
	})
}

// newWatchdogIntegrationEngine resolves worktreeRoot, loads its config and builds an engine without booting it.
// It skips the calling test when the configured multiplexer binary is absent.
func newWatchdogIntegrationEngine(t *testing.T, worktreeRoot string) *reedengine.Engine {
	t.Helper()
	location, err := lymcwd.ResolveWorktree(worktreeRoot)
	if err != nil {
		t.Fatalf("ResolveWorktree(%s): %v", worktreeRoot, err)
	}
	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	watchdogIntegrationTmux(t, cfg)
	geom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	return reedengine.New(cfg, geom, shuttleengines.EnvScrub())
}

// watchdogTestWait bounds a discovery-dependent condition in a test.
// The wait spans many cycles, so a slow tmux round trip never flakes it.
// A condition that holds returns at the first poll.
// watchdogSignalTestBase is the base cadence of the loop that proves the discover signal wakes a backed-off loop.
// watchdogBackedOffCalls is how many discovery listings that loop makes before its cadence counts as backed off:
// the first enters the session, and each later one finds the set unchanged and doubles the cadence.
const (
	watchdogTestWait       = 10 * time.Second
	watchdogSignalTestBase = 150 * time.Millisecond
	watchdogBackedOffCalls = 5
)

// sessionListed reports whether session is currently listed on socket by the tmux binary at tmuxPath.
func sessionListed(tmuxPath, socket, session string) bool {
	names, err := reedengine.ListSessions(tmuxPath, socket)
	if err != nil {
		return false
	}
	for _, n := range names {
		if n == session {
			return true
		}
	}
	return false
}

// listing is one session listing the daemon's loop made and when it returned.
type listing struct {
	at    time.Time
	names []string
}

// listingLog records every session listing a daemon loop makes, for a test to read from another goroutine.
type listingLog struct {
	mu       sync.Mutex
	listings []listing
}

// list lists sessions through reedengine.ListSessions and records the listing; it is the daemon's lister.
func (l *listingLog) list(tmuxPath, socketKey string) ([]string, error) {
	names, err := reedengine.ListSessions(tmuxPath, socketKey)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listings = append(l.listings, listing{at: time.Now(), names: names})
	return names, err
}

// count returns how many listings were made so far.
func (l *listingLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.listings)
}

// lastAt returns when the latest listing returned.
func (l *listingLog) lastAt() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.listings[len(l.listings)-1].at
}

// listed reports whether any listing made so far named session.
func (l *listingLog) listed(session string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, entry := range l.listings {
		for _, name := range entry.names {
			if name == session {
				return true
			}
		}
	}
	return false
}

// TestWatchdogDaemon runs the watchdog daemon's live claims against one hub with one extra pair worktree.
// One daemon, started through its command, runs through every step.
// The first step boots a second session while the daemon's cadence is backed off.
// It asserts a listing names the session before the next unsignalled cycle could have run.
// Only the discover signal that the boot touches can explain that.
// A down that leaves a session up then keeps the daemon running.
// The last down, run as the verb, ends it and frees the lock before the verb returns.
// A final step enters the prime's session twice across a flip of its watchdog: key to off.
// The scenario is parallel:
// the daemon command is told not to point the process-global durable log sink at the hub's logs directory.
func TestWatchdogDaemon(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const pairSlug = "watchdog-second"
	hubforge.AddPair(t, h, pairSlug)
	prime := h.PrimeWorktree()
	pair := h.PairCodeWorktree(pairSlug)
	lockPath := filepath.Join(fabriclayout.HubScratchDir(h.Path), watchdogLockFileName)

	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	tmuxPath := watchdogIntegrationTmux(t, cfg)
	tmuxkit.KillOnCleanup(t, tmuxPath, reedengine.ServerName(h.Path))
	primeEng := watchdogIntegrationEngine(t, prime)

	listings := &listingLog{}
	timing := watchdogTiming{
		DiscoveryCycle:   watchdogSignalTestBase,
		DiscoveryCeiling: 30 * time.Second,
		IdleCycles:       1000,
		OrphanGoneCycles: watchdogOrphanGoneCycles,
	}
	c := &reedCLI{watchdogTiming: &timing, watchdogListSessions: listings.list, watchdogSinkDir: func(string) {}}
	cmd := c.watchdogCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetArgs([]string{"--hub-path", h.Path, "--tmux", tmuxPath})
	ctx, cancel := context.WithCancel(context.Background())
	var daemonErr error
	finished := make(chan struct{})
	go func() {
		daemonErr = cmd.ExecuteContext(ctx)
		close(finished)
	}()
	t.Cleanup(func() {
		cancel()
		<-finished
	})

	// The prime's entry resets the cadence to the base, and each unchanged listing after it doubles the cadence.
	// Once the listing count is reached, the next unsignalled cycle is 2^(count-1) bases after the last listing.
	// The pair must be listed a base short of that, which no unsignalled cycle can do.
	if !t.Run("BootSignalWakesBackedOffDiscovery", func(t *testing.T) {
		// The pair engine is built before the wait, so the window below holds the boot's tmux work alone.
		pairEng := newWatchdogIntegrationEngine(t, pair)
		waitForCondition(t, watchdogTestWait, func() bool { return listings.count() >= watchdogBackedOffCalls })
		unsignalledCycleAt := listings.lastAt().Add((1<<(watchdogBackedOffCalls-1) - 1) * watchdogSignalTestBase)

		bootWatchdogIntegrationEngine(t, pairEng)
		waitForCondition(t, time.Until(unsignalledCycleAt), func() bool { return listings.listed(pairEng.SessionName()) })

		// A down that leaves the prime's session up must not end the daemon.
		before := listings.count()
		if _, err := pairEng.Down(); err != nil {
			t.Fatalf("pairEng.Down(): %v", err)
		}
		waitForCondition(t, watchdogTestWait, func() bool { return listings.count() >= before+2 })
		select {
		case <-finished:
			t.Fatalf("watchdog daemon exited (err=%v) after a down that left a session up; want it still running", daemonErr)
		default:
		}
	}) {
		return
	}

	// The last down runs as the verb, so the stop and the bounded wait are proven together:
	// the lock is free as soon as the verb returns.
	if !t.Run("LastDownStopsTheDaemonAndReleasesLock", func(t *testing.T) {
		var downOut bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), prime, &downOut, []string{"down"}); code != 0 {
			t.Fatalf("lym reed down exited %d: %s", code, downOut.String())
		}
		envelope.RequireOK(t, downOut.String())
		held, acquired, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil || !acquired {
			t.Fatalf("watchdog lock right after the verb returned: acquired=%v err=%v; want it free", acquired, err)
		}
		held.Release()
		select {
		case <-finished:
			if daemonErr != nil {
				t.Errorf("watchdogCmd RunE returned %v; want nil", daemonErr)
			}
		case <-time.After(watchdogTestWait):
			t.Fatal("watchdog daemon did not return after the last down's stop")
		}
	}) {
		return
	}

	// enterSession is the function the daemon's discovery loop calls for each appeared name.
	// It loads its config straight off disk, so the flip must be seeded into the Bolt checkout's reed.yaml.
	// The seed must be the whole resolved config with every key present;
	// a partial override fails LoadConfig's strictness check.
	t.Run("ReEntryReReadsFlippedConfig", func(t *testing.T) {
		first, err := enterSession(h.Path, tmuxPath, primeEng.SessionName(), watchdogDefaultTiming())
		if err != nil {
			t.Fatalf("enterSession (watchdog on): %v", err)
		}
		t.Cleanup(func() { stopWatchedSession(t, first) })
		if !first.repairsNames {
			t.Error("enterSession() with the default config started no name-repair loop; want one")
		}

		location, err := lymcwd.ResolveWorktree(prime)
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}
		offCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: location.AnchorPath()}, "reed")
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		offCfg.Watchdog = "off"
		seeded, err := yaml.Marshal(offCfg)
		if err != nil {
			t.Fatalf("marshal flipped config: %v", err)
		}
		hubforge.SeedBoltConfig(t, h, map[string]string{"reed": string(seeded)})

		second, err := enterSession(h.Path, tmuxPath, primeEng.SessionName(), watchdogDefaultTiming())
		if err != nil {
			t.Fatalf("enterSession (after the flip to off): %v", err)
		}
		t.Cleanup(func() { stopWatchedSession(t, second) })
		if second.repairsNames {
			t.Error("enterSession() after the flip to off started the name-repair loop; want none — re-entry must re-read the config")
		}
		if second.eng == nil {
			t.Error("enterSession() after the flip returned a nil eng; want a built Engine so departure bookkeeping stays uniform")
		}
	})
}

// waitForCondition polls cond every 100ms until it reports true, and fails the test if timeout elapses first.
func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within %s", timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
