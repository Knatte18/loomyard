// hookedit_test.go pins that the hook verbs run outside a hub, and what the verbs on a file edit print there.
// hook-edit, which sessions of an older build still run, stays silent and writes no file.
// hook-rendered-edit denies an edit of a file heddle rendered and of no other.

package shuttlecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHookVerbs_RunOutsideAHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	filekit.Write(t, at("PATTERN.local.md"), heddleengine.Marker+"\n\nRules.\n")
	filekit.Write(t, at("SKILL.md"), "---\nname: s\n---\n\n"+heddleengine.Marker+"\n")
	filekit.Write(t, at("README.md"), "It quotes "+heddleengine.Marker+"\n")
	filekit.Write(t, at("HEDDLE.md"), "# Heddle\n")
	for _, name := range []string{"heddle.json", "HEDDLE.md"} {
		filekit.Write(t, filepath.Join(dir, "bolt", name), "{}\n")
	}
	payload := func(tool string, input map[string]string) string {
		data, err := json.Marshal(map[string]any{"cwd": dir, "tool_name": tool, "tool_input": input})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	edit := func(file string) string { return payload("Edit", map[string]string{"file_path": file}) }
	patch := func(lines ...string) string {
		return payload("apply_patch", map[string]string{"command": "*** Begin Patch\n" + strings.Join(lines, "\n") + "\n*** End Patch\n"})
	}
	const (
		rendered = "hook-rendered-edit"
		deny     = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"lym heddle rendered a file`
	)
	unwritten := at("hook-file")
	tests := []struct {
		name  string
		args  []string
		input string
		// wantReport opens the verb's output; empty wants no output at all.
		wantReport string
	}{
		{name: "EditOfAnOlderClaudeSession", args: []string{"hook-edit", "claude", unwritten}, input: edit("/w/a.go")},
		{name: "EditOfAnOlderCodexSession", args: []string{"hook-edit", "codex", unwritten}, input: edit("/w/a.go")},
		// Hub resolution outside a git repository would print its error envelope in place of the verb's own report.
		{name: "AskEndOfAnUnknownEngine", args: []string{"hook-ask-end", "no-such-engine", unwritten}, input: edit("/w/a.go"), wantReport: "shuttle: the engine"},
		{name: "ClaudeEditsARenderedFile", args: []string{rendered, "claude"}, input: edit(at("PATTERN.local.md")), wantReport: deny},
		{name: "ClaudeEditsARenderedSkill", args: []string{rendered, "claude"}, input: edit(at("SKILL.md")), wantReport: deny},
		{name: "ClaudeEditsARenderedBoltFile", args: []string{rendered, "claude"}, input: edit(at("bolt/HEDDLE.md")), wantReport: deny},
		{name: "ClaudeEditsAFileNamedAsABoltFile", args: []string{rendered, "claude"}, input: edit(at("HEDDLE.md"))},
		{name: "ClaudeEditsAFileThatQuotesTheMarker", args: []string{rendered, "claude"}, input: edit(at("README.md"))},
		{name: "ClaudeWritesANewFile", args: []string{rendered, "claude"}, input: edit(at("new.md"))},
		{name: "CodexPatchesARenderedFileAmongOthers", args: []string{rendered, "codex"}, wantReport: deny,
			input: patch("*** Add File: new.md", "+x", "*** Update File: PATTERN.local.md", "@@", "-Rules.", "+Rule.")},
		{name: "CodexMovesAFileOntoARenderedOne", args: []string{rendered, "codex"}, wantReport: deny,
			input: patch("*** Update File: README.md", "*** Move to: "+at("PATTERN.local.md"), "@@", "-a", "+b")},
		{name: "CodexPatchesAnotherFile", args: []string{rendered, "codex"},
			input: patch("*** Update File: README.md", "@@", "-a", "+*** Update File: PATTERN.local.md")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			command := Command()
			command.SetIn(strings.NewReader(tt.input))
			var out bytes.Buffer
			code := clihelp.ExecuteIn(command, t.TempDir(), &out, tt.args)
			if code != 0 || !strings.HasPrefix(out.String(), tt.wantReport) || (tt.wantReport == "" && out.Len() != 0) {
				t.Errorf("exit %d, output %q; want exit 0 and output opening %q", code, out.String(), tt.wantReport)
			}
			if _, err := os.Stat(unwritten); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat of the verb's file: %v; want no file written", err)
			}
		})
	}
}
