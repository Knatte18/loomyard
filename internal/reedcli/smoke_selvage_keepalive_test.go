// smoke_selvage_keepalive_test.go pins Selvage's keepalive guarantee:
// a session with Selvage in it never dies just because every strand died.
// The guarantee is pinned against the real mechanism: an ordinary shell must survive a killed sibling pane.
// It must also survive Ctrl-C at its own idle prompt, and Ctrl-C to a foreground job running inside it.
// Tagged smoke because untagged reedcli tests must not spawn processes (Test Tier Purity Invariant).
// The scenario also pins Selvage's placement: the sole pane of the shell window, never a strand's pane.
// It also pins the status-line options `up` sets in the session.

package reedcli

import (
	"bytes"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// selvagePaneID reads the persisted SelvagePaneID for worktree, and fails the test if it is empty.
// The status output carries no Selvage field, so every caller reads the id straight from reed.json.
func selvagePaneID(t *testing.T, worktree string) string {
	t.Helper()
	st, err := reedengine.LoadState(filepath.Join(worktree, ".lym"))
	if err != nil || st == nil || st.SelvagePaneID == "" {
		t.Fatalf("LoadState(%s) = (%+v, %v), want a persisted SelvagePaneID", worktree, st, err)
	}
	return st.SelvagePaneID
}

// TestSmokeSelvage runs the Selvage claims against one session of one hub's prime worktree.
// The steps run in order on the session that the one up boots, and none depends on another's results.
// The scenario calls t.Parallel but no step does, because every step shares the one hub and its tmux server.
func TestSmokeSelvage(t *testing.T) {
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

	// up boots Selvage before any strand exists.
	// Read the persisted pane id from reed.json, since status carries no Selvage field.
	// Do not assume which of the session's panes it is.
	mustRunReed(t, prime, "up")
	selvage := selvagePaneID(t, prime)
	socket, session := socketAndSessionIn(t, prime)

	requireSelvageAlive := func(t *testing.T, when string) {
		t.Helper()
		if !sessionAlive(tmuxPath, socket, session) {
			t.Fatalf("session %s died %s; Selvage must have kept it alive", session, when)
		}
		if lines := listPaneLines(t, tmuxPath, socket, session); !paneLiveOnSession(lines, selvage) {
			t.Fatalf("Selvage pane %s not alive %s; panes=%v", selvage, when, lines)
		}
	}

	// StatusLinePinsIdentityAndPosition checks the status-bar pins that pinGeometryOptionsLocked sets after `up`.
	// `#{status}` reads "4" (one per line of the bar) and `#{status-position}` reads "bottom".
	// The bar's content is not a pane, so the assertion is a `display-message -p` readback rather than a pane-content poll.
	//
	// On Windows the identity values are not asserted directly:
	// psmux may refuse some or all of the status-bar set-option calls.
	// reed does not branch to compensate.
	// What is asserted there instead is the self-correcting half: whatever `#{status}` reads back is checked.
	// The reserved-row count it implies must match the window the layout was planned against,
	// so a psmux that refuses the options fails the identity assertion loudly, not silently corrupting the layout.
	if !t.Run("StatusLinePinsIdentityAndPosition", func(t *testing.T) {
		target := "=" + session + ":"

		readOption := func(option string) string {
			t.Helper()
			out, err := execkit.Command(tmuxPath, "-L", socket, "display-message", "-p", "-t", target, "#{"+option+"}").Output()
			if err != nil {
				t.Fatalf("display-message #{%s}: %v", option, err)
			}
			return strings.TrimSpace(string(out))
		}

		if runtime.GOOS == "windows" {
			// The mapping from #{status} to reserved rows, which this test expects:
			// "off" -> 0, "on" -> 1, a non-negative integer string -> that integer verbatim.
			status := strings.ToLower(readOption("status"))
			reserved := 0
			switch status {
			case "off":
				reserved = 0
			case "on":
				reserved = 1
			default:
				n, err := strconv.Atoi(status)
				if err != nil || n < 0 {
					t.Fatalf("#{status} = %q; want off, on, or a non-negative integer", status)
				}
				reserved = n
			}

			windowHeight, err := strconv.Atoi(readOption("window_height"))
			if err != nil {
				t.Fatalf("parse #{window_height}: %v", err)
			}
			lines := listPaneLines(t, tmuxPath, socket, session)
			paneRowsSum := 0
			for _, line := range lines {
				fields := strings.Fields(line)
				if len(fields) < 4 {
					continue
				}
				height, err := strconv.Atoi(fields[3])
				if err != nil {
					t.Fatalf("parse pane_height %q: %v", fields[3], err)
				}
				paneRowsSum += height
			}
			// tmux draws one border row between each pair of vertically stacked panes.
			borders := len(lines) - 1
			if borders < 0 {
				borders = 0
			}
			if paneRowsSum+borders+reserved != windowHeight {
				t.Errorf("panes(%d) + borders(%d) + status-reserved(%d) = %d; want the live window height %d — whatever #{status} reads back must match the window the layout was actually planned against", paneRowsSum, borders, reserved, paneRowsSum+borders+reserved, windowHeight)
			}
			return
		}

		if got := readOption("status"); got != "4" {
			t.Errorf("#{status} = %q; want \"4\"", got)
		}
		if got := readOption("status-position"); got != "bottom" {
			t.Errorf("#{status-position} = %q; want \"bottom\"", got)
		}
	}) {
		return
	}

	// SurvivesCtrlCAtIdlePromptAndKillsOnlyAForegroundJob checks Ctrl-C sent directly to Selvage.
	// At its idle prompt it never kills the pane, and the session that Selvage anchors survives as well.
	// Interactive bash ignores SIGINT while it waits at its own prompt, and that is what the survival rests on.
	// Sent to a foreground job typed into Selvage's own shell, it kills only that job.
	// reed does not start the job.
	if !t.Run("SurvivesCtrlCAtIdlePromptAndKillsOnlyAForegroundJob", func(t *testing.T) {
		// Bash ignores SIGINT only once it sits at its prompt;
		// a Ctrl-C that lands during startup kills it, so wait for the prompt to render.
		waitForCondition(t, 10*time.Second, func() bool {
			return strings.TrimSpace(capturePane(t, tmuxPath, socket, selvage)) != ""
		})
		if err := execkit.Command(tmuxPath, "-L", socket, "send-keys", "-t", selvage, "C-c").Run(); err != nil {
			t.Fatalf("send-keys C-c to idle Selvage %s: %v", selvage, err)
		}
		// The shell answering a command typed after the Ctrl-C proves it survived;
		// the empty subexpression keeps the typed text from containing the output it waits for.
		// A key that reaches the shell while it still handles the Ctrl-C can be discarded,
		// so the line is typed again until the shell answers it.
		// No tail of the line opens a quote or a parenthesis that would swallow the next copy.
		deadline := time.Now().Add(10 * time.Second)
		for {
			sendKeysLine(t, tmuxPath, socket, selvage, `echo SURVI$()VED`)
			if paneEventuallyContains(t, tmuxPath, socket, selvage, "SURVIVED", 2*time.Second) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Selvage %s never answered a command typed after Ctrl-C within 10s; last capture:\n%s",
					selvage, capturePane(t, tmuxPath, socket, selvage))
			}
		}
		requireSelvageAlive(t, "after Ctrl-C at Selvage's idle prompt")

		// Baseline: Selvage's own shell and whatever it has spawned before the foreground job starts.
		// panePaneSubtree returns the descendant closure of the pane, read from /proc on linux and from WMI on windows.
		before := map[int]bool{}
		for _, pid := range panePaneSubtree(t, tmuxPath, socket, session, selvage) {
			before[pid] = true
		}
		sendKeysLine(t, tmuxPath, socket, selvage, smokeReapLaunchCmd())

		// The Ctrl-C waits until the job owns the pane's foreground under its own name.
		// Sent while the shell's forked child has not yet run the job, it reaches a process that survives it,
		// and the job then runs on.
		// On Windows the job is a pwsh like Selvage's own shell, so the foreground name cannot tell them apart,
		// and the wait is for a new descendant alone.
		jobCommand := strings.Fields(smokeReapLaunchCmd())[0]
		jobOwnsForeground := func() bool {
			if runtime.GOOS == "windows" {
				return true
			}
			out, err := execkit.Command(tmuxPath, "-L", socket, "display-message", "-p", "-t", selvage,
				"#{pane_current_command}").Output()
			if err != nil {
				t.Fatalf("read Selvage %s's foreground command: %v", selvage, err)
			}
			return strings.TrimSpace(string(out)) == jobCommand
		}
		var jobPIDs []int
		deadline = time.Now().Add(10 * time.Second)
		for {
			if jobOwnsForeground() {
				for _, pid := range panePaneSubtree(t, tmuxPath, socket, session, selvage) {
					if !before[pid] {
						jobPIDs = append(jobPIDs, pid)
					}
				}
			}
			if len(jobPIDs) > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Selvage's foreground job never showed up as a new descendant owning the foreground within 10s")
			}
			time.Sleep(100 * time.Millisecond)
		}

		if err := execkit.Command(tmuxPath, "-L", socket, "send-keys", "-t", selvage, "C-c").Run(); err != nil {
			t.Fatalf("send-keys C-c to Selvage %s running a foreground job: %v", selvage, err)
		}
		for _, pid := range jobPIDs {
			pollProcessGone(t, pid, 10*time.Second)
		}
		requireSelvageAlive(t, "after Ctrl-C killed Selvage's foreground job")
	}) {
		return
	}

	// SurvivesAndStaysSoleAcrossAddRemoveAndReconcile pins Selvage's keepalive and placement guarantees.
	// The states are several adds, removes down to zero strands, a reconciling up, a further add,
	// and every strand pane force-killed through tmux directly, not through reed's own remove.
	// Selvage must survive every reconcile and stay alive when the strand table drops to zero.
	// Every strand lands in a window of its own.
	// Selvage is therefore never a strand's pane and stays the shell window's only pane in every state along the way.
	// The checks run tmux list-panes against the real binary, not reed's own reporting.
	t.Run("SurvivesAndStaysSoleAcrossAddRemoveAndReconcile", func(t *testing.T) {
		requireSelvageAliveAndSole := func(when string) {
			t.Helper()
			requireSelvageAlive(t, when)
			// A pane target without -s lists only the panes of the window holding that pane.
			out, err := execkit.Command(tmuxPath, "-L", socket, "list-panes", "-t", selvage, "-F", "#{pane_id}").Output()
			if err != nil {
				t.Fatalf("%s: list-panes -t %s: %v", when, selvage, err)
			}
			if got := strings.TrimSpace(string(out)); got != selvage {
				t.Errorf("%s: shell window panes = %q; want only Selvage %s", when, got, selvage)
			}
		}
		// requireLiveStrandApart reads the strand's status row, which must be live on a pane other than Selvage.
		requireLiveStrandApart := func(guid string) {
			t.Helper()
			strand, found := statusStrand(t, mustRunReed(t, prime, "status"), guid)
			if !found {
				t.Fatalf("status missing strand %s", guid)
			}
			if live, _ := strand["live"].(bool); !live {
				t.Errorf("strand %s live = false; want true", guid)
			}
			if paneID, _ := strand["paneId"].(string); paneID == "" || paneID == selvage {
				t.Errorf("strand %s paneId = %q; want a real, non-Selvage pane id", guid, paneID)
			}
		}
		requireSelvageAliveAndSole("right after up (zero strands)")

		first := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "first")
		requireSelvageAliveAndSole("after adding the first strand")
		requireLiveStrandApart(first)

		second := addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "second")
		requireSelvageAliveAndSole("after adding a second strand")
		requireLiveStrandApart(second)

		mustRunReed(t, prime, "remove", first)
		requireSelvageAliveAndSole("after removing the first strand")

		// remove down to zero strands: Selvage, a permanent extra pane, must keep the session and itself alive.
		mustRunReed(t, prime, "remove", second)
		requireSelvageAliveAndSole("after removing the last strand (zero strands tracked)")

		// A reconciling up with zero strands must not disturb Selvage.
		mustRunReed(t, prime, "up")
		requireSelvageAliveAndSole("after a reconciling up with zero strands")

		// The session Selvage keeps alive stays usable for new strands, and survives every strand pane being killed.
		guids := []string{
			addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "third"),
			addStrandIn(t, prime, smokeReapLaunchCmd(), "--name", "fourth"),
		}
		requireSelvageAliveAndSole("after adding strands with the table empty before them")
		requireLiveStrandApart(guids[0])
		for _, guid := range guids {
			paneID := paneIDForStrandIn(t, prime, guid)
			if err := execkit.Command(tmuxPath, "-L", socket, "kill-pane", "-t", paneID).Run(); err != nil {
				t.Fatalf("kill-pane %s (strand %s): %v", paneID, guid, err)
			}
		}
		requireSelvageAliveAndSole("after killing every strand pane")
		// status must still answer after the strand panes are gone.
		mustRunReed(t, prime, "status")
	})
}
