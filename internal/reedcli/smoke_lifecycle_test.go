// smoke_lifecycle_test.go runs the up, add, remove, status and down verbs through clihelp.ExecuteIn.
// It runs them against a real tmux server.

package reedcli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// mustRunReed runs one reed verb in worktree and fails the calling test unless it exits zero.
// It returns the verb's output.
func mustRunReed(t *testing.T, worktree string, args ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	if code := clihelp.ExecuteIn(Command(), worktree, &out, args); code != 0 {
		t.Fatalf("%v = %d; want 0, output: %s", args, code, out.String())
	}
	return out.Bytes()
}

// splitForeignPane splits a pane into session by hand, as an operator does, and returns its pane id.
// reed tracks no such pane.
func splitForeignPane(t *testing.T, tmuxPath, socket, session string) string {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "split-window", "-t", session, "-P", "-F", "#{pane_id}").Output()
	if err != nil {
		t.Fatalf("foreign split-window: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// statusStrandCount returns how many strands a `status` envelope lists.
func statusStrandCount(t *testing.T, statusJSON []byte) int {
	t.Helper()
	var listed struct {
		Strands []json.RawMessage `json:"strands"`
	}
	if err := json.Unmarshal(statusJSON, &listed); err != nil {
		t.Fatalf("parse status result %s: %v", statusJSON, err)
	}
	return len(listed.Strands)
}

// TestSmokeSessionReconcile runs the reconcile, recovery and idempotent-add claims on one session of one hub.
// The steps run in order on the session that the one up boots, and each leaves it usable for the next.
// Every step drives reed through clihelp.ExecuteIn,
// which seeds the worktree into the execution context without moving the process.
// So the anchor reed is told to use and the test process's own working directory are two different directories.
func TestSmokeSessionReconcile(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := tmuxBinaryPath(t)
	lymExe := lymbin.Build(t)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.PrimeWorktree()
	deferHubRelease(t, prime)
	stopHubPushersOnCleanup(t, h.Path)
	tmuxkit.KillOnCleanup(t, tmuxPath, reedengine.ServerName(h.Path))
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.ExecuteIn(Command(), prime, &buf, []string{"down"})
	})

	// Up boots the always-present Selvage pane before any strand exists.
	// With zero strands tracked, the newly alive Selvage authorizes reconcile's untracked-pane reap (reconcile.go),
	// so the session's pre-Selvage pane does not survive this first up.
	mustRunReed(t, prime, "up")
	selvage := selvagePaneID(t, prime)
	socket, session := socketAndSessionIn(t, prime)

	// ForeignPaneIsReapedByUpAndNeverAdoptedByAdd pins that a pane an operator splits in by hand is reaped.
	// An up reaps it with zero strands tracked, leaving exactly Selvage and no zero-pane wedge.
	// An add reaps it too, and binds its strand to a pane of its own instead.
	// The adoption bug fires only when the sole alive non-Selvage pane is the foreign one, which is this state.
	// The foreign pane's #{pane_pid} is captured before the add and polled gone afterward.
	// kill-pane terminates a pane's process asynchronously.
	// The pid check is the load-bearing assertion:
	// a pane-id check alone would pass under the adoption bug if ids were recycled.
	if !t.Run("ForeignPaneIsReapedByUpAndNeverAdoptedByAdd", func(t *testing.T) {
		splitForeignPane(t, tmuxPath, socket, session)
		mustRunReed(t, prime, "up")
		if panes := listPaneLines(t, tmuxPath, socket, session); len(panes) != 1 || !paneLiveOnSession(panes, selvage) {
			t.Fatalf("up with only a foreign pane must reap it, leaving exactly Selvage %s alive; got panes=%v", selvage, panes)
		}

		foreign := splitForeignPane(t, tmuxPath, socket, session)
		foreignPID := paneRootPID(t, tmuxPath, socket, session, foreign)
		guid := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "after-foreign")

		strand, found := statusStrand(t, mustRunReed(t, prime, "status"), guid)
		if !found {
			t.Fatalf("status missing strand %s", guid)
		}
		if live, _ := strand["live"].(bool); !live {
			t.Errorf("strand added after a foreign pane: live = false; want true")
		}
		strandPane, _ := strand["paneId"].(string)
		if strandPane == foreign {
			t.Fatalf("strand %s was bound to the foreign pane %s; the foreign pane must be reaped, never adopted", guid, foreign)
		}
		panes := listPaneLines(t, tmuxPath, socket, session)
		if len(panes) != 2 || !paneLiveOnSession(panes, strandPane) || !paneLiveOnSession(panes, selvage) {
			t.Errorf("after add, session panes = %v; want exactly the strand's pane %s and Selvage %s", panes, strandPane, selvage)
		}
		pollProcessGone(t, foreignPID, 20*time.Second)
	}) {
		return
	}

	// UpSurvivesAScrubbedStateFileWhileTheSessionIsUp pins that up recovers after the state file is scrubbed.
	// Deleting .lym/reed.json is the scrub: the file is never tracked, machine-local and disposable,
	// and `git clean -xdf` removes it.
	// The failure it guards is a wedged worktree:
	// up and resume fail on every later call with `split Selvage pane: exit status 1: no space for new pane`.
	// Meanwhile `lym reed status` still reports the session healthy.
	// The recovering `up` must exit 0 and converge on that `up` itself, not one verb later.
	// It rebuilds Selvage under a new pane id and reaps the old Selvage pane.
	// Each strand pane survives: the strand's identity record, kept outside the worktree, still binds it live.
	// So the session holds exactly the new Selvage and the strand panes it held before the scrub, each alive.
	// The following add shows the session is usable again, not only that it runs without error.
	if !t.Run("UpSurvivesAScrubbedStateFileWhileTheSessionIsUp", func(t *testing.T) {
		oldSelvage := selvage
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
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), prime, &out, []string{"up"}); code != 0 {
			t.Fatalf("up after the state file was scrubbed = %d; want 0 — a lost reed.json must not wedge the worktree, output: %s", code, out.String())
		}

		selvage = selvagePaneID(t, prime)
		if selvage == oldSelvage {
			t.Fatalf("SelvagePaneID after the recovering up = %s; want a NEW id distinct from the pre-scrub Selvage pane", selvage)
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
			t.Fatalf("panes after the recovering up = %v; want exactly the new Selvage pane %s and the record-bound strand panes %v, each alive",
				panes, selvage, strandPaneIDs)
		}

		addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "after-scrub")
	}) {
		return
	}

	// IfAbsentReopenIsIdempotent smokes the repeated reopen sequence that --if-absent exists for.
	// A live match no-ops, a dead match relaunches under the same guid, and status never grows a second strand.
	// It runs add --if-absent twice while the strand is alive, kills the strand's pane, and runs it a third time.
	// Liveness is asserted rather than pane presence:
	// tmux keeps a session's sole pane on screen after its process dies, so presence would pass without the relaunch.
	if !t.Run("IfAbsentReopenIsIdempotent", func(t *testing.T) {
		launch := smokeReapLaunchCmd()
		before := statusStrandCount(t, mustRunReed(t, prime, "status"))
		firstGUID := addStrandIn(t, prime, launch, "--if-absent", "--name", "claude")
		if secondGUID := addStrandIn(t, prime, launch, "--if-absent", "--name", "claude"); secondGUID != firstGUID {
			t.Fatalf("second add --if-absent guid = %s; want %s (the live match, left unchanged)", secondGUID, firstGUID)
		}
		if got := statusStrandCount(t, mustRunReed(t, prime, "status")); got != before+1 {
			t.Fatalf("status strands after two add --if-absent = %d; want %d (a repeated add must never stack a duplicate)", got, before+1)
		}

		// Kill the strand's pane directly, not via remove: the strand must stay tracked in reed's state.
		paneID := paneIDForStrandIn(t, prime, firstGUID)
		if err := execkit.Command(tmuxPath, "-L", socket, "kill-pane", "-t", paneID).Run(); err != nil {
			t.Fatalf("kill-pane %s: %v", paneID, err)
		}
		if thirdGUID := addStrandIn(t, prime, launch, "--if-absent", "--name", "claude"); thirdGUID != firstGUID {
			t.Fatalf("third add --if-absent guid = %s; want %s (the relaunched match, same guid, not a second strand)", thirdGUID, firstGUID)
		}
		statusOut := mustRunReed(t, prime, "status")
		if got := statusStrandCount(t, statusOut); got != before+1 {
			t.Fatalf("status strands after the relaunch = %d; want %d", got, before+1)
		}
		if strand, _ := statusStrand(t, statusOut, firstGUID); strand["live"] != true {
			t.Fatalf("status after the relaunch: strand %s live = %v; want true", firstGUID, strand["live"])
		}
	}) {
		return
	}

	// StrandPaneSpawnsAtToldAnchorNotProcessCwd guards against a strand pane opening in the wrong directory.
	// launchStrandLocked must pass -c with the anchor when it creates the pane.
	// Without -c, tmux takes the new pane's cwd from the calling process, not from the anchor.
	// Running through clihelp.ExecuteIn seeds the cwd into the execution context without moving the process,
	// so a process that stands in the anchor would hide this defect.
	// Both strands open a window of their own: the first beside the strands of earlier steps, the second beside the first.
	if !t.Run("StrandPaneSpawnsAtToldAnchorNotProcessCwd", func(t *testing.T) {
		anchor := h.Location.AnchorPath()
		for _, name := range []string{"anchor-first", "anchor-second"} {
			guid := addStrandIn(t, anchor, smokeReapLaunchCmd(), "--name", name)
			paneID := paneIDForStrandIn(t, anchor, guid)
			if got := paneCurrentPath(t, tmuxPath, socket, paneID); got != anchor {
				t.Errorf("pane %s of %s current path = %q; want the told anchor %q", paneID, name, got, anchor)
			}
		}
	}) {
		return
	}

	// RemoveByNameDetachedFromInsideStrand runs `lym reed remove --name <n> --detach` from inside the strand it removes.
	// The detached child must outlive the pane it kills and wait for the invoking process to exit.
	// It then removes the strand: reed.json stops listing it, the other strands stay live,
	// and the remaining panes are laid out with no dead pane and every pane at some height.
	t.Run("RemoveByNameDetachedFromInsideStrand", func(t *testing.T) {
		keeper := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "keeper")
		selfName := "selfrm"
		self := addStrandIn(t, prime, smokeInvokeLine(lymExe, "reed", "remove", "--name", selfName, "--detach"), "--name", selfName)

		var statusOut []byte
		deadline := time.Now().Add(60 * time.Second)
		for {
			statusOut = mustRunReed(t, prime, "status")
			if _, listed := statusStrand(t, statusOut, self); !listed {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("strand %s still listed 60s after its own detached remove; status: %s", self, statusOut)
			}
			time.Sleep(100 * time.Millisecond)
		}

		if strand, found := statusStrand(t, statusOut, keeper); !found || strand["live"] != true {
			t.Fatalf("keeper %s after the detached remove = %v (found %v); want it listed and live", keeper, strand, found)
		}
		for _, l := range listPaneLines(t, tmuxPath, socket, session) {
			f := strings.Fields(l)
			if len(f) != 4 {
				t.Fatalf("unexpected list-panes row %q", l)
			}
			if f[1] != "0" {
				t.Errorf("dead pane left after removal: %q", l)
			}
			if f[3] == "0" {
				t.Errorf("pane has no height after re-layout: %q", l)
			}
		}
		if !sessionAlive(tmuxPath, socket, session) {
			t.Errorf("reed session %s gone after self-removal", session)
		}
	})
}

// pollProcessGone polls processGone until pid is gone, failing the test if timeout elapses first.
// kill-pane terminates a pane's process asynchronously.
// A caller that asserts the process is gone must poll rather than sample once right after the killing verb returns.
func pollProcessGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if processGone(pid) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d still running %s after the pane that held it was reaped", pid, timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestSmokeUpRefusesAWorktreeNameTmuxWouldRewrite guards against booting a worktree whose name tmux would rewrite.
// It drives the CLI seam an operator uses.
//
// Without the refusal, in a hub with a sibling worktree named "svc.v2", `lym reed up` hangs until the boot timeout.
// It then leaves a session named "svc_v2" on the hub's shared per-hub server, where `lym reed status` cannot see it,
// and `lym reed down`, which targets the exact name "=svc.v2", cannot kill it.
// There is one row per rewrite class, because a single case cannot stand in for all of them.
//
// The load-bearing assertion is the last one:
// no session under the rewritten name may exist on the hub's socket after the refusal.
// A fix that merely produced a nicer error message fails there, rather than reporting a false green.
// So does a fix that sanitized the name instead of refusing it.
//
// The prime worktree is brought up first; the hub's shared tmux server is then live when the bad worktree boots.
// Each row gets its own sibling worktree, and the rows run serially.
// t.Parallel is called at the scenario level only, because the rows share the hub and its server.
func TestSmokeUpRefusesAWorktreeNameTmuxWouldRewrite(t *testing.T) {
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

	// Brings up the hub's shared tmux server, which the bad worktree boots against.
	mustRunReed(t, prime, "up")
	socket, primeSession := socketAndSessionIn(t, prime)

	tests := []struct {
		name string
		// worktreeName is the sibling worktree's directory name, and so the session name reed is told.
		worktreeName string
		// rewrittenSession is the name tmux would silently create the session under instead.
		rewrittenSession string
		// posixOnly marks a name Windows cannot hold as a directory name at all, so Windows generates no subtest for it.
		posixOnly bool
	}{
		{"dot is substituted", "rewritable.v2", "rewritable_v2", false},
		{"backslash is doubled", `rewritable\v2`, `rewritable\\v2`, true},
	}
	for _, tt := range tests {
		if tt.posixOnly && runtime.GOOS == "windows" {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			rewritable := materializeSibling(t, h, tt.worktreeName)
			deferHubRelease(t, rewritable)

			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), rewritable, &out, []string{"up"})
			if code == 0 {
				t.Fatalf("up in worktree %q = 0; want a non-zero refusal, output: %s", tt.worktreeName, out.String())
			}
			// Decode the envelope rather than substring-matching the raw JSON:
			// the backslash row's offending byte is JSON-escaped on the wire,
			// so a raw match would fail on a refusal that is worded correctly.
			var envelope struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("decode up refusal envelope %s: %v", out.String(), err)
			}
			if !strings.Contains(envelope.Error, tt.worktreeName) {
				t.Errorf("up refusal = %q; want it to name the offending worktree/session %q so the operator can act on it", envelope.Error, tt.worktreeName)
			}

			// Reed's own targets cannot see the stray session, so read the socket's whole session list.
			// Probing the rewritten name through reed would miss it.
			sessions, err := execkit.Command(tmuxPath, "-L", socket, "list-sessions", "-F", "#{session_name}").Output()
			if err != nil {
				t.Fatalf("list-sessions on socket %s: %v", socket, err)
			}
			names := strings.Fields(strings.TrimSpace(string(sessions)))
			if slices.Contains(names, tt.rewrittenSession) {
				t.Errorf("socket %s carries session %q after the refusal (sessions: %v); reed must never create substrate it cannot address or tear down", socket, tt.rewrittenSession, names)
			}
			if !slices.Contains(names, primeSession) {
				t.Errorf("socket %s lost the prime worktree's session %q (sessions: %v); the refusal must not disturb a sibling worktree", socket, primeSession, names)
			}
		})
	}
}
