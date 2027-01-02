// smoke_helperturn_linux_test.go interrupts a turn of a real claude that has helper agents at work.
// It logs what the pane shows at several widths.

package shuttlecli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// helperPaneWidths are the pane widths a running turn is read at, the last one the width of the interrupt.
var helperPaneWidths = []int{220, 110, 80, 53, 220}

// lastRuleSpans reports whether capture's lowest horizontal rule is one unwrapped line of width cells.
// A frame drawn at another width and only rewrapped since does not qualify:
// its rule is then shorter or longer than width, or continues from a rule line above.
func lastRuleSpans(capture string, width int) bool {
	isRule := func(line string) bool { return line != "" && strings.Trim(line, "─") == "" }
	lines := strings.Split(capture, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if isRule(lines[i]) {
			return utf8.RuneCountInString(lines[i]) == width && (i == 0 || !isRule(lines[i-1]))
		}
	}
	return false
}

// The test is serial: it changes the working directory.
func TestSmokeInterruptStopsATurnWithHelpers(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	// The status line under the input box is lym's own, so the session needs a lym that runs.
	installTreeLym(t)
	folder := t.TempDir()
	mark := func(name string) string { return filepath.Join(folder, name) }
	prompt := fmt.Sprintf("This is a test of a terminal. Do these three steps in one turn, in order, and nothing else. "+
		"Step 1: run this Bash command in the foreground, with a timeout of 600000: `touch %s; until [ -e %s ]; do sleep 1; done`. "+
		"Step 2: start four forked subagents with the Agent tool, subagent_type fork, in one message, in the background. "+
		"The whole task of fork number N, from 1 to 4, is to run the Bash command `touch %s-N; sleep 500`, with its own number for N, "+
		"in the foreground with a timeout of 600000. "+
		"Step 3: without waiting for the forks, run this Bash command in the foreground, with a timeout of 600000: `touch %s; sleep 500`.",
		mark("alone"), mark("go-on"), mark("helper"), mark("with-helpers"))
	run, err := hub.runner.Start(shuttleengine.Spec{
		PromptEngine:  "claude",
		Prompt:        prompt,
		OutputFiles:   []string{filepath.Join(hub.prime, "helper-turn.txt")},
		ModelChoice:   shuttleengine.ModelChoice{Model: smokeClaudeModel},
		ForkSubagents: true,
		Interactive:   true,
		Timeout:       turnScenarioTimeout,
	})
	if err != nil {
		t.Fatalf("runner.Start: %v", err)
	}
	t.Cleanup(func() { _ = run.Stop() })
	guid := run.StrandGUID()

	awaitFiles := func(names ...string) {
		t.Helper()
		if !pollkit.Until(4*time.Minute, 200*time.Millisecond, func() bool {
			for _, name := range names {
				if _, err := os.Stat(mark(name)); err != nil {
					return false
				}
			}
			return true
		}) {
			pane, paneErr := hub.reed.CapturePane(guid)
			t.Fatalf("the session made no %v; pane (%v):\n%s", names, paneErr, pane)
		}
	}
	readAtWidths := func(phase string) {
		t.Helper()
		pane := strandOf(t, guid).PaneID
		for _, width := range helperPaneWidths {
			resize := execkit.Command("tmux", "-L", reedengine.ServerName(filepath.Dir(hub.prime)), "resize-window", "-t", pane, "-x", strconv.Itoa(width))
			if out, err := resize.CombinedOutput(); err != nil {
				t.Fatalf("resize the window to %d: %v: %s", width, err, out)
			}
			var gotWidth int
			var redrawn string
			var sizeErr, redrawErr error
			if !pollkit.Until(5*time.Second, 200*time.Millisecond, func() bool {
				gotWidth, _, sizeErr = hub.reed.PaneSize(guid)
				redrawn, redrawErr = hub.reed.CapturePane(guid)
				return sizeErr == nil && redrawErr == nil && gotWidth == width && lastRuleSpans(redrawn, width)
			}) {
				t.Fatalf("%s: the pane never redrew at width %d: width read %d (%v, %v)\n%s", phase, width, gotWidth, sizeErr, redrawErr, redrawn)
			}
			var running bool
			var readErr error
			pollkit.Until(5*time.Second, 200*time.Millisecond, func() bool {
				running, readErr = hub.runner.PaneRunningTurn(guid)
				return readErr == nil && running
			})
			capture, captureErr := hub.reed.CapturePane(guid)
			t.Logf("%s, width %d, running turn read: %v (%v, %v)\n%s", phase, width, running, readErr, captureErr, strings.TrimSpace(capture))
			if !running {
				t.Errorf("%s at width %d: the pane reads as no running turn", phase, width)
			}
		}
	}

	awaitFiles("alone")
	readAtWidths("alone")
	filekit.Write(t, mark("go-on"), "")
	awaitFiles("helper-1", "helper-2", "helper-3", "helper-4", "with-helpers")
	readAtWidths("with helpers")

	if err := hub.runner.Interrupt(guid); err != nil {
		t.Fatalf("Interrupt() with helpers at work = %v; want the turn interrupted", err)
	}
	var state shuttleengine.SessionState
	if !pollkit.Until(30*time.Second, 200*time.Millisecond, func() bool {
		readings, err := shuttleengine.ReadSessionStates(hub.cfg, hub.prime, shuttlefake.EngineSet(hub.engine), time.Now())
		if err != nil {
			return false
		}
		for _, reading := range readings {
			if reading.StrandGUID == guid {
				state = reading.State
			}
		}
		return state.Name != "" && !state.RunningTurn()
	}) {
		t.Errorf("the session after the interrupt = %+v; want no running turn", state)
	}
}
