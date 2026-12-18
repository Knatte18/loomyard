// watchdogreap_integration_test.go holds the orphan-reap tier's live assertions as one TestWatchdogReap scenario.
// The scenario covers the reap end to end, healthy-sibling non-interference, and the reap's process half.
// It also covers loop liveness under a reap in flight, and a second reap of a re-created session.
// What the reap decides, which names to reap and when, is pinned over scripted inputs in watchdog_test.go.
//
// The scenario drives runWatchdogLoop directly, in-process, against a hub built through hubforge.
// The hub follows the hubforge Fabric-Fixture Invariant, and timings come from compressedReapTiming.
// It spawns no `lym reed watchdog` process of any kind.
// A live daemon spawn would re-exec the test binary under `go test`, which PATTERN-child-processes bars.
// suppressWatchdogSpawn exists to prevent that spawn.

package reedcli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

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

// TestWatchdogReap runs the reap claims against one hub whose prime worktree stays booted and healthy throughout.
// A pair worktree, booted with a strand whose process chain escapes the pane's process group, is orphaned.
// The first reap must end its session and every process of it, and leave the prime's session alone.
// The sibling's session name shares a prefix with the orphan's,
// so a kill target that matches by prefix instead of by exact name also takes the sibling down.
// The discovery loop must keep running through the reap.
// The pair's worktree is then restored and its session re-created under the identical name, and orphaned a second time.
// A second reap proves the first reap's in-flight mark was cleared on a later tick.
// Cancelling the loop must return promptly, whatever either reap's own budget.
// The scenario calls t.Parallel; its steps share the hub, its tmux server and the prime session, so they run in order.
func TestWatchdogReap(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	socket := reedengine.ServerName(h.Path)
	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	tmuxPath := watchdogIntegrationTmux(t, cfg)
	tmuxkit.KillOnCleanup(t, tmuxPath, socket)
	primeEng := watchdogIntegrationEngine(t, h.PrimeWorktree())

	hubforge.AddPair(t, h, "reap-orphan")
	orphanRoot := h.PairCodeWorktree("reap-orphan")
	orphanEng := watchdogIntegrationEngine(t, orphanRoot)
	orphanSession := orphanEng.SessionName()
	siblingSession := primeEng.SessionName()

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

	// The loop's select observes ctx.Done() on its next iteration, whether or not a reap is in flight,
	// so cancelling returns in a small fraction of either reap's graceful-plus-force budget.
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

// reapDescendantScript builds, on disk under dir, a three-level process chain and returns an
// AddSpec.Cmd that launches it: the pane's own process (root), a child detached into its own session
// via setsid (a pane child), and a grandchild that child forks in turn (a descendant of a pane
// child). Each level writes its own pid to its own file via "echo $$" as its first act.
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
