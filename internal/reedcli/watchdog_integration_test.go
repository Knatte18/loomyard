// watchdog_integration_test.go holds the watchdog daemon's live flow against real hubs and real tmux sessions.
// The flow covers the daemon's discovery and stop, its re-read of the config on re-entry, and the reap of an orphan.
// The daemon's pure decisions, its lock contention, its trace file and its idle exits, are pinned in watchdog_test.go.
//
// ensureWatchdogSpawned's os.Executable() re-exec is deliberately not exercised live here.
// Under `go test`, os.Executable() resolves to the test binary itself.
// Re-execing that binary with reed-watchdog-shaped args would recurse through the whole suite.
// suppressWatchdogSpawn exists to prevent that.
// The daemon runs in-process, through watchdogCmd()'s RunE or runWatchdogLoop, with the durable log sink left alone.

package reedcli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

// TestWatchdog_RealTmux runs the watchdog's live claims, each scenario on a hub and tmux server of its own.
func TestWatchdog_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	t.Run("Daemon", testWatchdogDaemonLifecycle)
	t.Run("ReapByExactName", testWatchdogReapByExactName)
}

// testWatchdogDaemonLifecycle runs one daemon, started through its command, through every step in order.
// A second session boots while the daemon's cadence is backed off.
// A listing must name it before the next unsignalled cycle could have run.
// Only the discover signal that the boot touches can explain that.
// A down that leaves a session up then keeps the daemon running.
// The last down, run as the verb, ends it and frees the lock before the verb returns.
// A final step enters the prime's session twice across a flip of its watchdog: key to off.
// It runs in parallel:
// the daemon command is told not to point the process-global durable log sink at the hub's logs directory.
func testWatchdogDaemonLifecycle(t *testing.T) {
	t.Parallel()
	h := newRigHubAndServer(t)
	const pairSlug = "watchdog-second"
	hubforge.AddPair(t, h, pairSlug)
	prime := h.PrimeWorktree()
	pair := h.PairCodeWorktree(pairSlug)
	lockPath := filepath.Join(fabriclayout.HubScratchDir(h.Path), watchdogLockFileName)

	primeEng := watchdogIntegrationEngine(t, prime)
	tmuxPath := primeEng.TmuxPath()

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

	if !t.Run("DaemonStart", func(t *testing.T) {
		waitForCondition(t, watchdogTestWait, func() bool { return listings.listed(primeEng.SessionName()) })
	}) {
		return
	}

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

// compressedReapTiming returns a watchdogTiming with a short discovery cycle.
// IdleCycles and OrphanGoneCycles keep their full values,
// so every case still needs the full run of consecutive cycles.
// ReapTimeout is short too, so a descendant that ignores SIGHUP is force-killed within a second.
func compressedReapTiming() watchdogTiming {
	return watchdogTiming{
		DiscoveryCycle:   100 * time.Millisecond,
		DiscoveryCeiling: 100 * time.Millisecond,
		IdleCycles:       watchdogHubIdleCycles,
		OrphanGoneCycles: watchdogOrphanGoneCycles,
		ReapTimeout:      time.Second,
	}
}

// reapSuccessWait bounds the waits for a session to go or to appear, for steps that expect to succeed.
// Each discovery cycle spawns tmux and git.
// A host whose security agent holds new process images stretches every cycle far past the compressed cadence,
// so a window derived from that cadence fails there.
// The waits poll, so a fast host returns as soon as the condition holds and never pays the bound.
const reapSuccessWait = 30 * time.Second

// reapForceKillGrace is the wait after a force-kill before the reap gives up on a straggler.
// It mirrors the engine's force-kill grace period, so keep the two equal.
const reapForceKillGrace = 5 * time.Second

// orphanWorktree removes worktreeRoot's directory from disk while its tmux session stays live on the hub socket.
// That leaves the state the reap exists to clean up: a live session whose worktree is gone.
func orphanWorktree(t *testing.T, worktreeRoot string) {
	t.Helper()
	if err := execkit.Command("rm", "-rf", worktreeRoot).Run(); err != nil {
		t.Fatalf("orphanWorktree: rm -rf %s: %v", worktreeRoot, err)
	}
}

// reapListPanePIDs lists session's live #{pane_pid} values by querying tmux directly.
// A case uses it to snapshot a session's pane process pids independently of the engine under test.
func reapListPanePIDs(t *testing.T, tmuxPath, socket, session string) []int {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "list-panes", "-s", "-t", "="+session+":", "-F", "#{pane_pid}").Output()
	if err != nil {
		return nil
	}
	var pids []int
	for _, field := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			continue
		}
		pids = append(pids, pid)
	}
	return pids
}

// waitProcessGone polls until pid is no longer alive, per proc.IsAlive.
// It fails the test if timeout elapses first.
// Use it to confirm a process exited, not only that its session disappeared.
func waitProcessGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	waitForCondition(t, timeout, func() bool {
		return !proc.IsAlive(pid)
	})
}

// startReapLoop starts runWatchdogLoop in the background against hubPath and tmuxPath.
// It returns its cancel func plus a channel receiving its return error once it stops.
func startReapLoop(hubPath, tmuxPath, shellPath string, timing watchdogTiming) (context.CancelFunc, chan error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runWatchdogLoop(ctx, hubPath, tmuxPath, shellPath, timing, reedengine.OpenFileWatch, reedengine.ListSessions, nil, nil)
	}()
	return cancel, done
}

// testWatchdogReapByExactName orphans a pair whose strand's process chain escapes the pane's process group.
// The first reap must end its session and every process of it, and leave the sibling's session alone.
// The sibling's session name extends the orphan's,
// so a kill target that matches by prefix instead of by exact name also takes the sibling down.
// The discovery loop must keep running through the reap.
// The pair's worktree is then restored and its session re-created under the identical name, and orphaned a second time.
// A second reap proves the first reap's in-flight mark was cleared on a later tick.
// Cancelling the loop must return promptly, whatever either reap's own budget.
func testWatchdogReapByExactName(t *testing.T) {
	t.Parallel()
	h := newRigHubAndServer(t)
	socket := reedengine.ServerName(h.Path)
	const orphanSlug = "reap-orphan"
	const siblingSlug = orphanSlug + "-sibling"
	hubforge.AddPair(t, h, orphanSlug)
	hubforge.AddPair(t, h, siblingSlug)
	orphanRoot := h.PairCodeWorktree(orphanSlug)
	siblingEng := watchdogIntegrationEngine(t, h.PairCodeWorktree(siblingSlug))
	orphanEng := watchdogIntegrationEngine(t, orphanRoot)
	tmuxPath := orphanEng.TmuxPath()
	orphanSession := orphanEng.SessionName()
	siblingSession := siblingEng.SessionName()

	dir := t.TempDir()
	rootFile := filepath.Join(dir, "root.pid")
	childFile := filepath.Join(dir, "child.pid")
	grandchildFile := filepath.Join(dir, "grandchild.pid")
	script := reapDescendantScript(t, dir, rootFile, childFile, grandchildFile)
	if _, err := orphanEng.AddStrand(reedengine.AddSpec{Cmd: script, Display: render.Display{Anchor: render.AnchorOwnWindow}}); err != nil {
		t.Fatalf("AddStrand(descendant script): %v", err)
	}
	childPID := readPIDFile(t, childFile)
	grandchildPID := readPIDFile(t, grandchildFile)
	if !proc.IsAlive(childPID) || !proc.IsAlive(grandchildPID) {
		t.Fatalf("pane child pid %d or its descendant pid %d not alive before reap", childPID, grandchildPID)
	}
	rootPIDs := reapListPanePIDs(t, tmuxPath, socket, orphanSession)
	if len(rootPIDs) == 0 {
		t.Fatalf("reapListPanePIDs(%s) before reap = empty; want at least one live pane pid", orphanSession)
	}

	// Renamed aside, not removed: the worktree is restored with its git worktree admin data untouched.
	// That lets the second reap orphan it again under the identical session name.
	restore := renameWorktreeAway(t, orphanRoot)

	// The shell path is empty on purpose:
	// the reap must still end every pane process, and the descendant closure on Linux reads no shell.
	timing := compressedReapTiming()
	cancel, loopDone := startReapLoop(h.Path, tmuxPath, "", timing)
	defer cancel()

	dispatchStart := time.Now()
	waitForCondition(t, reapSuccessWait, func() bool {
		return !sessionListed(tmuxPath, socket, orphanSession)
	})

	// The pane roots and the setsid descendants, which never get kill-session's hangup, are confirmed exited.
	// The descendant closure is computed before the kill.
	// One computed after kill-session collapses to the pane roots and leaves them alive for good.
	// A resistant descendant survives the reap for at most timing.ReapTimeout plus reapForceKillGrace.
	goneWithin := timing.ReapTimeout + reapForceKillGrace + 5*time.Second
	for _, pid := range append(rootPIDs, childPID, grandchildPID) {
		waitProcessGone(t, pid, goneWithin)
	}
	if !sessionListed(tmuxPath, socket, siblingSession) {
		t.Errorf("sibling session %s did not survive the orphan's reap; want it still listed", siblingSession)
	}
	select {
	case err := <-loopDone:
		t.Fatalf("runWatchdogLoop exited during the reap (err=%v); want it still running", err)
	default:
	}

	// Re-create a session under the same orphan name, against the still-running loop, and orphan it again.
	// A second reap succeeding proves the first reap's in-flight entry was cleared on a later tick.
	restore()
	secondEng := watchdogIntegrationEngine(t, orphanRoot)
	if secondEng.SessionName() != orphanSession {
		t.Fatalf("re-created session name = %q, want %q (same worktree, same session identity)", secondEng.SessionName(), orphanSession)
	}
	orphanWorktree(t, orphanRoot)
	waitForCondition(t, reapSuccessWait, func() bool {
		return !sessionListed(tmuxPath, socket, orphanSession)
	})
	if !sessionListed(tmuxPath, socket, siblingSession) {
		t.Errorf("sibling session %s did not survive the second reap; want it still listed", siblingSession)
	}

	// The loop's select observes ctx.Done() on its next iteration, even while a reap is in flight.
	// Cancelling therefore returns in a small fraction of either reap's graceful-plus-force budget.
	cancelDeadline := 5 * time.Second
	cancel()
	select {
	case <-loopDone:
	case <-time.After(cancelDeadline):
		t.Fatalf("runWatchdogLoop did not return within %s of cancel (first dispatch was %s earlier); want cancellation independent of either reap's own budget", cancelDeadline, time.Since(dispatchStart))
	}
}

// writeReapScript writes a small executable bash script to path, failing the test on error.
func writeReapScript(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("writeReapScript(%s): %v", path, err)
	}
}

// reapDescendantScript builds, on disk under dir, a three-level process chain.
// It returns an AddSpec.Cmd that launches the chain.
// The pane's own process is the root.
// The pane child is a process detached into its own session via setsid.
// The grandchild, a descendant of the pane child, is forked by that child in turn.
// Each level writes its own pid to its own file via "echo $$" as its first act.
//
// setsid makes this prove the wait-then-force-kill sequence rather than an ordinary hangup.
// A plain backgrounded job stays in the pane's process group,
// and the SIGHUP that tmux's kill-session sends to that group kills it,
// so this case would pass even with a reordered implementation that computes the descendant closure after the kill.
// A brand-new session makes the child and, through it, the grandchild immune to that group signal,
// so they survive the pane's death the way an orphaned agent descendant would.
// Only the explicit descendant-closure kill reaps them.
//
// setsid runs from its own non-interactive script file, level1.sh calling level1b.sh,
// so the fork does not run inline in the pane's interactive shell.
// There, an inline foreground fork can already be a process-group leader, and setsid() fails with EPERM.
// setsid then takes its fallback double-fork path and exits its immediate child right away.
// A plain "bash <file>" invocation with job control off never assigns the forked setsid call its own process group.
// So setsid() succeeds directly, and every level stays exactly one real process, with no premature exit.
func reapDescendantScript(t *testing.T, dir, rootFile, childFile, grandchildFile string) string {
	t.Helper()

	level2 := filepath.Join(dir, "level2.sh")
	level1b := filepath.Join(dir, "level1b.sh")
	level1 := filepath.Join(dir, "level1.sh")
	level0 := filepath.Join(dir, "level0.sh")

	writeReapScript(t, level2, fmt.Sprintf("#!/bin/bash\necho $$ > %s\nsleep 300\n", grandchildFile))
	writeReapScript(t, level1b, fmt.Sprintf("#!/bin/bash\necho $$ > %s\nbash %s &\nGPID=$!\nwait $GPID\n", childFile, level2))
	writeReapScript(t, level1, fmt.Sprintf("#!/bin/bash\nsetsid bash %s &\nCPID=$!\nwait $CPID\n", level1b))
	writeReapScript(t, level0, fmt.Sprintf("#!/bin/bash\necho $$ > %s\nbash %s\n", rootFile, level1))

	return "bash " + level0
}

// readPIDFile reads the int pid that a script's "echo $$ > file" step wrote to path.
// The pane's shell writes that file asynchronously after AddStrand returns, so this waits for it to appear.
func readPIDFile(t *testing.T, path string) int {
	t.Helper()
	var pid int
	waitForCondition(t, 10*time.Second, func() bool {
		out, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		trimmed := strings.TrimSpace(string(out))
		if trimmed == "" {
			return false
		}
		parsed, err := strconv.Atoi(trimmed)
		if err != nil {
			return false
		}
		pid = parsed
		return true
	})
	return pid
}

// renameWorktreeAway moves worktreeRoot's directory aside, so the worktree reads as gone at its original path.
// It returns a restore func that moves the directory back to that exact path.
// The git worktree admin data is left untouched throughout, so the restored worktree is intact.
func renameWorktreeAway(t *testing.T, worktreeRoot string) func() {
	t.Helper()
	backup := worktreeRoot + ".reap-backup"
	if err := os.Rename(worktreeRoot, backup); err != nil {
		t.Fatalf("renameWorktreeAway: rename %s aside: %v", worktreeRoot, err)
	}
	return func() {
		t.Helper()
		if err := os.Rename(backup, worktreeRoot); err != nil {
			t.Fatalf("renameWorktreeAway: restore %s: %v", worktreeRoot, err)
		}
	}
}
