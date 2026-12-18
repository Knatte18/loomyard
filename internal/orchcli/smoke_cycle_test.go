// smoke_cycle_test.go drives one full handoff cycle against a real Claude Code session in a real reed strand: start, one turn that launches a background task, a manual cycle, and the assertions that the handoff was written, the session was cleared and the resume prompt was typed.
// It also records, without failing, the two questions only a live session answers: whether a background task's completion notification survives `/clear`, and whether the session's `SendMessage` address does.
//
// Like the loomcli smoke tests, it drives the real built cmd/lym binary as a subprocess.
// It never runs the orch command in-process.
// `lym beam start` spawns a detached `lym orch watch` from os.Executable(), which must never be this test binary.
// This is the Live-Substrate Spawn Observability Invariant.
// The one in-process call is BeamUp, whose watcher spawn is a no-op under `go test`, so the test starts the built binary's watcher itself.
// The threshold is set far above anything the session can reach so the manual `lym orch refresh` is the only trigger;
// the threshold-triggered path is covered by the watcher's unit cases.
//
// The test skips when tmux or a `claude` binary is unavailable, and needs a logged-in Claude Code install.

package orchcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// smokeRun runs exe with args in dir, bounded by timeout, and returns the combined output and exit code.
func smokeRun(t *testing.T, exe, dir string, timeout time.Duration, args ...string) (string, int) {
	t.Helper()
	out, code, err := lymbin.Run(exe, dir, timeout, args...)
	if err != nil {
		t.Fatalf("lym %v: %v", args, err)
	}
	return out, code
}

// smokeBeamUp brings the orch of the hub's prime up through BeamUp, failing unless it succeeds.
// BeamUp spawns no watcher under `go test`, since re-executing the test binary would run the suite, so the built binary's `orch watch` is started detached here, as the production spawn does.
func smokeBeamUp(t *testing.T, exe string, location *lymcwd.Location) {
	t.Helper()
	if _, err := BeamUp(location, BeamUpOptions{}); err != nil {
		t.Fatalf("BeamUp: %v", err)
	}
	logFile, err := os.OpenFile(orchPaths(location).WatchLogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open the watch log: %v", err)
	}
	cmd := execkit.Command(exe, "orch", "watch")
	cmd.Dir = location.AnchorPath()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the watcher: %v", err)
	}
	_ = logFile.Close()
	go func() { _ = cmd.Wait() }()
}

// smokeStatus runs `lym orch status` and decodes its envelope.
func smokeStatus(t *testing.T, exe, prime string) map[string]any {
	t.Helper()
	out, code := smokeRun(t, exe, prime, 30*time.Second, "orch", "status")
	if code != 0 {
		t.Fatalf("orch status exited %d: %s", code, out)
	}
	var env map[string]any
	if err := json.Unmarshal(bytes.TrimSpace([]byte(out)), &env); err != nil {
		t.Fatalf("decode status %q: %v", out, err)
	}
	return env
}

// latestTranscript returns the transcript_path of the newest Stop payload in the run's events file, or "" when there is none yet.
func latestTranscript(t *testing.T, eventsPath string) string {
	t.Helper()
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		return ""
	}
	var latest string
	for _, line := range strings.Split(string(data), "\n") {
		var payload struct {
			TranscriptPath string `json:"transcript_path"`
		}
		if json.Unmarshal([]byte(line), &payload) == nil && payload.TranscriptPath != "" {
			latest = payload.TranscriptPath
		}
	}
	return latest
}

const (
	// smokeBackgroundSleepS is the background task's sleep, long enough that its completion notification arrives after `/clear` even when the handoff turn is slow.
	smokeBackgroundSleepS = 120
	// smokeNotificationMargin is how long past the sleep's end the notification observation waits before reading.
	smokeNotificationMargin = 20 * time.Second
	// smokeAddressPrefix marks the one answer line an address turn asks the session for.
	smokeAddressPrefix = "AGENT-ADDRESS:"
)

// lastTurnEnd returns the message of the newest turn end in the run's events file, or "" when there is none.
func lastTurnEnd(eventsPath string) string {
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		return ""
	}
	events, err := claudeengine.New().ParseEvents(data)
	if err != nil {
		return ""
	}
	message := ""
	for _, ev := range events {
		if ev.Kind == shuttleengine.EventStop || ev.Kind == shuttleengine.EventWaiting {
			message = ev.Message
		}
	}
	return message
}

// askAgentAddress sends a turn asking the session for its own SendMessage address as ListAgents shows it, waits for that turn to end,
// and returns the answer, or "" when the turn ended without the marked line.
func askAgentAddress(t *testing.T, reed *reedengine.Engine, guid, eventsPath string) string {
	t.Helper()
	before := turnEnds(eventsPath)
	prompt := "Call the ListAgents tool, then reply with exactly one line of the form `" + smokeAddressPrefix + " <the name ListAgents shows for this session>` and end your turn."
	if err := reed.SendText(guid, prompt, true); err != nil {
		t.Fatalf("send address turn: %v", err)
	}
	waitFor(t, 180, "the address turn to end", func() bool { return turnEnds(eventsPath) > before })
	for _, line := range strings.Split(lastTurnEnd(eventsPath), "\n") {
		if _, answer, found := strings.Cut(line, smokeAddressPrefix); found {
			return strings.Trim(strings.TrimSpace(answer), "`")
		}
	}
	return ""
}

// turnEnds counts the turn ends (Stop or Waiting) the run's events file holds so far, 0 while it is unreadable.
func turnEnds(eventsPath string) int {
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		return 0
	}
	events, err := claudeengine.New().ParseEvents(data)
	if err != nil {
		return 0
	}
	n := 0
	for _, ev := range events {
		if ev.Kind == shuttleengine.EventStop || ev.Kind == shuttleengine.EventWaiting {
			n++
		}
	}
	return n
}

// waitFor polls cond every second, up to attempts times, failing the test with what on exhaustion.
func waitFor(t *testing.T, attempts int, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < attempts; i++ {
		if cond() {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestSmokeOrch_OneFullCycle drives start, one background-task turn, a manual cycle and the assertions.
func TestSmokeOrch_OneFullCycle(t *testing.T) {
	tiergate.Require(t, 3)
	tmuxPath := os.Getenv("LYM_LOOM_TMUX")
	if tmuxPath == "" {
		var err error
		if tmuxPath, err = exec.LookPath("tmux"); err != nil {
			t.Skip("tmux not found on PATH; set LYM_LOOM_TMUX to override")
		}
	}
	llmkit.Claude(t, "LYM_SHUTTLE_CLAUDE")

	exe := lymbin.Build(t)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// The soft threshold sits above the hard one, so the manual cycle stays the only trigger.
	orchCfg := smokeOrchConfig("clear", "bypass", 200000000, 100000000, 300)
	hubforge.SeedBoltConfig(t, h, map[string]string{
		"orch":    orchCfg,
		"reed":    reedengine.ConfigTemplate(),
		"shuttle": shuttleengine.ConfigTemplate(),
	})
	prime := h.Location.AnchorPath()
	paths := orchPaths(h.Location)

	reedCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: prime}, "reed")
	if err != nil {
		t.Fatalf("load reed config: %v", err)
	}
	reedGeom, err := hubgeom.ReedGeometry(h.Location)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	reed := reedengine.New(reedCfg, reedGeom, shuttleengines.EnvScrub())
	tmuxkit.KillOnCleanup(t, tmuxPath, reedGeom.SocketKey)
	shuttleCfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: prime}, "shuttle")
	if err != nil {
		t.Fatalf("load shuttle config: %v", err)
	}

	stopped := false
	t.Cleanup(func() {
		if !stopped {
			smokeRun(t, exe, prime, 30*time.Second, "orch", "stop")
		}
		_, _ = reed.Down()
	})

	// (2) start and wait for the strand to report ready.
	smokeBeamUp(t, exe, h.Location)
	var guid string
	waitFor(t, 60, "the orch strand to be live", func() bool {
		env := smokeStatus(t, exe, prime)
		guid, _ = env["strand"].(string)
		live, _ := env["strand_live"].(bool)
		return guid != "" && live
	})
	run, _, err := shuttleengine.FindRun(shuttleCfg, prime, guid)
	if err != nil {
		t.Fatalf("FindRun(%s): %v", guid, err)
	}

	// (3) one turn that starts a short background task, then wait for its turn end.
	// The start prompt's turn end already names the transcript, so only a turn-end count past it proves the background-task turn ended.
	// The pre-cycle address is asked first, so its turn does not delay the cycle past the background task's sleep.
	waitFor(t, 120, "the start prompt's turn to end", func() bool { return turnEnds(run.EventsPath) > 0 })
	addressBefore := askAgentAddress(t, reed, guid, run.EventsPath)
	turnEndsBefore := turnEnds(run.EventsPath)
	if err := reed.SendText(guid, fmt.Sprintf("Start a background shell task with `sleep %d; echo BGDONE` (run_in_background), then end your turn immediately without waiting for it.", smokeBackgroundSleepS), true); err != nil {
		t.Fatalf("send background-task turn: %v", err)
	}
	backgroundDue := time.Now().Add(smokeBackgroundSleepS * time.Second)
	waitFor(t, 180, "the background-task turn to end", func() bool {
		return turnEnds(run.EventsPath) > turnEndsBefore && smokeStatusIdle(t, reed, guid)
	})
	preCycleTranscript := latestTranscript(t, run.EventsPath)
	if preCycleTranscript == "" {
		t.Fatalf("no Stop payload names a transcript after %d turn ends", turnEnds(run.EventsPath))
	}
	prePane, _ := reed.CapturePane(guid)

	// (4)+(5) request one cycle and wait for it to settle.
	if out, code := smokeRun(t, exe, prime, 30*time.Second, "orch", "refresh"); code != 0 {
		t.Fatalf("orch refresh exited %d: %s", code, out)
	}
	var env map[string]any
	waitFor(t, 600, "cycle_count 1 in phase idle", func() bool {
		env = smokeStatus(t, exe, prime)
		count, _ := env["cycle_count"].(float64)
		return count == 1 && env["phase"] == string(orchengine.PhaseIdle)
	})

	handoff, _ := env["last_handoff"].(string)
	if handoff == "" {
		t.Fatalf("last_handoff is empty after the cycle: %v", env)
	}
	if filepath.Dir(handoff) != paths.HandoffsDir {
		t.Errorf("last_handoff %q is not under %q", handoff, paths.HandoffsDir)
	}
	body, err := os.ReadFile(handoff)
	if err != nil || len(bytes.TrimSpace(body)) == 0 {
		t.Fatalf("handoff %q unreadable or empty: %v", handoff, err)
	}

	pane, err := reed.CapturePane(guid)
	if err != nil {
		t.Fatalf("capture pane after the cycle: %v", err)
	}
	if !strings.Contains(pane, filepath.Base(handoff)) {
		t.Errorf("pane after the cycle does not show the resume prompt naming %q", handoff)
	}
	if strings.Contains(prePane, "run_in_background") && strings.Contains(pane, "run_in_background") {
		t.Errorf("pane after the cycle still shows the pre-cycle transcript")
	}
	if after := latestTranscript(t, run.EventsPath); after == preCycleTranscript {
		t.Errorf("transcript after the cycle equals the pre-cycle one (%s); /clear did not start a new context", after)
	}

	// Observations that never fail the test.
	// The background task's notification cannot arrive before its sleep ends, so the observation waits past that deadline first;
	// the address turn after it also gives a pending notification a turn to be delivered on.
	if wait := time.Until(backgroundDue.Add(smokeNotificationMargin)); wait > 0 {
		time.Sleep(wait)
	}
	addressAfter := askAgentAddress(t, reed, guid, run.EventsPath)
	resumedTranscript, _ := os.ReadFile(latestTranscript(t, run.EventsPath))
	finalPane, _ := reed.CapturePane(guid)
	t.Logf("background task notification reached the resumed session: transcript=%v pane=%v",
		bytes.Contains(resumedTranscript, []byte("BGDONE")), strings.Contains(finalPane, "BGDONE"))
	t.Logf("SendMessage address across /clear: before=%q after=%q stable=%v",
		addressBefore, addressAfter, addressBefore != "" && addressBefore == addressAfter)

	stopped = true
	if out, code := smokeRun(t, exe, prime, 30*time.Second, "orch", "stop"); code != 0 {
		t.Errorf("orch stop exited %d: %s", code, out)
	}
}

// smokeStatusIdle reports whether the session's pane shows an idle input box, via the pane capture alone (the provider's own probe is exercised by the watcher).
func smokeStatusIdle(t *testing.T, reed *reedengine.Engine, guid string) bool {
	t.Helper()
	pane, err := reed.CapturePane(guid)
	if err != nil {
		return false
	}
	return !strings.Contains(pane, "esc to interrupt")
}
