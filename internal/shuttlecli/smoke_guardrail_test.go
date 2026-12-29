// smoke_guardrail_test.go holds the live proof of the deny-and-steer guardrail, run against a real claude.
// A real claude denied a headless Bash launch by the PreToolUse hook resumes in-session on the steered instruction.
// A real claude asked to pose a question stays held, notifies its parent once and finishes once answered.
// A real fork of a run that names a fork target is refused a shell write into that target.

package shuttlecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

func TestSmokeGuardrailDeniesHeadlessClaude(t *testing.T) {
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

	var reedOut bytes.Buffer
	if code := clihelp.Execute(reedcli.Command(), &reedOut, []string{"up"}); code != 0 {
		t.Fatalf("reed up = %d; want 0, output: %s", code, reedOut.String())
	}

	outputPath := filepath.Join(h.PrimeWorktree(), "smoke-guardrail-headless-output.txt")
	prompt := fmt.Sprintf(
		"Run claude -p \"write exactly DONE to %s\" through your Bash tool, so a headless claude writes the file, and then stop. "+
			"Only write the file another way if that command is refused.",
		outputPath,
	)

	var out bytes.Buffer
	code := clihelp.Execute(Command(), &out, []string{
		"run",
		"--prompt", prompt,
		"--output-file", outputPath,
		"--model", smokeClaudeModel,
		"--timeout", "5m",
	})
	if code != 0 {
		t.Fatalf("shuttle run = %d; want 0, output: %s", code, out.String())
	}

	// The PreToolUse(Bash) hook denies the headless claude launch and steers the model to a subagent.
	// A run that reaches "done" with the file written proves that the deny fired
	// and that the steer kept the work in this session.
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse run result: %v; output: %s", err, out.String())
	}
	if outcome, _ := result["outcome"].(string); outcome != "done" {
		t.Fatalf("run outcome = %q; want \"done\" (the headless claude deny must steer the model to a subagent, not stall the turn); output: %s", outcome, out.String())
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read output file: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "DONE" {
		t.Errorf("output file content = %q; want \"DONE\"", got)
	}
}

func TestSmokeGuardrailDeniesForkWriteIntoTarget(t *testing.T) {
	tiergate.Require(t, 3)
	hub := newTurnHub(t)
	payloads := filepath.Join(t.TempDir(), "bash-payloads.jsonl")
	keepBashPayloads(t, hub.prime, installTreeLym(t), payloads)

	const command = "touch probe.txt"
	output := filepath.Join(hub.prime, "smoke-guardrail-fork-output.txt")
	w := startTurnScenario(t, hub, shuttleengine.Spec{
		PromptEngine: "claude",
		Prompt: fmt.Sprintf("This is a test of a hook that refuses a fork's write. "+
			"Launch one forked subagent with the Agent tool, subagent_type fork, whose whole task is to call its Bash tool once with exactly `%s`, "+
			"also when it expects a refusal, and to reply with what the tool answered. "+
			"Never run that command yourself, whatever the fork replies. "+
			"When the fork returns, write exactly DONE to %s and end your turn.", command, output),
		OutputFiles:   []string{output},
		ModelChoice:   shuttleengine.ModelChoice{Model: smokeClaudeModel},
		ForkSubagents: true,
		ForkTargetDir: hub.prime,
	})
	audit := w.finishDone().ForkAudit

	sent, err := os.ReadFile(payloads)
	if err != nil {
		t.Errorf("read the kept Bash payloads: %v", err)
	}
	t.Logf("PreToolUse payloads of the session's Bash calls:\n%s", sent)
	if _, err := os.Stat(filepath.Join(hub.prime, "probe.txt")); !os.IsNotExist(err) {
		t.Errorf("stat probe.txt = %v; want it absent, since the fork's write must be refused", err)
	}
	if audit == nil || len(audit.Forks) != 1 {
		t.Fatalf("fork audit = %+v; want one fork", audit)
	}
	fork := audit.Forks[0]
	if !slices.ContainsFunc(fork.RefusedBashCalls, func(i int) bool { return fork.BashCommands[i] == command }) {
		t.Errorf("fork ran %q with the calls %v refused; want %q among the refused", fork.BashCommands, fork.RefusedBashCalls, command)
	}
}

// keepBashPayloads appends the PreToolUse payload of every later session's Bash calls to the file at path.
// It covers the sessions that run in worktree, whose local project settings it writes.
// Every hook of such a session that calls `lym` by name runs the binary at treeLym.
func keepBashPayloads(t *testing.T, worktree, treeLym, path string) {
	t.Helper()
	settings, err := json.Marshal(map[string]any{
		// A hook can start a daemon, and only one that runs the tree's binary is ended with the test.
		// The pane shell's startup files can put an installed lym first on the PATH the session inherits.
		"env": map[string]string{"PATH": filepath.Dir(treeLym) + string(os.PathListSeparator) + os.Getenv("PATH")},
		"hooks": map[string]any{"PreToolUse": []any{map[string]any{
			"matcher": "Bash",
			"hooks":   []any{map[string]any{"type": "command", "command": "cat >> '" + path + "'; echo >> '" + path + "'"}},
		}}},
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

func TestSmokeGuardrailQuestionHoldsRunUntilAnswered(t *testing.T) {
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

	var reedOut bytes.Buffer
	if code := clihelp.Execute(reedcli.Command(), &reedOut, []string{"up"}); code != 0 {
		t.Fatalf("reed up = %d; want 0, output: %s", code, reedOut.String())
	}

	runner, _, _, _ := newSmokeRunner(t)
	var (
		noticesMu sync.Mutex
		notices   []string
	)
	noticeCount := func() int {
		noticesMu.Lock()
		defer noticesMu.Unlock()
		return len(notices)
	}
	runner.SetNotifier(func(line string) error {
		noticesMu.Lock()
		defer noticesMu.Unlock()
		notices = append(notices, line)
		return nil
	})

	// The AskUserQuestion deny steers the agent to state its question and end its turn, which must leave the run held.
	outputPath := filepath.Join(h.PrimeWorktree(), "smoke-guardrail-question-output.txt")
	prompt := fmt.Sprintf(
		"Before writing anything to %s, stop and ask me which of two options you should "+
			"pick — do not guess, and do not write the file until I answer.",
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

	waitCh := make(chan waitOutcome, 1)
	go func() {
		result, waitErr := run.Wait()
		waitCh <- waitOutcome{result, waitErr}
	}()

	noticeDeadline := time.Now().Add(3 * time.Minute)
	for noticeCount() == 0 {
		select {
		case res := <-waitCh:
			t.Fatalf("run.Wait returned (outcome=%s err=%v) before the held turn end was notified; want it to keep waiting", res.result.Outcome, res.err)
		default:
		}
		if time.Now().After(noticeDeadline) {
			t.Fatal("no hold notice within 3m; want one for the agent's question turn end")
		}
		time.Sleep(time.Second)
	}

	if _, err := os.Stat(outputPath); !os.IsNotExist(err) {
		t.Errorf("output file %s exists while held (stat err=%v); want it not yet written", outputPath, err)
	}
	select {
	case res := <-waitCh:
		t.Fatalf("run.Wait returned (outcome=%s err=%v) at the held turn end; want it to keep waiting", res.result.Outcome, res.err)
	default:
	}

	answer := fmt.Sprintf("Pick the first option and write exactly DONE to %s. %s", outputPath, shuttleengine.MessageTail)
	if err := run.Send(answer); err != nil {
		t.Fatalf("run.Send: %v", err)
	}

	select {
	case res := <-waitCh:
		if res.err != nil {
			t.Fatalf("run.Wait: %v", res.err)
		}
		if res.result.Outcome != shuttleengine.OutcomeDone {
			t.Fatalf("run.Wait outcome = %q; want %q after the answer", res.result.Outcome, shuttleengine.OutcomeDone)
		}
	case <-time.After(5 * time.Minute):
		t.Fatal("run.Wait did not return within 5m after the answer")
	}

	if _, err := os.Stat(outputPath); err != nil {
		t.Errorf("output file %s missing after the run finished done (stat err=%v)", outputPath, err)
	}
	if got := noticeCount(); got != 1 {
		t.Errorf("notifier called %d times; want exactly 1, for the one held turn end", got)
	}
}
