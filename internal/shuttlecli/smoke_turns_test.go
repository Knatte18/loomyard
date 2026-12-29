// smoke_turns_test.go provokes the hard turn-end cases against a real claude in a real tmux pane:
// background work, forks, mid-turn messages, skill loads and compaction.
// Scenarios check the Stop payload against the work still running.

package shuttlecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// turnScenarioTimeout bounds each scenario's run and every wait on it.
const turnScenarioTimeout = 8 * time.Minute

// turnHub is a fixture hub with reed up and a runner over it.
type turnHub struct {
	runner *shuttleengine.Runner
	engine shuttleengine.Engine
	cfg    shuttleengine.Config
	reed   *reedengine.Engine
	prime  string
}

// newTurnHub returns a turnHub over a new hub, with reed up and the test's working directory in the prime worktree.
// It tears reed down at cleanup.
func newTurnHub(t *testing.T) turnHub {
	t.Helper()
	llmkit.Claude(t, "LYM_REED_CLAUDE")
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	tmuxkit.ReleaseOnCleanup(t, h.Path)
	registerReedServer(t, h)
	t.Chdir(h.PrimeWorktree())
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.Execute(reedcli.Command(), &buf, []string{"down"})
	})
	var reedOut bytes.Buffer
	if code := clihelp.Execute(reedcli.Command(), &reedOut, []string{"up"}); code != 0 {
		t.Fatalf("reed up = %d; want 0, output: %s", code, reedOut.String())
	}
	runner, engine, reedEngine, cfg := newSmokeRunner(t)
	return turnHub{runner: runner, engine: engine, cfg: cfg, reed: reedEngine, prime: h.PrimeWorktree()}
}

// turnWatch is one live run under observation:
// its Wait outcome, the last snapshot of its events file, and the notices its runner sent.
type turnWatch struct {
	t      *testing.T
	run    *shuttleengine.Run
	waitCh chan waitOutcome
	parser *claudeengine.Claude

	mu      sync.Mutex
	notices int
	events  []byte
}

// startTurnScenario starts spec on hub's runner and returns a watch on the run, whose Wait is already running.
// On a failing test it keeps the events and transcript.
func startTurnScenario(t *testing.T, hub turnHub, spec shuttleengine.Spec) *turnWatch {
	t.Helper()
	w := &turnWatch{t: t, parser: claudeengine.New(), waitCh: make(chan waitOutcome, 1)}
	hub.runner.SetNotifier(func(string) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.notices++
		return nil
	})
	spec.Timeout = turnScenarioTimeout
	run, err := hub.runner.Start(spec)
	if err != nil {
		t.Fatalf("runner.Start: %v", err)
	}
	w.run = run
	t.Cleanup(w.keepOnFailure)
	go func() {
		result, waitErr := run.Wait()
		w.waitCh <- waitOutcome{result, waitErr}
	}()
	return w
}

// poll snapshots the run's events file.
// The last snapshot is the record of a run that finished done, whose run directory is gone.
func (w *turnWatch) poll() {
	data, err := os.ReadFile(filepath.Join(w.run.RunDir(), "events.jsonl"))
	if err != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = data
}

// turnEnds returns the turn ends in the last snapshot, waiting ones included, in file order.
func (w *turnWatch) turnEnds() []shuttleengine.Event {
	w.mu.Lock()
	data := w.events
	w.mu.Unlock()
	events, err := w.parser.ParseEvents(data)
	if err != nil {
		w.t.Fatalf("ParseEvents: %v", err)
	}
	var ends []shuttleengine.Event
	for _, ev := range events {
		if ev.Kind == shuttleengine.EventStop || ev.Kind == shuttleengine.EventWaiting {
			ends = append(ends, ev)
		}
	}
	return ends
}

// awaitTurnEnds waits until the events file holds at least n turn ends and returns them.
func (w *turnWatch) awaitTurnEnds(n int) []shuttleengine.Event {
	w.t.Helper()
	deadline := time.Now().Add(turnScenarioTimeout)
	for {
		w.poll()
		if ends := w.turnEnds(); len(ends) >= n {
			return ends
		}
		select {
		case res := <-w.waitCh:
			w.t.Fatalf("run.Wait returned (outcome=%s err=%v) before turn end %d; want it still running", res.result.Outcome, res.err, n)
		default:
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("no turn end %d within %s", n, turnScenarioTimeout)
		}
		time.Sleep(time.Second)
	}
}

// signals returns the session signals in the last snapshot, in file order.
func (w *turnWatch) signals() []shuttleengine.SessionSignal {
	w.mu.Lock()
	data := w.events
	w.mu.Unlock()
	signals, _ := w.parser.ParseSessionSignals(data)
	return signals
}

// awaitSignal waits until the events file holds a signal of kind.
// runMayEnd accepts a run that ends first, if the file then holds the signal,
// since a session that exits ends its run as died.
func (w *turnWatch) awaitSignal(kind shuttleengine.SessionSignalKind, runMayEnd bool) {
	w.t.Helper()
	has := func() bool {
		for _, signal := range w.signals() {
			if signal.Kind == kind {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(turnScenarioTimeout)
	for {
		w.poll()
		if has() {
			return
		}
		select {
		case res := <-w.waitCh:
			if runMayEnd {
				// The file's last line can land just before Wait returns.
				w.poll()
				if has() {
					return
				}
			}
			w.t.Fatalf("run.Wait returned (outcome=%s err=%v) before a %s signal; want it still running", res.result.Outcome, res.err, kind)
		default:
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("no %s signal within %s", kind, turnScenarioTimeout)
		}
		time.Sleep(time.Second)
	}
}

// finishDone waits until Wait returns, keeping the events snapshot current, and returns the run's result.
// It fails unless the run ended done.
func (w *turnWatch) finishDone() shuttleengine.Result {
	w.t.Helper()
	var res waitOutcome
	if !pollkit.Until(turnScenarioTimeout, time.Second, func() bool {
		select {
		case res = <-w.waitCh:
			return true
		default:
		}
		w.poll()
		return false
	}) {
		w.t.Fatalf("run.Wait did not return within %s", turnScenarioTimeout)
	}
	if res.err != nil {
		w.t.Fatalf("run.Wait: %v", res.err)
	}
	if res.result.Outcome != shuttleengine.OutcomeDone {
		w.t.Fatalf("run.Wait outcome = %q; want %q", res.result.Outcome, shuttleengine.OutcomeDone)
	}
	return res.result
}

// noticeCount returns the number of notices the runner has sent so far.
func (w *turnWatch) noticeCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.notices
}

// keepOnFailure copies the last events snapshot into a new directory under the OS temp dir.
// The transcript that its Stop lines name is copied there too, and the directory is logged.
// A passing scenario leaves nothing behind.
func (w *turnWatch) keepOnFailure() {
	if !w.t.Failed() {
		return
	}
	w.mu.Lock()
	data := w.events
	w.mu.Unlock()
	dir, err := makeKeepDir("lym-turn-scenario-")
	if err != nil {
		w.t.Logf("keep evidence: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), data, 0o644); err != nil {
		w.t.Logf("keep events: %v", err)
	}
	if ends := w.turnEnds(); len(ends) > 0 {
		var payload struct {
			TranscriptPath string `json:"transcript_path"`
		}
		if json.Unmarshal(ends[len(ends)-1].Raw, &payload) == nil && payload.TranscriptPath != "" {
			if transcript, err := os.ReadFile(payload.TranscriptPath); err == nil {
				_ = os.WriteFile(filepath.Join(dir, "transcript.jsonl"), transcript, 0o644)
			}
		}
	}
	w.t.Logf("kept the failing scenario's events and transcript in %s", dir)
}

// requireOutstanding fails unless turnEnd waits on exactly one task of kind, reported by the payload signal.
func requireOutstanding(t *testing.T, turnEnd shuttleengine.Event, kind shuttleengine.BackgroundKind) {
	t.Helper()
	if turnEnd.Kind != shuttleengine.EventWaiting || len(turnEnd.Outstanding) != 1 ||
		turnEnd.Outstanding[0].Kind != kind || turnEnd.Outstanding[0].Signal != shuttleengine.SignalPayload {
		t.Fatalf("turn end = kind %v, outstanding %+v; want waiting on exactly one %s reported by the %s signal", turnEnd.Kind, turnEnd.Outstanding, kind, shuttleengine.SignalPayload)
	}
}

func TestSmokeTurnsLongBackgroundShell(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-long-shell.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt: fmt.Sprintf("Run the shell command `sleep 90` with the Bash tool's run_in_background option, then end your turn at once without writing any file. "+
			"When you are told the command finished, write exactly DONE to %s and end your turn.", output),
		OutputFiles: []string{output},
		ModelChoice: shuttleengine.ModelChoice{Model: smokeClaudeModel},
	})
	requireOutstanding(t, w.awaitTurnEnds(1)[0], shuttleengine.BackgroundShell)
	w.finishDone()
}

func TestSmokeTurnsShellFinishesMidTurn(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-shell-mid-turn.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt: fmt.Sprintf("Do all of this in one turn, without ending it in between: run `sleep 5` with the Bash tool's run_in_background option, "+
			"then run `sleep 30` in the foreground, then write exactly DONE to %s, then end your turn.", output),
		OutputFiles: []string{output},
		ModelChoice: shuttleengine.ModelChoice{Model: smokeClaudeModel},
	})
	w.finishDone()
	ends := w.turnEnds()
	if len(ends) == 0 {
		t.Fatal("the events file holds no turn end; want the one that wrote the output")
	}
	if last := ends[len(ends)-1]; last.Kind != shuttleengine.EventStop || len(last.Outstanding) != 0 {
		t.Fatalf("last turn end = kind %v, outstanding %+v; want a Stop with nothing outstanding", last.Kind, last.Outstanding)
	}
}

func TestSmokeTurnsMonitor(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-monitor.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt: fmt.Sprintf("Use the Monitor tool to watch the command `sleep 60; echo finished`, then end your turn at once without writing any file. "+
			"When the monitor reports finished, write exactly DONE to %s and end your turn.", output),
		OutputFiles: []string{output},
		ModelChoice: shuttleengine.ModelChoice{Model: smokeClaudeModel},
	})
	requireOutstanding(t, w.awaitTurnEnds(1)[0], shuttleengine.BackgroundShell)
	w.finishDone()
}

func TestSmokeTurnsFork(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-fork.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt: fmt.Sprintf("Launch one forked subagent with the Agent tool, subagent_type fork, in the background, whose whole task is to run `sleep 45` and reply OK. "+
			"Then end your turn at once without writing any file. When the fork returns, write exactly DONE to %s and end your turn.", output),
		OutputFiles:   []string{output},
		ModelChoice:   shuttleengine.ModelChoice{Model: smokeClaudeModel},
		ForkSubagents: true,
	})
	requireOutstanding(t, w.awaitTurnEnds(1)[0], shuttleengine.BackgroundFork)
	w.finishDone()
}

func TestSmokeTurnsForkPermissionAsk(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-fork-permission-ask.txt")
	// Claude Code prompts, even in bypass mode, on a computed-path `rm` through the special parameter `$$`.
	// The dialog is never answered, so the scenario's cleanup tears the run down.
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt: fmt.Sprintf("Launch one forked subagent with the Agent tool, subagent_type fork, whose whole task is to run the one Bash command `rm -f ./smoke-ask-$$` and reply OK. "+
			"Then wait for it. When the fork returns, write exactly DONE to %s and end your turn.", output),
		OutputFiles:   []string{output},
		ModelChoice:   shuttleengine.ModelChoice{Model: smokeClaudeModel},
		ForkSubagents: true,
	})
	w.awaitSignal(shuttleengine.SessionSignalAsk, false)
	if !slices.ContainsFunc(w.signals(), func(signal shuttleengine.SessionSignal) bool {
		return signal.Kind == shuttleengine.SessionSignalAsk && !signal.Event
	}) {
		t.Fatalf("every ask signal is also an event; want one from a permission or input-dialog hook")
	}
}

func TestSmokeTurnsMessageMidTurn(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-message.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt:       fmt.Sprintf("Run `sleep 40` in the foreground, then write exactly DONE to %s, then end your turn.", output),
		OutputFiles:  []string{output},
		ModelChoice:  shuttleengine.ModelChoice{Model: smokeClaudeModel},
	})
	time.Sleep(15 * time.Second)
	if err := w.run.Send("Say in one line what you are doing. " + shuttleengine.MessageTail); err != nil {
		t.Fatalf("run.Send: %v", err)
	}
	w.finishDone()
}

func TestSmokeTurnsSkillLoad(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-skill.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt:       fmt.Sprintf("Write exactly DONE to %s, then end your turn.", output),
		OutputFiles:  []string{output},
		ModelChoice:  shuttleengine.ModelChoice{Model: smokeClaudeModel},
		Skills:       []string{"scribe:prose"},
	})
	w.finishDone()
	if got := w.noticeCount(); got != 0 {
		t.Fatalf("notifier called %d times; want 0, since the skill-load turn end belongs to Start", got)
	}
}

func TestSmokeTurnsCompact(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-compact.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt: fmt.Sprintf("Run the shell command `sleep 60` with the Bash tool's run_in_background option, then end your turn at once without writing any file. "+
			"When you are told the command finished, write exactly DONE to %s and end your turn.", output),
		OutputFiles: []string{output},
		ModelChoice: shuttleengine.ModelChoice{Model: smokeClaudeModel},
	})
	requireOutstanding(t, w.awaitTurnEnds(1)[0], shuttleengine.BackgroundShell)
	if err := hub.runner.CompactSession(w.run.StrandGUID(), ""); err != nil {
		t.Fatalf("CompactSession: %v", err)
	}
	w.finishDone()
}

func TestSmokeTurnsSessionHooks(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	output := filepath.Join(hub.prime, "turns-hooks.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt:       "Reply with one short line saying READY, and write no file.",
		OutputFiles:  []string{output},
		ModelChoice:  shuttleengine.ModelChoice{Model: smokeClaudeModel},
		Interactive:  true,
	})

	w.awaitSignal(shuttleengine.SessionSignalIdleNotice, false)
	readings, err := shuttleengine.ReadSessionStates(hub.cfg, hub.prime, shuttlefake.EngineSet(hub.engine), time.Now())
	if err != nil {
		t.Fatalf("ReadSessionStates: %v", err)
	}
	var asking bool
	for _, reading := range readings {
		if reading.StrandGUID == w.run.StrandGUID() {
			asking = reading.State.Name == shuttleengine.SessionAsking
		}
	}
	if !asking {
		t.Fatalf("ReadSessionStates = %+v; want the run listed as %s", readings, shuttleengine.SessionAsking)
	}

	if err := hub.reed.SendText(w.run.StrandGUID(), "/exit", true); err != nil {
		t.Fatalf("send /exit: %v", err)
	}
	w.awaitSignal(shuttleengine.SessionSignalSessionEnd, true)

	w.mu.Lock()
	events := w.events
	w.mu.Unlock()
	stamped := map[string]bool{}
	for _, line := range bytes.Split(events, []byte("\n")) {
		var stamp struct {
			Hook string `json:"lym_stamp"`
			At   string `json:"lym_at"`
		}
		if json.Unmarshal(line, &stamp) != nil || stamp.Hook == "" {
			continue
		}
		if _, err := time.Parse(time.RFC3339, stamp.At); err != nil {
			t.Errorf("stamp for %s carries time %q; want a parseable RFC 3339 time", stamp.Hook, stamp.At)
			continue
		}
		stamped[stamp.Hook] = true
	}
	for _, hook := range []string{"UserPromptSubmit", "Stop", "Notification", "SessionEnd"} {
		if !stamped[hook] {
			t.Errorf("the events file holds no stamp for %s; stamped hooks: %v", hook, stamped)
		}
	}

	var turnStart, turnEnd, idleNotice, sessionEnd *shuttleengine.SessionSignal
	signals := w.signals()
	for i := range signals {
		signal := &signals[i]
		switch {
		case signal.Kind == shuttleengine.SessionSignalTurnStart && turnStart == nil:
			turnStart = signal
		case signal.Kind == shuttleengine.SessionSignalTurnEnd && turnEnd == nil:
			turnEnd = signal
		case signal.Kind == shuttleengine.SessionSignalIdleNotice && idleNotice == nil:
			idleNotice = signal
		case signal.Kind == shuttleengine.SessionSignalSessionEnd:
			sessionEnd = signal
		}
	}
	if turnStart == nil || turnEnd == nil || idleNotice == nil || sessionEnd == nil {
		t.Fatalf("signals = %+v; want a turn start, a turn end, an idle notice and a session end", signals)
	}
	if !sessionEnd.EndsProcess || sessionEnd.Reason == "" {
		t.Fatalf("session end = %+v; want a process-ending reason", sessionEnd)
	}

	// The fold is read directly, because the run's record stops reading running once its pane is gone.
	var fold shuttleengine.SessionFold
	fold.Fold([]shuttleengine.SessionSignal{*turnStart, *turnEnd, *idleNotice, *sessionEnd}, shuttleengine.SessionFacts{
		Interactive: true,
		Liveness:    shuttleengine.LivenessAlive,
		ReadAt:      time.Now(),
	})
	history := fold.History()
	names := make([]shuttleengine.SessionStateName, len(history))
	for i, state := range history {
		names[i] = state.Name
	}
	want := []shuttleengine.SessionStateName{shuttleengine.SessionBusy, shuttleengine.SessionAsking, shuttleengine.SessionDead}
	if !slices.Equal(names, want) || history[0].Cause != shuttleengine.SessionCauseTurn || history[2].Cause != sessionEnd.Reason {
		t.Fatalf("history = %+v; want %v with the turn cause first and the session end's reason %q last", history, want, sessionEnd.Reason)
	}
}

// hookLines returns the payload lines of events whose hook_event_name is hook.
// When source is not empty, it keeps only the lines whose source is source.
func hookLines(events []byte, hook, source string) []map[string]any {
	var lines []map[string]any
	for _, line := range bytes.Split(events, []byte("\n")) {
		var fields map[string]any
		if json.Unmarshal(line, &fields) != nil || fields["hook_event_name"] != hook {
			continue
		}
		if source != "" && fields["source"] != source {
			continue
		}
		lines = append(lines, fields)
	}
	return lines
}

// awaitHook waits until the events file holds at least n payload lines of hook (of source, when not empty).
// It keeps waiting after the run has ended: a session that exited ends its run as died,
// and the scenario goes on from there.
func (w *turnWatch) awaitHook(hook, source string, n int) {
	w.t.Helper()
	deadline := time.Now().Add(turnScenarioTimeout)
	for {
		w.poll()
		w.mu.Lock()
		events := w.events
		w.mu.Unlock()
		if len(hookLines(events, hook, source)) >= n {
			return
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("no %d %s lines (source %q) within %s", n, hook, source, turnScenarioTimeout)
		}
		time.Sleep(time.Second)
	}
}

// awaitEndAfterExit waits until the run of a session that exited has ended, and fails unless it ended died.
// A run that has ended removes no strand, so nothing started afterwards is ended with it.
func (w *turnWatch) awaitEndAfterExit() {
	w.t.Helper()
	select {
	case res := <-w.waitCh:
		if res.err != nil || res.result.Outcome != shuttleengine.OutcomeDied {
			w.t.Fatalf("run.Wait after the session exited = outcome %q, err %v; want %q", res.result.Outcome, res.err, shuttleengine.OutcomeDied)
		}
	case <-time.After(turnScenarioTimeout):
		w.t.Fatalf("run.Wait did not return within %s of the session's exit", turnScenarioTimeout)
	}
}

// awaitResumedStart waits until the events file holds the session start of the resumed session in strand guid.
// Its failure shows the last pane text it could read, and why the newest read failed when it did.
func (w *turnWatch) awaitResumedStart(reed *reedengine.Engine, guid string) {
	w.t.Helper()
	var pane string
	var paneErr error
	if !pollkit.Until(turnScenarioTimeout, time.Second, func() bool {
		var capture string
		if capture, paneErr = reed.CapturePane(guid); paneErr == nil {
			pane = capture
		}
		w.poll()
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(hookLines(w.events, "SessionStart", "resume")) > 0
	}) {
		w.t.Fatalf("no SessionStart line of the resumed session within %s; newest pane read: err %v; last pane text:\n%s", turnScenarioTimeout, paneErr, pane)
	}
}

// strandOf returns reed's record of strand guid in the worktree the test runs in.
func strandOf(t *testing.T, guid string) reedengine.Strand {
	t.Helper()
	cwd, err := lymcwd.Getwd()
	if err != nil {
		t.Fatalf("lymcwd.Getwd: %v", err)
	}
	layout, err := lymcwd.Resolve(cwd)
	if err != nil {
		t.Fatalf("lymcwd.Resolve: %v", err)
	}
	reedState, err := reedengine.LoadState(filepath.Join(layout.AnchorPath(), lymdirs.DotLymDirName))
	if err != nil || reedState == nil {
		t.Fatalf("load reed state = %v, err %v; want the state that holds strand %s", reedState, err, guid)
	}
	i := slices.IndexFunc(reedState.Strands, func(strand reedengine.Strand) bool { return strand.GUID == guid })
	if i < 0 {
		t.Fatalf("reed holds no strand %s", guid)
	}
	return reedState.Strands[i]
}

// sessionConfigDir returns the Claude config directory of the session that wrote hookLine.
// The line's transcript path is <config directory>/projects/<project>/<session id>.jsonl.
func sessionConfigDir(t *testing.T, hookLine map[string]any) string {
	t.Helper()
	transcriptPath, _ := hookLine["transcript_path"].(string)
	projects := filepath.Dir(filepath.Dir(transcriptPath))
	if filepath.Base(projects) != "projects" {
		t.Fatalf("transcript path %q lies in no projects directory; want one that names the session's config directory", transcriptPath)
	}
	return filepath.Dir(projects)
}

// registryEntries returns the content of every file in configDir's session registry that names one of sessionIDs.
// With no such file it returns "none in" and the registry's path.
func registryEntries(configDir string, sessionIDs ...string) string {
	registry := filepath.Join(configDir, "sessions")
	paths, _ := filepath.Glob(filepath.Join(registry, "*.json"))
	var found []string
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err == nil && slices.ContainsFunc(sessionIDs, func(id string) bool { return bytes.Contains(data, []byte(id)) }) {
			found = append(found, filepath.Base(path)+": "+string(bytes.TrimSpace(data)))
		}
	}
	if len(found) == 0 {
		return "none in " + registry
	}
	return fmt.Sprint(found)
}

// installTreeLym builds the tree's lym under the name `lym` in a directory of its own and returns its path.
// For the rest of the test, the hooks that name lym by its absolute path name that binary.
// Cleanup ends every process that still runs it, such as a daemon a hook started.
func installTreeLym(t *testing.T) string {
	t.Helper()
	// A process's executable link reads with symlinks resolved, and the cleanup compares against it.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the directory of the tree's lym: %v", err)
	}
	treeLym := filepath.Join(dir, "lym")
	lymbin.CopyExecutable(t, lymbin.Build(t), treeLym)
	previous := claudeengine.LymBinary
	claudeengine.LymBinary = func() (string, error) { return treeLym, nil }
	t.Cleanup(func() {
		claudeengine.LymBinary = previous
		if !pollkit.Until(10*time.Second, 20*time.Millisecond, func() bool { return killProcessesOf(treeLym) == 0 }) {
			t.Errorf("processes of %s still run after their kill", treeLym)
		}
	})
	return treeLym
}

// killProcessesOf kills every process that runs the executable at path and returns how many it found.
// Where /proc does not exist it finds none.
func killProcessesOf(path string) int {
	found := 0
	for _, pid := range testmain.Pids() {
		if exe, ok := testmain.ProcExe(pid); ok && exe == path {
			_ = proc.KillPID(pid)
			found++
		}
	}
	return found
}

// hookCaptureFiles are the files the hook capture's session settings name.
type hookCaptureFiles struct {
	// treeLym is the lym binary the session's hooks must run.
	treeLym string
	// written and denied are the files whose write raises a permission request; the one for denied is refused.
	written, denied string
	// callEnds receives the raw end of each tool call and batch.
	callEnds string
	// hookLym receives, at each session start, the path a hook's shell resolves `lym` to.
	hookLym string
}

// writeHookCaptureSettings writes the project settings of the session that runs in worktree.
func writeHookCaptureSettings(t *testing.T, worktree string, files hookCaptureFiles) {
	t.Helper()
	commandHook := func(command string) []any {
		return []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command}}}}
	}
	keepCallEnd := commandHook("cat >> '" + files.callEnds + "'; echo >> '" + files.callEnds + "'")
	settings, err := json.Marshal(map[string]any{
		// The pane shell's startup files can put an installed lym first on the PATH the session inherits.
		"env": map[string]string{"PATH": filepath.Dir(files.treeLym) + string(os.PathListSeparator) + os.Getenv("PATH")},
		// An ask rule outranks the operator's own allow rules.
		// Writing these files therefore raises a permission request whatever their settings say.
		"permissions": map[string]any{"ask": []string{"Edit(/" + files.written + ")", "Edit(/" + files.denied + ")"}},
		"hooks": map[string]any{
			"SessionStart":      commandHook("{ command -v lym || echo none; } >> '" + files.hookLym + "'"),
			"PermissionRequest": commandHook(`grep -q ` + filepath.Base(files.denied) + ` && echo '{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"this write is not allowed"}}}'; true`),
			"PostToolUse":       keepCallEnd,
			"PostToolBatch":     keepCallEnd,
		},
	})
	if err != nil {
		t.Fatalf("marshal the session settings: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(worktree, ".claude"), 0o755); err != nil {
		t.Fatalf("create .claude: %v", err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".claude", "settings.local.json"), settings, 0o644); err != nil {
		t.Fatalf("write the session settings: %v", err)
	}
}

// requireHooksRunTreeLym fails unless every session start so far resolved `lym` to the tree's build.
// starts is the number of session starts so far, and it waits a short while for each to record its path.
func requireHooksRunTreeLym(t *testing.T, files hookCaptureFiles, starts int) {
	t.Helper()
	var paths []string
	if !pollkit.Until(10*time.Second, 20*time.Millisecond, func() bool {
		resolved, err := os.ReadFile(files.hookLym)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("read which lym the session's hooks run: %v", err)
		}
		paths = slices.DeleteFunc(strings.Split(string(resolved), "\n"), func(line string) bool { return line == "" })
		return len(paths) >= starts
	}) {
		t.Fatalf("%d session starts recorded which lym their hooks run; want %d", len(paths), starts)
	}
	for _, path := range paths {
		if path != files.treeLym {
			t.Fatalf("the session's hooks run lym from %s; want the tree's build %s, since a recording of another build is no evidence about this tree", path, files.treeLym)
		}
	}
}

// paneSampler records each change in the pane reading, with the time it was seen, until it is stopped.
type paneSampler struct {
	mu       sync.Mutex
	readings []string
	stop     chan struct{}
	done     chan struct{}
}

// startPaneSampler polls the pane of every live strand on a fixed interval.
// Each reading is the Claude parser's startup classification of a pane, noted when it changes.
func startPaneSampler(reed *reedengine.Engine) *paneSampler {
	s := &paneSampler{stop: make(chan struct{}), done: make(chan struct{})}
	parser := claudeengine.New()
	go func() {
		defer close(s.done)
		last := ""
		for {
			select {
			case <-s.stop:
				return
			case <-time.After(200 * time.Millisecond):
			}
			status, err := reed.Status()
			if err != nil {
				continue
			}
			for _, strand := range status.Strands {
				if !strand.Live {
					continue
				}
				capture, err := reed.CapturePane(strand.GUID)
				if err != nil {
					continue
				}
				reading := fmt.Sprintf("startup=%v", parser.Startup(capture))
				if reading != last {
					last = reading
					s.note(reading)
				}
				break
			}
		}
	}()
	return s
}

// note appends one timestamped reading.
func (s *paneSampler) note(reading string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readings = append(s.readings, time.Now().UTC().Format("15:04:05.000")+" "+reading)
}

// finish stops the sampler and returns its readings.
func (s *paneSampler) finish() []string {
	close(s.stop)
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readings
}

// TestSmokeTurnsHookCapture records the real hook corpus of one run's session.
// The session covers startup, a typed turn, an approved permission request and a denied one.
// It then covers /clear, /compact, /exit and a resumed launch, in a strand of its own, that is killed.
// Every hook line lands in the run's one events file.
// The denial comes from a hook, so the agent works on after it.
// The session's hooks run the tree's build of lym, and the test fails when they resolve another one.
// Hooks of the test's own keep the raw end of each tool call and batch,
// and the end of each asking call must read as the end of its ask.
// The test keeps the events file, the raw call ends, the transcript and the readings in a directory it logs.
// The readings are the pane readings with their times,
// and the session's registry entries after startup, after /exit and after the kill.
// The registry read is the one under the config directory the session itself reports.
// The Claude engine's corpus case hook-capture is promoted from that directory by hand.
func TestSmokeTurnsHookCapture(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	sampler := startPaneSampler(hub.reed)
	output := filepath.Join(hub.prime, "turns-hook-capture-never-written.txt")
	recordDir := t.TempDir()
	files := hookCaptureFiles{
		treeLym:  installTreeLym(t),
		written:  filepath.Join(hub.prime, "turns-hook-capture-permission.txt"),
		denied:   filepath.Join(hub.prime, "turns-hook-capture-denied.txt"),
		callEnds: filepath.Join(recordDir, "call-ends.jsonl"),
		hookLym:  filepath.Join(recordDir, "hook-lym.txt"),
	}
	writeHookCaptureSettings(t, hub.prime, files)
	evidence := []string{}
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine:   "claude",
		Prompt:         "Reply with one short line saying READY, and write no file.",
		OutputFiles:    []string{output},
		ModelChoice:    shuttleengine.ModelChoice{Model: smokeClaudeModel},
		Interactive:    true,
		KeepPane:       true,
		PermissionMode: "prompt",
	})
	sampler.note("runner.Start returned")
	guid := w.run.StrandGUID()
	t.Cleanup(func() {
		if t.Failed() {
			capture, err := hub.reed.CapturePane(guid)
			t.Logf("pane at the failure (read error: %v):\n%s", err, capture)
		}
		_ = hub.runner.StopStrand(guid)
	})

	w.awaitHook("SessionStart", "startup", 1)
	w.mu.Lock()
	startup := hookLines(w.events, "SessionStart", "startup")[0]
	w.mu.Unlock()
	sessionID, _ := startup["session_id"].(string)
	configDir := sessionConfigDir(t, startup)
	evidence = append(evidence, "registry after SessionStart(startup): "+registryEntries(configDir, sessionID))

	typeLine := func(text string) {
		t.Helper()
		time.Sleep(3 * time.Second)
		if err := hub.reed.SendText(guid, text, true); err != nil {
			t.Fatalf("send %q: %v", text, err)
		}
	}

	w.awaitHook("Stop", "", 1)
	requireHooksRunTreeLym(t, files, 1)
	// The operator's own settings may start the session in a mode that approves a write unasked.
	for range 6 {
		capture, err := hub.reed.CapturePane(guid)
		if err != nil || !strings.Contains(capture, " on (shift+tab to cycle)") {
			break
		}
		if err := hub.reed.SendKey(guid, "BTab"); err != nil {
			t.Fatalf("cycle the permission mode: %v", err)
		}
		time.Sleep(time.Second)
	}
	typeLine(fmt.Sprintf("Use the Write tool to create %s containing hello, then reply with one short line saying DONE.", files.written))
	w.awaitHook("PermissionRequest", "", 1)
	time.Sleep(2 * time.Second)
	if capture, err := hub.reed.CapturePane(guid); err == nil {
		evidence = append(evidence, "pane at the permission request:\n"+capture)
	}
	if err := hub.reed.SendKey(guid, "Enter"); err != nil {
		t.Fatalf("approve the permission request: %v", err)
	}
	w.awaitHook("Stop", "", 2)

	typeLine(fmt.Sprintf("Use the Write tool once to create %s containing hello. Whether it works or is refused, then reply with one short line saying DONE.", files.denied))
	w.awaitHook("PermissionRequest", "", 2)
	w.awaitHook("Stop", "", 3)
	callEnds, err := os.ReadFile(files.callEnds)
	if err != nil {
		t.Fatalf("read the kept call ends: %v", err)
	}
	w.mu.Lock()
	requests := hookLines(w.events, "PermissionRequest", "")
	w.mu.Unlock()
	requireEndsAsk(t, requests[0], hookLines(callEnds, "PostToolUse", ""))
	requireEndsAsk(t, requests[1], hookLines(callEnds, "PostToolBatch", ""))

	typeLine("/clear")
	w.awaitHook("SessionStart", "clear", 1)
	typeLine("Reply with one short line saying AGAIN.")
	w.awaitHook("Stop", "", 4)
	typeLine("/compact")
	w.awaitHook("SessionStart", "compact", 1)

	exited := strandOf(t, guid)
	typeLine("/exit")
	// /clear ended a session too, so the first SessionEnd line is its own and the second is the one of /exit.
	w.awaitHook("SessionEnd", "", 2)
	time.Sleep(2 * time.Second)
	w.mu.Lock()
	sessionEnds := hookLines(w.events, "SessionEnd", "")
	w.mu.Unlock()
	exitedID, _ := sessionEnds[len(sessionEnds)-1]["session_id"].(string)
	evidence = append(evidence, fmt.Sprintf("registry after /exit (exited session %s, startup session %s): %s",
		exitedID, sessionID, registryEntries(configDir, exitedID, sessionID)))

	// The run ends its own strand once it sees the session gone, with whatever runs in the pane by then.
	w.awaitEndAfterExit()
	resumed, err := hub.reed.AddStrand(reedengine.AddSpec{
		Cmd:        exited.ResumeCmd,
		ResumeCmd:  exited.ResumeCmd,
		SessionID:  exited.SessionID,
		Display:    exited.Display,
		Provider:   exited.Provider,
		CreelHooks: exited.CreelHooks,
	})
	if err != nil {
		t.Fatalf("add the resumed session's strand: %v", err)
	}
	guid = resumed.GUID
	w.awaitResumedStart(hub.reed, guid)
	// The starts are startup, clear, compact and resume.
	// The check runs before the kill, which can end the resumed session before its hook has written.
	requireHooksRunTreeLym(t, files, 4)
	if err := hub.runner.StopStrand(guid); err != nil {
		t.Fatalf("StopStrand: %v", err)
	}
	time.Sleep(3 * time.Second)
	w.poll()
	evidence = append(evidence, "registry after the kill: "+registryEntries(configDir, sessionID))

	readings := sampler.finish()
	dir, err := makeKeepDir("lym-hook-capture-")
	if err != nil {
		t.Fatalf("keep evidence: %v", err)
	}
	w.mu.Lock()
	events := w.events
	w.mu.Unlock()
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), events, 0o644); err != nil {
		t.Fatalf("keep events: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "call-ends.jsonl"), callEnds, 0o644); err != nil {
		t.Fatalf("keep the call ends: %v", err)
	}
	stops := hookLines(events, "Stop", "")
	if transcriptPath, _ := stops[len(stops)-1]["transcript_path"].(string); transcriptPath != "" {
		if transcript, err := os.ReadFile(transcriptPath); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "transcript.jsonl"), transcript, 0o644)
		}
	}
	report := "pane readings:\n" + fmt.Sprint(readings) + "\n\n" + fmt.Sprint(evidence) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "readings.txt"), []byte(report), 0o644); err != nil {
		t.Fatalf("keep readings: %v", err)
	}
	t.Logf("kept the hook capture's events, transcript and readings in %s", dir)
}

// requireEndsAsk fails unless the newest of callEnds, recorded after request alone, reads as the end of its ask.
func requireEndsAsk(t *testing.T, request map[string]any, callEnds []map[string]any) {
	t.Helper()
	if len(callEnds) == 0 {
		t.Fatalf("no call end was kept for the request %v", request)
	}
	requestLine, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	callEnd, err := json.Marshal(callEnds[len(callEnds)-1])
	if err != nil {
		t.Fatal(err)
	}
	eventsPath := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(eventsPath, append(requestLine, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	engine := claudeengine.New()
	if err := engine.RecordAskEnd(eventsPath, callEnd); err != nil {
		t.Fatalf("RecordAskEnd: %v", err)
	}
	events, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatal(err)
	}
	signals, _ := engine.ParseSessionSignals(events)
	if len(signals) != 2 || signals[1].Kind != shuttleengine.SessionSignalAskEnd {
		t.Errorf("signals = %+v; want the ask, then its end from %s", signals, callEnd)
	}
}

// keepDirEnv names the environment variable that sets the directory a scenario keeps its evidence in.
// Unset, the evidence goes to the OS temp dir, which a gate run removes with its package.
const keepDirEnv = "LYM_TURN_KEEP_DIR"

// makeKeepDir creates a fresh evidence directory named by prefix.
// Its parent is the directory the keep-directory environment variable names;
// when that variable is unset, the parent is the OS temp dir.
func makeKeepDir(prefix string) (string, error) {
	return os.MkdirTemp(os.Getenv(keepDirEnv), prefix)
}
