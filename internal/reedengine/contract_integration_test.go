// contract_integration_test.go pins the psmux/tmux wire contract against the real binary that LoadConfig resolves.
// It catches drift in that binary, and the same assertions run unchanged against whichever binary is configured.
// The test skips when that binary is absent.
// It is separate from the agent-driven SANDBOX-REED-SUITE, which drives a real hub through the CLI.
// This test pins the narrower wire contract in isolation.
// It uses its own scratch socket, so it never collides with a real hub server.

package reedengine

import (
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestMultiplexerContract validates the multiplexer wire contract against a real binary.
func TestMultiplexerContract(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmpDir := t.TempDir()
	seedReedConfig(t, tmpDir)

	cfg, err := LoadConfig(configengine.Dirs{Anchor: tmpDir}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	// The test validates whatever binary is configured, so an absent binary means nothing to validate, not a failure.
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}

	socket := tmuxkit.Socket(t, cfg.Tmux)

	session := "contract-session"
	reed := NewTmuxCmd(cfg.Tmux, socket)

	// new-session matches the shape ensureServerAndSessionLocked spawns: -x/-y sizing and a real shell command.
	// The session and socket are scratch ones this test owns exclusively.
	if err := reed.run("new-session", "-d", "-s", session, "-x", "80", "-y", "24", cfg.Shell); err != nil {
		t.Fatalf("new-session: %v", err)
	}

	// remain-on-exit keeps a pane after its command exits, so the dead-pane assertion below can read it.
	// Production sets it at boot in lifecycle.go.
	// This scratch session boots without ensureServerAndSessionLocked, so the test sets it too.
	if err := reed.run("set-option", "-g", "remain-on-exit", "on"); err != nil {
		t.Fatalf("set-option remain-on-exit: %v", err)
	}

	// has-session: the subcommand hasSession wraps.
	up, err := reed.hasSession(session)
	if err != nil {
		t.Fatalf("has-session: %v", err)
	}
	if !up {
		t.Fatal("has-session reported the freshly created session absent")
	}

	// (a) pins the exact list-panes -F output shape and its parsePaneList parse.
	// The raw format string is called directly, not through listPanes.
	// Drift in the literal itself fails here, not only in parsePaneList's tolerance of the output.
	const paneFormat = "#{pane_id} #{pane_dead} #{pane_top} #{pane_width} #{pane_height} #{pane_pid}"
	rawOut, err := reed.output("list-panes", "-t", session, "-F", paneFormat)
	if err != nil {
		t.Fatalf("list-panes: %v", err)
	}
	rawLines := strings.Split(strings.TrimSpace(rawOut), "\n")
	if len(rawLines) != 1 {
		t.Fatalf("list-panes -F %q = %d line(s), want exactly 1 for a freshly created session:\n%s", paneFormat, len(rawLines), rawOut)
	}
	if fields := strings.Fields(rawLines[0]); len(fields) != 6 {
		t.Fatalf("list-panes line %q has %d field(s), want 6 (#{pane_id} #{pane_dead} #{pane_top} #{pane_width} #{pane_height} #{pane_pid})", rawLines[0], len(fields))
	}

	parsed, err := parsePaneList(rawOut)
	if err != nil {
		t.Fatalf("parsePaneList(%q): %v", rawOut, err)
	}
	if len(parsed) != 1 {
		t.Fatalf("parsePaneList(%q) = %d pane(s), want 1", rawOut, len(parsed))
	}
	initialPane := parsed[0]
	if initialPane.Dead {
		t.Errorf("initial pane reports Dead = true, want false (freshly created pane's command has not exited)")
	}
	if initialPane.Width != 80 || initialPane.Height != 24 {
		t.Errorf("initial pane size = %dx%d, want 80x24 (the -x/-y new-session args)", initialPane.Width, initialPane.Height)
	}
	if initialPane.PID <= 0 {
		t.Errorf("initial pane PID = %d, want a positive OS pid", initialPane.PID)
	}

	// listPanes (overlay.go) wraps the same format string and parser, so its result matches the raw parse above.
	viaListPanes, err := reed.listPanes(exactSessionWindowTarget(session))
	if err != nil {
		t.Fatalf("listPanes: %v", err)
	}
	if len(viaListPanes) != 1 || viaListPanes[0].ID != initialPane.ID {
		t.Errorf("listPanes() = %+v, want a single pane matching the raw parse %+v", viaListPanes, initialPane)
	}

	// pwsh takes a moment to print its first prompt, and keys sent before then reach a shell that is not yet listening.
	// Poll until the pane has output before driving it, rather than sleep for a fixed time.
	waitUntil(t, 15*time.Second, "initial pane never produced a prompt", func() bool {
		out, err := reed.output("capture-pane", "-p", "-t", initialPane.ID)
		return err == nil && strings.TrimSpace(out) != ""
	})

	// (c) send-keys -l with a leading-dash payload: psmux/tmux parses a bare '-'-prefixed literal as flags and drops it.
	// sendKeysLiteralArg's one-space prefix must carry the payload through to the pane verbatim.
	// The payload is typed without a trailing Enter, so this checks delivery, not shell execution.
	const dashPayload = "-contract-dash-marker"
	if err := reed.run("send-keys", "-t", initialPane.ID, "-l", sendKeysLiteralArg(dashPayload)); err != nil {
		t.Fatalf("send-keys -l %q: %v", dashPayload, err)
	}
	// capture-pane wraps output at the 80-column pane width, which can split the payload word across a line break.
	// A long cwd in the prompt can push the wrap point mid-word.
	// Stripping embedded newlines before matching rejoins any such wrap.
	// The assertion checks delivery, not terminal line-wrapping.
	var lastCapture string
	waitUntil(t, 10*time.Second, fmt.Sprintf("capture-pane never showed the literal payload %q", dashPayload), func() bool {
		out, err := reed.output("capture-pane", "-p", "-t", initialPane.ID)
		if err != nil {
			return false
		}
		lastCapture = out
		return strings.Contains(strings.ReplaceAll(out, "\n", ""), dashPayload)
	})
	if !strings.Contains(strings.ReplaceAll(lastCapture, "\n", ""), dashPayload) {
		t.Errorf("capture-pane after send-keys -l %q = %q, want it to contain the literal payload (leading-dash bug not worked around)", dashPayload, lastCapture)
	}
	// Clear the typed-but-not-submitted line before the pane is reused below.
	if err := reed.run("send-keys", "-t", initialPane.ID, "C-c"); err != nil {
		t.Fatalf("send-keys C-c: %v", err)
	}

	// (b) split-window: the raw split the wire contract must honour.
	// launchStrandLocked creates every pane through new-window.
	splitOut, err := reed.output("split-window", "-t", initialPane.ID, "-P", "-F", "#{pane_id}")
	if err != nil {
		t.Fatalf("split-window: %v", err)
	}
	secondPaneID := strings.TrimSpace(splitOut)
	if secondPaneID == "" || secondPaneID == initialPane.ID {
		t.Fatalf("split-window -P -F #{pane_id} = %q, want a new, distinct pane id (target %s)", splitOut, initialPane.ID)
	}

	// (c) select-layout succeeds against the live pane set.
	// A built-in tmux/psmux layout keyword is enough:
	// the check only needs to show the subcommand works against a live two-pane session.
	if err := reed.run("select-layout", "-t", session, "even-vertical"); err != nil {
		t.Fatalf("select-layout: %v", err)
	}

	if err := reed.run("select-pane", "-t", secondPaneID); err != nil {
		t.Fatalf("select-pane: %v", err)
	}

	// set-hook and resize-pane are optional wire surface: they are left out of requiredSubcommands,
	// so this section documents their semantics instead of gating the capability probe on them.
	// It pins two wire behaviours that the resize-pin hook in windowsize.go relies on and no unit test can reach:
	// array independence across set-hook -u, set-hook and set-hook -a,
	// and a window-resized hook firing after tmux has already resized the layout.
	windowTarget := exactSessionWindowTarget(session)

	// set-hook -u followed by set-hook and set-hook -a yields independent array entries.
	// Entry [0] names a pane id that no session on this socket owns.
	// The live-firing half below can assert that its failure does not take entry [1] down with it.
	if err := reed.run("set-hook", "-u", "-w", "-t", windowTarget, "window-resized"); err != nil {
		t.Fatalf("set-hook -u -w -t %q window-resized: %v", windowTarget, err)
	}
	if err := reed.run("set-hook", "-w", "-t", windowTarget, "window-resized", "resize-pane -t %99 -y 1"); err != nil {
		t.Fatalf("set-hook -w -t %q window-resized (entry [0]): %v", windowTarget, err)
	}
	if err := reed.run("set-hook", "-a", "-w", "-t", windowTarget, "window-resized", fmt.Sprintf("resize-pane -t %s -y 1", initialPane.ID)); err != nil {
		t.Fatalf("set-hook -a -w -t %q window-resized (entry [1]): %v", windowTarget, err)
	}

	// Read the array back: one line per entry, each naming its own pane id.
	// The readback shape is the one tmux 3.6 prints.
	hooksOut, err := reed.output("show-hooks", "-w", "-t", windowTarget)
	if err != nil {
		t.Fatalf("show-hooks -w -t %q: %v", windowTarget, err)
	}
	if !strings.Contains(hooksOut, "window-resized[0]") || !strings.Contains(hooksOut, "%99") {
		t.Errorf("show-hooks -w -t %q = %q, want a window-resized[0] line naming pane %%99", windowTarget, hooksOut)
	}
	if !strings.Contains(hooksOut, "window-resized[1]") || !strings.Contains(hooksOut, initialPane.ID) {
		t.Errorf("show-hooks -w -t %q = %q, want a window-resized[1] line naming pane %s", windowTarget, hooksOut, initialPane.ID)
	}

	// A window-resized hook fires after tmux has resized the layout,
	// so a resize-pane -y inside it survives the resize that triggered it,
	// and the dead entry [0] does not take entry [1] down with it.
	// window-size manual is required to make a detached session resizable at all.
	if err := reed.run("set-option", "-w", "-t", windowTarget, "window-size", "manual"); err != nil {
		t.Fatalf("set-option -w -t %q window-size manual: %v", windowTarget, err)
	}
	if err := reed.run("resize-window", "-t", windowTarget, "-x", "80", "-y", "60"); err != nil {
		t.Fatalf("resize-window -t %q -x 80 -y 60: %v", windowTarget, err)
	}
	waitUntil(t, 10*time.Second, "listPanes never reported the window fully laid out at 60 rows", func() bool {
		live, err := reed.listPanes(exactSessionWindowTarget(session))
		if err != nil {
			return false
		}
		maxBottom := 0
		for _, p := range live {
			if bottom := p.Top + p.Height; bottom > maxBottom {
				maxBottom = bottom
			}
		}
		return maxBottom == 60
	})
	afterResizeLive, err := reed.listPanes(exactSessionWindowTarget(session))
	if err != nil {
		t.Fatalf("listPanes after resize-window: %v", err)
	}
	var pinnedHeight int
	var pinnedFound bool
	for _, p := range afterResizeLive {
		if p.ID == initialPane.ID {
			pinnedHeight = p.Height
			pinnedFound = true
		}
	}
	if !pinnedFound {
		t.Fatalf("listPanes after resize-window = %+v, want pane %s still present", afterResizeLive, initialPane.ID)
	}
	if pinnedHeight != 1 {
		t.Errorf("pane %s height after resize-window = %d, want exactly 1 (the resize-pane -y entry [1] fired after tmux's own resize and pinned it)", initialPane.ID, pinnedHeight)
	}

	// Leave the window as the later steps expect it.
	// Clear the hook array, and drop the window-size override with the -u unset form.
	// Reading the prior value back and re-setting it would be the ad-hoc alternative.
	if err := reed.run("set-hook", "-u", "-w", "-t", windowTarget, "window-resized"); err != nil {
		t.Fatalf("set-hook -u -w -t %q window-resized (final clear): %v", windowTarget, err)
	}
	if err := reed.run("set-option", "-uw", "-t", windowTarget, "window-size"); err != nil {
		t.Fatalf("set-option -uw -t %q window-size (unset): %v", windowTarget, err)
	}

	// (b) list-sessions: distinguishes "no server" from "server up".
	sessionsOut, err := reed.output("list-sessions", "-F", "#{session_name}")
	if err != nil {
		t.Fatalf("list-sessions: %v", err)
	}
	if strings.TrimSpace(sessionsOut) != session {
		t.Errorf("list-sessions -F #{session_name} = %q, want %q", strings.TrimSpace(sessionsOut), session)
	}

	// (b) display-message: the #{pid} format variable names the server's OS pid that Down's process-exit wait needs.
	pidOut, err := reed.output("display-message", "-p", "-t", session, "#{pid}")
	if err != nil {
		t.Fatalf("display-message: %v", err)
	}
	if pid, err := strconv.Atoi(strings.TrimSpace(pidOut)); err != nil || pid <= 0 {
		t.Errorf("display-message -p #{pid} = %q, want a positive integer pid", pidOut)
	}

	// (c) remain-on-exit keeps a dead pane visible with pane_dead=1:
	// make the second pane's shell exit, then poll until list-panes reports it dead rather than absent.
	if err := reed.run("send-keys", "-t", secondPaneID, "-l", "exit"); err != nil {
		t.Fatalf("send-keys exit: %v", err)
	}
	if err := reed.run("send-keys", "-t", secondPaneID, "Enter"); err != nil {
		t.Fatalf("send-keys Enter: %v", err)
	}
	waitUntil(t, 10*time.Second, "second pane never reported dead under remain-on-exit", func() bool {
		live, err := reed.listPanes(exactSessionWindowTarget(session))
		if err != nil {
			return false
		}
		for _, p := range live {
			if p.ID == secondPaneID {
				return p.Dead
			}
		}
		// An absent pane, not merely a dead one, means remain-on-exit failed to keep the corpse visible,
		// so the poll treats it as not yet satisfied, and the deadline message covers both failure shapes.
		return false
	})

	if err := reed.run("kill-pane", "-t", secondPaneID); err != nil {
		t.Fatalf("kill-pane: %v", err)
	}
	live, err := reed.listPanes(exactSessionWindowTarget(session))
	if err != nil {
		t.Fatalf("list panes after kill-pane: %v", err)
	}
	for _, p := range live {
		if p.ID == secondPaneID {
			t.Errorf("pane %s still present after kill-pane", secondPaneID)
		}
	}

	// (b) kill-session: the scratch server is left running for t.Cleanup's kill-server to reap.
	if err := reed.run("kill-session", "-t", session); err != nil {
		t.Fatalf("kill-session: %v", err)
	}
	if stillUp, err := reed.hasSession(session); err == nil && stillUp {
		t.Errorf("has-session reports %q still present after kill-session", session)
	}
}

// TestExactSessionTargetsNeverPrefixMatchSiblings checks the exact-match target forms.
// They are "=<name>" for a session and "=<name>:" for its window.
// Each resolves only the named session on a real multiplexer.
// A bare -t name falls back to prefix matching when no session matches exactly.
// With sessions "repo" and "repo2" on one server, a bare kill-session -t repo after "repo" is gone kills "repo2",
// and a bare has-session -t repo reports "repo2" present.
// The test asserts that the exact forms resolve the named session while it exists,
// and that they error once it is gone without touching the sibling.
// It is the canary for a configured binary, such as psmux, that lacks the "=" target syntax.
func TestExactSessionTargetsNeverPrefixMatchSiblings(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmpDir := t.TempDir()
	seedReedConfig(t, tmpDir)

	cfg, err := LoadConfig(configengine.Dirs{Anchor: tmpDir}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}

	socket := tmuxkit.PackageServer(t, cfg.Tmux)
	// The sibling's name extends session's, so a prefix-match fallback would hit the sibling once session is gone.
	const session = "exact-target"
	const sibling = "exact-target2"
	reed := NewTmuxCmd(cfg.Tmux, socket)

	for _, name := range []string{session, sibling} {
		if err := reed.run("new-session", "-d", "-s", name, "-x", "80", "-y", "24", cfg.Shell); err != nil {
			t.Fatalf("new-session %s: %v", name, err)
		}
	}

	// While the exact-named session exists, both grammars resolve it.
	if up, err := reed.hasSession(session); err != nil || !up {
		t.Fatalf("hasSession(%q) = (%v, %v), want (true, nil) while it exists", session, up, err)
	}
	if _, err := reed.listPanes(exactSessionWindowTarget(session)); err != nil {
		t.Fatalf("listPanes(%q) via exact window target: %v", session, err)
	}
	if _, err := reed.output("display-message", "-p", "-t", exactSessionWindowTarget(session), "#{pid}"); err != nil {
		t.Fatalf("display-message -t %q: %v", exactSessionWindowTarget(session), err)
	}
	if err := reed.run("select-layout", "-t", exactSessionWindowTarget(session), "even-vertical"); err != nil {
		t.Fatalf("select-layout -t %q: %v", exactSessionWindowTarget(session), err)
	}

	// Kill the exact-named session, leaving only the prefix-sharing sibling.
	if err := reed.run("kill-session", "-t", exactSessionTarget(session)); err != nil {
		t.Fatalf("kill-session -t %q: %v", exactSessionTarget(session), err)
	}

	// The trap the "=" forms exist for: every exact-target probe must now
	// report the session ABSENT/ERROR rather than resolving the sibling.
	if up, err := reed.hasSession(session); err != nil || up {
		t.Fatalf("hasSession(%q) = (%v, %v) with only %q present, want (false, nil) — a true result means the target prefix-matched the sibling", session, up, err, sibling)
	}
	if _, err := reed.listPanes(exactSessionWindowTarget(session)); err == nil {
		t.Fatalf("listPanes(%q) succeeded with only %q present, want an error — success means the window target prefix-matched the sibling", session, sibling)
	}
	// The idempotent-down shape: a second kill-session against the gone
	// session must error, and above all must NOT kill the sibling.
	if err := reed.run("kill-session", "-t", exactSessionTarget(session)); err == nil {
		t.Errorf("kill-session -t %q succeeded with only %q present, want an error — success means it prefix-matched (and killed) the sibling", exactSessionTarget(session), sibling)
	}
	if up, err := reed.hasSession(sibling); err != nil || !up {
		t.Fatalf("hasSession(%q) = (%v, %v) after the re-kill, want (true, nil) — the sibling must survive every exact-target op against its prefix", sibling, up, err)
	}
}

// TestDisplayMessageDoesNotErrorForAnAbsentSession pins the wire-contract fact that the pane-generation
// guards rely on: display-message does not report an absent session as an error.
//
// Unlike has-session and list-panes, which exit 1 for a -t target naming no session, display-message
// exits 0 and expands every session-scoped format to empty while the server-global #{pid} still fills.
// It does not fall back to a current session when other sessions exist on the socket.
// The generation probe's absent-session case therefore surfaces as parsePaneGeneration's empty-field rejection.
// That rejection is load-bearing.
// Relaxing it would stop the still-running-orphan check from ever refusing.
// It would also let adoptPaneGenerationLocked clear every worktree's bindings on every op.
// The assertions below pair the raw wire answer with what parsePaneGeneration makes of it,
// so the connection cannot be broken from either end without a failure.
func TestDisplayMessageDoesNotErrorForAnAbsentSession(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmpDir := t.TempDir()
	seedReedConfig(t, tmpDir)

	cfg, err := LoadConfig(configengine.Dirs{Anchor: tmpDir}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}

	socket := tmuxkit.PackageServer(t, cfg.Tmux)
	const present = "absent-probe-present"
	const absent = "absent-probe-missing"
	reed := NewTmuxCmd(cfg.Tmux, socket)

	if err := reed.run("new-session", "-d", "-s", present, "-x", "80", "-y", "24", cfg.Shell); err != nil {
		t.Fatalf("new-session %s: %v", present, err)
	}

	// The present session answers a complete, parseable stamp.
	out, err := reed.output("display-message", "-p", "-t", exactSessionWindowTarget(present), paneGenerationFormat)
	if err != nil {
		t.Fatalf("display-message for the present session %q: %v", present, err)
	}
	presentGeneration, err := parsePaneGeneration(present, out)
	if err != nil {
		t.Fatalf("parsePaneGeneration(%q) for the present session: %v", out, err)
	}
	if !presentGeneration.Recorded() {
		t.Errorf("parsePaneGeneration(%q) = %+v; want a recorded generation", out, presentGeneration)
	}

	// The absent session answers with exit 0.
	// A tmux that errors here instead would make the probe's error path mean two different things.
	absentOut, err := reed.output("display-message", "-p", "-t", exactSessionWindowTarget(absent), paneGenerationFormat)
	if err != nil {
		t.Fatalf("display-message for the absent session %q = %v; want no error — the guards in generation.go are built on display-message NOT reporting absence as an error, and doc.go states that as a pinned contract", absent, err)
	}

	// It must not resolve to the one session that IS on the socket, which would make an absent
	// session indistinguishable from a live namesake.
	if strings.Contains(absentOut, presentGeneration.TmuxSessionID) {
		t.Errorf("display-message -t %q answered %q, which carries the present session's id %q; want the session-scoped fields empty — a fallback to a current session would let a gone session masquerade as a live one",
			exactSessionWindowTarget(absent), absentOut, presentGeneration.TmuxSessionID)
	}

	// And the empty-field answer must be what parsePaneGeneration rejects, since that rejection is
	// the only thing standing between "the session is gone" and a partial stamp reed would compare
	// against every future probe.
	if _, err := parsePaneGeneration(absent, absentOut); err == nil {
		t.Errorf("parsePaneGeneration(%q) for an absent session = nil error; want a rejection — the orphan check reads a probe failure as 'not identifiable', and a partial stamp accepted here would be compared as an identity", absentOut)
	}
}

// TestSessionNameRewriteIsSilentAndExactTargetsMissIt pins the wire-contract fact behind
// validateToldTmuxIdentity (server.go): tmux does not reject a session name containing '.' or ':'.
// It rewrites each to '_', creates the session under the rewritten name, and exits 0.
// That silence is the hazard.
// Every session target this package issues is the exact-match "=<name>" form,
// so the created session cannot be reached by the name that created it.
// The boot loop polls forever, the operator sees a timeout naming no cause,
// and the rewritten session is left on a shared per-hub server with no reed verb able to address it.
// A future tmux change would then fail a test rather than silently weakening the guard.
// It might be a hard rejection, a different substitute character, or a wider rewrite set.
func TestSessionNameRewriteIsSilentAndExactTargetsMissIt(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmpDir := t.TempDir()
	seedReedConfig(t, tmpDir)

	cfg, err := LoadConfig(configengine.Dirs{Anchor: tmpDir}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}

	socket := tmuxkit.PackageServer(t, cfg.Tmux)
	reed := NewTmuxCmd(cfg.Tmux, socket)

	tests := []struct {
		name      string
		requested string
		rewritten string
	}{
		{"dot", "rewrite-dot.v2", "rewrite-dot_v2"},
		{"colon", "rewrite-colon:v2", "rewrite-colon_v2"},
		// The vis-encode half of the same rewrite: a raw TAB becomes two literal characters, backslash and t, not '_'.
		// It is pinned so that a tmux which starts rejecting or re-encoding control characters fails here.
		{"tab", "rewrite-tab\tv2", `rewrite-tab\tv2`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// new-session SUCCEEDS: this is the silence the guard exists for.
			if err := reed.run("new-session", "-d", "-s", tt.requested, "-x", "80", "-y", "24", cfg.Shell); err != nil {
				t.Fatalf("new-session -s %q = %v; want nil — this test's premise is that tmux ACCEPTS the name rather than rejecting it", tt.requested, err)
			}

			// ...but under a different name than the one asked for.
			out, err := reed.output("list-sessions", "-F", "#{session_name}")
			if err != nil {
				t.Fatalf("list-sessions: %v", err)
			}
			names := strings.Fields(strings.TrimSpace(out))
			if !slices.Contains(names, tt.rewritten) {
				t.Fatalf("list-sessions = %v after new-session -s %q; want it to contain the rewritten name %q", names, tt.requested, tt.rewritten)
			}
			if slices.Contains(names, tt.requested) {
				t.Fatalf("list-sessions = %v; want the requested name %q ABSENT — if tmux stopped rewriting, validateToldTmuxIdentity's ban is now over-strict and must be revisited", names, tt.requested)
			}

			// The exact-match target this package always uses misses it as well.
			// So reed cannot tear the session down.
			if up, err := reed.hasSession(tt.requested); err != nil || up {
				t.Fatalf("hasSession(%q) = (%v, %v); want (false, nil) — an exact target must not resolve the rewritten session", tt.requested, up, err)
			}
			// Sessions are not killed per case: killing the last session on a socket takes the server down with it.
			// The next case's new-session would then race that asynchronous teardown ("server exited unexpectedly").
			// The package server's kill-server tears every case's session down together when the package ends.
		})
	}
}
