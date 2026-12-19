// recovery_integration_test.go drives state loss and recovery through the CLI, against a real tmux server.
// It covers a stale or removed reed.json, a session orphaned by a renamed or copied worktree, and a killed server.
// These are ordinary operator and environment events, and the flow pins the outcome an operator sees.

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
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRecovery_RealTmux runs each way reed.json and its session fall out of step, and the way back from it.
// Every subtest takes a hub and tmux server of its own, because each takes down, kills or orphans a session.
func TestRecovery_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := tmuxBinaryPath(t)

	t.Run("StaleStateFileStrandIsRestored", func(t *testing.T) {
		t.Parallel()
		testStaleStateFileStrandIsRestored(t)
	})
	t.Run("OrphanSessionIsRefusedUntilTheNamedRemedy", func(t *testing.T) {
		t.Parallel()
		testOrphanSessionIsRefusedUntilTheNamedRemedy(t, tmuxPath)
	})
	t.Run("UpSurvivesAScrubbedStateFileWhileTheSessionIsUp", func(t *testing.T) {
		t.Parallel()
		testUpSurvivesAScrubbedStateFile(t, tmuxPath)
	})
	t.Run("ResumeRebuildsTheStrandAfterAServerKill", func(t *testing.T) {
		t.Parallel()
		testResumeRebuildsTheStrandAfterAServerKill(t, tmuxPath)
	})
}

// testStaleStateFileStrandIsRestored restores an earlier reed.json over a later session.
// Tmux pane ids are server-global and restart at %0 on every server rebirth,
// so the restored file names panes that exist and belong to something else.
// status must report the strand dead, and resume must rebuild it rather than answer resumed:0.
// Asserting only the first would pass for a fix that stops trusting the binding and leaves the strand unrestored.
func testStaleStateFileStrandIsRestored(t *testing.T) {
	h := newRigHubAndServer(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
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

	// down kills the server, so the next up's pane ids restart at %0 and collide with the ids generation 1 recorded.
	mustRunReed(t, prime, "down")
	mustRunReed(t, prime, "up")

	if err := os.WriteFile(primeStatePath, generationOne, 0o600); err != nil {
		t.Fatalf("restore %s: %v", primeStatePath, err)
	}

	live, paneID := statusStrandLive(t, prime, guid)
	if live {
		t.Errorf("status strand %s live = true on pane %q after a stale reed.json was restored; want false", guid, paneID)
	}

	var resumeResult map[string]any
	if err := json.Unmarshal(mustRunReed(t, prime, "resume"), &resumeResult); err != nil {
		t.Fatalf("parse resume result: %v", err)
	}
	if dropped, ok := resumeResult["dropped"].(float64); !ok || dropped != 0 {
		t.Errorf("resume dropped = %v; want 0 present for a state with no done-when lists", resumeResult["dropped"])
	}
	if resumed, _ := resumeResult["resumed"].(float64); resumed < 1 {
		t.Errorf("resume resumed = %v; want at least 1", resumeResult["resumed"])
	}

	if live, _ := statusStrandLive(t, prime, guid); !live {
		t.Errorf("status strand %s live = false after resume rebuilt it; want true", guid)
	}
}

// testOrphanSessionIsRefusedUntilTheNamedRemedy drives a session whose recorded worktree moved.
// The tmux session name derives from the worktree basename, while .lym travels with the directory.
// Renaming a worktree whose session is up, or copying its .lym to a sibling, therefore records another session name.
// The sibling worktrees are plain clones, because moving a linked worktree breaks its gitdir link.
// The steps run in order on one session, which survives every one until the last.
func testOrphanSessionIsRefusedUntilTheNamedRemedy(t *testing.T, tmuxPath string) {
	h := newRigHubAndServer(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)

	original := materializeSibling(t, h, "before-rename")
	copied := materializeSibling(t, h, "copy-target")
	renamed := filepath.Join(h.Path, "after-rename")
	// Only the renamed path is released: the release waits for a directory to become renameable,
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

	// status refuses on its own read, and attach and add refuse on their self-healing boot paths.
	// Resume refuses too, and no refusal may deposit a second session on the shared per-hub server.
	if !t.Run("DiagnosticVerbsNameTheOrphanSessionRatherThanPointingAtResume", func(t *testing.T) {
		assertDiagnosticVerbsRefuseAndDepositNothing(t, tmuxPath, renamed, socket, originalSession)
		assertDiagnosticVerbsRefuseAndDepositNothing(t, tmuxPath, copied, socket, originalSession)

		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), renamed, &out, []string{"resume"}); code == 0 {
			t.Fatalf("resume in the renamed worktree = 0; want a refusal, output: %s", out.String())
		}
		reported := envelopeError(t, out.Bytes())
		for _, want := range []string{originalSession, "kill-session"} {
			if !strings.Contains(reported, want) {
				t.Errorf("resume refusal = %s; want it to contain %q", reported, want)
			}
		}
		if names := sessionNamesOnSocket(t, tmuxPath, socket); len(names) != 1 || names[0] != originalSession {
			t.Errorf("sessions on socket %s = %v; want exactly [%s]", socket, names, originalSession)
		}
	}) {
		return
	}

	// The tmux socket is per hub and pane ids are server-global,
	// so a reed.json carrying another worktree's pane ids addresses that worktree's live panes.
	// remove may succeed or be refused here; destroying the sibling's pane is the one unacceptable outcome.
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
			t.Errorf("victim pane %s is gone or dead after a remove in another worktree; panes=%v", victimPane, panes)
		}
	}) {
		return
	}

	// down loads no state, so it is the one lym-only escape from the refusal and must succeed.
	// It deletes reed.json, so it must name the session it leaves running, and it must not kill it.
	if !t.Run("DownReportsTheSessionItAbandons", func(t *testing.T) {
		var downResult map[string]any
		if err := json.Unmarshal(mustRunReed(t, copied, "down"), &downResult); err != nil {
			t.Fatalf("parse down result: %v", err)
		}
		if got, _ := downResult["abandonedSession"].(string); got != originalSession {
			t.Errorf("down abandonedSession = %q; want %q", got, originalSession)
		}
		if names := sessionNamesOnSocket(t, tmuxPath, socket); !slices.Contains(names, originalSession) {
			t.Errorf("sessions on socket %s = %v; want %s still among them", socket, names, originalSession)
		}
	}) {
		return
	}

	t.Run("TheNamedRemedyClearsTheRefusal", func(t *testing.T) {
		if err := execkit.Command(tmuxPath, "-L", socket, "kill-session", "-t", "="+originalSession).Run(); err != nil {
			t.Fatalf("kill-session -t =%s: %v", originalSession, err)
		}
		mustRunReed(t, renamed, "resume")
	})
}

// testUpSurvivesAScrubbedStateFile removes reed.json, as `git clean -xdf` does, while the session is up.
// The failure it guards is a wedged worktree, where up and resume fail on every later call for want of pane space.
// The recovering up rebuilds Selvage under a new pane id and reaps the old one.
// Each strand pane survives, still bound by the identity record kept outside the worktree.
func testUpSurvivesAScrubbedStateFile(t *testing.T, tmuxPath string) {
	h := newRigHubAndServer(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.ExecuteIn(Command(), prime, &buf, []string{"down"})
	})

	mustRunReed(t, prime, "up")
	oldSelvage := selvagePaneID(t, prime)
	socket, session := socketAndSessionIn(t, prime)
	addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "first")
	addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "before-scrub")
	var strandPaneIDs []string
	for _, l := range listPaneLines(t, tmuxPath, socket, session) {
		if id := strings.Fields(l)[0]; id != oldSelvage {
			strandPaneIDs = append(strandPaneIDs, id)
		}
	}

	statePath := filepath.Join(prime, ".lym", "reed.json")
	if err := os.Remove(statePath); err != nil {
		t.Fatalf("remove %s: %v", statePath, err)
	}
	mustRunReed(t, prime, "up")

	selvage := selvagePaneID(t, prime)
	if selvage == oldSelvage {
		t.Fatalf("SelvagePaneID after the recovering up = %s; want an id distinct from the pre-scrub Selvage pane", selvage)
	}
	wantPaneIDs := append(slices.Clone(strandPaneIDs), selvage)
	panes := listPaneLines(t, tmuxPath, socket, session)
	var gotPaneIDs []string
	for _, l := range panes {
		gotPaneIDs = append(gotPaneIDs, strings.Fields(l)[0])
	}
	slices.Sort(wantPaneIDs)
	slices.Sort(gotPaneIDs)
	allLive := true
	for _, id := range wantPaneIDs {
		allLive = allLive && paneLiveOnSession(panes, id)
	}
	if !slices.Equal(gotPaneIDs, wantPaneIDs) || !allLive {
		t.Fatalf("panes after the recovering up = %v; want exactly the new Selvage pane %s and the strand panes %v, each alive",
			panes, selvage, strandPaneIDs)
	}

	addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "after-scrub")
}

// testResumeRebuildsTheStrandAfterAServerKill kills the whole server under reed, as a tmux crash does.
// The reborn session reuses the old pane ids, so the up after the kill must clear the strand's stale binding.
// Resume must then rebuild the strand live.
func testResumeRebuildsTheStrandAfterAServerKill(t *testing.T, tmuxPath string) {
	h := newRigHub(t)
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)

	mustRunReed(t, prime, "up")
	// The server key is registered after the first up, so reed starts its own server.
	socket, session := socketAndSessionIn(t, prime)
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.ExecuteIn(Command(), prime, &buf, []string{"down"})
	})
	guid := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "crashed")

	if err := execkit.Command(tmuxPath, "-L", socket, "kill-server").Run(); err != nil {
		t.Fatalf("kill-server: %v", err)
	}
	// An up while the dying server still answers has-session treats the session as up and keeps the stale binding.
	waitServerGone(t, tmuxPath, socket, session)

	mustRunReed(t, prime, "up")
	if live, paneID := statusStrandLive(t, prime, guid); live {
		t.Errorf("strand %s live = true on pane %q after the up that follows a server kill; want false", guid, paneID)
	}

	var resumeResult map[string]any
	if err := json.Unmarshal(mustRunReed(t, prime, "resume"), &resumeResult); err != nil {
		t.Fatalf("parse resume result: %v", err)
	}
	if resumed, _ := resumeResult["resumed"].(float64); resumed < 1 {
		t.Errorf("resume resumed = %v; want at least 1", resumeResult["resumed"])
	}
	if live, _ := statusStrandLive(t, prime, guid); !live {
		t.Errorf("strand %s live = false after resume; want true", guid)
	}
}

// statusStrandLive reports whether guid is live in the output of `status` run in cwd, and names its pane.
// It fails the test when the strand is missing from that report.
func statusStrandLive(t *testing.T, cwd, guid string) (live bool, paneID string) {
	t.Helper()
	out := mustRunReed(t, cwd, "status")
	strand, ok := statusStrand(t, out, guid)
	if !ok {
		t.Fatalf("status missing strand %s: %s", guid, out)
	}
	live, _ = strand["live"].(bool)
	paneID, _ = strand["paneId"].(string)
	return live, paneID
}

// sessionNamesOnSocket returns the names of every session tmux lists on socket.
// A failed list-sessions means no server, which yields no sessions.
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

// assertDiagnosticVerbsRefuseAndDepositNothing runs status, attach and add against cwd.
// cwd is a worktree whose reed.json names originalSession, which still runs on socket under a different name.
// Each verb must refuse, name originalSession and the kill-session remedy, and never point at resume.
// None may deposit a session under cwd's own session name.
func assertDiagnosticVerbsRefuseAndDepositNothing(t *testing.T, tmuxPath, cwd, socket, originalSession string) {
	t.Helper()
	ownSession := reedengine.SessionName(cwd)

	for _, verb := range [][]string{{"status"}, {"attach"}, {"add", "--cmd", smokeReapLaunchCmd(), "--name", "post-rename"}} {
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), cwd, &out, verb); code == 0 {
			t.Fatalf("%v in %s = 0; want a failure naming the orphan session, output: %s", verb, cwd, out.String())
		}
		reported := envelopeError(t, out.Bytes())
		for _, want := range []string{originalSession, "kill-session"} {
			if !strings.Contains(reported, want) {
				t.Errorf("%v error = %s; want it to name %q", verb, reported, want)
			}
		}
		// Resume refuses while the session runs, so naming it as the remedy would send the operator into a loop.
		if strings.Contains(reported, `run "lym reed resume"`) {
			t.Errorf("%v error = %s; want it not to point at resume", verb, reported)
		}
		if sessionAlive(tmuxPath, socket, ownSession) {
			t.Errorf("%v in %s left a session %q on socket %s despite refusing", verb, cwd, ownSession, socket)
		}
	}
}
