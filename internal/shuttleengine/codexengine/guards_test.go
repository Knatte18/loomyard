// guards_test.go pins the shell guard rows a Codex launch installs.
// It also pins the hook entries rendered for them and the deny notice announcing them.

package codexengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the literal installed row names per input, which TestPrepare_InstallsGuardsFromItsInputs derives from installedGuards itself
func TestInstalledGuards_CoverEveryRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	shipped := langtable.Shipped()
	every := rowNames(shellguard.Rows(foregroundPhrase, sampleRefuseRaw, shellguard.StrayLymDirs{}, shipped, langtable.Row{}))
	goLanguage, _ := shipped.Lookup("go")
	everyGo := rowNames(shellguard.Rows(foregroundPhrase, sampleRefuseRaw, shellguard.StrayLymDirs{}, shipped, goLanguage))
	everySwitch := shellguard.SwitchInputs{DenyPython: true, DenyPublish: true, ReadOnly: true, ForkTarget: true}
	rawTmuxAllowed, pushAllowed := everySwitch, everySwitch
	rawTmuxAllowed.AllowRawTmux, pushAllowed.AllowPush = true, true
	autonomous := guardInputs{SwitchInputs: everySwitch, languages: shipped, hubLanguages: []langtable.Row{goLanguage}}
	interactive := autonomous
	interactive.Interactive = true
	// switchedRows are the rows a launch spec turns on.
	// The python row is not one of them: it is installed under every input.
	switchedRows := []string{"publish", "read-only-lym", "read-only-git", "read-only-write", "fork-target-write"}
	tests := []struct {
		name      string
		refuseRaw []string
		in        guardInputs
		want      []string
	}{
		{"EverySwitchOn", sampleRefuseRaw, guardInputs{SwitchInputs: everySwitch}, every},
		{"SwitchesOff", sampleRefuseRaw, guardInputs{}, slices.DeleteFunc(slices.Clone(every), func(name string) bool { return slices.Contains(switchedRows, name) })},
		{"ReadOnlyAlone", sampleRefuseRaw, guardInputs{SwitchInputs: shellguard.SwitchInputs{ReadOnly: true}}, slices.DeleteFunc(slices.Clone(every), func(name string) bool { return name == "publish" || name == "fork-target-write" })},
		{"RawTmuxAllowed", sampleRefuseRaw, guardInputs{SwitchInputs: rawTmuxAllowed}, slices.DeleteFunc(slices.Clone(every), func(name string) bool { return name == "tmux-script" })},
		{"PushAllowed", sampleRefuseRaw, guardInputs{SwitchInputs: pushAllowed}, slices.DeleteFunc(slices.Clone(every), func(name string) bool { return name == "hand-push" })},
		{"NoRefuseList", nil, guardInputs{SwitchInputs: everySwitch}, slices.DeleteFunc(slices.Clone(every), func(name string) bool { return name == "refuse-raw" })},
		{"AutonomousInAGoHub", sampleRefuseRaw, autonomous, everyGo},
		{"InteractiveInAGoHub", sampleRefuseRaw, interactive, slices.DeleteFunc(slices.Clone(everyGo), func(name string) bool { return name == "foreign-script" })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := rowNames(installedGuards(tt.refuseRaw, tt.in)); !slices.Equal(got, tt.want) {
				t.Errorf("installedGuards() = %v; want %v", got, tt.want)
			}
		})
	}
}

//testtiming:keep pins the literal deny JSON and the deny notice order, question notice first, which TestPrepare_CreelHooksInAHub does not read
func TestGuardCommand_RendersEveryRowWithItsCodexText(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// Codex honours this literal deny output.
	if got, want := shellguard.DenyOutput("x"), `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"x"}}`; got != want {
		t.Errorf("DenyOutput(x) = %s; want %s", got, want)
	}
	every := guardInputs{SwitchInputs: shellguard.SwitchInputs{DenyPython: true, DenyPublish: true, ReadOnly: true}}
	rows := installedGuards(sampleRefuseRaw, every)
	command := guardCommand(rows, testLymPath)
	var notices, noticesWithoutPython []string
	for _, row := range rows {
		if row.Name != "python" {
			noticesWithoutPython = append(noticesWithoutPython, row.NoticeFor(engineName))
		}
		if !strings.Contains(command, shellguard.DenyOutput(row.SteerFor(engineName))) {
			t.Errorf("guardCommand() = %s; want it to carry the %s row's Codex deny", command, row.Name)
		}
		notices = append(notices, row.NoticeFor(engineName))
	}
	// Linux starts no Codex whose one PreToolUse argument reaches the cap.
	// No read-only session starts on Codex, so its largest launch installs every other row.
	// The refuse-raw pattern grows with the hub's rows.
	// The largest hub therefore lists every language but none, whose hub drops the foreign-script row.
	var hubLanguages []langtable.Row
	for _, name := range []string{"go", "dotnet", "python", "typescript", "rust"} {
		row, _ := langtable.Shipped().Lookup(name)
		hubLanguages = append(hubLanguages, row)
	}
	refuseRaw := []string{
		"go test", "dotnet test",
		"pytest", "python -m pytest",
		"vitest", "npx vitest", "npm test", "npm t", "npm run test",
		"cargo test", "cargo t", "cargo nextest run", "cargo nextest r", "cargo-nextest nextest run", "cargo-nextest nextest r",
	}
	largest := toolHooks{questionDeny: true, renderedEditDeny: true, lymPath: testLymPath, guards: installedGuards(refuseRaw, guardInputs{
		SwitchInputs: shellguard.SwitchInputs{DenyPython: true, DenyPublish: true},
		strayLymDirs: shellguard.StrayLymDirs{Root: "/home/u/hub/task", Anchor: "/home/u/hub/task/src/app", DirNames: []string{"_lym", ".lym"}},
		hubLanguages: hubLanguages,
		languages:    langtable.Shipped(),
	})}
	guarded := false
	for _, setting := range hookSettings("/run/events.jsonl", largest, creelDelivery{}) {
		if len(setting) >= maxArgumentBytes {
			t.Errorf("a hook setting of the largest launch is %d bytes; want less than %d", len(setting), maxArgumentBytes)
		}
		guarded = guarded || strings.HasPrefix(setting, `hooks.PreToolUse=[`) && strings.Contains(setting, `{matcher="Bash",hooks=[`)
	}
	if !guarded {
		t.Error("hookSettings() of the largest launch hold no PreToolUse entry with the literal Bash matcher")
	}
	if got, want := denyNotice(false, rows, every), strings.Join(notices, " "); got != want {
		t.Errorf("denyNotice(false, rows) = %q; want %q", got, want)
	}
	if got, want := denyNotice(true, rows, every), noticeQuestionDeny+" "+strings.Join(notices, " "); got != want {
		t.Errorf("denyNotice(true, rows) = %q; want %q", got, want)
	}
	if got, want := denyNotice(false, rows, guardInputs{SwitchInputs: shellguard.SwitchInputs{DenyPublish: true, ReadOnly: true}}), strings.Join(noticesWithoutPython, " "); got != want {
		t.Errorf("denyNotice(false, rows) with python allowed = %q; want %q", got, want)
	}
	if got := denyNotice(false, rows, every); strings.Contains(got, "with Read") || !strings.Contains(got, "apply_patch") {
		t.Errorf("denyNotice() = %q; want the Codex edit rule in place of the Claude one", got)
	}
	if got := denyNotice(false, nil, every); got != "" {
		t.Errorf("denyNotice(false, nil) = %q; want empty", got)
	}
	if !strings.Contains(questionDenyCommand(), shellguard.DenyOutput(steerQuestionDeny)) || strings.ContainsAny(steerQuestionDeny, `'"\`) {
		t.Errorf("questionDenyCommand() = %s; want it to carry the question deny, whose steer holds no quote or backslash", questionDenyCommand())
	}
}
