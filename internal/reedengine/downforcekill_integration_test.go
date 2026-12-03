//go:build !windows

// downforcekill_integration_test.go pins that Down force-kills the pane children a real tmux's hangup leaves running.
// POSIX-only: the payload needs a shell-level SIGHUP trap, which has no Windows equivalent.

package reedengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// forceKillReapTimeout is the reap timeout the force-kill test gives Down in place of the production one.
// The payload forks its late child as the hangup lands, well inside this window.
const forceKillReapTimeout = 1500 * time.Millisecond

// TestDown_ForceKillsHangupImmunePaneChildren pins that Down force-kills a pane child that survives the hangup.
// The payload runs a descendant that catches SIGHUP, so only Down's force-kill can reap it;
// Down must block until it is gone.
// On the hangup that descendant forks a late child that ignores SIGHUP.
// A pane shell does the same when down lands just after a strand's command was typed.
// The late child starts after Down's snapshot of the pane subtrees.
// Only the reap of the pane session's remaining members reaches it.
func TestDown_ForceKillsHangupImmunePaneChildren(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newColdScratchEngine(t)
	shortenWaits(e)
	e.reapTimeout = forceKillReapTimeout

	dir := t.TempDir()
	readyFile := filepath.Join(dir, "ready")
	lateFile := filepath.Join(dir, "late.pid")
	script := filepath.Join(dir, "immune.sh")
	// The handler ignores SIGHUP from then on, so the late child it forks inherits the ignore.
	// The first sleep keeps wait blocked until the hangup; the late child keeps it blocked after.
	// The immune shell records its own pid, so the test names it without asking the code under test.
	body := fmt.Sprintf("trap 'trap \"\" HUP; sleep 300 & echo $! > %s' HUP\necho $$ > %s\nsleep 300 &\nwhile :; do wait; done\n", lateFile, readyFile)
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		t.Fatalf("write the payload script: %v", err)
	}
	// exec on the outer sleep keeps the immune shell's parent pid stable,
	// so the immune shell stays inside the pane's descendant closure Down snapshots.
	if _, err := e.AddStrand(AddSpec{
		NameOverride: "immune",
		Cmd:          fmt.Sprintf("bash -c 'bash %s & exec sleep 300'", script),
		Display:      render.Display{Anchor: render.AnchorOwnWindow},
	}); err != nil {
		t.Fatalf("AddStrand(immune) = %v, want nil", err)
	}
	// Without this wait, Down can land before the pane shell runs the payload at all,
	// and the test passes with nothing immune to reap.
	// The redirect creates the file before the pid is written, so wait for a whole pid rather than for the file.
	var immunePID int
	waitUntil(t, 10*time.Second, "the payload records its pid", func() bool {
		raw, err := os.ReadFile(readyFile)
		if err != nil {
			return false
		}
		immunePID, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil && immunePID > 0
	})

	pids := e.paneProcessTreePIDsLocked()
	if len(pids) == 0 {
		t.Fatalf("the session reported no pane process subtree")
	}
	if !proc.IsAlive(immunePID) {
		t.Fatalf("hangup-immune shell pid %d not running before Down", immunePID)
	}
	if _, err := os.Stat(lateFile); err == nil {
		t.Fatalf("late child already forked before Down; want it forked on the hangup, after Down's snapshot")
	}

	if _, err := e.Down(); err != nil {
		t.Fatalf("Down() = %v, want nil", err)
	}
	if proc.IsAlive(immunePID) {
		t.Errorf("hangup-immune shell pid %d still running after Down returned; want it force-killed", immunePID)
	}
	for _, pid := range pids {
		if proc.IsAlive(pid) {
			t.Errorf("pane subtree pid %d still running after Down returned; want it force-killed", pid)
		}
	}
	raw, err := os.ReadFile(lateFile)
	if err != nil {
		t.Fatalf("read the late child's pid: %v; want the immune shell to have forked it on the hangup", err)
	}
	latePID, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("parse the late child's pid %q: %v", raw, err)
	}
	if proc.IsAlive(latePID) {
		t.Errorf("late pane session member pid %d still running after Down returned; want it reaped beyond the snapshot", latePID)
	}
}
