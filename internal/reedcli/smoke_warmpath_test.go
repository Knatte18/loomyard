// smoke_warmpath_test.go covers `reed add` and `reed attach` against a live session that holds at least one pane.
// On that path neither command reconciles, applies the layout, or calls SaveState.
// It adds no config validation.
// Their only extra work is the tmux list-panes and has-session queries the warm path needs.
// The scenario boots the session explicitly first,
// so the self-healing pre-flight under test takes its early return rather than its delegate-to-boot branch.
// It also drives the interactive terminal handover of `attach` inside a harness pane.

package reedcli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// writeReedConfigWithOverride writes the reed config for worktree from the full config template.
// Exactly one key's value is replaced, and the file lands at the path the config engine resolves for the reed module.
// A single-key fragment would fail LoadOrTemplate's key-completeness check, so the whole template is written.
func writeReedConfigWithOverride(t *testing.T, worktree, key, value string) {
	t.Helper()
	lines := strings.Split(reedengine.ConfigTemplate(), "\n")
	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, key+":") {
			indent := line[:len(line)-len(trimmed)]
			lines[i] = indent + key + ": " + value
			replaced = true
			break
		}
	}
	if !replaced {
		t.Fatalf("reed config template has no %q key to override", key)
	}

	configDir := configengine.ConfigDir(worktree)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", configDir, err)
	}
	configFile := configengine.ConfigFile(worktree, "reed")
	if err := os.WriteFile(configFile, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatalf("write %s: %v", configFile, err)
	}
}

// TestSmokeAttach runs the warm-path and terminal-handover claims of `attach` against one hub.
// Its prime worktree is brought up once with two strands, the last of which prints a marker,
// so each step reuses that live session instead of building its own hub and server.
// The steps run in a fixed order:
// each leaves the session up with the strands' state intact for the next step, except the last, which tears it down.
// The scenario calls t.Parallel but no step does, because every step shares the one hub and session.
func TestSmokeAttach(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := tmuxBinaryPath(t)
	lymExe := lymbin.Build(t)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	worktree := h.PrimeWorktree()
	deferHubRelease(t, worktree)
	stopHubPushersOnCleanup(t, h.Path)
	socket := reedengine.ServerName(h.Path)
	tmuxkit.KillOnCleanup(t, tmuxPath, socket)
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.ExecuteIn(Command(), worktree, &buf, []string{"down"})
	})

	mustRunReed(t, worktree, "up")
	addStrandIn(t, worktree, smokeReapLaunchCmd(), "--name", "warm-strand")
	addStrandIn(t, worktree, smokeMarkerLaunchCmd("ATTACH-MARKER-ALPHA"), "--name", "amarker")

	session := reedengine.SessionName(worktree)
	statePath := filepath.Join(worktree, ".lym", "reed.json")

	// WarmAttachWritesNoStateAndReapsNoPane pins that a warm attach leaves .lym/reed.json untouched.
	// Its modification time and bytes are identical afterward, and an untracked pane stays alive.
	// The pane is created directly through the multiplexer, as an operator's hand-split does, while the session is up.
	// This step fails if the pre-flight is ever routed back through the boot path:
	// upLocked's tail reaches planReconcile, which adds every live non-exempt pane to its kill list once Selvage is alive.
	// It leaves the foreign pane in the session for the steps after it.
	if !t.Run("WarmAttachWritesNoStateAndReapsNoPane", func(t *testing.T) {
		foreign := splitForeignPane(t, tmuxPath, socket, session)
		before, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatalf("read %s: %v", statePath, err)
		}
		beforeInfo, err := os.Stat(statePath)
		if err != nil {
			t.Fatalf("stat %s: %v", statePath, err)
		}

		runReedCLINoFatal(t, lymExe, worktree, 30*time.Second, "reed", "attach")

		after, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatalf("read %s after warm attach: %v", statePath, err)
		}
		afterInfo, err := os.Stat(statePath)
		if err != nil {
			t.Fatalf("stat %s after warm attach: %v", statePath, err)
		}
		if !bytes.Equal(before, after) {
			t.Errorf("reed.json bytes changed after a warm attach; want it untouched (a warm attach must SaveState nothing)")
		}
		if !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
			t.Errorf("reed.json mtime changed after a warm attach (%s -> %s); want it untouched", beforeInfo.ModTime(), afterInfo.ModTime())
		}
		if !paneLiveOnSession(listPaneLines(t, tmuxPath, socket, session), foreign) {
			t.Errorf("foreign pane %s not alive after a warm attach; want it untouched -- a warm attach must never reconcile", foreign)
		}
	}) {
		return
	}

	// WarmAttachStillRefusesOnAnUnreadableStateFile pins that a warm attach aborts on an unparseable .lym/reed.json.
	// The state file is made unparseable under a live session,
	// and the abort is the JSON envelope with the state loader's diagnosis.
	// This step fails if the Status call is ever dropped from attach's pre-flight:
	// EnsureSession's own early return reads no state at all.
	// It restores the state file afterwards, so the steps after it find the strands' state intact.
	if !t.Run("WarmAttachStillRefusesOnAnUnreadableStateFile", func(t *testing.T) {
		original, err := os.ReadFile(statePath)
		if err != nil {
			t.Fatalf("read %s: %v", statePath, err)
		}
		if err := os.WriteFile(statePath, []byte(`{"socket":"lym-x","strands":[{"gu`), 0o600); err != nil {
			t.Fatalf("truncate %s: %v", statePath, err)
		}
		t.Cleanup(func() {
			if err := os.WriteFile(statePath, original, 0o600); err != nil {
				t.Errorf("restore %s: %v", statePath, err)
			}
		})

		var attachOut bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), worktree, &attachOut, []string{"attach"}); code == 0 {
			t.Fatalf("warm attach with an unreadable reed.json = 0; want a failure, output: %s", attachOut.String())
		}
		// Without Status's diagnosis attach would fail later, on the terminal handover, so the wording tells the two apart.
		unreadable := envelopeError(t, attachOut.Bytes())
		for _, want := range []string{"unreadable", "reed.json", "lym reed down"} {
			if !strings.Contains(unreadable, want) {
				t.Errorf("warm attach error = %s; want it to contain %q (Status's state-loader diagnosis)", unreadable, want)
			}
		}
	}) {
		return
	}

	// AttachRendersInsideHarnessPane drives the interactive terminal handover of `lym reed attach`.
	// It runs inside a private harness tmux server whose pane starts in the worktree,
	// so the attach command it runs resolves that worktree.
	if !t.Run("AttachRendersInsideHarnessPane", func(t *testing.T) {
		shellPath := harnessShellBinaryPath(t)
		harness := tmuxkit.Socket(t, tmuxPath)
		if err := exec.Command(tmuxPath, "-L", harness, "new-session", "-d", "-s", "h", "-c", worktree, "-x", "140", "-y", "42",
			shellPath).Run(); err != nil {
			t.Fatalf("boot harness server: %v", err)
		}
		t.Cleanup(func() {
			reapHarnessServer(t, tmuxPath, harness)
		})
		waitSessionUp(t, tmuxPath, harness, "h")

		harnessPane := harnessOnlyPaneID(t, tmuxPath, harness, "h")
		sendKeysLine(t, tmuxPath, harness, harnessPane, smokeAttachInvokeLine(lymExe))
		pollPaneContains(t, tmuxPath, harness, harnessPane, "ATTACH-MARKER-ALPHA", 20*time.Second)

		// On Unix the attach replaces the lym process with tmux,
		// so the pane's foreground command is tmux and no lym parent is left waiting.
		if runtime.GOOS != "windows" {
			command, err := exec.Command(tmuxPath, "-L", harness, "display-message", "-p", "-t", harnessPane, "#{pane_current_command}").Output()
			if err != nil {
				t.Fatalf("read the harness pane's current command: %v", err)
			}
			if got := strings.TrimSpace(string(command)); !strings.HasPrefix(got, "tmux") {
				t.Errorf("harness pane's current command = %q; want tmux, the attach having replaced the lym process", got)
			}
		}

		if err := exec.Command(tmuxPath, "-L", harness, "send-keys", "-t", harnessPane, "C-b", "d").Run(); err != nil {
			t.Fatalf("send detach keys: %v", err)
		}
		pollPaneContains(t, tmuxPath, harness, harnessPane, "ATTACH-EXIT:0", 15*time.Second)

		if !sessionAlive(tmuxPath, socket, session) {
			t.Errorf("reed session %s gone after detach", session)
		}
	}) {
		return
	}

	// WarmAttachSurvivesAConfigErrorButColdStillRefuses pins that the liveness probe runs before config validation.
	// With the session up, an invalid mouse value in this worktree's reed config must not make attach refuse.
	// The cold direction is asserted too: with no session up, the identical bad config must still fire the same error.
	// Together the two pin that EnsureSession's early return is what skips validation, not a weakened check.
	// It ends by bringing the session down.
	t.Run("WarmAttachSurvivesAConfigErrorButColdStillRefuses", func(t *testing.T) {
		writeReedConfigWithOverride(t, worktree, "mouse", "sideways")

		warmOutput := runReedCLINoFatal(t, lymExe, worktree, 30*time.Second, "reed", "attach")
		if strings.Contains(warmOutput, "invalid mouse value") {
			t.Errorf("warm attach output = %q; want it NOT to refuse with the config error -- the liveness probe must precede the boot path's validation block for an already-live session", warmOutput)
		}

		mustRunReed(t, worktree, "down")

		var coldOut bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), worktree, &coldOut, []string{"attach"}); code == 0 {
			t.Fatalf("cold attach with the same bad config = 0; want a refusal, output: %s", coldOut.String())
		}
		refusal := envelopeError(t, coldOut.Bytes())
		if !strings.Contains(refusal, "invalid mouse value") {
			t.Errorf("cold attach error = %s; want it to contain the config error -- the same bad config must still refuse a boot that has to validate it", refusal)
		}
	})
}
