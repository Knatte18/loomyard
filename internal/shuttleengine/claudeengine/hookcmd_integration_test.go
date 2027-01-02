//go:build !windows

// hookcmd_integration_test.go runs each shell command the engine renders under the shell it is written for:
// the hook, deny, status line and plugin hook commands under `sh`, and the env file content under `bash`.
// The deny pattern tables live with the shell guard rows, not here.

package claudeengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordingHookCommands returns the command of each recording hook in the generated settings, keyed by hook event name.
// The settings are generated for the events file at eventsPath.
// The interactive AskUserQuestion record is keyed "AskUserQuestion".
func recordingHookCommands(t *testing.T, eventsPath string) map[string]string {
	t.Helper()
	commands := map[string]string{}
	for _, interactive := range []bool{false, true} {
		data, err := buildSettings(eventsPath, interactive, shuttleengine.Config{}, Config{}, guardSwitches{}, "", "", "", "", 0, testLymPath, sessionScope{})
		if err != nil {
			t.Fatalf("buildSettings() error: %v", err)
		}
		var doc struct {
			Hooks map[string][]struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"hooks"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatalf("unmarshal settings: %v", err)
		}
		for event, entries := range doc.Hooks {
			for _, entry := range entries {
				switch {
				case event == "PreToolUse" && entry.Matcher == "AskUserQuestion":
					commands["AskUserQuestion"] = entry.Hooks[0].Command
				case event != "PreToolUse":
					commands[event] = entry.Hooks[0].Command
				}
			}
		}
	}
	return commands
}

// runHookCommand runs command under sh with stdin as its standard input and env as its environment.
// It returns the command's standard output and exit code.
func runHookCommand(t *testing.T, command, stdin string, env []string) (stdout string, exitCode int) {
	t.Helper()
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Fatalf("sh not found: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := execkit.CommandContext(ctx, shPath, "-c", command)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout = &out
	err = cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return out.String(), 0
	case errors.As(err, &exitErr):
		return out.String(), exitErr.ExitCode()
	}
	t.Fatalf("run hook: %v (ctx: %v)", err, ctx.Err())
	return "", -1
}

// writeExecutable writes content to path as an executable file, creating its directory.
// No process forks while the file is open for writing:
// a child forked then holds the write until it execs, and a start of the file fails with "text file busy".
func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte(content), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// makeDirs creates each of dirs and its parents.
func makeDirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// toolPayload returns the PreToolUse payload of a call of tool with input, its text left unescaped.
func toolPayload(t *testing.T, tool string, input map[string]any) string {
	t.Helper()
	var payload bytes.Buffer
	encoder := json.NewEncoder(&payload)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(map[string]any{"tool_name": tool, "tool_input": input}); err != nil {
		t.Fatal(err)
	}
	return payload.String()
}

// requireStampedPayload fails unless file is a stamp line naming hook, then payload byte for byte and a newline.
func requireStampedPayload(t *testing.T, file []byte, hook, payload string) {
	t.Helper()
	stampLine, rest, found := strings.Cut(string(file), "\n")
	var stamp map[string]string
	if !found || rest != payload+"\n" || json.Unmarshal([]byte(stampLine), &stamp) != nil || stamp["lym_stamp"] != hook {
		t.Fatalf("events file = %d bytes, first line %q; want the %s stamp line, then the %d-byte payload and a newline", len(file), stampLine, hook, len(payload))
	}
}

// requireParsesAsPayload fails unless ParseEvents reads file as the one event it reads from payload alone.
func requireParsesAsPayload(t *testing.T, file []byte, payload string) {
	t.Helper()
	claude := &Claude{}
	fromFile, err := claude.ParseEvents(file)
	if err != nil {
		t.Fatal(err)
	}
	fromPayload, err := claude.ParseEvents([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	if len(fromPayload) != 1 || !reflect.DeepEqual(fromFile, fromPayload) {
		t.Errorf("ParseEvents over the file = %+v; want the payload's %+v", fromFile, fromPayload)
	}
}

// turnHookFixture is the directory tree and stub scripts that the composed turn hook commands run against.
// The stub turn hook records its working directory and arguments, and its standard input, then prints and fails as told.
// The stub `lym` stands in for creel's mail command.
type turnHookFixture struct {
	binDir, flagDir, projectDir, eventsPath string
	hookArgvPath, hookStdinPath             string
	turnHookCommand                         string
}

const turnHookStrandName = "ly:turn-hook:driver"

// writeTurnHookStubs writes the stub turn hook and the stub `lym` into a fresh directory and returns it.
func writeTurnHookStubs(t *testing.T) string {
	t.Helper()
	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "turnhook"), "#!/bin/sh\nprintf '%s %s\\n' \"$(pwd -P)\" \"$*\" > \"$HOOK_ARGV\"\ncat > \"$HOOK_STDIN\"\necho hook-output\necho hook-error >&2\nexit \"$HOOK_EXIT\"\n")
	writeExecutable(t, filepath.Join(binDir, "lym"), "#!/bin/sh\ncat > /dev/null\n[ -n \"$STUB_OUT\" ] && printf '%s\\n' \"$STUB_OUT\"\nexit \"$STUB_EXIT\"\n")
	return binDir
}

// newTurnHookFixture lays out the fixture under a temp dir, over the stubs in binDir.
// The events file lives in eventsDir below that temp dir.
func newTurnHookFixture(t *testing.T, binDir, eventsDir string) turnHookFixture {
	t.Helper()
	root := t.TempDir()
	fx := turnHookFixture{
		binDir: binDir, flagDir: filepath.Join(root, "flags"), projectDir: filepath.Join(root, "project"),
		eventsPath:   filepath.Join(root, eventsDir, "events.jsonl"),
		hookArgvPath: filepath.Join(root, "hook-argv"), hookStdinPath: filepath.Join(root, "hook-stdin"),
	}
	makeDirs(t, fx.flagDir, fx.projectDir)
	resolvedProjectDir, err := filepath.EvalSymlinks(fx.projectDir)
	if err != nil {
		t.Fatal(err)
	}
	fx.projectDir = resolvedProjectDir
	fx.turnHookCommand = shell.Posix().Quote(filepath.Join(binDir, "turnhook"))
	return fx
}

// standFlag raises the strand's mail flag in the fixture's flag directory.
func (fx turnHookFixture) standFlag(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(fx.flagDir, agentname.FileName(turnHookStrandName)), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// env returns the environment the commands run in.
// The stub turn hook exits with hookExit, and the stub `lym` exits with lymExit after printing lymOut.
func (fx turnHookFixture) env(hookExit, lymExit, lymOut string) []string {
	return []string{
		"PATH=" + fx.binDir + ":/usr/bin:/bin", "CLAUDE_PROJECT_DIR=" + fx.projectDir, agentname.StrandNameEnv + "=" + turnHookStrandName,
		"HOOK_ARGV=" + fx.hookArgvPath, "HOOK_STDIN=" + fx.hookStdinPath, "HOOK_EXIT=" + hookExit,
		"STUB_EXIT=" + lymExit, "STUB_OUT=" + lymOut,
	}
}

// commands returns the UserPromptSubmit and Stop commands composed for the fixture.
// inHub gives the Stop command its creel merge.
func (fx turnHookFixture) commands(t *testing.T, inHub bool) (prompt, stop string) {
	t.Helper()
	flagDir := ""
	if inHub {
		flagDir = fx.flagDir
	}
	data, err := buildSettings(fx.eventsPath, false, shuttleengine.Config{}, Config{}, guardSwitches{}, "", fx.turnHookCommand, flagDir, "", 0, testLymPath, sessionScope{})
	if err != nil {
		t.Fatalf("buildSettings() error: %v", err)
	}
	doc := parseSettings(t, data)
	return firstHookCommand(t, doc, "UserPromptSubmit"), firstHookCommand(t, doc, "Stop")
}

// hookRow is one rendered command run once, with what it must do.
type hookRow struct {
	name string
	run  func(t *testing.T)
}

// recordingHookRows covers the commands that append a stamp line and the payload to the events file.
// The other hooks exit 0, and the Stop and ask record commands fail, when that file cannot be written.
// It writes the shared stub, so call it before the test goes parallel.
func recordingHookRows(t *testing.T) []hookRow {
	t.Helper()
	const payloadSize = 20000
	var rows []hookRow

	// failingDateDir holds a `date` that fails, beside the `cat` the hook still needs.
	failingDateDir := t.TempDir()
	catPath, err := exec.LookPath("cat")
	if err != nil {
		t.Fatalf("cat not found: %v", err)
	}
	if err := os.Symlink(catPath, filepath.Join(failingDateDir, "cat")); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(failingDateDir, "date"), "#!/bin/sh\nexit 1\n")

	roundTrips := []struct {
		hook    string
		stamped string
		fields  map[string]any
	}{
		{"Stop", "Stop", map[string]any{"hook_event_name": "Stop", "session_id": "s1", "last_assistant_message": "done"}},
		{"AskUserQuestion", "PreToolUse", map[string]any{
			"hook_event_name": "PreToolUse", "session_id": "s1", "tool_name": "AskUserQuestion",
			"tool_input": map[string]any{"questions": []any{map[string]any{"question": "which?"}}},
		}},
	}
	for _, tt := range roundTrips {
		rows = append(rows, hookRow{"Recording_" + tt.hook + "_RoundTrip", func(t *testing.T) {
			eventsPath := filepath.Join(t.TempDir(), "events.jsonl")
			command := recordingHookCommands(t, eventsPath)[tt.hook]
			payload := paddedPayload(t, tt.fields, payloadSize)

			before := time.Now().UTC().Truncate(time.Second)
			stdout, exitCode := runHookCommand(t, command, payload, os.Environ())
			after := time.Now().UTC()
			if stdout != "" || exitCode != 0 {
				t.Fatalf("hook stdout = %q, exit = %d; want no output and exit 0", stdout, exitCode)
			}
			file, err := os.ReadFile(eventsPath)
			if err != nil {
				t.Fatal(err)
			}
			requireStampedPayload(t, file, tt.stamped, payload)
			requireParsesAsPayload(t, file, payload)
			signals, _ := (&Claude{}).ParseSessionSignals(file)
			if len(signals) != 1 || signals[0].At.Before(before) || signals[0].At.After(after) {
				t.Errorf("signals = %+v; want one signal timed between %v and %v", signals, before, after)
			}
		}})
	}

	rows = append(rows, hookRow{"Recording_FailingDateAppendsThePayloadWithNoTime", func(t *testing.T) {
		eventsPath := filepath.Join(t.TempDir(), "events.jsonl")
		payload := paddedPayload(t, map[string]any{"hook_event_name": "Stop", "session_id": "s1"}, 200)
		stdout, exitCode := runHookCommand(t, recordingHookCommands(t, eventsPath)["Stop"], payload, []string{"PATH=" + failingDateDir})
		if stdout != "" || exitCode != 0 {
			t.Fatalf("hook stdout = %q, exit = %d; want no output and exit 0", stdout, exitCode)
		}
		file, err := os.ReadFile(eventsPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(string(file), "\n"+payload+"\n") {
			t.Fatalf("events file = %q; want it to end with the payload", file)
		}
		signals, _ := (&Claude{}).ParseSessionSignals(file)
		if len(signals) != 1 || !signals[0].At.IsZero() {
			t.Errorf("signals = %+v; want one signal with a zero time", signals)
		}
	}})

	unwritable := []struct {
		hook      string
		wantFails bool
	}{
		{"Stop", true},
		{"AskUserQuestion", true},
		{"UserPromptSubmit", false},
		{"StopFailure", false},
		{"Notification", false},
		{"SessionEnd", false},
	}
	for _, tt := range unwritable {
		rows = append(rows, hookRow{"Recording_" + tt.hook + "_UnwritableEventsFile", func(t *testing.T) {
			eventsPath := filepath.Join(t.TempDir(), "missing-dir", "events.jsonl")
			command := recordingHookCommands(t, eventsPath)[tt.hook]
			stdout, exitCode := runHookCommand(t, command, `{"hook_event_name":"x"}`, os.Environ())
			if stdout != "" || (exitCode != 0) != tt.wantFails {
				t.Errorf("hook stdout = %q, exit = %d; want no output and failure = %v", stdout, exitCode, tt.wantFails)
			}
		}})
	}
	return rows
}

// turnHookRows covers the prompt and Stop commands composed with a turn hook.
// The hook runs from the project directory with the engine name as its only argument and the payload on standard input.
// What it prints at a prompt is the command's output,
// and what it prints at a turn end is discarded.
// How it exits never reaches the command's exit status.
// The merged creel Stop command runs it whether mail continues the turn or the turn end is recorded.
// It writes the shared stubs, so call it before the test goes parallel.
func turnHookRows(t *testing.T) []hookRow {
	t.Helper()
	binDir := writeTurnHookStubs(t)
	const (
		mail    = `{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"mail"}}`
		echo    = `{"systemMessage":"echo"}`
		payload = `{"hook_event_name":"Stop","session_id":"s1"}`
	)
	tests := []struct {
		name            string
		event           string
		inHub           bool
		flagStands      bool
		eventsDir       string
		hookExit        string
		lymExit, lymOut string
		wantStdout      string
		wantRecord      bool
		wantFailure     bool
	}{
		{name: "UserPromptSubmit", event: "UserPromptSubmit", hookExit: "0", lymExit: "1", wantStdout: "hook-output\n", wantRecord: true},
		{name: "Stop", event: "Stop", hookExit: "0", lymExit: "1", wantRecord: true},
		{name: "StopInAHubWithNoMail", event: "Stop", inHub: true, hookExit: "0", lymExit: "1", wantRecord: true},
		{name: "PromptWithAFailingHook", event: "UserPromptSubmit", hookExit: "3", lymExit: "1", wantStdout: "hook-output\n", wantRecord: true},
		{name: "PromptWithAFailingHookAndAnUnwritableEventsFile", event: "UserPromptSubmit", eventsDir: "missing-dir", hookExit: "3", lymExit: "1", wantStdout: "hook-output\n"},
		{name: "StopWithAFailingHook", event: "Stop", hookExit: "3", lymExit: "1", wantRecord: true},
		{name: "StopWithAFailingHookAndAnUnwritableEventsFile", event: "Stop", eventsDir: "missing-dir", hookExit: "3", lymExit: "1", wantFailure: true},
		{name: "StopInAHubWithAFailingHook", event: "Stop", inHub: true, hookExit: "3", lymExit: "1", wantRecord: true},
		{name: "StopInAHubWithAFailingHookAndAnUnwritableEventsFile", event: "Stop", inHub: true, eventsDir: "missing-dir", hookExit: "3", lymExit: "1", wantFailure: true},
		{name: "MergedStopWithMailHandedOut", event: "Stop", inHub: true, flagStands: true, hookExit: "0", lymExit: "0", lymOut: mail, wantStdout: mail + "\n"},
		{name: "MergedStopWithAnEchoAloneHandedOut", event: "Stop", inHub: true, flagStands: true, hookExit: "0", lymExit: "1", lymOut: echo, wantStdout: echo + "\n", wantRecord: true},
		{name: "MergedStopWithNothingClaimed", event: "Stop", inHub: true, flagStands: true, hookExit: "0", lymExit: "1", wantRecord: true},
	}
	var rows []hookRow
	for _, tt := range tests {
		rows = append(rows, hookRow{"TurnHook_" + tt.name, func(t *testing.T) {
			fx := newTurnHookFixture(t, binDir, tt.eventsDir)
			if tt.flagStands {
				fx.standFlag(t)
			}
			prompt, command := fx.commands(t, tt.inHub)
			if tt.event == "UserPromptSubmit" {
				command = prompt
			}
			stdout, exitCode := runHookCommand(t, command, payload, fx.env(tt.hookExit, tt.lymExit, tt.lymOut))
			if stdout != tt.wantStdout || (exitCode != 0) != tt.wantFailure {
				t.Fatalf("hook stdout = %q, exit = %d; want %q and failure = %v", stdout, exitCode, tt.wantStdout, tt.wantFailure)
			}
			argv, err := os.ReadFile(fx.hookArgvPath)
			if want := fx.projectDir + " claude\n"; err != nil || string(argv) != want {
				t.Errorf("turn hook working directory and arguments = %q (err %v); want %q", argv, err, want)
			}
			stdin, err := os.ReadFile(fx.hookStdinPath)
			if err != nil || string(stdin) != payload {
				t.Errorf("turn hook standard input = %q (err %v); want the payload %q", stdin, err, payload)
			}
			file, _ := os.ReadFile(fx.eventsPath)
			if !tt.wantRecord {
				if len(file) != 0 {
					t.Errorf("events file = %q; want it empty", file)
				}
				return
			}
			requireStampedPayload(t, file, tt.event, payload)
		}})
	}
	return rows
}

// creelStopRows covers the merged creel Stop command and the open one.
// Mail written (the stub `lym` exits 0) leaves the events file empty and the output on standard output.
// Otherwise the turn end is recorded, and an echo alone stays the command's output.
// The open command records nothing and always exits 0.
// It writes the shared stub, so call it before the test goes parallel:
// a parallel test's fork could otherwise inherit the open write and fail the stub's exec with ETXTBSY.
func creelStopRows(t *testing.T) []hookRow {
	t.Helper()
	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "lym"), "#!/bin/sh\ncat > \"$STUB_STDIN.$1\"\n[ -n \"$STUB_OUT\" ] && printf '%s\\n' \"$STUB_OUT\"\nexit \"$STUB_EXIT\"\n")

	const (
		name = "ly:creel-stop:driver"
		mail = `{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"mail"}}`
		echo = `{"systemMessage":"echo"}`
	)
	tests := []struct {
		name        string
		flagStands  bool
		stubExit    string
		stubOut     string
		eventsDir   string
		wantStdout  string
		wantRecord  bool
		wantStubRun bool
		wantFailure bool
		// open runs the open Stop command in place of the merged command.
		open bool
		// turnHook gives the merged command the turn hook `lym slack hook`.
		turnHook bool
	}{
		{name: "FlagStandsAndMailIsWritten", flagStands: true, stubExit: "0", stubOut: mail, wantStdout: mail + "\n", wantStubRun: true},
		{name: "FlagStandsAndAnEchoAloneIsWritten", flagStands: true, stubExit: "1", stubOut: echo, wantStdout: echo + "\n", wantRecord: true, wantStubRun: true},
		{name: "FlagStandsAndNothingIsClaimed", flagStands: true, stubExit: "1", wantRecord: true, wantStubRun: true},
		{name: "FlagAbsent", stubExit: "0", stubOut: mail, wantRecord: true},
		{name: "UnwritableEventsFile", flagStands: true, stubExit: "1", eventsDir: "missing-dir", wantStubRun: true, wantFailure: true},
		{name: "OpenFlagStandsAndMailIsWritten", flagStands: true, stubExit: "0", stubOut: mail, wantStdout: mail + "\n", wantStubRun: true, open: true},
		{name: "OpenFlagStandsAndAnEchoReachesTheOperator", flagStands: true, stubExit: "1", stubOut: echo, wantStdout: echo + "\n", wantStubRun: true, open: true},
		{name: "OpenFlagAbsent", stubExit: "0", stubOut: mail, open: true},
		{name: "TurnHookGetsTheInputWhenMailIsWritten", flagStands: true, stubExit: "0", stubOut: mail, wantStdout: mail + "\n", wantStubRun: true, turnHook: true},
		{name: "TurnHookGetsTheInputWhenTheTurnEnds", stubExit: "0", stubOut: mail, wantRecord: true, turnHook: true},
	}
	var rows []hookRow
	for _, tt := range tests {
		rows = append(rows, hookRow{"CreelStop_" + tt.name, func(t *testing.T) {
			root := t.TempDir()
			flagDir, projectDir := filepath.Join(root, "flags"), filepath.Join(root, "project")
			makeDirs(t, flagDir, projectDir)
			stdinPrefix := filepath.Join(root, "stub-stdin")
			stdinPath, turnHookStdinPath := stdinPrefix+".creel", stdinPrefix+".slack"
			if tt.flagStands {
				if err := os.WriteFile(filepath.Join(flagDir, agentname.FileName(name)), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			eventsPath := filepath.Join(root, tt.eventsDir, "events.jsonl")
			turnHookCommand := ""
			if tt.turnHook {
				turnHookCommand = "lym slack hook"
			}
			command := creelStopHookCommand(shell.Posix().Quote(flagDir), shell.Posix().Quote(eventsPath), turnHookCommand)
			if tt.open {
				command = creelOpenStopHookCommand(shell.Posix().Quote(flagDir))
			}
			env := []string{
				"PATH=" + binDir + ":/usr/bin:/bin", "CLAUDE_PROJECT_DIR=" + projectDir, agentname.StrandNameEnv + "=" + name,
				"STUB_STDIN=" + stdinPrefix, "STUB_OUT=" + tt.stubOut, "STUB_EXIT=" + tt.stubExit,
			}
			payload := paddedPayload(t, map[string]any{"hook_event_name": "Stop", "session_id": "s1", "last_assistant_message": "done"}, 20000)

			stdout, exitCode := runHookCommand(t, command, payload, env)
			if stdout != tt.wantStdout || (exitCode != 0) != tt.wantFailure {
				t.Fatalf("hook stdout = %q, exit = %d; want %q and failure = %v", stdout, exitCode, tt.wantStdout, tt.wantFailure)
			}
			got, err := os.ReadFile(stdinPath)
			switch {
			case tt.wantStubRun && (err != nil || string(got) != payload):
				t.Errorf("the stub's standard input = %d bytes (err %v); want the %d-byte payload", len(got), err, len(payload))
			case !tt.wantStubRun && err == nil:
				t.Errorf("the stub ran with the flag absent")
			}
			turnHookInput, err := os.ReadFile(turnHookStdinPath)
			switch {
			case tt.turnHook && (err != nil || string(turnHookInput) != payload):
				t.Errorf("the turn hook's standard input = %d bytes (err %v); want the %d-byte payload", len(turnHookInput), err, len(payload))
			case !tt.turnHook && err == nil:
				t.Errorf("a turn hook ran with none given")
			}
			file, _ := os.ReadFile(eventsPath)
			if !tt.wantRecord {
				if len(file) != 0 {
					t.Errorf("events file = %q; want it empty", file)
				}
				return
			}
			requireStampedPayload(t, file, "Stop", payload)
			requireParsesAsPayload(t, file, payload)
		}})
	}
	return rows
}

// creelMailRows covers the creel mail hook and the idle waiter hook, each running a stub `lym` from PATH.
// The mail hook runs it from the project directory only while the strand's own flag stands.
// The waiter hook runs it from there whether or not a flag stands.
// It writes the shared stub, so call it before the test goes parallel.
func creelMailRows(t *testing.T) []hookRow {
	t.Helper()
	const name = "ly:creel-hook:driver-2"
	root := t.TempDir()
	flagDir, binDir, projectDir := filepath.Join(root, "flags"), filepath.Join(root, "bin"), filepath.Join(root, "project")
	makeDirs(t, flagDir, projectDir)
	writeExecutable(t, filepath.Join(binDir, "lym"), "#!/bin/sh\necho \"$(pwd -P) $*\"\n")
	if err := os.WriteFile(filepath.Join(flagDir, agentname.FileName(name)), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	resolvedProjectDir, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	mail, waiter := creelMailHookCommand(shell.Posix().Quote(flagDir)), creelWaitHookCommand()
	mailRan, waiterRan := resolvedProjectDir+" creel hook-read claude\n", resolvedProjectDir+" creel hook-wait claude\n"

	tests := []struct {
		name    string
		command string
		env     []string
		want    string
	}{
		{"MailFlagStands", mail, []string{agentname.StrandNameEnv + "=" + name}, mailRan},
		{"MailAnotherStrandsFlag", mail, []string{agentname.StrandNameEnv + "=ly:creel-hook:driver"}, ""},
		{"MailEmptyName", mail, []string{agentname.StrandNameEnv + "="}, ""},
		{"MailUnsetName", mail, nil, ""},
		{"WaiterWithTheFlagStanding", waiter, []string{agentname.StrandNameEnv + "=" + name}, waiterRan},
		{"WaiterWithNoFlag", waiter, nil, waiterRan},
	}
	var rows []hookRow
	for _, tt := range tests {
		rows = append(rows, hookRow{"Creel_" + tt.name, func(t *testing.T) {
			env := append([]string{"PATH=" + binDir + ":/usr/bin:/bin", "CLAUDE_PROJECT_DIR=" + projectDir}, tt.env...)
			stdout, exitCode := runHookCommand(t, tt.command, `{"hook_event_name":"PostToolUse"}`, env)
			if stdout != tt.want || exitCode != 0 {
				t.Errorf("hook stdout = %q, exit = %d; want %q and exit 0", stdout, exitCode, tt.want)
			}
		}})
	}
	return rows
}

// askEndRows covers the life of two agents' asks through the hook commands and the record the ask-end verb writes.
// A `lym` wrapper keeps the arguments a command hands the verb and passes the call on to the built binary.
// The session reads asking until the call of each agent has ended, and with no ask open a call's end starts no verb.
// It builds the binary and writes the wrapper, so call it before the test goes parallel.
func askEndRows(t *testing.T) []hookRow {
	t.Helper()
	realLym := lymbin.Build(t)
	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "lym"), "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$STUB_ARGV\"\ncd \"$HOME\" && exec \"$REAL_LYM\" \"$@\"\n")

	return []hookRow{{"AskEnd_EachAgentsCallReleasesItsOwnAsk", func(t *testing.T) {
		runDir := t.TempDir()
		eventsPath, argvPath := filepath.Join(runDir, "events.jsonl"), filepath.Join(runDir, "argv")
		env := []string{"PATH=" + binDir + ":/usr/bin:/bin", "HOME=" + runDir, "REAL_LYM=" + realLym, "STUB_ARGV=" + argvPath}
		commands := recordingHookCommands(t, eventsPath)
		denied := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "rm -f ./a-$$"}}
		allowed := map[string]any{"agent_id": "fork-1", "tool_name": "Write", "tool_input": map[string]any{"file_path": "/w/a.go", "content": "a<b"}}
		allowedEnd := map[string]any{"tool_response": map[string]any{"filePath": "/w/a.go"}}
		for key, value := range allowed {
			allowedEnd[key] = value
		}
		steps := []struct {
			hook   string
			fields map[string]any
			// wantVerb is whether the command starts the ask-end verb.
			wantVerb  bool
			wantState shuttleengine.SessionStateName
		}{
			{"UserPromptSubmit", nil, false, shuttleengine.SessionBusy},
			{"PostToolUse", map[string]any{"tool_name": "Read"}, false, shuttleengine.SessionBusy},
			{"PermissionRequest", denied, false, shuttleengine.SessionAsking},
			{"PermissionRequest", allowed, false, shuttleengine.SessionAsking},
			{"Notification", map[string]any{"notification_type": "permission_prompt"}, false, shuttleengine.SessionAsking},
			{"PostToolUseFailure", map[string]any{"tool_name": "Read"}, true, shuttleengine.SessionAsking},
			{"PostToolBatch", map[string]any{"tool_calls": []any{denied}}, true, shuttleengine.SessionAsking},
			{"PostToolUse", allowedEnd, true, shuttleengine.SessionBusy},
			{"PostToolBatch", map[string]any{"agent_id": "fork-1"}, false, shuttleengine.SessionBusy},
		}
		for i, step := range steps {
			payload := strings.TrimSuffix(signalPayload(t, step.hook, step.fields), "\n")
			if stdout, exitCode := runHookCommand(t, commands[step.hook], payload, env); stdout != "" || exitCode != 0 {
				t.Fatalf("step %d, %s: stdout = %q, exit = %d; want no output and exit 0", i, step.hook, stdout, exitCode)
			}
			argv, err := os.ReadFile(argvPath)
			if started := err == nil; started != step.wantVerb {
				t.Fatalf("step %d, %s: the verb started = %v; want %v", i, step.hook, started, step.wantVerb)
			}
			if step.wantVerb {
				if want := "shuttle hook-ask-end claude " + eventsPath + "\n"; string(argv) != want {
					t.Fatalf("step %d, %s: verb arguments = %q; want %q", i, step.hook, argv, want)
				}
				if err := os.Remove(argvPath); err != nil {
					t.Fatal(err)
				}
			}
			events, err := os.ReadFile(eventsPath)
			if err != nil {
				t.Fatal(err)
			}
			signals, _ := New().ParseSessionSignals(events)
			var fold shuttleengine.SessionFold
			fold.Fold(signals, shuttleengine.SessionFacts{Liveness: shuttleengine.LivenessAlive})
			if got := fold.State().Name; got != step.wantState {
				t.Fatalf("step %d, %s: session state = %s; want %s", i, step.hook, got, step.wantState)
			}
		}
	}}}
}

// standingDenyRows covers the rendered PreToolUse deny commands: a matching call echoes the deny JSON.
// Any other call prints nothing, and every command exits 0.
// It builds the binary the rendered-edit deny asks, so call it before the test goes parallel.
func standingDenyRows(t *testing.T) []hookRow {
	t.Helper()
	shellDeny := func(row string) standingDeny { return renderShellGuard(shellRow(t, row), testLymPath) }
	denies := claudeDenies(lymbin.Build(t))
	claudeDeny := func(steer string) standingDeny {
		index := slices.IndexFunc(denies, func(deny standingDeny) bool { return deny.steer == steer })
		if index < 0 {
			t.Fatalf("claudeDenies() holds no deny with the steer %q", steer)
		}
		return denies[index]
	}
	agent, trailingSpace := claudeDeny(steerAgentWorktreeDeny), claudeDeny(steerEditTrailingSpaceDeny)
	bash := func(command string) map[string]any { return map[string]any{"command": command} }
	outputFiles := []string{"/work/verdict.md"}
	readOnlyEdit := standingDeny{command: readOnlyEditDenyCommand(outputFiles), steer: steerReadOnlyEditDeny(outputFiles)}
	renderedEdit := claudeDeny(shuttleengine.RenderedEditSteer)
	rendered := filepath.Join(t.TempDir(), "PATTERN.local.md")
	if err := os.WriteFile(rendered, []byte(heddleengine.Marker+"\n\nRules.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		deny   standingDeny
		tool   string
		input  map[string]any
		denied bool
	}{
		{"MachineSleep", shellDeny("machine-sleep"), "Bash", bash("systemctl hibernate"), true},
		{"MachineSleep_Status", shellDeny("machine-sleep"), "Bash", bash("systemctl status"), false},
		{"MachineSleep_QuotedInAGrep", shellDeny("machine-sleep"), "Bash", bash("grep 'x; systemctl hibernate' f"), false},
		{"ShellEdit", shellDeny("shell-edit"), "Bash", bash("sed -i s/a/b/ f"), true},
		{"ShellEdit_Print", shellDeny("shell-edit"), "Bash", bash("sed -n 1p f"), false},
		{"ComputedRm", shellDeny("computed-rm"), "Bash", bash("rm $DIR/f"), true},
		{"ComputedRm_LiteralPath", shellDeny("computed-rm"), "Bash", bash("rm .scratch/a"), false},
		{"AgentWorktreeIsolation", agent, "Agent", map[string]any{"description": "d", "prompt": "p", "isolation": "worktree"}, true},
		{"AgentNoIsolation", agent, "Agent", map[string]any{"description": "d", "prompt": "p", "subagent_type": "general-purpose"}, false},
		{"AgentPromptQuotesTheField", agent, "Agent", map[string]any{"description": "d", "prompt": `never pass "isolation": "worktree"`}, false},
		{"TrailingSpace_OldText", trailingSpace, "Edit", map[string]any{"file_path": "f", "old_string": "say \"a\" ", "new_string": "b"}, true},
		{"TrailingSpace_NewText", trailingSpace, "Edit", map[string]any{"file_path": "f", "old_string": "a", "new_string": "b "}, true},
		{"TrailingSpace_InAListOfEdits", trailingSpace, "MultiEdit", map[string]any{"file_path": "f", "edits": []map[string]any{{"old_string": "a", "new_string": "b"}, {"old_string": "c ", "new_string": "d "}}}, true},
		{"TrailingSpace_SpacesInsideTheTexts", trailingSpace, "Edit", map[string]any{"file_path": "f", "old_string": " a b\n", "new_string": "\tc d"}, false},
		{"TrailingSpace_TextQuotesTheField", trailingSpace, "Edit", map[string]any{"file_path": "f", "old_string": `{"old_string": "a "}`, "new_string": "b"}, false},
		{"ReadOnlyEdit_OutputFile", readOnlyEdit, "Edit", map[string]any{"file_path": "/work/verdict.md", "old_string": "a", "new_string": "b"}, false},
		{"ReadOnlyWrite_OutputFile", readOnlyEdit, "Write", map[string]any{"file_path": "/work/verdict.md", "content": "x"}, false},
		{"ReadOnlyNotebookEdit_OutputFile", readOnlyEdit, "NotebookEdit", map[string]any{"notebook_path": "/work/verdict.md", "new_source": "x"}, false},
		{"ReadOnlyEdit_OtherFile", readOnlyEdit, "Edit", map[string]any{"file_path": "/work/other.go", "old_string": "a", "new_string": "b"}, true},
		{"ReadOnlyWrite_PathExtendingTheOutputFile", readOnlyEdit, "Write", map[string]any{"file_path": "/work/verdict.md.bak", "content": "x"}, true},
		{"ReadOnlyWrite_OutputFileNamedInTheContentOnly", readOnlyEdit, "Write", map[string]any{"file_path": "/work/other.go", "content": `"file_path": "/work/verdict.md"`}, true},
		{"ReadOnlyWrite_NoPathField", readOnlyEdit, "Write", map[string]any{"content": "x"}, true},
		{"RenderedEdit", renderedEdit, "Edit", map[string]any{"file_path": rendered, "old_string": "Rules", "new_string": "Rule"}, true},
		{"RenderedEdit_OtherFile", renderedEdit, "Write", map[string]any{"file_path": rendered + ".new", "content": heddleengine.Marker}, false},
	}
	row := func(name string, deny standingDeny, payload string, denied bool) hookRow {
		return hookRow{"Deny_" + name, func(t *testing.T) {
			stdout, exitCode := runHookCommand(t, deny.command, payload, os.Environ())
			want := ""
			if denied {
				want = shellguard.DenyOutput(deny.steer) + "\n"
			}
			if stdout != want || exitCode != 0 {
				t.Errorf("hook on %s: stdout = %q, exit = %d; want %q and exit 0", payload, stdout, exitCode, want)
			}
		}}
	}
	var rows []hookRow
	for _, tt := range tests {
		rows = append(rows, row(tt.name, tt.deny, toolPayload(t, tt.tool, tt.input), tt.denied))
	}
	// The same call is refused in a fork alone.
	call := toolPayload(t, "Write", map[string]any{"file_path": "f", "content": `"agent_type": "fork"`})
	calledBy := func(agentType string) string { return `{"agent_id":"a1","agent_type":"` + agentType + `",` + call[1:] }
	forkEdit := claudeDeny(steerForkEditDeny)
	return append(rows,
		row("ForkEdit_InAFork", forkEdit, calledBy(forkSubagentType), true),
		row("ForkEdit_InAFreshSubagent", forkEdit, calledBy("general-purpose"), false),
		row("ForkEdit_InTheSession", forkEdit, call, false),
	)
}

// pythonDenyRows covers the python guard, which asks a stub `lym` whether the hub allows Python before it denies.
// It denies unless the stub exits 0, also when no lym stands at the path or the project directory cannot be entered.
// A command that runs no python never runs lym.
// It writes the shared stub, so call it before the test goes parallel.
func pythonDenyRows(t *testing.T) []hookRow {
	t.Helper()
	row := shellRow(t, "python")
	stub := filepath.Join(t.TempDir(), "lym")
	writeExecutable(t, stub, "#!/bin/sh\necho \"$(pwd -P) $*\" >> \"$STUB_LOG\"\nexit \"$STUB_EXIT\"\n")
	tests := []struct {
		name    string
		command string
		// lymExit is the stub's exit code; empty leaves no lym at the path the row is rendered over.
		lymExit string
		// projectDirMissing points CLAUDE_PROJECT_DIR at a directory that does not exist.
		projectDirMissing bool
		denied            bool
		// wantAsked reports whether the hook ran the stub.
		wantAsked bool
	}{
		{name: "AllowedByTheHub", command: "python3 -c 1", lymExit: "0", wantAsked: true},
		{name: "DeniedByTheHub", command: "python3 -c 1", lymExit: "1", denied: true, wantAsked: true},
		{name: "NoLymAtThePath", command: "python3 -c 1", denied: true},
		{name: "ProjectDirectoryCannotBeEntered", command: "python3 -c 1", lymExit: "0", projectDirMissing: true, denied: true},
		{name: "NoPythonCommand", command: "ls -la", lymExit: "1"},
	}
	var rows []hookRow
	for _, tt := range tests {
		rows = append(rows, hookRow{"Python_" + tt.name, func(t *testing.T) {
			root := t.TempDir()
			projectDir, logPath := filepath.Join(root, "project"), filepath.Join(root, "lym.log")
			if !tt.projectDirMissing {
				makeDirs(t, projectDir)
			}
			lymPath := stub
			if tt.lymExit == "" {
				lymPath = filepath.Join(root, "lym")
			}
			command := renderShellGuard(row, lymPath).command
			payload := toolPayload(t, "Bash", map[string]any{"command": tt.command})

			env := []string{"PATH=/usr/bin:/bin", "CLAUDE_PROJECT_DIR=" + projectDir, "STUB_LOG=" + logPath, "STUB_EXIT=" + tt.lymExit}
			stdout, exitCode := runHookCommand(t, command, payload, env)
			want := ""
			if tt.denied {
				want = shellguard.DenyOutput(row.Steer) + "\n"
			}
			if stdout != want || exitCode != 0 {
				t.Errorf("python hook on %q: stdout = %q, exit = %d; want %q and exit 0", tt.command, stdout, exitCode, want)
			}
			wantLog := ""
			if tt.wantAsked {
				resolvedProjectDir, err := filepath.EvalSymlinks(projectDir)
				if err != nil {
					t.Fatal(err)
				}
				wantLog = resolvedProjectDir + " shuttle " + shuttleengine.PythonAllowedHookVerb + "\n"
			}
			if logged, _ := os.ReadFile(logPath); string(logged) != wantLog {
				t.Errorf("lym runs = %q; want %q", logged, wantLog)
			}
		}})
	}
	return rows
}

// cacheDue returns a seed that caches line for the launch L1, standing until due.
func cacheDue(line string, due time.Time) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		if err := writeStatusLineCache(dir, "L1", line, due); err != nil {
			t.Fatalf("write the status line cache: %v", err)
		}
	}
}

// cacheText returns a seed that writes text verbatim as the status line cache of the launch L1.
func cacheText(text string) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		path := filepath.Join(dir, "statusline", "L1")
		makeDirs(t, filepath.Dir(path))
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatalf("write the status line cache: %v", err)
		}
	}
}

// statusLineRows covers the status line command.
// A standing cache prints without lym.
// A due, missing or unreadable cache runs lym with the payload instead.
// It writes the shared stub, so call it before the test goes parallel.
func statusLineRows(t *testing.T) []hookRow {
	t.Helper()
	lym := filepath.Join(t.TempDir(), "lym")
	writeExecutable(t, lym, "#!/bin/sh\nprintf 'lym ran with %s\\n' \"$*\"\ncat\n")

	const payload = `{"session_id":"s"}` + "\n"
	const lymRan = "lym ran with claude statusline 1 --kind orch --model opus --launch L1\n" + payload
	// The shell's `date` reads the wall clock, so the due times lie an hour away from it on either side.
	now := time.Now()
	tests := []struct {
		name string
		// seed writes the cache in the machine directory dir; nil writes none.
		seed func(t *testing.T, dir string)
		want string
	}{
		{"AStandingLinePrintsWithoutLym", cacheDue("Account A [1]: [5h: 3%]", now.Add(time.Hour)), "Account A [1]: [5h: 3%]\n"},
		{"ADueLineRunsLym", cacheDue("Account A [1]: [5h: 3%]", now.Add(-time.Hour)), lymRan},
		{"NoCacheRunsLym", nil, lymRan},
		{"AnUnreadableDueTimeRunsLym", cacheText("soon\nAccount A [1]\n"), lymRan},
	}
	var rows []hookRow
	for _, tt := range tests {
		rows = append(rows, hookRow{"StatusLine_" + tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.seed != nil {
				tt.seed(t, dir)
			}
			command := statusLineCommand(lym, "1", dir, statusLineLaunch{kind: "orch", model: "opus", id: "L1"})
			if got, code := runHookCommand(t, command, payload, nil); code != 0 || got != tt.want {
				t.Errorf("status line command = exit %d, %q; want exit 0, %q", code, got, tt.want)
			}
		}})
	}
	return rows
}

// pluginHookDeadline is the bound a test puts on a call that must return, far past any load.
const pluginHookDeadline = 60 * time.Second

// requireProcessGone fails unless the process whose pid pidFile holds is gone within pluginHookDeadline.
func requireProcessGone(t *testing.T, pidFile string) {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read the forked child's pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("forked child's pid %q: %v", data, err)
	}
	if !pollkit.Until(pluginHookDeadline, 25*time.Millisecond, func() bool {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}) {
		t.Fatalf("forked child %d outlived the timeout's group kill", pid)
	}
}

// pluginHookRows covers RunPluginHook: its output, a failing command's error and a timeout.
// A timeout returns long before the command's own sleep ends and takes a child the shell forked with it.
func pluginHookRows() []hookRow {
	tests := []struct {
		name       string
		command    string
		stdin      string
		timeout    time.Duration
		wantStdout string
		// wantErr is a text the error holds; empty wants none.
		wantErr string
		// killsForkedChild also checks that the child the shell forked is gone after the call.
		killsForkedChild bool
	}{
		{
			name: "ReturnsItsStdinAndPluginRoot", command: `cat; printf '%s' "$CLAUDE_PLUGIN_ROOT"`, stdin: "payload",
			timeout: 30 * time.Second, wantStdout: "payload/plugin",
		},
		{name: "NonZeroExitNamesItsStderr", command: `echo boom >&2; exit 3`, timeout: 30 * time.Second, wantErr: "boom"},
		{name: "TimeoutEndsAForkedSleep", command: `sleep 120; true`, timeout: 100 * time.Millisecond, wantErr: "timed out"},
		{
			name: "TimeoutKillsTheForkedChild", command: `sleep 120 & echo $! > "$PIDFILE"; wait`, timeout: 5 * time.Second,
			wantErr: "timed out", killsForkedChild: true,
		},
	}
	var rows []hookRow
	for _, tt := range tests {
		rows = append(rows, hookRow{"Plugin_" + tt.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "child.pid")
			run := shuttleengine.HookRun{
				Command: tt.command, Dir: t.TempDir(), Stdin: []byte(tt.stdin), Timeout: tt.timeout,
				Env: []string{"CLAUDE_PLUGIN_ROOT=/plugin", "PIDFILE=" + pidFile},
			}
			// result holds what one RunPluginHook call returned.
			type result struct {
				stdout []byte
				err    error
			}
			done := make(chan result, 1)
			go func() {
				stdout, err := RunPluginHook(run)
				done <- result{stdout, err}
			}()
			var got result
			select {
			case got = <-done:
			case <-time.After(pluginHookDeadline):
				t.Fatalf("RunPluginHook(%q) did not return within %s", tt.command, pluginHookDeadline)
			}

			if tt.wantErr == "" {
				if got.err != nil || string(got.stdout) != tt.wantStdout {
					t.Fatalf("RunPluginHook(%q) = %q, %v; want %q and no error", tt.command, got.stdout, got.err, tt.wantStdout)
				}
			} else if got.err == nil || !strings.Contains(got.err.Error(), tt.wantErr) {
				t.Fatalf("RunPluginHook(%q) error = %v; want one holding %q", tt.command, got.err, tt.wantErr)
			}
			if tt.killsForkedChild {
				requireProcessGone(t, pidFile)
			}
		}})
	}
	return rows
}

// envFileRows covers the env file content, run as `bash -c '<content>eval <command>'`.
// The shell's stdin is an open pipe that nothing writes to or closes while the shell runs.
// The content closes that default stdin without touching one a command supplies itself.
// It also puts LYM_BIN's directory ahead of a decoy `lym` on PATH.
// It writes the shared stubs, so call it before the test goes parallel.
func envFileRows(t *testing.T) []hookRow {
	t.Helper()
	root := t.TempDir()
	decoyDir := filepath.Join(root, "decoy")
	realDir := filepath.Join(root, "real dir")
	stubDir := filepath.Join(root, "stub")
	realLym := filepath.Join(realDir, "lym")
	writeExecutable(t, filepath.Join(decoyDir, "lym"), "#!/bin/sh\nexit 0\n")
	writeExecutable(t, realLym, "#!/bin/sh\nexit 0\n")
	writeExecutable(t, filepath.Join(stubDir, "cygpath"), "#!/bin/sh\nfor arg; do last=$arg; done\nprintf %s \"$last\"\n")

	hostPath := os.Getenv("PATH")
	decoyPath := decoyDir + string(os.PathListSeparator) + hostPath
	stubPath := stubDir + string(os.PathListSeparator) + decoyPath

	var baseEnv []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "PATH=") || strings.HasPrefix(entry, agentname.LymBinEnv+"=") {
			continue
		}
		baseEnv = append(baseEnv, entry)
	}

	lymBinSet := agentname.LymBinEnv + "=" + realLym
	lymBinEmpty := agentname.LymBinEnv + "="
	lymPath := realDir + string(os.PathListSeparator) + decoyPath
	tests := []struct {
		name     string
		goos     string
		command  string
		path     string
		extraEnv []string
		want     string
	}{
		{"BareCatEndsAtOnce", "linux", "cat", hostPath, nil, ""},
		{"HeredocStillFeedsCat", "linux", "cat <<'EOF'\nheredoc body\nEOF", hostPath, nil, "heredoc body\n"},
		{"PipeStillFeedsCat", "linux", "printf data | bash -c 'cat'", hostPath, nil, "data"},
		{"LymBinDirectoryShadowsTheDecoy", "linux", "command -v lym", decoyPath, []string{lymBinSet}, realLym + "\n"},
		{"LymBinUnsetLeavesPath", "linux", `printf %s "$PATH"`, decoyPath, nil, decoyPath},
		{"LymBinEmptyLeavesPath", "linux", `printf %s "$PATH"`, decoyPath, []string{lymBinEmpty}, decoyPath},
		{"LymBinDirectoryLeadsPath", "linux", `printf %s "$PATH"`, decoyPath, []string{lymBinSet}, lymPath},
		{"WindowsWithoutCygpathLeavesPath", "windows", `printf %s "$PATH"`, decoyPath, []string{lymBinSet}, decoyPath},
		{"WindowsLymBinUnsetLeavesPath", "windows", `printf %s "$PATH"`, stubPath, nil, stubPath},
		{"WindowsConvertsAndUnsetsTheScratchVariable", "windows", `command -v lym; printf %s "${__lym_bin_dir-unset}"`, stubPath, []string{lymBinSet}, realLym + "\nunset"},
	}
	var rows []hookRow
	for _, tt := range tests {
		rows = append(rows, hookRow{"EnvFile_" + tt.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatalf("pipe: %v", err)
			}
			defer r.Close()
			defer w.Close()

			// The bound fails a row whose cat still reads the open pipe, instead of hanging the suite.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := execkit.CommandContext(ctx, "bash", "-c", envFileContentFor(tt.goos)+"eval "+shell.Posix().Quote(tt.command))
			cmd.Env = append(append([]string{}, baseEnv...), append([]string{"PATH=" + tt.path}, tt.extraEnv...)...)
			cmd.Stdin = r
			var out bytes.Buffer
			cmd.Stdout = &out
			if err := cmd.Run(); err != nil {
				t.Fatalf("bash exited with %v (ctx: %v); stdout=%q", err, ctx.Err(), out.String())
			}
			if got := out.String(); got != tt.want {
				t.Errorf("output = %q; want %q", got, tt.want)
			}
		}})
	}
	return rows
}

func TestHookCommands_RunUnderTheirShell(t *testing.T) {
	tiergate.Require(t, 1)
	// Every group is built, its shared stubs written, before the test goes parallel.
	rows := slices.Concat(
		recordingHookRows(t),
		turnHookRows(t),
		creelStopRows(t),
		creelMailRows(t),
		askEndRows(t),
		standingDenyRows(t),
		pythonDenyRows(t),
		statusLineRows(t),
		pluginHookRows(),
		envFileRows(t),
	)
	t.Parallel()

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			row.run(t)
		})
	}
}
