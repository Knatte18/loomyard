// smoke_interrupt_test.go proves the run loop's interrupt use case against a real claude in a real tmux pane:
// while a run's Wait blocks, its agent's turn can be stopped and sent a one-line replacement instruction
// without killing the pane or the session.

package shuttlecli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// midTurnActivityThreshold is how many pane-capture changes an input-ready pane must show across polls
// before the agent counts as mid-turn.
// A changing capture is the only mid-turn signal the pane gives.
// The provider TUI renders no streamed text mid-turn,
// so content could only match after the turn ended, and it cannot signal a turn in progress.
// Three changes at the one-second poll cadence mean about three seconds of sustained turn activity.
// That is shorter than a counting turn.
// An idle pane makes no changes, so it never reaches the threshold.
// Only input-ready captures take part, so launch noise cannot count.
// An input-ready pane has the provider TUI on screen.
const midTurnActivityThreshold = 3

// waitOutcome holds the result and error of a completed run.Wait() call.
type waitOutcome struct {
	result shuttleengine.Result
	err    error
}

// maxMidTurnAttempts bounds how many fresh runs are started to catch one mid-turn.
// The real claude process sometimes ends the counting turn on its own before that turn is observed.
// A retry is cheap,
// and it keeps one missed window from failing the test.
const maxMidTurnAttempts = 4

// startMidTurnCountingRun starts one shuttle run with a prompt that directs an open-ended counting task.
// It returns the run handle, the wait channel, and true once mid-turn is observed.
// It returns false when the run reaches a terminal outcome first.
// It also returns false when the window elapses without a terminal outcome or turn activity.
// In both cases it tears the strand down so the caller can retry with a fresh run.
func startMidTurnCountingRun(t *testing.T, runner *shuttleengine.Runner, engine shuttleengine.Engine, reedEngine *reedengine.Engine, shuttleCfg shuttleengine.Config, outputPath string) (run *shuttleengine.Run, waitCh chan waitOutcome, ok bool) {
	t.Helper()

	prompt := fmt.Sprintf(
		"Count out loud starting from 1, one number per line, going up forever with no "+
			"upper bound and no pause to ask anything — do not write any file and do not stop "+
			"counting until you are told otherwise. (The file %s only matters if you are later "+
			"told to write it.)",
		outputPath,
	)

	run, err := runner.Start(shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt:       prompt,
		OutputFiles:  []string{outputPath},
		ModelChoice:  shuttleengine.ModelChoice{Model: smokeClaudeModel},
		Timeout:      5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("runner.Start: %v", err)
	}

	waitCh = make(chan waitOutcome, 1)
	go func() {
		result, waitErr := run.Wait()
		waitCh <- waitOutcome{result, waitErr}
	}()

	guid := run.StrandGUID()

	// An attempt that ends before a usable mid-turn window is a transient miss against a live model, not a test failure,
	// so it is retried rather than hard-failed.
	// The strand is removed so a run that died, timed out, or was still mid-turn does not leak into the next attempt.
	// A failed removal is only logged.
	abandonAttempt := func(reason string) (*shuttleengine.Run, chan waitOutcome, bool) {
		t.Logf("%s; retrying with a fresh run", reason)
		if _, rerr := reedEngine.RemoveStrand(guid, false, ""); rerr != nil {
			t.Logf("cleanup: remove strand %s after abandoned attempt (non-fatal): %v", guid, rerr)
		}
		return nil, nil, false
	}

	// The activity window is generous relative to startup, so a slow launch alone is not mistaken for a hang.
	deadline := time.Now().Add(time.Duration(shuttleCfg.StartupTimeoutS)*time.Second + 120*time.Second)

	// Boot frames, where the provider TUI is not on screen yet, neither set the baseline nor count:
	// the shell echoing the launch line changes the pane too, but that is not turn activity.
	previousCapture := ""
	haveBaseline := false
	observedChanges := 0
	for {
		select {
		case res := <-waitCh:
			// The model sometimes ends the counting turn on its own;
			// that is not a test failure, only a missed window.
			return abandonAttempt(fmt.Sprintf("attempt reached a terminal outcome (%s, err=%v) before mid-turn was observed", res.result.Outcome, res.err))
		default:
		}
		if time.Now().After(deadline) {
			// A live turn repaints its spinner every second, so a silent pane means the provider TUI never came up or froze.
			// One miss does not fail the test:
			// a persistent hang exhausts maxMidTurnAttempts, and the test then fails.
			return abandonAttempt(fmt.Sprintf("timed out waiting for the pane to show turn activity (guid %s)", guid))
		}

		capture, err := reedEngine.CapturePane(guid)
		if err != nil {
			t.Logf("CapturePane during mid-turn poll (retrying): %v", err)
			time.Sleep(time.Second)
			continue
		}
		// Interrupt and Send require the input-ready StartupReady state,
		// so a detection here means the interrupt that follows finds the pane in it.
		if engine.Startup(capture) == shuttleengine.StartupReady {
			if haveBaseline && capture != previousCapture {
				observedChanges++
				if observedChanges >= midTurnActivityThreshold {
					return run, waitCh, true
				}
			}
			previousCapture, haveBaseline = capture, true
		}
		time.Sleep(time.Second)
	}
}

// pollFileContentEquals waits until the trimmed content of path equals want or deadline passes.
// It returns the last content read and whether that content matched want.
// A redirected agent keeps writing after the run's wait has already returned,
// so the file itself is the property to observe.
func pollFileContentEquals(path, want string, deadline time.Time) (last string, matched bool) {
	for {
		if data, err := os.ReadFile(path); err == nil {
			last = strings.TrimSpace(string(data))
			if last == want {
				return last, true
			}
		}
		if time.Now().After(deadline) {
			return last, false
		}
		time.Sleep(time.Second)
	}
}

func TestSmokeInterruptSendContinues(t *testing.T) {
	tiergate.Require(t, 3)
	llmkit.Claude(t, "LYM_REED_CLAUDE")

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	tmuxkit.ReleaseOnCleanup(t, h.Path)
	registerReedServer(t, h)
	t.Chdir(h.PrimeWorktree())
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.Execute(reedcli.Command(), &buf, []string{"down"})
	})

	// A strand can be bound to a pane only in a session that is up.
	var reedOut bytes.Buffer
	if code := clihelp.Execute(reedcli.Command(), &reedOut, []string{"up"}); code != 0 {
		t.Fatalf("reed up = %d; want 0, output: %s", code, reedOut.String())
	}

	// Keep the *Run handle Start returns instead of blocking on Runner.Run:
	// the test needs it to Interrupt/Send while Wait blocks in a goroutine.
	runner, engine, reedEngine, shuttleCfg := newSmokeRunner(t)

	outputPath := filepath.Join(h.PrimeWorktree(), "smoke-interrupt-output.txt")

	var run *shuttleengine.Run
	var waitCh chan waitOutcome
	for attempt := 1; attempt <= maxMidTurnAttempts; attempt++ {
		r, ch, ok := startMidTurnCountingRun(t, runner, engine, reedEngine, shuttleCfg, outputPath)
		if ok {
			run, waitCh = r, ch
			break
		}
		t.Logf("mid-turn attempt %d/%d did not catch the run mid-turn", attempt, maxMidTurnAttempts)
	}
	if run == nil {
		t.Fatalf("never observed the counting task genuinely underway after %d attempts", maxMidTurnAttempts)
	}

	if err := run.Interrupt(); err != nil {
		t.Fatalf("run.Interrupt: %v", err)
	}
	if err := run.Send(fmt.Sprintf("write exactly REDIRECTED to %s and stop", outputPath)); err != nil {
		t.Fatalf("run.Send: %v", err)
	}

	// The redirected instruction reaches the still-live pane and the agent eventually rewrites the output file.
	fileDeadline := time.Now().Add(3 * time.Minute)
	if last, matched := pollFileContentEquals(outputPath, "REDIRECTED", fileDeadline); !matched {
		t.Fatalf("output file content = %q after 3m; want %q (the interrupt+send sequence must have redirected the run)", last, "REDIRECTED")
	}

	// Drain Wait so the goroutine and reed/run-dir state settle before teardown.
	// The interrupted turn's Stop is a hold, so only the redirect turn's completion ends the run:
	// any error or outcome but OutcomeDone indicates a mechanism failure.
	select {
	case res := <-waitCh:
		t.Logf("run.Wait outcome=%s err=%v", res.result.Outcome, res.err)
		if res.err != nil {
			t.Fatalf("run.Wait: %v", res.err)
		}
		if res.result.Outcome != shuttleengine.OutcomeDone {
			t.Fatalf("run.Wait outcome = %q; want %q (any other outcome after a successful redirect indicates a real mechanism failure)", res.result.Outcome, shuttleengine.OutcomeDone)
		}
	case <-time.After(5 * time.Minute):
		t.Fatal("run.Wait did not return within 5m after the interrupt+send sequence")
	}
}

// newSmokeRunner returns a shuttleengine.Runner for the hub the test is chdir'd into, set up as in a real CLI run,
// with the engine, reed engine and config it was built from.
// Use it when a test needs the *Run handle Start returns, because a blocking run never hands that handle back.
func newSmokeRunner(t *testing.T) (*shuttleengine.Runner, shuttleengine.Engine, *reedengine.Engine, shuttleengine.Config) {
	t.Helper()

	cwd, err := lymcwd.Getwd()
	if err != nil {
		t.Fatalf("lymcwd.Getwd: %v", err)
	}
	layout, err := lymcwd.Resolve(cwd)
	if err != nil {
		t.Fatalf("lymcwd.Resolve: %v", err)
	}
	shuttleCfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: layout.AnchorPath()}, "shuttle")
	if err != nil {
		t.Fatalf("shuttleengine.LoadConfig: %v", err)
	}
	reedCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: layout.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("reedengine.LoadConfig: %v", err)
	}
	reedGeom, err := hubgeom.ReedGeometry(layout)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	reedEngine := reedengine.New(reedCfg, reedGeom, shuttleengines.EnvScrub())
	engine := claudeengine.NewFromConfig(shuttleCfg, fabricengine.ConfigDirs(layout))
	runner := shuttleengine.NewRunner(reedEngine, shuttlefake.EngineSet(engine), reedGeom.AnchorPath, reedGeom.WorktreeRoot, shuttleCfg)
	return runner, engine, reedEngine, shuttleCfg
}

// registerReedServer registers the hub's reed socket key, so that the reed boot finds the hermetic tmux server.
// Call it before the test's first reed boot.
func registerReedServer(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	reedCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("reedengine.LoadConfig: %v", err)
	}
	tmuxkit.KillOnCleanup(t, reedCfg.Tmux, reedengine.ServerName(h.Path))
}
