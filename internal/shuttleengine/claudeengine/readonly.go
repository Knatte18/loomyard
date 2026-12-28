// readonly.go renders the edit deny of a read-only run.
// It is the PreToolUse hook on Claude's file-writing tools that refuses every path but the run's output files.
// The file also holds the sentence announcing it.

package claudeengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shellguard"
)

// toolMultiEdit and toolNotebookEdit are the file-writing tools beside Edit and Write.
const (
	toolMultiEdit    = "MultiEdit"
	toolNotebookEdit = "NotebookEdit"
)

// readOnlyEditMatcher is the PreToolUse matcher of the read-only edit deny: every tool that writes a file.
// Claude Code reads a matcher of letters and `|` alone as a list of exact tool names.
const readOnlyEditMatcher = toolEdit + "|" + toolWrite + "|" + toolMultiEdit + "|" + toolNotebookEdit

// noticeReadOnlyEditDeny announces the read-only edit deny in the system prompt.
const noticeReadOnlyEditDeny = "Your edit tools refuse every path but your output file."

// readOnlyPathFields is the grep -E alternation of the tool input fields that name the file a writing tool changes.
const readOnlyPathFields = "file_path|notebook_path"

// jsonStringContent returns s as the characters between the quotes of a JSON string, as Claude Code encodes a payload.
// Encoding a string never fails.
func jsonStringContent(s string) string {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(s)
	quoted := strings.TrimSpace(encoded.String())
	return quoted[1 : len(quoted)-1]
}

// readOnlyAllowedPathPattern returns the grep -E pattern matching a payload whose edited path is one of outputFiles.
// Each file is matched as the whole JSON string of a path field, so a longer path sharing its start is no match.
func readOnlyAllowedPathPattern(outputFiles []string) string {
	alternatives := make([]string, len(outputFiles))
	for i, file := range outputFiles {
		alternatives[i] = regexp.QuoteMeta(jsonStringContent(file))
	}
	return `"(` + readOnlyPathFields + `)"[[:space:]]*:[[:space:]]*"(` + strings.Join(alternatives, "|") + `)"`
}

// steerReadOnlyEditDeny returns the read-only edit deny's steer, naming the one file the session may write.
// It must contain no single/double quote or backslash, as it rides a shell-quoted JSON constant.
// A path holding one is left out, so the steer then names the output file without its path.
func steerReadOnlyEditDeny(outputFiles []string) string {
	var named []string
	for _, file := range outputFiles {
		if path := filepath.ToSlash(file); !strings.ContainsAny(path, steerTextForbiddenChars) {
			named = append(named, path)
		}
	}
	target := "your output file"
	if len(named) > 0 {
		target = "your output file " + strings.Join(named, " or ")
	}
	return "this session is read-only, so its edit tools write only " + target + ". Read and search every other file, and write nothing else. This call is refused."
}

// readOnlyEditDenyCommand returns the hook command of the read-only edit deny over the run's absolute outputFiles.
// The command prints the deny unless a path field of the payload names one of them.
// A payload with no such field, which a malformed call would be, is denied too.
// With no output file, every edit is denied.
// The command exits 0, so an edit of an output file runs.
func readOnlyEditDenyCommand(outputFiles []string) string {
	deny := "echo '" + shellguard.DenyOutput(steerReadOnlyEditDeny(outputFiles)) + "'"
	if len(outputFiles) == 0 {
		return deny
	}
	return "grep -Eq " + shell.Posix().Quote(readOnlyAllowedPathPattern(outputFiles)) + " || " + deny + "; true"
}

// addReadOnlyEditDeny returns the settings document with the read-only edit deny added to its PreToolUse hooks.
// Every other key of the document is kept.
func addReadOnlyEditDeny(settings []byte, outputFiles []string) ([]byte, error) {
	return addPreToolUseEntry(settings, hookEntry{Matcher: readOnlyEditMatcher, Hooks: []hookCommand{{Type: "command", Command: readOnlyEditDenyCommand(outputFiles)}}})
}

// addPreToolUseEntry returns the settings document with added appended to its PreToolUse hooks.
// Every other key of the document is kept.
func addPreToolUseEntry(settings []byte, added hookEntry) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(settings, &doc); err != nil {
		return nil, fmt.Errorf("decode the settings document: %w", err)
	}
	var hooks map[string]json.RawMessage
	if err := json.Unmarshal(doc["hooks"], &hooks); err != nil {
		return nil, fmt.Errorf("decode the settings document's hooks: %w", err)
	}
	var preToolUse []json.RawMessage
	if raw, held := hooks["PreToolUse"]; held {
		if err := json.Unmarshal(raw, &preToolUse); err != nil {
			return nil, fmt.Errorf("decode the settings document's PreToolUse hooks: %w", err)
		}
	}
	entry, err := json.Marshal(added)
	if err != nil {
		return nil, fmt.Errorf("marshal the PreToolUse entry on %s: %w", added.Matcher, err)
	}
	if hooks["PreToolUse"], err = json.Marshal(append(preToolUse, entry)); err != nil {
		return nil, fmt.Errorf("marshal the PreToolUse hooks: %w", err)
	}
	if doc["hooks"], err = json.Marshal(hooks); err != nil {
		return nil, fmt.Errorf("marshal the settings document's hooks: %w", err)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal the settings document: %w", err)
	}
	return data, nil
}
