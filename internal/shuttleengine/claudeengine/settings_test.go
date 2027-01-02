// settings_test.go tests the settings document built for a run, across the deny toggles and run modes.
// It also tests preparing a run end to end against a temp directory.

package claudeengine

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// parseSettings returns the settings JSON in data as a generic map,
// so that assertions do not depend on the typed settings struct's (de)serialization.
func parseSettings(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal settings: %v; data: %s", err, data)
	}
	return doc
}

// hooksFor returns doc["hooks"][event] as a slice, or nil if absent.
func hooksFor(doc map[string]any, event string) []any {
	hooks, _ := doc["hooks"].(map[string]any)
	entries, _ := hooks[event].([]any)
	return entries
}

// TestBuildSettings_LeavesWorktreeSettingsOut pins the worktree-wide keys out of a document built with no session scope.
// Those are the keys the worktree's rendered .claude/settings.local.json sets.
// It holds in every run mode, in a hub and out of one.
// A session scope may add its own per-session permissions.deny.
//
//testtiming:keep pins the absence of the worktree-wide keys in every run mode, which its covering tests do not assert
func TestBuildSettings_LeavesWorktreeSettingsOut(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	worktreeKeys := []string{
		"promptSuggestionEnabled", "attribution", "disableClaudeAiConnectors",
		"disableBundledSkills", "disableWorkflows", "permissions",
	}
	tests := []struct {
		name        string
		interactive bool
		flagDir     string
	}{
		{"interactive", true, ""},
		{"autonomous", false, ""},
		{"interactive_in_a_hub", true, "/c/hub/flags"},
		{"autonomous_in_a_hub", false, "/c/hub/flags"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			data, err := buildSettings("/c/run/events.jsonl", tt.interactive, shuttleengine.Config{}, Config{}, guardSwitches{}, "", "", tt.flagDir, "", 0, testLymPath, sessionScope{})
			if err != nil {
				t.Fatalf("buildSettings() error: %v", err)
			}
			doc := parseSettings(t, data)
			for _, key := range worktreeKeys {
				if _, ok := doc[key]; ok {
					t.Errorf("document holds %q; want it left to the worktree settings (data: %s)", key, data)
				}
			}
		})
	}
}

// stampPrintf returns the stamp line a recording hook for hookEventName runs before its payload,
// written out by hand as the copy that pins the line's shape.
func stampPrintf(hookEventName, quotedEventsPath string) string {
	return `printf '{"lym_stamp":"` + hookEventName + `","lym_at":"%s"}\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >> ` + quotedEventsPath
}

// TestBuildSettings_RecordingHooks pins the recording hooks every document carries.
// Each event gets one command entry with no tool matcher.
// The entry appends a stamp line and then the payload to the events path in its POSIX form.
// Stop keeps the payload append's exit status.
// The other hooks end in `; true`, so they exit 0 whatever the append does.
// The two that can raise an ask also touch the ask marker beside the events file.
// Outside a hub, each event of a tool call's end and of a compaction carries one command that exits 0.
// It touches the activity stamp, runs the ask-end verb while the ask marker stands, or does both.
// A run directory path with a literal apostrophe must not break out of the hooks' single-quoted shell argument.
//
//testtiming:keep pins the recording hooks' exact commands and their single-quote escaping, which its covering test does not assert
func TestBuildSettings_RecordingHooks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		eventsPath string
		quoted     string
		// quotedStamp is the quoted activity stamp path beside the events file.
		quotedStamp string
		// quotedMarker is the quoted ask marker path beside the events file.
		quotedMarker string
	}{
		{"plain_path", "/c/run/events.jsonl", `'/c/run/events.jsonl'`, `'/c/run/activity-stamp'`, `'/c/run/open-ask'`},
		{"embedded_single_quote_escaped", `/c/run's dir/events.jsonl`, `'/c/run'\''s dir/events.jsonl'`, `'/c/run'\''s dir/activity-stamp'`, `'/c/run'\''s dir/open-ask'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data, err := buildSettings(tt.eventsPath, false, shuttleengine.Config{}, Config{}, guardSwitches{}, "", "", "", "", 0, testLymPath, sessionScope{})
			if err != nil {
				t.Fatalf("buildSettings() error: %v", err)
			}
			doc := parseSettings(t, data)
			payload := `cat >> ` + tt.quoted + ` && printf '\n' >> ` + tt.quoted
			raise := "; s=$?; touch " + tt.quotedMarker + "; exit $s); true"
			endAsk := "[ -f " + tt.quotedMarker + " ] && lym shuttle hook-ask-end claude " + tt.quoted + "; true"
			for _, hook := range []struct {
				event   string
				command string
			}{
				{"Stop", stampPrintf("Stop", tt.quoted) + "; " + payload},
				{"UserPromptSubmit", stampPrintf("UserPromptSubmit", tt.quoted) + "; " + payload + "; true"},
				{"StopFailure", stampPrintf("StopFailure", tt.quoted) + "; " + payload + "; true"},
				{"Notification", "(" + stampPrintf("Notification", tt.quoted) + "; " + payload + raise},
				{"SessionEnd", stampPrintf("SessionEnd", tt.quoted) + "; " + payload + "; true"},
				{"SessionStart", stampPrintf("SessionStart", tt.quoted) + "; " + payload + "; true"},
				{"PermissionRequest", "(" + stampPrintf("PermissionRequest", tt.quoted) + "; " + payload + raise},
				{"PostToolUse", "touch " + tt.quotedStamp + "; " + endAsk},
				{"PostToolUseFailure", endAsk},
				{"PostToolBatch", endAsk},
				{"PreCompact", "touch " + tt.quotedStamp + "; true"},
				{"PostCompact", "touch " + tt.quotedStamp + "; true"},
			} {
				entries := hooksFor(doc, hook.event)
				if len(entries) != 1 {
					t.Fatalf("%s hooks = %v; want exactly one entry", hook.event, entries)
				}
				entry, _ := entries[0].(map[string]any)
				if _, hasMatcher := entry["matcher"]; hasMatcher {
					t.Errorf("%s entry has a matcher field; want none: %v", hook.event, entry)
				}
				innerHooks, _ := entry["hooks"].([]any)
				if len(innerHooks) != 1 {
					t.Fatalf("%s hooks list = %v; want exactly one command", hook.event, innerHooks)
				}
				cmd, _ := innerHooks[0].(map[string]any)
				if cmd["type"] != "command" {
					t.Errorf("%s hook type = %v; want %q", hook.event, cmd["type"], "command")
				}
				if command, _ := cmd["command"].(string); command != hook.command {
					t.Errorf("%s hook command = %q; want %q", hook.event, command, hook.command)
				}
			}
		})
	}
}

func TestBuildSettings_SessionStartHook(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const quoted = `'/c/run/events.jsonl'`
	const command = "lym orch resume-context"
	recording := stampPrintf("SessionStart", quoted) + "; cat >> " + quoted + " && printf '\\n' >> " + quoted + "; true"
	tests := []struct {
		name         string
		command      string
		wantMatchers []string
		wantCommands [][]string
	}{
		{"empty_command_records_every_source_in_one_entry", "", []string{""}, [][]string{{recording}}},
		{
			"set_command_splits_compaction_from_the_other_sources",
			command,
			[]string{"startup|resume|clear", "compact"},
			[][]string{{recording}, {recording, command}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			data, err := buildSettings("/c/run/events.jsonl", false, shuttleengine.Config{}, Config{}, guardSwitches{}, tt.command, "", "", "", 0, testLymPath, sessionScope{})
			if err != nil {
				t.Fatalf("buildSettings() error: %v", err)
			}
			entries := hooksFor(parseSettings(t, data), "SessionStart")
			if len(entries) != len(tt.wantMatchers) {
				t.Fatalf("SessionStart hooks = %v; want %d entries", entries, len(tt.wantMatchers))
			}
			for i, raw := range entries {
				entry, _ := raw.(map[string]any)
				matcher, _ := entry["matcher"].(string)
				if matcher != tt.wantMatchers[i] {
					t.Errorf("entry %d matcher = %q; want %q", i, matcher, tt.wantMatchers[i])
				}
				inner, _ := entry["hooks"].([]any)
				if len(inner) != len(tt.wantCommands[i]) {
					t.Fatalf("entry %d commands = %v; want %d", i, inner, len(tt.wantCommands[i]))
				}
				for j, want := range tt.wantCommands[i] {
					cmd, _ := inner[j].(map[string]any)
					if got, _ := cmd["command"].(string); got != want {
						t.Errorf("entry %d command %d = %q; want %q", i, j, got, want)
					}
				}
			}
		})
	}
}

func TestHookContext(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const mail = `read "role.md"`
	const echo = "[creel] Delivered while idle:\nread \"role.md\""
	hookOutput := func(event shuttleengine.HookEvent, mail, echo string) func() ([]byte, error) {
		return func() ([]byte, error) { return New().HookOutput(event, mail, echo) }
	}
	sessionStart := func() ([]byte, error) { return SessionStartContext(mail) }
	tests := []struct {
		name   string
		render func() ([]byte, error)
		want   string
	}{
		{"SessionStart", sessionStart, `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"read \"role.md\""}}`},
		{"ToolBoundaryWithMail", hookOutput(shuttleengine.HookEventToolBoundary, mail, ""), `{"systemMessage":"read \"role.md\"","hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"read \"role.md\""}}`},
		{"ToolBoundaryWithMailAndEcho", hookOutput(shuttleengine.HookEventToolBoundary, mail, echo), `{"systemMessage":"[creel] Delivered while idle:\nread \"role.md\"\nread \"role.md\"","hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"read \"role.md\""}}`},
		{"ToolBoundaryWithEchoAlone", hookOutput(shuttleengine.HookEventToolBoundary, "", echo), `{"systemMessage":"[creel] Delivered while idle:\nread \"role.md\""}`},
		{"StopWithMail", hookOutput(shuttleengine.HookEventStop, mail, ""), `{"hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"read \"role.md\""}}`},
		{"StopWithMailAndEcho", hookOutput(shuttleengine.HookEventStop, mail, echo), `{"systemMessage":"[creel] Delivered while idle:\nread \"role.md\"","hookSpecificOutput":{"hookEventName":"Stop","additionalContext":"read \"role.md\""}}`},
		{"StopWithEchoAlone", hookOutput(shuttleengine.HookEventStop, "", echo), `{"systemMessage":"[creel] Delivered while idle:\nread \"role.md\""}`},
		{"PromptWithContext", hookOutput(shuttleengine.HookEventPrompt, mail, ""), `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"read \"role.md\""}}`},
	}
	for _, tt := range tests {
		got, err := tt.render()
		if err != nil {
			t.Fatalf("%s context error: %v", tt.name, err)
		}
		if string(got) != tt.want {
			t.Errorf("%s context = %s; want %s", tt.name, got, tt.want)
		}
	}
}

// TestBuildSettings_CreelMailHook pins the creel hooks in a hub and out of one:
// PostToolUse carries the mail hook, an entry with no matcher after the one command every session has.
// The hook checks the flag directory it is given.
// Stop carries two entries: the merged turn-end command, and the idle waiter.
// The idle waiter sets asyncRewake and an 86400-second timeout.
// Told no flag directory, PostToolUse carries that one command alone and Stop the one plain recording.
func TestBuildSettings_CreelMailHook(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const eventsPath = "/c/run/events.jsonl"
	quotedEventsPath := shell.Posix().Quote(eventsPath)
	quotedFlagDir := `'/c/hub'\''s/` + fabriclayout.BoltDirName + `/.lym/creel/flags'`
	stampAndAskEnd := "touch '/c/run/activity-stamp'; " + askEndHookStep(eventsPath) + "; true"
	// stopHook holds the compared fields of one Stop hook.
	type stopHook struct {
		command       string
		asyncRewake   bool
		timeout       float64
		rewakeMessage string
		rewakeSummary string
	}
	tests := []struct {
		name     string
		flagDir  string
		wantPost []string
		wantStop []stopHook
	}{
		{
			"InAHub", `/c/hub's/` + fabriclayout.BoltDirName + `/.lym/creel/flags`,
			[]string{stampAndAskEnd, creelMailHookCommand(quotedFlagDir)},
			[]stopHook{
				{command: creelStopHookCommand(quotedFlagDir, quotedEventsPath, "")},
				{command: creelWaitHookCommand(), asyncRewake: true, timeout: 86400, rewakeMessage: creelRewakeMessage, rewakeSummary: creelRewakeSummary},
			},
		},
		{"Standalone", "", []string{stampAndAskEnd}, []stopHook{{command: shuttleengine.RecordingCommand(hookEventStop, quotedEventsPath)}}},
	}
	for _, tt := range tests {
		data, err := buildSettings(eventsPath, false, shuttleengine.Config{}, Config{}, guardSwitches{}, "", "", tt.flagDir, "", 0, testLymPath, sessionScope{})
		if err != nil {
			t.Fatalf("buildSettings(%s) error: %v", tt.name, err)
		}
		var gotPost []string
		for _, raw := range hooksFor(parseSettings(t, data), "PostToolUse") {
			entry, _ := raw.(map[string]any)
			if _, hasMatcher := entry["matcher"]; hasMatcher {
				t.Errorf("%s: PostToolUse entry carries a matcher: %v", tt.name, entry)
			}
			hooks, _ := entry["hooks"].([]any)
			for _, hook := range hooks {
				command, _ := hook.(map[string]any)["command"].(string)
				gotPost = append(gotPost, command)
			}
		}
		if !reflect.DeepEqual(gotPost, tt.wantPost) {
			t.Errorf("%s: PostToolUse commands = %q; want %q", tt.name, gotPost, tt.wantPost)
		}
		var gotStop []stopHook
		for _, raw := range hooksFor(parseSettings(t, data), "Stop") {
			entry, _ := raw.(map[string]any)
			if _, hasMatcher := entry["matcher"]; hasMatcher {
				t.Errorf("%s: Stop entry carries a matcher: %v", tt.name, entry)
			}
			hooks, _ := entry["hooks"].([]any)
			for _, raw := range hooks {
				hook, _ := raw.(map[string]any)
				command, _ := hook["command"].(string)
				asyncRewake, _ := hook["asyncRewake"].(bool)
				timeout, _ := hook["timeout"].(float64)
				rewakeMessage, _ := hook["rewakeMessage"].(string)
				rewakeSummary, _ := hook["rewakeSummary"].(string)
				gotStop = append(gotStop, stopHook{command, asyncRewake, timeout, rewakeMessage, rewakeSummary})
			}
		}
		if !reflect.DeepEqual(gotStop, tt.wantStop) {
			t.Errorf("%s: Stop hooks = %+v; want %+v", tt.name, gotStop, tt.wantStop)
		}
	}
}

// firstHookCommand returns the command of the first hook of the first entry of the settings document's event.
func firstHookCommand(t *testing.T, doc map[string]any, event string) string {
	t.Helper()
	entries := hooksFor(doc, event)
	if len(entries) == 0 {
		t.Fatalf("%s hooks are absent", event)
	}
	entry, _ := entries[0].(map[string]any)
	hooks, _ := entry["hooks"].([]any)
	if len(hooks) == 0 {
		t.Fatalf("%s entry holds no hook", event)
	}
	command, _ := hooks[0].(map[string]any)["command"].(string)
	return command
}

// TestBuildSettings_TurnHookCommand pins the UserPromptSubmit and Stop commands a turn hook command adds.
// Both read the input once and pipe it to the recording, then to the hook step run from the project directory.
// The prompt command keeps the step's standard output and ends in `; true`.
// The Stop command discards the step's output and exits with the recording's status.
// In a hub the merged creel Stop command runs the step first, before creel's delivery and the recording.
// The commands without a turn hook are pinned by the recording and creel tests.
func TestBuildSettings_TurnHookCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		eventsPath = "/c/run/events.jsonl"
		quoted     = `'/c/run/events.jsonl'`
		flagDir    = "/c/hub/flags"
	)
	run := `printf '%s' "$in" | (cd "${CLAUDE_PROJECT_DIR:-.}" 2>/dev/null; lym slack hook claude) `
	step := run + `>/dev/null 2>&1`
	record := func(event string) string {
		return `printf '%s' "$in" | { ` + stampPrintf(event, quoted) + "; cat >> " + quoted + " && printf '\\n' >> " + quoted + `; }`
	}
	wantPrompt := `in=$(cat); ` + record("UserPromptSubmit") + `; ` + run + `2>/dev/null; true`
	wantStop := `in=$(cat); ` + record("Stop") + `; s=$?; ` + step + `; exit $s`
	wantMergedStop := `in=$(cat); ` + step + `; ` + creelStopDelivery(shell.Posix().Quote(flagDir)) + `; ` + record("Stop")

	tests := []struct {
		name     string
		flagDir  string
		wantStop string
	}{
		{"OutsideAHub", "", wantStop},
		{"InAHub", flagDir, wantMergedStop},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			data, err := buildSettings(eventsPath, false, shuttleengine.Config{}, Config{}, guardSwitches{}, "", "lym slack hook", tt.flagDir, "", 0, testLymPath, sessionScope{})
			if err != nil {
				t.Fatalf("buildSettings() error: %v", err)
			}
			doc := parseSettings(t, data)
			if got := firstHookCommand(t, doc, "UserPromptSubmit"); got != wantPrompt {
				t.Errorf("UserPromptSubmit command = %q; want %q", got, wantPrompt)
			}
			if got := firstHookCommand(t, doc, "Stop"); got != tt.wantStop {
				t.Errorf("Stop command = %q; want %q", got, tt.wantStop)
			}
		})
	}
}

//testtiming:keep pins each Bash deny's presence and the PreToolUse count across every interactive and publish combination, which TestPrepare_WritesTheManifest checks for one autonomous spec
func TestBuildSettings_DenyToggleMatrix(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name             string
		askUserDeny      bool
		interactive      bool
		wantAskUserEntry bool
		denyPublish      bool
	}{
		{"all_off_autonomous", false, false, false, false},
		{"askuser_on_autonomous", true, false, true, false},
		// Interactive runs always carry the non-denying AskUserQuestion marker entry, regardless of DenyAskUserQuestion.
		// The deny is autonomous-only, and the marker and the deny are mutually exclusive.
		{"askuser_on_interactive_marker_not_deny", true, true, true, false},
		{"askuser_off_interactive_marker_still_present", false, true, true, false},
		// The publish deny is installed only on the launch-spec switch, in every run mode.
		{"publish_on", false, false, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := shuttleengine.Config{}
			claude := Config{DenyAskUserQuestion: tt.askUserDeny}
			data, err := buildSettings("/c/run/events.jsonl", tt.interactive, cfg, claude, guardSwitches{denyPublish: tt.denyPublish}, "", "", "", "", 0, testLymPath, sessionScope{})
			if err != nil {
				t.Fatalf("buildSettings() error: %v", err)
			}
			doc := parseSettings(t, data)
			preToolUse := hooksFor(doc, "PreToolUse")

			askUserCommand := func() (string, bool) {
				for _, e := range preToolUse {
					entry, _ := e.(map[string]any)
					if entry["matcher"] != "AskUserQuestion" {
						continue
					}
					hooks, _ := entry["hooks"].([]any)
					if len(hooks) == 0 {
						return "", true
					}
					cmd, _ := hooks[0].(map[string]any)
					command, _ := cmd["command"].(string)
					return command, true
				}
				return "", false
			}
			command, present := askUserCommand()
			if present != tt.wantAskUserEntry {
				t.Errorf("AskUserQuestion PreToolUse entry present = %v; want %v (preToolUse: %v)", present, tt.wantAskUserEntry, preToolUse)
			}
			if present && tt.interactive {
				if strings.Contains(command, "permissionDecision") {
					t.Errorf("interactive AskUserQuestion command = %q; want no deny JSON", command)
				}
				stop := hooksFor(doc, "Stop")
				stopEntry, _ := stop[0].(map[string]any)
				stopHooks, _ := stopEntry["hooks"].([]any)
				stopCmd, _ := stopHooks[0].(map[string]any)
				stopCommand, _ := stopCmd["command"].(string)
				wantCommand := strings.Replace(stopCommand, `"lym_stamp":"Stop"`, `"lym_stamp":"PreToolUse"`, 1) + "; s=$?; touch '/c/run/open-ask'; exit $s"
				if command != wantCommand {
					t.Errorf("interactive AskUserQuestion command = %q; want the Stop hook command with a PreToolUse stamp and the ask marker %q", command, wantCommand)
				}
			}
			if present && !tt.interactive {
				if !strings.Contains(command, "permissionDecision") {
					t.Errorf("autonomous AskUserQuestion command = %q; want the deny JSON payload", command)
				}
			}
			pythonInstalled, rawGoInstalled, shellEditInstalled, computedRmInstalled, sleepInstalled, headlessClaudeInstalled, adoptTakeHoldInstalled, publishInstalled, amendInstalled := false, false, false, false, false, false, false, false, false
			for _, command := range matcherCommands(doc, "Bash") {
				amendInstalled = amendInstalled || strings.Contains(command, shellRow(t, "amend").Steer)
				adoptTakeHoldInstalled = adoptTakeHoldInstalled || strings.Contains(command, shellRow(t, "adopt-take-hold").Steer)
				pythonInstalled = pythonInstalled || strings.Contains(command, shellRow(t, "python").Steer)
				rawGoInstalled = rawGoInstalled || strings.Contains(command, shellRow(t, "raw-go").Steer)
				shellEditInstalled = shellEditInstalled || strings.Contains(command, shellRow(t, "shell-edit").Steer)
				computedRmInstalled = computedRmInstalled || strings.Contains(command, shellRow(t, "computed-rm").Steer)
				sleepInstalled = sleepInstalled || strings.Contains(command, shellRow(t, "machine-sleep").Steer)
				headlessClaudeInstalled = headlessClaudeInstalled || strings.Contains(command, shellRow(t, "headless-claude").Steer)
				publishInstalled = publishInstalled || strings.Contains(command, shellRow(t, "publish").Steer)
			}
			if !pythonInstalled {
				t.Errorf("python Bash PreToolUse entry present = false; want it installed under every input (preToolUse: %v)", preToolUse)
			}
			// The raw go deny has no toggle: every run mode installs it.
			if !rawGoInstalled {
				t.Errorf("raw go Bash PreToolUse entry present = false; want it installed under every input (preToolUse: %v)", preToolUse)
			}
			// The denies checked from here up to the publish deny have no toggle either.
			if !adoptTakeHoldInstalled {
				t.Errorf("adopt takeover Bash PreToolUse entry present = false; want it installed under every input (preToolUse: %v)", preToolUse)
			}
			if !headlessClaudeInstalled {
				t.Errorf("headless claude Bash PreToolUse entry present = false; want it installed under every input (preToolUse: %v)", preToolUse)
			}
			if !shellEditInstalled {
				t.Errorf("shell-edit Bash PreToolUse entry present = false; want it installed under every input (preToolUse: %v)", preToolUse)
			}
			if !computedRmInstalled {
				t.Errorf("computed-rm Bash PreToolUse entry present = false; want it installed under every input (preToolUse: %v)", preToolUse)
			}
			if !sleepInstalled {
				t.Errorf("sleep Bash PreToolUse entry present = false; want it installed under every input (preToolUse: %v)", preToolUse)
			}
			if !amendInstalled {
				t.Errorf("amend Bash PreToolUse entry present = false; want it installed under every input (preToolUse: %v)", preToolUse)
			}
			if publishInstalled != tt.denyPublish {
				t.Errorf("publish Bash PreToolUse entry present = %v; want %v (preToolUse: %v)", publishInstalled, tt.denyPublish, preToolUse)
			}
			if !tt.wantAskUserEntry && !tt.denyPublish && len(preToolUse) != 21 {
				t.Errorf("PreToolUse = %v with no denies/marker configured; want only the Agent worktree, edit trailing space, rendered edit, python, raw go, shell-edit, computed-rm, sleep, headless claude, adopt takeover, peer grant, yes to tenter, tmux and script, session bus, hub tmux server, amend, LLM credit, push, hand push and scratch cd denies and the web hook", preToolUse)
			}
		})
	}
}

func TestStandingDenies_RenderEveryShellGuardRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := shellguard.Rows(bashForegroundPhrase, sampleRefuseRaw, shellguard.StrayLymDirs{}, langtable.Shipped(), langtable.Row{})
	denies := standingDeniesFor(sampleRefuseRaw, shellguard.StrayLymDirs{}, langtable.Shipped(), nil, testLymPath)
	claudeCount := len(claudeDenies(testLymPath))
	if len(denies) != claudeCount+len(rows) {
		t.Fatalf("standingDeniesFor has %d entries; want %d Claude entries plus %d shell guard rows", len(denies), claudeCount, len(rows))
	}
	for i, row := range rows {
		deny := denies[claudeCount+i]
		if deny.matcher != "Bash" || deny.steer != row.Steer || deny.notice != row.Notice {
			t.Errorf("standingDeniesFor[%d] = {%q, steer %q, notice %q}; want the %q row's Bash entry with its steer and notice", claudeCount+i, deny.matcher, deny.steer, deny.notice, row.Name)
		}
		multiPattern := strings.HasPrefix(deny.command, "in=$(cat); ")
		if multiPattern != (len(row.Patterns) > 1) {
			t.Errorf("%q command = %q; want the several-pattern shape exactly when the row has several patterns", row.Name, deny.command)
		}
		if got := strings.Count(deny.command, "grep -Eq '"); got != len(row.Patterns) {
			t.Errorf("%q command greps %d times; want one grep per pattern (%d)", row.Name, got, len(row.Patterns))
		}
		if !strings.HasSuffix(deny.command, "echo '"+shellguard.DenyOutput(row.Steer)+"'; true") {
			t.Errorf("%q command = %q; want it to end with its deny JSON and `; true`", row.Name, deny.command)
		}
	}
}

// noticeTextForbiddenChars are the characters a deny notice must not hold:
// single and double quotes, a backslash, and line breaks.
// A notice rides echo and JSON constants,
// and it shares one line of the append-system-prompt file with the sentences that follow it.
const noticeTextForbiddenChars = steerTextForbiddenChars + "\n\r"

//testtiming:keep a guard that fires when a steer constant gains a forbidden character, which no covering test asserts
func TestBuildSettings_NoForbiddenCharsInSteerText(t *testing.T) {
	tiergate.Require(t, 0)
	if strings.ContainsAny(shuttleengine.CreelTrustSentence, "\n\r") {
		t.Errorf("the creel trust sentence %q holds a line break; want one line, as the appended system prompt carries it", shuttleengine.CreelTrustSentence)
	}
	// Each steer constant rides inside a JSON string literal, so a literal `"` or `\` would corrupt the payload.
	// The JSON sits inside a single-quoted echo argument under git-bash, so a literal `'` would corrupt the hook command.
	// The first shipped row lists source extensions, so the foreign-script row is among the denies.
	for _, deny := range standingDeniesFor(sampleRefuseRaw, shellguard.StrayLymDirs{}, langtable.Shipped(), langtable.Shipped().Rows()[:1], testLymPath) {
		if strings.ContainsAny(deny.steer, steerTextForbiddenChars) {
			t.Errorf("steer text contains a forbidden character (one of %q): %q", steerTextForbiddenChars, deny.steer)
		}
		if strings.ContainsAny(deny.notice, noticeTextForbiddenChars) {
			t.Errorf("notice text contains a forbidden character (one of %q): %q", noticeTextForbiddenChars, deny.notice)
		}
	}
}

// matcherCommands returns the first command of every PreToolUse entry with the given matcher.
// An entry with no hooks contributes an empty command.
func matcherCommands(doc map[string]any, matcher string) []string {
	var commands []string
	for _, e := range hooksFor(doc, "PreToolUse") {
		entry, _ := e.(map[string]any)
		if entry["matcher"] != matcher {
			continue
		}
		hooks, _ := entry["hooks"].([]any)
		if len(hooks) == 0 {
			commands = append(commands, "")
			continue
		}
		cmd, _ := hooks[0].(map[string]any)
		command, _ := cmd["command"].(string)
		commands = append(commands, command)
	}
	return commands
}

// TestBuildSettings_AgentWorktreeGuard covers the PreToolUse entries across the AskUserQuestion modes.
// It also checks that every input installs one Agent entry, the deny on a subagent's own git worktree.
// Every document carries the raw go, shell-edit, computed-rm, sleep, headless claude and adopt takeover Bash entries.
// There is no other Bash entry, so no run mode installs a Bash stdin rewrite.
//
//testtiming:keep pins the Agent and Bash PreToolUse entries for every AskUserQuestion combination, which its covering test does not assert
func TestBuildSettings_AgentWorktreeGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	askDeny := Config{DenyAskUserQuestion: true}
	tests := []struct {
		name         string
		claude       Config
		interactive  bool
		allowRawTmux bool
		wantAskDeny  bool
	}{
		{name: "autonomous_without_the_ask_deny", claude: Config{}},
		{name: "autonomous", claude: askDeny, wantAskDeny: true},
		{name: "interactive", claude: askDeny, interactive: true},
		{name: "interactive_with_the_tmux_exemption", claude: askDeny, interactive: true, allowRawTmux: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data, err := buildSettings("/c/run/events.jsonl", tt.interactive, shuttleengine.Config{}, tt.claude, guardSwitches{allowRawTmux: tt.allowRawTmux}, "", "", "", "", 0, testLymPath, sessionScope{})
			if err != nil {
				t.Fatalf("buildSettings() error: %v", err)
			}
			doc := parseSettings(t, data)

			if agentCommands := matcherCommands(doc, "Agent"); len(agentCommands) != 1 || !strings.Contains(agentCommands[0], steerAgentWorktreeDeny) {
				t.Errorf("Agent PreToolUse entries = %q; want exactly the deny on a subagent's own git worktree (data: %s)", agentCommands, data)
			}

			// Every input installs the python, raw go, shell-edit, computed-rm, sleep and headless claude denies.
			// It also installs the adopt takeover, session bus, hub tmux server, push, hand push and scratch cd denies,
			// and every input but one that sets the exemption the tmux and script deny.
			// No Bash entry is left beyond these.
			var bashCommands, pythonCommands, rawGoCommands, shellEditCommands, computedRmCommands, sleepCommands, headlessClaudeCommands, adoptTakeHoldCommands, peerGrantCommands, tentYesCommands, tmuxScriptCommands, sessionBusCommands, hubTmuxServerCommands, amendCommands, llmCreditCommands, pushCommands, handPushCommands, scratchCdCommands []string
			for _, command := range matcherCommands(doc, "Bash") {
				switch {
				case strings.Contains(command, shellRow(t, "llm-credit").Steer):
					llmCreditCommands = append(llmCreditCommands, command)
				case strings.Contains(command, shellRow(t, "push").Steer):
					pushCommands = append(pushCommands, command)
				case strings.Contains(command, shellRow(t, "hand-push").Steer):
					handPushCommands = append(handPushCommands, command)
				case strings.Contains(command, shellRow(t, "scratch-cd").Steer):
					scratchCdCommands = append(scratchCdCommands, command)
				case strings.Contains(command, shellRow(t, "amend").Steer):
					amendCommands = append(amendCommands, command)
				case strings.Contains(command, shellRow(t, "tmux-script").Steer):
					tmuxScriptCommands = append(tmuxScriptCommands, command)
				case strings.Contains(command, shellRow(t, "session-bus").Steer):
					sessionBusCommands = append(sessionBusCommands, command)
				case strings.Contains(command, shellRow(t, "hub-tmux-server").Steer):
					hubTmuxServerCommands = append(hubTmuxServerCommands, command)
				case strings.Contains(command, shellRow(t, "python").Steer):
					pythonCommands = append(pythonCommands, command)
				case strings.Contains(command, shellRow(t, "adopt-take-hold").Steer):
					adoptTakeHoldCommands = append(adoptTakeHoldCommands, command)
				case strings.Contains(command, shellRow(t, "peer-grant").Steer):
					peerGrantCommands = append(peerGrantCommands, command)
				case strings.Contains(command, shellRow(t, "tent-yes").Steer):
					tentYesCommands = append(tentYesCommands, command)
				case strings.Contains(command, shellRow(t, "raw-go").Steer):
					rawGoCommands = append(rawGoCommands, command)
				case strings.Contains(command, shellRow(t, "shell-edit").Steer):
					shellEditCommands = append(shellEditCommands, command)
				case strings.Contains(command, shellRow(t, "computed-rm").Steer):
					computedRmCommands = append(computedRmCommands, command)
				case strings.Contains(command, shellRow(t, "machine-sleep").Steer):
					sleepCommands = append(sleepCommands, command)
				case strings.Contains(command, shellRow(t, "headless-claude").Steer):
					headlessClaudeCommands = append(headlessClaudeCommands, command)
				default:
					bashCommands = append(bashCommands, command)
				}
			}
			wantTmuxScript := 1
			if tt.allowRawTmux {
				wantTmuxScript = 0
			}
			if len(tmuxScriptCommands) != wantTmuxScript {
				t.Errorf("tmux and script Bash PreToolUse entries = %q; want %d (data: %s)", tmuxScriptCommands, wantTmuxScript, data)
			}
			if len(headlessClaudeCommands) != 1 {
				t.Errorf("headless claude Bash PreToolUse entries = %q; want exactly one (data: %s)", headlessClaudeCommands, data)
			}
			if len(adoptTakeHoldCommands) != 1 {
				t.Errorf("adopt takeover Bash PreToolUse entries = %q; want exactly one (data: %s)", adoptTakeHoldCommands, data)
			}
			if len(peerGrantCommands) != 1 {
				t.Errorf("peer grant Bash PreToolUse entries = %q; want exactly one (data: %s)", peerGrantCommands, data)
			}
			if len(tentYesCommands) != 1 {
				t.Errorf("yes to tenter Bash PreToolUse entries = %q; want exactly one (data: %s)", tentYesCommands, data)
			}
			if len(pythonCommands) != 1 {
				t.Errorf("python Bash PreToolUse entries = %q; want exactly one (data: %s)", pythonCommands, data)
			}
			if len(rawGoCommands) != 1 {
				t.Errorf("raw go Bash PreToolUse entries = %q; want exactly one (data: %s)", rawGoCommands, data)
			}
			if len(shellEditCommands) != 1 {
				t.Errorf("shell-edit Bash PreToolUse entries = %q; want exactly one (data: %s)", shellEditCommands, data)
			}
			if len(computedRmCommands) != 1 {
				t.Errorf("computed-rm Bash PreToolUse entries = %q; want exactly one (data: %s)", computedRmCommands, data)
			}
			if len(sleepCommands) != 1 {
				t.Errorf("sleep Bash PreToolUse entries = %q; want exactly one (data: %s)", sleepCommands, data)
			}
			if len(sessionBusCommands) != 1 {
				t.Errorf("session bus Bash PreToolUse entries = %q; want exactly one (data: %s)", sessionBusCommands, data)
			}
			if len(amendCommands) != 1 {
				t.Errorf("amend Bash PreToolUse entries = %q; want exactly one (data: %s)", amendCommands, data)
			}
			if len(llmCreditCommands) != 1 {
				t.Errorf("LLM credit Bash PreToolUse entries = %q; want exactly one (data: %s)", llmCreditCommands, data)
			}
			if len(pushCommands) != 1 {
				t.Errorf("push Bash PreToolUse entries = %q; want exactly one (data: %s)", pushCommands, data)
			}
			if len(handPushCommands) != 1 {
				t.Errorf("hand push Bash PreToolUse entries = %q; want exactly one (data: %s)", handPushCommands, data)
			}
			if len(scratchCdCommands) != 1 {
				t.Errorf("scratch cd Bash PreToolUse entries = %q; want exactly one (data: %s)", scratchCdCommands, data)
			}
			if len(hubTmuxServerCommands) != 1 {
				t.Errorf("hub tmux server Bash PreToolUse entries = %q; want exactly one (data: %s)", hubTmuxServerCommands, data)
			}
			if len(bashCommands) != 0 {
				t.Errorf("Bash PreToolUse entries = %q; want none (data: %s)", bashCommands, data)
			}

			askCommands := matcherCommands(doc, "AskUserQuestion")
			notice := buildDenyNotice(tt.interactive, shuttleengine.Config{}, tt.claude, guardSwitches{allowRawTmux: tt.allowRawTmux})
			if got, want := strings.Contains(notice, shellRow(t, "tmux-script").Notice), !tt.allowRawTmux; got != want {
				t.Errorf("notice announces the tmux and script deny = %v; want %v (notice: %q)", got, want, notice)
			}
			if tt.wantAskDeny {
				if len(askCommands) != 1 || !strings.Contains(askCommands[0], steerAskUserQuestionDeny) {
					t.Errorf("AskUserQuestion commands = %q; want the deny kept", askCommands)
				}
				if !strings.Contains(notice, noticeAskUserQuestionDeny) {
					t.Errorf("notice = %q; want the AskUserQuestion sentence kept", notice)
				}
				for _, text := range append(askCommands, notice) {
					if !strings.Contains(text, "waits for the answer, which arrives as your next turn") {
						t.Errorf("AskUserQuestion text = %q; want it to say the run waits for the answer as the next turn", text)
					}
				}
			}
		})
	}
}

func TestPrepare_PromptLaunchLimit(t *testing.T) {
	tiergate.Require(t, 0)
	cfg := shuttleengine.Config{}
	c := engineWith(t, templateConfig(t))

	t.Run("LargePrompt_LaunchesWithPointer", func(t *testing.T) {
		runDir := t.TempDir()
		prompt := strings.Repeat("p", maxLaunchPromptBytes+1)
		launch, err := c.Prepare(runDir, shuttleengine.Spec{Prompt: prompt, PromptEngine: engineName}, cfg)
		if err != nil {
			t.Fatalf("Prepare() with an over-30000-byte prompt error: %v; want nil", err)
		}
		promptPath, err := filepath.Abs(filepath.Join(runDir, "prompt.md"))
		if err != nil {
			t.Fatalf("Abs: %v", err)
		}
		if !strings.Contains(launch.Cmd, launchPointer(promptPath)) {
			t.Errorf("launch cmd = %q; want it to carry the pointer to %s", launch.Cmd, promptPath)
		}
		if strings.Contains(launch.Cmd, prompt) {
			t.Error("launch cmd carries the prompt text; want only the pointer")
		}
		got, err := os.ReadFile(promptPath)
		if err != nil {
			t.Fatalf("read prompt.md: %v", err)
		}
		if string(got) != prompt {
			t.Errorf("prompt.md holds %d bytes; want the full %d-byte prompt", len(got), len(prompt))
		}
	})

	t.Run("PathologicalRunDir_RejectedBeforeArtifacts", func(t *testing.T) {
		base := t.TempDir()
		runDir := filepath.Join(base, strings.Repeat("d", maxLaunchPromptBytes))
		_, err := c.Prepare(runDir, shuttleengine.Spec{Prompt: "p", PromptEngine: engineName}, cfg)
		if err == nil {
			t.Fatal("Prepare() with an over-limit pointer = nil error; want the launch-limit rejection")
		}
		if !strings.Contains(err.Error(), "launch limit") {
			t.Errorf("Prepare() error = %q; want it to name the launch limit", err)
		}
		// The run directory itself is too long to stat, so assert nothing was created beside it.
		if entries, readErr := os.ReadDir(base); readErr != nil || len(entries) != 0 {
			t.Errorf("ReadDir(%s) = %v entries, err=%v; want no artifacts written after a rejected Prepare", base, len(entries), readErr)
		}
	})
}

//testtiming:keep pins the creel flag directory that Prepare derives from the told board directory into the written PostToolUse commands, which the settings-builder test covering it does not drive through Prepare
func TestPrepare_CreelMailHookFollowsTheBoardDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boardDir := t.TempDir()
	flagDir := shuttleengine.CreelFlagDir(boardDir)
	if runtime.GOOS == "windows" {
		posixFlagDir, err := shuttleengine.PosixPath(flagDir)
		if err != nil {
			t.Fatalf("PosixPath(%q) error: %v", flagDir, err)
		}
		flagDir = posixFlagDir
	}
	tests := []struct {
		name  string
		board string
		// mail is the creel mail command expected after the command every session has; empty expects that one alone.
		mail string
	}{
		{"InAHub", boardDir, creelMailHookCommand(shell.Posix().Quote(flagDir))},
		{"Standalone", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			engine := engineWith(t, templateConfig(t))
			engine.dirs.Board = tt.board
			runDir := t.TempDir()
			// A started run's directory holds the folder its hooks write in.
			hookDir := filepath.Join(runDir, "agent")
			if err := os.Mkdir(hookDir, 0o755); err != nil {
				t.Fatal(err)
			}
			launch, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName}, shuttleengine.Config{})
			if err != nil {
				t.Fatalf("Prepare() error: %v", err)
			}
			if launch.CreelHooks != (tt.board != "") {
				t.Errorf("Launch.CreelHooks = %v; want %v", launch.CreelHooks, tt.board != "")
			}
			settingsBytes, err := os.ReadFile(filepath.Join(runDir, "settings.json"))
			if err != nil {
				t.Fatalf("read settings.json: %v", err)
			}
			var got []string
			for _, raw := range hooksFor(parseSettings(t, settingsBytes), "PostToolUse") {
				entry, _ := raw.(map[string]any)
				if _, hasMatcher := entry["matcher"]; hasMatcher {
					t.Errorf("PostToolUse entry carries a matcher: %v", entry)
				}
				hooks, _ := entry["hooks"].([]any)
				for _, hook := range hooks {
					command, _ := hook.(map[string]any)["command"].(string)
					got = append(got, command)
				}
			}
			eventsPathForHook := filepath.Join(hookDir, "events.jsonl")
			if runtime.GOOS == "windows" {
				if eventsPathForHook, err = shuttleengine.PosixPath(eventsPathForHook); err != nil {
					t.Fatal(err)
				}
			}
			want := []string{"touch " + shell.Posix().Quote(path.Join(path.Dir(eventsPathForHook), shuttleengine.ActivityStampFileName)) + "; " + askEndHookStep(eventsPathForHook) + "; true"}
			if tt.mail != "" {
				want = append(want, tt.mail)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("PostToolUse commands = %q; want %q", got, want)
			}
		})
	}
}

// TestPrepare_AdvisorAndContextCapReachSettings pins three spec fields reaching the run's settings.json.
// The advisor lands as advisorModel, the context cap as autoCompactWindow and the fork target as a hook on Agent.
// A spec naming none leaves all three out.
// A cap below Claude Code's floor is refused before any artifact is written.
//
//testtiming:keep pins advisorModel and autoCompactWindow in settings.json for a spec naming each and their absence for one naming neither, which TestPrepare_BatchingNudgeHook does not assert
func TestPrepare_AdvisorAndContextCapReachSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		advisor string
		cap     int
		target  string
		wantErr bool
	}{
		{"NoAdvisor", "", 0, "", false},
		{"Advisor", "opus", 0, "", false},
		{"CapAtTheFloor", "", 100000, "", false},
		{"CapBelowTheFloor", "", 99999, "", true},
		{"ForkTarget", "", 0, "/work/the target", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			engine := engineWith(t, templateConfig(t))
			_, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "p", PromptEngine: engineName, Advisor: tt.advisor, ContextCap: tt.cap, ForkTargetDir: tt.target}, shuttleengine.Config{})
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "way forward: cap the context at 100000 or more") {
					t.Errorf("Prepare() error = %v; want the refusal naming the 100000-token floor", err)
				}
				if entries, readErr := os.ReadDir(runDir); readErr != nil || len(entries) != 0 {
					t.Errorf("ReadDir(%s) = %d entries, err=%v; want no artifacts after a refused Prepare", runDir, len(entries), readErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Prepare() error: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(runDir, settingsFileName))
			if err != nil {
				t.Fatalf("read settings.json: %v", err)
			}
			settings := parseSettings(t, data)
			got, present := settings["advisorModel"]
			if tt.advisor == "" {
				if present {
					t.Errorf("settings.json advisorModel = %v; want the key absent", got)
				}
			} else if got != tt.advisor {
				t.Errorf("settings.json advisorModel = %v; want %q", got, tt.advisor)
			}
			got, present = settings["autoCompactWindow"]
			if tt.cap == 0 {
				if present {
					t.Errorf("settings.json autoCompactWindow = %v; want the key absent", got)
				}
			} else if got != float64(tt.cap) {
				t.Errorf("settings.json autoCompactWindow = %v; want %d", got, tt.cap)
			}
			agentHooks := strings.Join(matcherCommands(settings, toolAgent), "\n")
			if tt.target == "" {
				if strings.Contains(agentHooks, shuttleengine.ForkTargetHookVerb) {
					t.Errorf("Agent hooks = %q; want no fork-target hook", agentHooks)
				}
			} else if !strings.Contains(agentHooks, "lym shuttle "+shuttleengine.ForkTargetHookVerb+" claude ") || !strings.Contains(agentHooks, " '"+tt.target+"' ") {
				t.Errorf("Agent hooks = %q; want the fork-target hook on %q", agentHooks, tt.target)
			}
		})
	}
}

// TestPrepare_WritesArtifactsAndReturnsConsistentLaunch pins the artifacts Prepare leaves on disk.
// It also pins that the launch and resume lines agree with them,
// and that the launch guards the account's plugin tree, settings and credentials.
// It also pins the shared links the launch names: each one the account holds as a link, or lacks.
// With skills, an effort and a role named, it pins their values in the settings, launch manifest and prompt line.
//
//testtiming:keep pins the prompt.md, settings.json and bash-env.sh contents and the env-file lead on both lines, which its covering test does not assert
func TestPrepare_WritesArtifactsAndReturnsConsistentLaunch(t *testing.T) {
	tiergate.Require(t, 0)
	runDir := t.TempDir()
	spec := shuttleengine.Spec{
		Prompt: "do the thing", PromptEngine: engineName, Interactive: false,
		Skills: []string{"scribe:prose"}, ModelChoice: shuttleengine.ModelChoice{Effort: "high"},
		Role: "implementer", ConfigRole: agentconfig.RoleDarn,
	}
	template, err := LoadConfig(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("load the shipped claude template: %v", err)
	}
	claude := templateConfig(t)
	claude.DenyAskUserQuestion = true
	claude.BatchingNudge = template.BatchingNudge
	claude.SessionScope = ScopeConfig{Enabled: true, SkillsOff: []string{"superpowers:brainstorming"}, AgentsOff: []string{"Explore"}}
	agents := templateAgentsConfig(t)

	c := engineWith(t, claude)
	// The account keeps settings of its own, links the shared plugin tree, and lacks the shared instructions.
	defaultDir, accountDir := filepath.Join(c.home, claudeConfigDirName), numberedConfigDir(c.home, 1)
	for _, dir := range []string{filepath.Join(defaultDir, "plugins"), accountDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	for _, file := range []string{filepath.Join(defaultDir, "settings.json"), filepath.Join(defaultDir, "CLAUDE.md"), filepath.Join(accountDir, "settings.json")} {
		if err := os.WriteFile(file, []byte("{}"), 0o644); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
	if err := fslink.CreateDirLink(filepath.Join(accountDir, "plugins"), filepath.Join(defaultDir, "plugins")); err != nil {
		t.Fatalf("link the plugin tree: %v", err)
	}
	launch, err := c.Prepare(runDir, spec, agents)
	if err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}

	promptPath := filepath.Join(runDir, "prompt.md")
	promptBytes, err := os.ReadFile(promptPath)
	if err != nil {
		t.Fatalf("read prompt.md: %v", err)
	}
	if string(promptBytes) != spec.Prompt {
		t.Errorf("prompt.md = %q; want %q", promptBytes, spec.Prompt)
	}

	settingsPath := filepath.Join(runDir, "settings.json")
	settingsBytes, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	doc := parseSettings(t, settingsBytes)
	if len(hooksFor(doc, "Stop")) != 1 {
		t.Errorf("settings.json missing its Stop hook entry: %s", settingsBytes)
	}
	var nudgeCommands []string
	for _, raw := range hooksFor(doc, "PostToolUse") {
		entry, _ := raw.(map[string]any)
		if entry["matcher"] != batchingNudgeMatcher {
			continue
		}
		hooks, _ := entry["hooks"].([]any)
		for _, hook := range hooks {
			command, _ := hook.(map[string]any)["command"].(string)
			nudgeCommands = append(nudgeCommands, command)
		}
	}
	if len(nudgeCommands) != 1 || !strings.Contains(nudgeCommands[0], batchingNudgeStateFileName) {
		t.Errorf("batching hook commands = %q; want one naming the run's state file", nudgeCommands)
	}
	for key, want := range map[string]any{
		"env":                    map[string]any{promptCacheTTLEnvKey: "5m", subagentPromptCacheTTLEnvKey: "5m", agentconfig.SubagentEffortEnv: "medium"},
		"skillOverrides":         map[string]any{"superpowers:brainstorming": skillOff, agentconfig.BoardPolicySkill: skillOff},
		"autoMemoryEnabled":      false,
		"includeGitInstructions": false,
		"permissions":            map[string]any{"deny": []any{"Agent(Explore)"}},
	} {
		if !reflect.DeepEqual(doc[key], want) {
			t.Errorf("settings.json %s = %v; want %v", key, doc[key], want)
		}
	}
	statusLine, _ := doc["statusLine"].(map[string]any)
	statusCommand, _ := statusLine["command"].(string)
	for _, want := range []string{
		"claude statusline '1' --kind 'implementer' --model 'default'",
		"--activity " + shell.Posix().Quote(filepath.Join(runDir, shuttleengine.ActivityStampFileName)),
	} {
		if !strings.Contains(statusCommand, want) {
			t.Errorf("settings.json statusLine command = %q; want it to contain %q", statusCommand, want)
		}
	}

	manifest, found, err := shuttleengine.ReadManifest(filepath.Join(runDir, shuttleengine.ManifestFileName))
	if err != nil || !found {
		t.Fatalf("ReadManifest() = found %v, error %v; want the manifest Prepare wrote", found, err)
	}
	if manifest.Engine != engineName || manifest.Role != spec.Role || manifest.PromptEngine != spec.PromptEngine {
		t.Errorf("manifest header = %q, %q, %q; want %q, %q, %q", manifest.Engine, manifest.Role, manifest.PromptEngine, engineName, spec.Role, spec.PromptEngine)
	}
	for channel, key := range map[shuttleengine.ManifestChannel]string{shuttleengine.ChannelSkillLoad: "scribe:prose", shuttleengine.ChannelBatchingNudge: "batching-nudge"} {
		if items := manifestItems(manifest, channel, key); len(items) != 1 || items[0].Delivery != shuttleengine.DeliveryDelivered {
			t.Errorf("manifest items %s/%s = %+v; want one delivered", channel, key, items)
		}
	}
	if !strings.Contains(launch.PromptLine, promptPath) || strings.Contains(launch.Cmd, promptPath) {
		t.Errorf("Launch.PromptLine = %q, Cmd = %q; want the pointer to %s on the prompt line alone", launch.PromptLine, launch.Cmd, promptPath)
	}
	for name, line := range map[string]string{"Cmd": launch.Cmd, "ResumeCmd": launch.ResumeCmd} {
		if !strings.Contains(line, "--effort 'high'") {
			t.Errorf("Launch.%s = %q; want the spec's effort", name, line)
		}
	}

	appendPromptBytes, err := os.ReadFile(filepath.Join(runDir, "append-system-prompt.txt"))
	if err != nil {
		t.Fatalf("read append-system-prompt.txt: %v", err)
	}
	if want := buildDenyNotice(false, shuttleengine.Config{}, claude, guardSwitches{}) + " " + shuttleengine.CreelTrustSentence + "\n\n" + subagentEffortText(agents.Agents, spec.ConfigRole, spec.Skills) + " " + subagentShellDirectoryBrief() + " " + subagentGateRule; string(appendPromptBytes) != want {
		t.Errorf("append-system-prompt.txt = %q; want the deny notice, the trust sentence and the subagent passage %q", appendPromptBytes, want)
	}

	if launch.SessionID == "" {
		t.Error("Launch.SessionID is empty")
	}
	if !launch.RecordsSessionStarts {
		t.Error("Launch.RecordsSessionStarts = false; want true, since the settings record every session start")
	}
	if !strings.Contains(launch.Cmd, launch.SessionID) {
		t.Errorf("Launch.Cmd = %q; want it to embed SessionID %q", launch.Cmd, launch.SessionID)
	}
	if !strings.Contains(launch.Cmd, "--dangerously-skip-permissions") {
		t.Errorf("Launch.Cmd = %q; want --dangerously-skip-permissions for an autonomous spec", launch.Cmd)
	}
	if !strings.Contains(launch.ResumeCmd, launch.SessionID) {
		t.Errorf("Launch.ResumeCmd = %q; want it to embed SessionID %q", launch.ResumeCmd, launch.SessionID)
	}
	if !strings.Contains(launch.ResumeCmd, "--resume") {
		t.Errorf("Launch.ResumeCmd = %q; want --resume, never --continue", launch.ResumeCmd)
	}
	if strings.Contains(launch.ResumeCmd, "--continue") {
		t.Errorf("Launch.ResumeCmd = %q; must never use --continue (ambiguous under concurrent runs)", launch.ResumeCmd)
	}

	envFilePath, err := filepath.Abs(filepath.Join(runDir, "bash-env.sh"))
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	envBytes, err := os.ReadFile(envFilePath)
	if err != nil {
		t.Fatalf("read bash-env.sh: %v", err)
	}
	if want := envFileContentFor(runtime.GOOS); string(envBytes) != want {
		t.Errorf("bash-env.sh = %q; want %q", envBytes, want)
	}
	// A launch with no told worktree runs on the registered account 1.
	// Its line exports that account's directory ahead of the env file.
	const marker = "|"
	envFileLead := shell.ForGOOS().WithEnv(envFileKey, envFilePath, "") + marker
	wantLead := strings.TrimSuffix(shell.ForGOOS().WithEnv(claudeConfigDirEnv, numberedConfigDir(c.home, 1), envFileLead), marker)
	if !strings.HasPrefix(launch.Cmd, wantLead) {
		t.Errorf("Launch.Cmd = %q; want it to lead with %q", launch.Cmd, wantLead)
	}
	if !strings.HasPrefix(launch.ResumeCmd, wantLead) {
		t.Errorf("Launch.ResumeCmd = %q; want it to lead with %q", launch.ResumeCmd, wantLead)
	}

	// The refuse list comes from the gate config under the engine's dirs.
	// A seeded scoper go adds the foreign-script row to the autonomous spec.
	var refuseRow shellguard.Row
	goRow, _ := langtable.Shipped().Lookup("go")
	for _, row := range shellguard.Rows(bashForegroundPhrase, []string{"go test"}, shellguard.StrayLymDirs{}, langtable.Shipped(), goRow) {
		if row.Name == "refuse-raw" {
			refuseRow = row
		}
	}
	gateTests := []struct {
		name        string
		gate        string
		wantBash    int
		wantRefused bool
		wantErr     bool
	}{
		{"SeededRefuseRawReachesSettingsAndNotice", "slots: 2\nscoper: go\nrefuse_raw: [\"go test\"]\n", 19, true, false},
		{"ScopelessGateKeyStillLaunchesWithRefuseRaw", "slots: 2\nscoper: go\nrefuse_raw: [\"go test\"]\ngates:\n  harden-live-copies:\n    tiers: [1]\n", 19, true, false},
		{"AbsentGateConfigRendersNoRefuseRawRow", "", 17, false, false},
		{"UnparsableGateConfigRefusesBeforeArtifacts", "slots: [\n", 0, false, true},
		{"InvalidRefuseRawBesideAScopelessGateKeyRefusesBeforeArtifacts", "slots: 2\nrefuse_raw: [\"go  test\"]\ngates:\n  harden-live-copies:\n    tiers: [1]\n", 0, false, true}}
	for _, tt := range gateTests {
		t.Run(tt.name, func(t *testing.T) {
			engine, anchor := engineWithAnchor(t)
			if tt.gate != "" {
				writeClaudeLayer(t, configengine.ConfigFile(anchor, "gate"), tt.gate)
			}
			gateRunDir := t.TempDir()
			gateLaunch, err := engine.Prepare(gateRunDir, spec, shuttleengine.Config{})
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "gate") {
					t.Errorf("Prepare() error = %v; want a refusal naming the gate config", err)
				}
				if entries, readErr := os.ReadDir(gateRunDir); readErr != nil || len(entries) != 0 {
					t.Errorf("ReadDir(%s) = %d entries, err=%v; want no artifacts after a refused Prepare", gateRunDir, len(entries), readErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Prepare() error: %v", err)
			}
			gateSettings, err := os.ReadFile(filepath.Join(gateRunDir, "settings.json"))
			if err != nil {
				t.Fatalf("read settings.json: %v", err)
			}
			commands := matcherCommands(parseSettings(t, gateSettings), "Bash")
			if len(commands) != tt.wantBash {
				t.Errorf("settings.json carries %d Bash denies; want %d", len(commands), tt.wantBash)
			}
			gotRefuse := false
			for _, command := range commands {
				if strings.Contains(command, refuseRow.Steer) {
					gotRefuse = true
				}
			}
			if gotRefuse != tt.wantRefused {
				t.Errorf("settings.json carries the refuse-raw deny = %v; want %v", gotRefuse, tt.wantRefused)
			}
			gatePrompt, err := os.ReadFile(filepath.Join(gateRunDir, "append-system-prompt.txt"))
			if err != nil {
				t.Fatalf("read append-system-prompt.txt: %v", err)
			}
			if got := strings.Contains(string(gatePrompt), refuseRow.Notice); got != tt.wantRefused {
				t.Errorf("append-system-prompt.txt names the refuse-raw notice = %v; want %v", got, tt.wantRefused)
			}
			if !strings.Contains(gateLaunch.Cmd, "--append-system-prompt-file") {
				t.Errorf("Launch.Cmd = %q; want it to name the append-system-prompt file", gateLaunch.Cmd)
			}
		})
	}
}

// TestBuildDenyNotice_MatchesInstalledDenies pins that the notice names exactly the denies the settings install.
// The python deny is the one exception:
// it is installed in every run, and named only while the launch's config denies Python.
// It checks every deny combination, in a Go hub:
// an interactive run keeps every interpreter, so only there is the foreign-script deny neither installed nor announced.
//
//testtiming:keep pins the notice sentences against the installed hooks over every combination, which its covering test checks only for the append-system-prompt.txt file
func TestBuildDenyNotice_MatchesInstalledDenies(t *testing.T) {
	tiergate.Require(t, 0)
	goLanguage, _ := langtable.Shipped().Lookup("go")
	var foreign shellguard.Row
	for _, row := range shellguard.Rows(bashForegroundPhrase, nil, shellguard.StrayLymDirs{}, langtable.Shipped(), goLanguage) {
		if row.Name == "foreign-script" {
			foreign = row
		}
	}
	for _, askUserDeny := range []bool{false, true} {
		for _, pythonDeny := range []bool{false, true} {
			for _, interactive := range []bool{false, true} {
				cfg := shuttleengine.Config{DenyPython: pythonDeny, RefuseRaw: sampleRefuseRaw, Languages: []langtable.Row{goLanguage}}
				claude := Config{DenyAskUserQuestion: askUserDeny}
				data, err := buildSettings("/c/run/events.jsonl", interactive, cfg, claude, guardSwitches{}, "", "", "", "", 0, testLymPath, sessionScope{})
				if err != nil {
					t.Fatalf("buildSettings() error: %v", err)
				}
				var wantSentences []string
				for _, e := range hooksFor(parseSettings(t, data), "PreToolUse") {
					entry, _ := e.(map[string]any)
					hooks, _ := entry["hooks"].([]any)
					cmd, _ := hooks[0].(map[string]any)
					command, _ := cmd["command"].(string)
					for _, deny := range standingDeniesFor(cfg.RefuseRaw, cfg.StrayLymDirs, langtable.Shipped(), cfg.Languages, testLymPath) {
						if deny.command == command && deny.notice != "" && (pythonDeny || deny.notice != shellRow(t, "python").Notice) {
							wantSentences = append(wantSentences, deny.notice)
						}
					}
				}
				if installed := slices.Contains(wantSentences, foreign.Notice); installed == interactive {
					t.Errorf("interactive=%v: foreign-script installed = %v; want %v", interactive, installed, !interactive)
				}
				want := strings.Join(wantSentences, " ")
				notice := buildDenyNotice(interactive, cfg, claude, guardSwitches{})
				if notice != want {
					t.Errorf("ask=%v python=%v interactive=%v: notice = %q; want the sentences of the installed denies %q", askUserDeny, pythonDeny, interactive, notice, want)
				}
				if strings.ContainsAny(notice, noticeTextForbiddenChars) {
					t.Errorf("notice contains a forbidden character: %q", notice)
				}
			}
		}
	}
}
