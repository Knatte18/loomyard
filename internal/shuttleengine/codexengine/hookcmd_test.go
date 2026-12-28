// hookcmd_test.go runs the guard and hook commands a Codex launch renders under sh, as Codex runs them.
// It reads what the recording hooks write back through the parsers.
// It also runs the idle wake against a stand-in codex executable.

package codexengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// hookCase is one row of the hook-command table.
type hookCase struct {
	name string
	// serial marks a row that sets environment variables, which a parallel subtest may not.
	serial bool
	run    func(t *testing.T)
}

// toolCallPayload returns a Codex PreToolUse payload of the tool toolName running command.
// The characters `<`, `>` and `&` of command stay unescaped, so a pattern greps them as written.
func toolCallPayload(t *testing.T, toolName, command string) string {
	t.Helper()
	var payload bytes.Buffer
	encoder := json.NewEncoder(&payload)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(map[string]any{"hook_event_name": "PreToolUse", "tool_name": toolName, "tool_input": map[string]any{"command": command}}); err != nil {
		t.Fatalf("encode payload: %v", err)
	}
	return payload.String()
}

// expectHook runs command under sh with payload and reports output other than want.
func expectHook(t *testing.T, command, payload, want string) {
	t.Helper()
	if got := runHook(t, command, payload); got != want {
		t.Errorf("hook on %q printed %q; want %q", payload, got, want)
	}
}

// questionDenyCases are the rows of the question-tool deny.
// A tool name ending in request_user_input or request_user_input_async is denied, a namespace prefix included.
// Any other tool, and a shell command that only mentions the name, pass.
func questionDenyCases(t *testing.T) []hookCase {
	row := func(name, toolName, command, want string) hookCase {
		payload := toolCallPayload(t, toolName, command)
		return hookCase{name: "QuestionDeny_" + name, run: func(t *testing.T) {
			expectHook(t, questionDenyCommand(), payload, want)
		}}
	}
	deny := shellguard.DenyOutput(steerQuestionDeny) + "\n"
	return []hookCase{
		row("QuestionTool", "request_user_input", "", deny),
		row("AsyncQuestionToolWithANamespacePrefix", "functionsrequest_user_input_async", "", deny),
		row("SpawnAgent", "collaborationspawn_agent", "", "{}\n"),
		row("ShellCommandMentioningTheTool", "Bash", `echo "tool_name":"request_user_input"`, "{}\n"),
	}
}

// guardCases are the rows of the rendered shell guards, matching and not.
// A guard of several patterns denies only when all match, and a pattern holding a single quote greps as written.
// In a command of several guards, the first in order that refuses the payload gives the deny.
func guardCases(t *testing.T, guards map[string]shellguard.Row) []hookCase {
	row := func(guard, command string, denied bool) hookCase {
		payload := toolCallPayload(t, "Bash", command)
		return hookCase{name: "Guard_" + guard + "_" + command, run: func(t *testing.T) {
			want := "{}\n"
			if denied {
				want = shellguard.DenyOutput(guards[guard].SteerFor(engineName)) + "\n"
			}
			expectHook(t, guardCommand([]shellguard.Row{guards["machine-sleep"], guards[guard], guards["headless-claude"]}, testLymPath), payload, want)
		}}
	}
	return []hookCase{
		row("push", "git push; claude -p x", true),
		row("push", "bash -c 'git push'", true),
		row("push", `bash -c "git push"`, true),
		row("machine-sleep", "systemctl hibernate", true),
		row("machine-sleep", "systemctl status", false),
		row("machine-sleep", "grep 'x; systemctl hibernate' f", false),
		row("shell-edit", "sed -i s/a/b/ f.go", true),
		row("shell-edit", "sed -n 1p f.go", false),
		row("computed-rm", "rm $DIR/f", true),
		row("computed-rm", "rm .scratch/a", false),
		row("refuse-raw", "go test ./internal/x", true),
		row("push", "git push origin main", true),
		row("llm-credit", "git commit -m x -m 'Co-Authored-By: Claude <x@y>'", true),
		row("llm-credit", "git commit -m x -m 'Co-Authored-By: Ann <x@y>'", false),
	}
}

// pythonGuardCases are the rows of the python guard, whose hook asks the lym binary it is rendered over.
// A stand-in lym logs its directory and arguments and exits as each row says.
// The hook denies unless that lym exits 0, a missing one included, and a command running no python never runs it.
func pythonGuardCases(t *testing.T, python shellguard.Row) []hookCase {
	// The stand-in is written once, before any row runs:
	// a row forking while a sibling still held its own stand-in open for writing could not execute it.
	standIn := filepath.Join(t.TempDir(), "lym")
	writeExecutable(t, standIn, "#!/bin/sh\necho \"$(pwd -P) $*\" >> \"$FAKE_LOG\"\nexit \"$FAKE_CODE\"\n")
	// lymExit is the stand-in's exit code; empty leaves no lym at the path.
	row := func(name, command, lymExit string, denied, wantAsked bool) hookCase {
		payload := toolCallPayload(t, "Bash", command)
		return hookCase{name: "Python_" + name, run: func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatalf("resolve temp dir: %v", err)
			}
			workDir, lymPath, logPath := filepath.Join(root, "work"), standIn, filepath.Join(root, "lym.log")
			mkdirAll(t, workDir)
			if lymExit == "" {
				lymPath = filepath.Join(root, "lym")
			}
			want := "{}\n"
			if denied {
				want = shellguard.DenyOutput(python.SteerFor(engineName)) + "\n"
			}
			env := fmt.Sprintf("FAKE_LOG=%s; FAKE_CODE=%s; export FAKE_LOG FAKE_CODE; ", shell.Posix().Quote(logPath), lymExit)
			expectHook(t, env+"cd "+shell.Posix().Quote(workDir)+"; "+guardCommand([]shellguard.Row{python}, lymPath), payload, want)
			wantLog := ""
			if wantAsked {
				wantLog = workDir + " shuttle " + shuttleengine.PythonAllowedHookVerb + "\n"
			}
			if logged, _ := os.ReadFile(logPath); string(logged) != wantLog {
				t.Errorf("lym runs = %q; want %q", logged, wantLog)
			}
		}}
	}
	return []hookCase{
		row("AllowedByTheHub", "python3 -c 1", "0", false, true),
		row("DeniedByTheHub", "python3 -c 1", "1", true, true),
		row("NoLymAtThePath", "python3 -c 1", "", true, false),
		row("NoPythonCommand", "ls -la", "1", false, false),
	}
}

// recordingCases are the rows of the recording hooks and the activity hook.
// Each recording hook appends a stamped payload the parsers read back, and each hook prints the empty decision.
func recordingCases() []hookCase {
	const earlier = "earlier\n"
	row := func(hook, payload string, wantKind shuttleengine.SessionSignalKind, wantMessages ...string) hookCase {
		return hookCase{name: "Record_" + hook, run: func(t *testing.T) {
			events := filepath.Join(t.TempDir(), "run dir's", "events.jsonl")
			mkdirAll(t, filepath.Dir(events))
			filekit.Write(t, events, earlier)
			expectHook(t, recordingCommand(hook, events), payload, "{}\n")

			data, found := strings.CutPrefix(readText(t, events), earlier)
			if !found {
				t.Fatalf("events = %q; want the hook to append", data)
			}
			signals, consumed := New().ParseSessionSignals([]byte(data))
			if consumed != len(data) {
				t.Errorf("consumed = %d; want the whole record, %d", consumed, len(data))
			}
			if len(signals) != 1 || signals[0].Kind != wantKind || signals[0].At.IsZero() {
				t.Errorf("signals = %+v; want one %s with its stamp time", signals, wantKind)
			}
			parsed, _ := New().ParseEvents([]byte(data))
			if len(parsed) != len(wantMessages) || len(parsed) == 1 && parsed[0].Message != wantMessages[0] {
				t.Errorf("ParseEvents() = %+v; want turn ends with messages %q", parsed, wantMessages)
			}
		}}
	}
	activity := hookCase{name: "Activity", run: func(t *testing.T) {
		events := filepath.Join(t.TempDir(), "events.jsonl")
		expectHook(t, activityCommand(events), "{}", "{}\n")
		if _, err := os.Stat(filepath.Join(filepath.Dir(events), shuttleengine.ActivityStampFileName)); err != nil {
			t.Errorf("activity stamp: %v; want it touched", err)
		}
	}}
	return []hookCase{
		row(hookEventSessionStart, sessionStartPayload, shuttleengine.SessionSignalSessionStart),
		row(hookEventUserPromptSubmit, userPromptSubmitPayload, shuttleengine.SessionSignalTurnStart),
		row(hookEventStop, stopPayload, shuttleengine.SessionSignalTurnEnd, "ok"),
		activity,
	}
}

// creelCases are the rows of the creel mail hook and the merged Stop hook.
// A stand-in lym on PATH records its arguments and input, and answers as told.
// With no flag neither hook runs it.
// With the flag set, mail that hook-read hands out is the hook's output, and the Stop hook then records no turn end.
func creelCases(t *testing.T) []hookCase {
	const (
		block       = `{"decision":"block","reason":"[creel] #1"}`
		toolPayload = `{"hook_event_name":"PostToolUse"}`
	)
	// Written once, before any row runs, so no row forks while the stand-in is open for writing.
	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "lym"), "#!/bin/sh\nprintf '%s|' \"$*\" >> \"$FAKE_CALLS\"; cat >> \"$FAKE_CALLS\"; printf '%s' \"$FAKE_OUT\"; exit \"$FAKE_CODE\"\n")
	// stop selects the merged Stop hook over the mail hook; an empty wantCall means the stand-in never ran.
	row := func(name string, stop, flag bool, fakeOut string, fakeCode int, wantOut, wantCall string, wantStops int) hookCase {
		return hookCase{name: "Creel_" + name, run: func(t *testing.T) {
			dir := t.TempDir()
			flagDir, calls, events := filepath.Join(dir, "flags"), filepath.Join(dir, "calls"), filepath.Join(dir, "events.jsonl")
			mkdirAll(t, flagDir)
			if flag {
				filekit.Write(t, filepath.Join(flagDir, "ly.alpha"), "")
			}
			command, payload := creelMailHookCommand(flagDir), toolPayload
			if stop {
				command, payload = creelStopHookCommand(flagDir, events), stopPayload
			}
			env := fmt.Sprintf("LYM_STRAND_NAME=ly:alpha; PATH=%s:$PATH; FAKE_CALLS=%s; FAKE_OUT=%s; FAKE_CODE=%d; export FAKE_CALLS FAKE_OUT FAKE_CODE; ",
				shell.Posix().Quote(binDir), shell.Posix().Quote(calls), shell.Posix().Quote(fakeOut), fakeCode)

			expectHook(t, env+command, payload, wantOut)
			if got, _ := os.ReadFile(calls); string(got) != wantCall {
				t.Errorf("stand-in lym recorded %q; want %q", got, wantCall)
			}
			data, _ := os.ReadFile(events)
			if parsed, _ := New().ParseEvents(data); len(parsed) != wantStops {
				t.Errorf("ParseEvents() = %+v; want %d turn ends", parsed, wantStops)
			}
		}}
	}
	return []hookCase{
		row("MailHookNoFlag", false, false, "", 0, "{}\n", "", 0),
		row("MailHookFlagStands", false, true, block, 0, block, "creel hook-read codex|"+toolPayload, 0),
		row("StopNoFlag", true, false, "", 0, "{}\n", "", 1),
		row("StopHandsOutMail", true, true, block, 0, block, "creel hook-read codex|"+stopPayload, 0),
		row("StopHandsOutNothing", true, true, "", 1, "", "creel hook-read codex|"+stopPayload, 1),
	}
}

// wakeIdleCases are the rows of the idle wake.
// A stand-in codex runs as `queue --thread <session_id> --message <text>` under the CODEX_HOME of the environment.
// A payload naming no session id starts nothing, and a queue that fails returns an error carrying its output.
func wakeIdleCases() []hookCase {
	const text = "[creel] #1 from \"ly:orch\": go\n[creel] #2 from \"ly:orch\": stop"
	// An empty wantError means the wake succeeds, and an empty wantRun that the stand-in never ran.
	row := func(name, script, payload, wantError, wantRun string) hookCase {
		return hookCase{name: "WakeIdle_" + name, serial: true, run: func(t *testing.T) {
			dir := t.TempDir()
			codex, ran := filepath.Join(dir, "codex"), filepath.Join(dir, "ran")
			writeExecutable(t, codex, "#!/bin/sh\nran="+shell.Posix().Quote(ran)+"\n"+script+"\n")
			t.Setenv(codexBinaryEnvKey, codex)
			t.Setenv(codexHomeEnvKey, "/lym-home")

			err := New().WakeIdle([]byte(payload), text)
			if wantError == "" && err != nil {
				t.Errorf("WakeIdle() error: %v", err)
			}
			if wantError != "" && (err == nil || !strings.Contains(err.Error(), wantError)) {
				t.Errorf("WakeIdle() error = %v; want one naming %q", err, wantError)
			}
			if got, _ := os.ReadFile(ran); string(got) != wantRun {
				t.Errorf("stand-in codex ran with %q; want %q", got, wantRun)
			}
		}}
	}
	const record = `printf '%s\n' "$CODEX_HOME" "$@" > "$ran"`
	return []hookCase{
		row("Queued", record, `{"hook_event_name":"Stop","session_id":"thread-1"}`, "", "/lym-home\nqueue\n--thread\nthread-1\n--message\n"+text+"\n"),
		row("NoSessionID", record, `{"hook_event_name":"Stop"}`, "session_id", ""),
		row("FailingQueue", "echo no such thread >&2\nexit 3", `{"session_id":"thread-1"}`, "no such thread", ""),
	}
}

// The table does not call t.Parallel: the idle wake's rows set LYM_CODEX_BINARY and CODEX_HOME, and run first.
func TestHookCommands_RunUnderSh(t *testing.T) {
	tiergate.Require(t, 1)

	guards := map[string]shellguard.Row{}
	everySwitch := shellguard.SwitchInputs{DenyPython: true, DenyPublish: true, ReadOnly: true}
	for _, row := range installedGuards(sampleRefuseRaw, guardInputs{SwitchInputs: everySwitch}) {
		guards[row.Name] = row
	}
	var tests []hookCase
	for _, cases := range [][]hookCase{
		wakeIdleCases(),
		questionDenyCases(t),
		guardCases(t, guards),
		pythonGuardCases(t, guards["python"]),
		recordingCases(),
		creelCases(t),
	} {
		tests = append(tests, cases...)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.serial {
				t.Parallel()
			}
			tt.run(t)
		})
	}
}
