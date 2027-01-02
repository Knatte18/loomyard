// readonly_test.go tests what a read-only launch adds to its settings document and its deny notice.

package claudeengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReadOnly_InstallsTheShellRowsTheEditDenyAndTheNotice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const renderedEditVerb = " shuttle hook-rendered-edit claude "
	const refusedSuffix = " Read and search every other file, and write nothing else. This call is refused."
	tests := []struct {
		name        string
		outputFiles []string
		wantSteer   string
	}{
		{"OneOutputFile", []string{"/work/verdict.md"}, "this session is read-only, so its edit tools write only your output file /work/verdict.md." + refusedSuffix},
		{"TwoOutputFiles", []string{"/work/verdict.md", "/work/notes.md"}, "this session is read-only, so its edit tools write only your output file /work/verdict.md or /work/notes.md." + refusedSuffix},
		{"PathHoldingAQuoteIsLeftOut", []string{"/work/it's.md"}, "this session is read-only, so its edit tools write only your output file." + refusedSuffix},
		{"NoOutputFile", nil, "this session is read-only, so its edit tools write only your output file." + refusedSuffix},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			settings, err := buildSettings("/c/run/events.jsonl", false, shuttleengine.Config{}, Config{}, guardSwitches{readOnly: true}, "", "", "", "", 0, testLymPath, sessionScope{})
			if err != nil {
				t.Fatalf("buildSettings() error: %v", err)
			}
			data, err := addReadOnlyEditDeny(settings, tt.outputFiles)
			if err != nil {
				t.Fatalf("addReadOnlyEditDeny() error: %v", err)
			}
			doc := parseSettings(t, data)

			// The first entry on the writing tools is the deny every run installs.
			editCommands := matcherCommands(doc, "Edit|Write|MultiEdit|NotebookEdit")
			if len(editCommands) != 2 || !strings.Contains(editCommands[0], renderedEditVerb) {
				t.Fatalf("PreToolUse entries on the writing tools = %q; want the rendered-edit deny and then exactly one more", editCommands)
			}
			readOnlyCommand := editCommands[1]
			if !strings.Contains(readOnlyCommand, "echo '"+shellguard.DenyOutput(tt.wantSteer)+"'") {
				t.Errorf("edit deny command = %q; want it to print the deny with the steer %q", readOnlyCommand, tt.wantSteer)
			}
			if gotsExit := strings.HasSuffix(readOnlyCommand, "; true"); gotsExit != (len(tt.outputFiles) > 0) {
				t.Errorf("edit deny command = %q; want it to end with `; true` exactly when an output file is named", readOnlyCommand)
			}
			bashCommands := strings.Join(matcherCommands(doc, "Bash"), "\n")
			for _, name := range []string{"read-only-lym", "read-only-git", "read-only-write"} {
				if !strings.Contains(bashCommands, shellRow(t, name).Steer) {
					t.Errorf("Bash PreToolUse entries hold no deny with the %s steer", name)
				}
			}
			if len(hooksFor(doc, "Stop")) == 0 {
				t.Errorf("settings after the edit deny hold no Stop hook; want every other key kept")
			}

			notice := buildDenyNotice(false, shuttleengine.Config{}, Config{}, guardSwitches{readOnly: true})
			if !strings.HasSuffix(notice, " "+noticeReadOnlyEditDeny) {
				t.Errorf("notice = %q; want it to end with %q", notice, noticeReadOnlyEditDeny)
			}
			for _, name := range []string{"read-only-lym", "read-only-git", "read-only-write"} {
				if !strings.Contains(notice, shellRow(t, name).Notice) {
					t.Errorf("notice = %q; want the %s notice", notice, name)
				}
			}
		})
	}

	t.Run("NotReadOnlyHoldsNone", func(t *testing.T) {
		t.Parallel()
		settings, err := buildSettings("/c/run/events.jsonl", false, shuttleengine.Config{}, Config{}, guardSwitches{}, "", "", "", "", 0, testLymPath, sessionScope{})
		if err != nil {
			t.Fatalf("buildSettings() error: %v", err)
		}
		doc := parseSettings(t, settings)
		if commands := matcherCommands(doc, "Edit|Write|MultiEdit|NotebookEdit"); len(commands) != 1 || !strings.Contains(commands[0], renderedEditVerb) {
			t.Errorf("PreToolUse entries on the writing tools = %q; want only the rendered-edit deny", commands)
		}
		notice := buildDenyNotice(false, shuttleengine.Config{}, Config{}, guardSwitches{})
		for _, name := range []string{"read-only-lym", "read-only-git", "read-only-write"} {
			if strings.Contains(notice, shellRow(t, name).Notice) || strings.Contains(strings.Join(matcherCommands(doc, "Bash"), "\n"), shellRow(t, name).Steer) {
				t.Errorf("a launch that is not read-only holds the %s row", name)
			}
		}
		if strings.Contains(notice, noticeReadOnlyEditDeny) {
			t.Errorf("notice = %q; want no read-only sentence", notice)
		}
	})
}
