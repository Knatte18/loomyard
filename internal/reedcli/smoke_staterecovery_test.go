// smoke_staterecovery_test.go drives state-loss and recovery through the CLI, against a real tmux server.
// Two scenarios cover the ordinary operator and environment events that leave a reed.json out of step with its session.
// A reed.json outlives the session it was written for, as after a backup restore.
// A worktree is renamed while its session is up, as by a `mv`.
// A .lym directory is copied between two worktrees of one hub, as by a `cp -r`.
// They are not adversarial misuse, so they belong in the live suite rather than only in hermetic unit tests.
// The hermetic counterparts in reedengine (generation_test.go, strand_test.go) pin the decision each one rests on.
// This file pins the outcome an operator sees.

package reedcli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// statusStrandLive reports whether guid is live in the output of `status` run in cwd.
// It fails the test when the strand is missing from that report entirely.
func statusStrandLive(t *testing.T, cwd, guid string) (live bool, paneID string) {
	t.Helper()
	var out bytes.Buffer
	if code := clihelp.ExecuteIn(Command(), cwd, &out, []string{"status"}); code != 0 {
		t.Fatalf("status = %d; want 0, output: %s", code, out.String())
	}
	strand, ok := statusStrand(t, out.Bytes(), guid)
	if !ok {
		t.Fatalf("status missing strand %s: %s", guid, out.String())
	}
	live, _ = strand["live"].(bool)
	paneID, _ = strand["paneId"].(string)
	return live, paneID
}

// sessionNamesOnSocket returns the names of every session tmux lists on socket.
// An errored or empty list-sessions means no server: tmux exits 1 with "no server running".
// That yields no sessions, not a failure.
func sessionNamesOnSocket(t *testing.T, tmuxPath, socket string) []string {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "list-sessions", "-F", "#{session_name}").Output()
	if err != nil {
		return nil
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	return names
}

// envelopeError returns the "error" field of a one-line JSON output envelope.
// It returns the message reed produced, not its JSON-escaped rendering, so an assertion compares the real text.
func envelopeError(t *testing.T, envelope []byte) string {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal(envelope, &result); err != nil {
		t.Fatalf("parse output envelope %s: %v", envelope, err)
	}
	message, _ := result["error"].(string)
	if message == "" {
		t.Fatalf("output envelope %s carries no error message", envelope)
	}
	return message
}

// assertDiagnosticVerbsRefuseAndDepositNothing runs status, attach and add against cwd.
// cwd is a worktree whose reed.json names originalSession; a session still runs on socket under a different name.
// Each verb must refuse, name originalSession and the kill-session remedy, and never point at resume.
// It must also deposit no session under cwd's own session name, which is derivable but not yet created.
// status reaches the refusal directly through requireSessionLocked;
// attach and add reach it through their own self-healing boot path.
// Either way the refusal must fire before anything creates substrate.
func assertDiagnosticVerbsRefuseAndDepositNothing(t *testing.T, tmuxPath, cwd, socket, originalSession string) {
	t.Helper()
	ownSession := reedengine.SessionName(cwd)

	var out bytes.Buffer
	for _, verb := range [][]string{{"status"}, {"attach"}, {"add", "--cmd", smokeReapLaunchCmd(), "--name", "post-rename"}} {
		out.Reset()
		if code := clihelp.ExecuteIn(Command(), cwd, &out, verb); code == 0 {
			t.Fatalf("%v in %s = 0; want a failure naming the orphan session, output: %s", verb, cwd, out.String())
		}
		reported := out.String()
		for _, want := range []string{originalSession, "kill-session"} {
			if !strings.Contains(reported, want) {
				t.Errorf("%v error = %s; want it to name %q so the operator can act on it", verb, reported, want)
			}
		}
		// Resume refuses for the reason the message leaves out;
		// naming it as the remedy would send the operator back into that loop.
		if strings.Contains(reported, `run "lym reed resume"`) {
			t.Errorf("%v error = %s; want it NOT to point at resume, which refuses while %q is still running", verb, reported, originalSession)
		}

		// Both self-healing verbs, add and attach, reach a boot path before this refusal,
		// so each must still refuse before depositing any substrate under cwd's own session name.
		if sessionAlive(tmuxPath, socket, ownSession) {
			t.Errorf("%v in %s deposited a session %q on socket %s despite refusing; want the refusal to leave no residue", verb, cwd, ownSession, socket)
		}
	}
}

// TestSmokeStaleStateFile drives a stale reed.json through the CLI seam.
//
// Tmux pane ids are server-global and restart at %0 on every server rebirth.
// A reed.json restored over a later session incarnation names panes that exist and belong to something else.
// The file may be a backup, a resurrected untracked copy, or simply older than the running session.
// `lym reed status` must report the strand live:false, not live:true against the new session's bare initial shell.
// `lym reed resume` must rebuild the strand rather than answer resumed:0.
//
// The load-bearing assertions are that status reports live:false and that resume rebuilds the strand.
// Asserting only the first would pass for a fix that merely stops trusting the binding;
// such a fix leaves the strand unrestored.
func TestSmokeStaleStateFile(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := tmuxBinaryPath(t)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	tmuxkit.KillOnCleanup(t, tmuxPath, reedengine.ServerName(h.Path))
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.ExecuteIn(Command(), prime, &buf, []string{"down"})
	})
	primeStatePath := filepath.Join(prime, ".lym", "reed.json")

	mustRunReed(t, prime, "up")
	guid := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "generation-1")

	generationOne, err := os.ReadFile(primeStatePath)
	if err != nil {
		t.Fatalf("read %s: %v", primeStatePath, err)
	}

	// down + up is the ordinary route to a second incarnation: down kills the server, so the next
	// up's pane ids restart at %0 and collide with the ids generation 1 recorded.
	mustRunReed(t, prime, "down")
	mustRunReed(t, prime, "up")

	if err := os.WriteFile(primeStatePath, generationOne, 0o600); err != nil {
		t.Fatalf("restore %s: %v", primeStatePath, err)
	}

	live, paneID := statusStrandLive(t, prime, guid)
	if live {
		t.Errorf("status strand %s live = true on pane %q after a stale reed.json was restored; want false — that pane belongs to a different session incarnation", guid, paneID)
	}

	var resumeResult map[string]any
	if err := json.Unmarshal(mustRunReed(t, prime, "resume"), &resumeResult); err != nil {
		t.Fatalf("parse resume result: %v", err)
	}
	if dropped, ok := resumeResult["dropped"].(float64); !ok || dropped != 0 {
		t.Errorf("resume dropped = %v; want 0 present for a state with no done-when lists", resumeResult["dropped"])
	}
	if resumed, _ := resumeResult["resumed"].(float64); resumed < 1 {
		t.Errorf("resume resumed = %v; want at least 1 — the stale binding must not make resume skip a strand whose process is not running", resumeResult["resumed"])
	}

	if live, _ := statusStrandLive(t, prime, guid); !live {
		t.Errorf("status strand %s live = false after resume rebuilt it; want true", guid)
	}
}

// TestSmokeOrphanSession drives a session whose recorded worktree moved, through the CLI seam.
//
// The tmux session name derives from the worktree basename, while .lym travels with the directory.
// Renaming a worktree whose session is up leaves that session running under the old name.
// A .lym copied by hand between two worktrees of one hub records the same still-running session.
// The sibling worktrees are plain clones, not linked git worktrees, so they can be renamed:
// moving a linked worktree breaks its gitdir link, and lymcwd.Resolve would then fail for an unrelated reason.
//
// The steps run in order on one hub and one session, and the session survives every one until the last.
// Every non-booting verb refuses and names the still-running session and its kill-session remedy.
// None points at resume or up, which refuse with the same error.
// A refusal deposits no session of its own on the hub socket.
// A remove run where a copied reed.json carries another worktree's pane ids must never kill those panes.
// down reports the session it abandons and kills nothing.
// After a hand-copied .lym the recorded name belongs to a sibling worktree's live session,
// and reed cannot tell the two cases apart.
// The remedy the refusal names must clear it.
func TestSmokeOrphanSession(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := tmuxBinaryPath(t)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	tmuxkit.KillOnCleanup(t, tmuxPath, reedengine.ServerName(h.Path))

	original := materializeSibling(t, h, "before-rename")
	copied := materializeSibling(t, h, "copy-target")
	renamed := filepath.Join(h.Path, "after-rename")
	// Only the renamed path is released: deferHubRelease waits up to 100s for a directory to become renameable,
	// and the pre-rename path is gone by cleanup time.
	deferHubRelease(t, renamed)
	deferHubRelease(t, copied)

	mustRunReed(t, original, "up")
	socket, originalSession := socketAndSessionIn(t, original)
	t.Cleanup(func() {
		execkit.Command(tmuxPath, "-L", socket, "kill-session", "-t", "="+originalSession).Run()
		for _, worktree := range []string{renamed, copied, prime} {
			var buf bytes.Buffer
			clihelp.ExecuteIn(Command(), worktree, &buf, []string{"down"})
		}
	})
	guid := addStrandIn(t, original, smokeReapLaunchCmd(), "--name", "pre-rename")
	victimPane := paneIDForStrandIn(t, original, guid)

	// A hand-copied .lym directory: an operator moves it between worktrees of one hub while the original session is live.
	originalState, err := os.ReadFile(filepath.Join(original, ".lym", "reed.json"))
	if err != nil {
		t.Fatalf("read original state: %v", err)
	}
	copiedStatePath := filepath.Join(copied, ".lym", "reed.json")
	if err := os.MkdirAll(filepath.Dir(copiedStatePath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(copiedStatePath), err)
	}
	if err := os.WriteFile(copiedStatePath, originalState, 0o600); err != nil {
		t.Fatalf("write copied state to %s: %v", copiedStatePath, err)
	}
	if err := os.Rename(original, renamed); err != nil {
		t.Fatalf("rename %s -> %s: %v", original, renamed, err)
	}

	// DiagnosticVerbsNameTheOrphanSessionRatherThanPointingAtResume checks the foreign-session refusal for both routes in.
	// status refuses through requireSessionLocked;
	// attach and add refuse through the diagnosis their self-healing boot paths consult before anything creates substrate.
	// Resume refuses too, and the refusal must leave no residue:
	// a second session on the shared per-hub server is the stranded-substrate outcome reed refuses before creating.
	if !t.Run("DiagnosticVerbsNameTheOrphanSessionRatherThanPointingAtResume", func(t *testing.T) {
		assertDiagnosticVerbsRefuseAndDepositNothing(t, tmuxPath, renamed, socket, originalSession)
		assertDiagnosticVerbsRefuseAndDepositNothing(t, tmuxPath, copied, socket, originalSession)

		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), renamed, &out, []string{"resume"}); code == 0 {
			t.Fatalf("resume in the renamed worktree = 0; want a refusal — continuing double-launches every strand and orphans %q, output: %s", originalSession, out.String())
		}
		for _, want := range []string{originalSession, "kill-session"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("resume refusal = %s; want it to contain %q so the operator can act on it", out.String(), want)
			}
		}
		if names := sessionNamesOnSocket(t, tmuxPath, socket); len(names) != 1 || names[0] != originalSession {
			t.Errorf("sessions on socket %s = %v; want exactly [%s] — a refusal must not deposit a session of its own", socket, names, originalSession)
		}
	}) {
		return
	}

	// RemoveNeverKillsASiblingWorktreesPane is the regression guard for a persisted pane id spent as a tmux target.
	// The tmux socket is per hub and tmux pane ids are server-global.
	// So a reed.json carrying another worktree's pane ids addresses that worktree's live panes.
	// Removing a strand must never kill a pane it does not own: the sibling's process would die with it.
	// Remove may succeed or be refused here; destroying the victim's pane is the one unacceptable outcome.
	if !t.Run("RemoveNeverKillsASiblingWorktreesPane", func(t *testing.T) {
		mustRunReed(t, prime, "up")
		if err := os.WriteFile(filepath.Join(prime, ".lym", "reed.json"), originalState, 0o600); err != nil {
			t.Fatalf("write copied state to the prime: %v", err)
		}
		var out bytes.Buffer
		clihelp.ExecuteIn(Command(), prime, &out, []string{"remove", guid})

		if !sessionAlive(tmuxPath, socket, originalSession) {
			t.Fatalf("session %s died after a remove in another worktree", originalSession)
		}
		if panes := listPaneLines(t, tmuxPath, socket, originalSession); !paneLiveOnSession(panes, victimPane) {
			t.Errorf("victim pane %s is gone or dead after a remove in another worktree; panes=%v — a persisted pane id must never be spent as a tmux target outside its own session", victimPane, panes)
		}
	}) {
		return
	}

	// DownReportsTheSessionItAbandons is an end-to-end regression guard.
	// down loads no state, so it never reaches the foreign-session refusal.
	// That makes it the only lym-only escape from the refusal, and the one a tmux-less operator is steered toward.
	// The bug it guards against is down reporting {"ok":true,...} and deleting reed.json.
	// That leaves the recorded session and its strand process running with nothing on disk to name them.
	// The test asserts that down still succeeds, since it is the escape and it is idempotent;
	// that the envelope names the abandoned session; and that down does not kill it.
	if !t.Run("DownReportsTheSessionItAbandons", func(t *testing.T) {
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), copied, &out, []string{"down"}); code != 0 {
			t.Fatalf("down in the copied worktree = %d; want 0 — down is the only lym-only escape from the refusal, output: %s", code, out.String())
		}
		var downResult map[string]any
		if err := json.Unmarshal(out.Bytes(), &downResult); err != nil {
			t.Fatalf("parse down result: %v", err)
		}
		if got, _ := downResult["abandonedSession"].(string); got != originalSession {
			t.Errorf("down abandonedSession = %q; want %q — deleting reed.json removes the only record naming that still-running session", got, originalSession)
		}
		if names := sessionNamesOnSocket(t, tmuxPath, socket); !slices.Contains(names, originalSession) {
			t.Errorf("sessions on socket %s = %v; want %s still among them — down must report the abandoned session, never kill it", socket, names, originalSession)
		}
	}) {
		return
	}

	// TheNamedRemedyClearsTheRefusal pins that the refusal is escapable by the remedy it names.
	t.Run("TheNamedRemedyClearsTheRefusal", func(t *testing.T) {
		if err := execkit.Command(tmuxPath, "-L", socket, "kill-session", "-t", "="+originalSession).Run(); err != nil {
			t.Fatalf("kill-session -t =%s: %v", originalSession, err)
		}
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), renamed, &out, []string{"resume"}); code != 0 {
			t.Fatalf("resume after the orphan was killed = %d; want 0 — the refusal must be escapable by the remedy it names, output: %s", code, out.String())
		}
	})
}
