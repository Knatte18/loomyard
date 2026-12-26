// start_test.go tests a run's real start path with Claude's own box and session readings over a fake pane.

package claudeengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// virtualClock is a clock whose Sleep advances it without waiting.
type virtualClock struct{ now time.Time }

func (c *virtualClock) Now() time.Time        { return c.now }
func (c *virtualClock) Sleep(d time.Duration) { c.now = c.now.Add(d) }

// cannedLaunchEngine is Claude with a canned Prepare, so every box and session reading is Claude's own.
type cannedLaunchEngine struct {
	*Claude
}

func (cannedLaunchEngine) Prepare(string, shuttleengine.Spec, shuttleengine.Config) (shuttleengine.Launch, error) {
	return shuttleengine.Launch{Cmd: "claude", SessionID: "start-test", PromptLine: "Read the prompt."}, nil
}

// gatedPane is a Claude pane that shows its startup gates in turn and then the idle capture.
// Each gate opens with the caret on its refusing option, and Enter there quits Claude, which sets refused.
type gatedPane struct {
	clock *virtualClock
	// gates holds the captures of the gates not yet accepted, the one on screen first.
	gates []string
	idle  string
	// lostMoves is how many caret moves the pane still loses.
	lostMoves int

	caretOnAccept bool
	refused       bool
	// keys and keyTimes hold each key pressed while a gate was on screen, and when.
	keys     []string
	keyTimes []time.Time
}

// caretToAccept redraws a gate capture with its caret on the accepting option in place of the refusing one.
var caretToAccept = strings.NewReplacer("❯ No, exit", "  No, exit", "  Yes, I", "❯ Yes, I")

func (p *gatedPane) capture(string) (string, error) {
	switch {
	case len(p.gates) == 0:
		return p.idle, nil
	case p.caretOnAccept:
		return caretToAccept.Replace(p.gates[0]), nil
	default:
		return p.gates[0], nil
	}
}

func (p *gatedPane) sendKey(_, key string) error {
	if len(p.gates) == 0 {
		return nil
	}
	p.keys = append(p.keys, key)
	p.keyTimes = append(p.keyTimes, p.clock.Now())
	switch {
	case key == "Enter" && p.caretOnAccept:
		p.gates, p.caretOnAccept = p.gates[1:], false
	case key == "Enter":
		p.refused = true
	case p.lostMoves > 0:
		p.lostMoves--
	default:
		p.caretOnAccept = !p.caretOnAccept
	}
	return nil
}

func TestStart_GatesWithALostMoveThenALoneEOLMarkBoxTakeStartupKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	idle, err := os.ReadFile(filepath.Join("testdata", "pane-idle-eol-mark.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	worktree := t.TempDir()
	clock := &virtualClock{now: time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)}
	pane := &gatedPane{clock: clock, gates: []string{realTrustGateCapture, realBypassGateCapture}, idle: string(idle), lostMoves: 1}
	reed := &shuttlefake.Reed{
		CapturePaneFn: pane.capture,
		// The captures have no escape sequences, so the styled capture is the same text.
		CapturePaneStyledFn: pane.capture,
		SendKeyFn:           pane.sendKey,
	}
	reed.AddStrandFn = func(spec reedengine.AddSpec) (reedengine.Strand, error) {
		strand := reedengine.Strand{GUID: "start-test-guid", Name: spec.Role, SessionID: spec.SessionID}
		reed.Strands = append(reed.Strands, reedengine.StrandStatus{GUID: strand.GUID, Name: strand.Name, Live: true})
		return strand, nil
	}

	claude := New()
	cfg := shuttleengine.Config{PollIntervalMS: 1000, LivenessEveryNPolls: 10, RunTimeoutMin: 60, StartupTimeoutS: 30, BackgroundShellWaitMin: 10}
	runner := shuttleengine.NewRunner(reed, shuttlefake.EngineSet(cannedLaunchEngine{claude}), worktree, worktree, cfg)
	runner.SetClock(clock)

	spec := shuttleengine.Spec{
		Prompt:      "start",
		OutputFiles: []string{filepath.Join(worktree, "output.md")},
		Role:        "start-test",
		Timeout:     time.Hour,
		Skills:      []string{"scribe:prose"},
	}
	run, err := runner.StartGated(spec, nil)
	if pane.refused {
		t.Errorf("Enter was pressed with the caret on the refusing option; keys: %v", pane.keys)
	}
	if err != nil || run == nil {
		t.Fatalf("StartGated = (%v, %v); want a run and a nil error", run, err)
	}

	if want := []string{"Down", "Down", "Enter", "Down", "Enter"}; !slices.Equal(pane.keys, want) {
		t.Fatalf("keys pressed at the gates = %v; want %v", pane.keys, want)
	}
	// The dismissal gap is 10 s here; the second gate's Enter follows its move at the next poll.
	if waited := pane.keyTimes[4].Sub(pane.keyTimes[2]); waited != 2*time.Second {
		t.Errorf("the second gate was accepted %s after the first; want 2s", waited)
	}

	pasted := make(map[string]bool)
	for _, call := range reed.PasteSubmitCalls {
		pasted[call.Text] = true
	}
	// No turn end reaches the events file, so the launch-carried load turn times out on the virtual clock.
	// The prompt then goes out without a typed load message.
	if !pasted["Read the prompt."] {
		t.Errorf("the pane never received the prompt; pastes: %v", reed.PasteSubmitCalls)
	}
	if loadMessage := claude.SkillLoadMessage(spec.Skills); pasted[loadMessage] {
		t.Errorf("the pane received the load message %q; the launch line carries it", loadMessage)
	}
}
