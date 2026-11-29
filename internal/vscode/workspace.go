// workspace.go builds the content of a VS Code .code-workspace file.
// It sets the workspace look in the settings it splices.
// It owns VS Code format knowledge only: folder names and paths arrive as values,
// and no hub geometry is known here.

package vscode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// WorkspaceFolder is one entry of a .code-workspace file's folders array.
type WorkspaceFolder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// BuildWorkspace returns the bytes of a .code-workspace file that lists folders in order.
// It splices settings verbatim as the value of the "settings" key.
// A leading BOM is stripped and trailing whitespace trimmed from settings first;
// settings holding no JSON value (empty, whitespace, or only comments) become {}.
// Each of members follows "settings" as a top-level key of its own, in name order.
// A member's value is spliced verbatim with trailing whitespace trimmed.
// A member named "folders" or "settings" is an error, and so is a folder list that cannot be encoded.
func BuildWorkspace(folders []WorkspaceFolder, settings []byte, members map[string]json.RawMessage) ([]byte, error) {
	for _, name := range []string{"folders", "settings"} {
		if _, taken := members[name]; taken {
			return nil, fmt.Errorf("workspace member %q is a key the workspace builder writes itself", name)
		}
	}
	if folders == nil {
		folders = []WorkspaceFolder{}
	}
	var enc bytes.Buffer
	e := json.NewEncoder(&enc)
	e.SetEscapeHTML(false)
	e.SetIndent("  ", "  ")
	if err := e.Encode(folders); err != nil {
		return nil, err
	}
	value := bytes.TrimRight(bytes.TrimPrefix(settings, utf8BOM), " \t\r\n")
	if !holdsValue(value) {
		value = []byte("{}")
	}

	var out bytes.Buffer
	out.WriteString("{\n  \"folders\": ")
	out.Write(bytes.TrimRight(enc.Bytes(), "\n"))
	out.WriteString(",\n  \"settings\": ")
	out.Write(value)
	// A line comment ending the settings would swallow a comma written on its line.
	lastLine := value[bytes.LastIndexByte(value, '\n')+1:]
	if len(members) > 0 && bytes.Contains(lastLine, []byte("//")) {
		out.WriteString("\n")
	}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		key, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		out.WriteString(",\n  ")
		out.Write(key)
		out.WriteString(": ")
		out.Write(bytes.TrimRight(members[name], " \t\r\n"))
	}
	out.WriteString("\n}\n")
	return out.Bytes(), nil
}

// WorkspaceTasks returns the top-level "tasks" member of a workspace file: its name and its value.
// The value holds one on-demand "beam start" task, which runs lymPath with "beam start <beam>" in the directory cwd.
// It is a process task, since a workspace file admits only shell and process tasks.
// An empty lymPath becomes "lym".
func WorkspaceTasks(lymPath, beam, cwd string) (name string, value json.RawMessage) {
	if lymPath == "" {
		lymPath = "lym"
	}
	value, err := json.Marshal(map[string]any{
		"version": "2.0.0",
		"tasks": []map[string]any{
			{
				"label":   beamStartTaskLabel,
				"type":    "process",
				"command": lymPath,
				"args":    []string{"beam", "start", beam},
				"options": map[string]any{"cwd": cwd},
				"presentation": map[string]any{
					"reveal": "always",
					"panel":  "new",
					"echo":   true,
					"focus":  true,
				},
			},
		},
	})
	if err != nil {
		panic(fmt.Sprintf("vscode: encode the workspace tasks: %v", err))
	}
	return "tasks", value
}

// WorkspaceSettings returns settings with the keys lym owns set to the look of a workspace window titled title,
// so a workspace window is told apart from the worktree windows whose settings it splices.
// The title bar keeps the project colour that settings hold, or the prime's green when they hold none.
// The activity bar takes the workspace colour.
// Every other key is kept, though comments are not.
// Settings holding no JSON value yield the look's keys alone;
// settings that do not decode as a JSONC object are returned unchanged with a warning, so the workspace file still splices them.
func WorkspaceSettings(settings []byte, title string) ([]byte, error) {
	value := bytes.TrimPrefix(settings, utf8BOM)
	decoded := map[string]any{}
	if holdsValue(value) {
		if err := json.Unmarshal(stripJSONC(value), &decoded); err != nil || decoded == nil {
			logger.Warn("vscode: workspace settings are not a JSON object; splicing them without the workspace title and colours", "error", err)
			return settings, nil
		}
	}
	customizations, _ := decoded[colorCustomizationsKey].(map[string]any)
	projectColor, _ := customizations[titleBarActiveBackground].(string)
	if projectColor == "" {
		projectColor = PrimeColor
	}
	applyLook(decoded, Look{Title: title, ProjectColor: projectColor, WorktreeColor: WorkspaceColor})
	return json.MarshalIndent(decoded, "", "  ")
}

// RelativeSettingKeys returns, sorted, the top-level keys whose string value starts with "./" or "../".
// Before splicing, such a value resolves against the folder's own .vscode/;
// once spliced into a workspace file, it resolves against that file's directory.
// Values of other types and keys nested inside an object are not examined.
// Settings holding no value yield nil.
// Settings that do not decode as a JSON object once comments and trailing commas are stripped yield nil too.
func RelativeSettingKeys(settings []byte) []string {
	value := bytes.TrimPrefix(settings, utf8BOM)
	if !holdsValue(value) {
		return nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(stripJSONC(value), &doc); err != nil {
		return nil
	}
	var keys []string
	for k, raw := range doc {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// stripJSONC removes comments and trailing commas from a JSONC document, leaving string contents untouched.
func stripJSONC(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		switch {
		case b[i] == '"':
			j := i + 1
			for j < len(b) && b[j] != '"' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(b) {
				j = len(b) - 1
			}
			out = append(out, b[i:j+1]...)
			i = j + 1
		case bytes.HasPrefix(b[i:], []byte("//")):
			end := bytes.IndexByte(b[i:], '\n')
			if end < 0 {
				return out
			}
			i += end
		case bytes.HasPrefix(b[i:], []byte("/*")):
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			i += 2 + end + 2
		case b[i] == ',' && trailingComma(b[i+1:]):
			i++
		default:
			out = append(out, b[i])
			i++
		}
	}
	return out
}

// trailingComma reports whether the first significant byte of rest, skipping whitespace and comments, closes an object or array.
func trailingComma(rest []byte) bool {
	for i := 0; i < len(rest); {
		switch {
		case rest[i] == ' ' || rest[i] == '\t' || rest[i] == '\r' || rest[i] == '\n':
			i++
		case bytes.HasPrefix(rest[i:], []byte("//")):
			end := bytes.IndexByte(rest[i:], '\n')
			if end < 0 {
				return false
			}
			i += end + 1
		case bytes.HasPrefix(rest[i:], []byte("/*")):
			end := bytes.Index(rest[i+2:], []byte("*/"))
			if end < 0 {
				return false
			}
			i += 2 + end + 2
		default:
			return rest[i] == '}' || rest[i] == ']'
		}
	}
	return false
}

// holdsValue reports whether b has any byte outside whitespace and JSONC comments.
// An unterminated block comment holds no value.
func holdsValue(b []byte) bool {
	for i := 0; i < len(b); {
		switch {
		case b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n':
			i++
		case bytes.HasPrefix(b[i:], []byte("//")):
			end := bytes.IndexByte(b[i:], '\n')
			if end < 0 {
				return false
			}
			i += end + 1
		case bytes.HasPrefix(b[i:], []byte("/*")):
			end := bytes.Index(b[i+2:], []byte("*/"))
			if end < 0 {
				return false
			}
			i += 2 + end + 2
		default:
			return true
		}
	}
	return false
}
