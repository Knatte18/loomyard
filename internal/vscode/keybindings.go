// keybindings.go seeds the lym block of key bindings into the user's VS Code keybindings.json.
// The block makes the integrated terminal forward the Alt keys that reed's tmux bindings listen for.
// It also adds the keys that run the reed attach, board open and beam start tasks.
// The file holds only VS Code format knowledge:
// the user-file path per platform, a comment-aware JSONC merge of the block, and an atomic write.

package vscode

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	keybindingsBeginMarker = "lym:begin"
	keybindingsEndMarker   = "lym:end"
	keybindingsFileName    = "keybindings.json"

	terminalSendSequenceCommand = "workbench.action.terminal.sendSequence"
	runTaskCommand              = "workbench.action.tasks.runTask"
)

// keybindingsBlockEntries are the block's entries.
// They hold a terminal sendSequence per Alt key and a key per task they run.
// alt+shift+1 to alt+shift+6 stay unbound, since another tool's block in the same file holds them.
// Each args value is written as in the JSON file: a sendSequence text keeps its escape sequences unexpanded.
// An empty when adds no when clause.
var keybindingsBlockEntries = []struct{ key, command, args, when string }{
	{"alt+up", terminalSendSequenceCommand, `{ "text": "\u001b[1;3A" }`, "terminalFocus"},
	{"alt+down", terminalSendSequenceCommand, `{ "text": "\u001b[1;3B" }`, "terminalFocus"},
	{"alt+right", terminalSendSequenceCommand, `{ "text": "\u001b[1;3C" }`, "terminalFocus"},
	{"alt+left", terminalSendSequenceCommand, `{ "text": "\u001b[1;3D" }`, "terminalFocus"},
	{"ctrl+alt+a", runTaskCommand, strconv.Quote(attachTaskLabel), ""},
	{"alt+shift+9", runTaskCommand, strconv.Quote(boardOpenTaskLabel), ""},
	{"alt+shift+0", runTaskCommand, strconv.Quote(beamStartTaskLabel), ""},
}

// KeybindingsOutcome is what a seed did to the user's keybindings file.
type KeybindingsOutcome string

// The values of KeybindingsOutcome.
const (
	// KeybindingsCreated means the file did not exist and was created holding the block.
	KeybindingsCreated KeybindingsOutcome = "created"
	// KeybindingsWritten means an existing file was changed to hold the current block.
	KeybindingsWritten KeybindingsOutcome = "written"
	// KeybindingsUnchanged means the file already held the current block and was not written.
	KeybindingsUnchanged KeybindingsOutcome = "unchanged"
	// KeybindingsSkipped means the file was left untouched, and the result's Reason gives the cause.
	KeybindingsSkipped KeybindingsOutcome = "skipped"
)

// KeybindingsResult reports what a seed did to the file and, for a skip, why.
type KeybindingsResult struct {
	Outcome KeybindingsOutcome `json:"outcome"`
	Reason  string             `json:"reason"`
}

// UserKeybindingsPath returns the user-level VS Code keybindings.json for the running platform.
func UserKeybindingsPath() (string, error) {
	home, _ := os.UserHomeDir()
	return userKeybindingsPath(runtime.GOOS, os.Getenv, home)
}

// userKeybindingsPath resolves the user keybindings.json for goos from getenv and the home directory.
func userKeybindingsPath(goos string, getenv func(string) string, home string) (string, error) {
	switch goos {
	case "windows":
		appData := getenv("APPDATA")
		if appData == "" {
			return "", errors.New("APPDATA is not set")
		}
		return appData + `\Code\User\` + keybindingsFileName, nil
	case "darwin":
		if home == "" {
			return "", errors.New("home directory is unknown")
		}
		return filepath.Join(home, "Library", "Application Support", "Code", "User", keybindingsFileName), nil
	default:
		if configHome := getenv("XDG_CONFIG_HOME"); configHome != "" {
			return filepath.Join(configHome, "Code", "User", keybindingsFileName), nil
		}
		if home == "" {
			return "", errors.New("home directory is unknown")
		}
		return filepath.Join(home, ".config", "Code", "User", keybindingsFileName), nil
	}
}

// keybindingsBlock returns the block's lines from the begin marker to the end marker, joined by lineEnding.
// It has no trailing line ending.
func keybindingsBlock(lineEnding string) string {
	lines := []string{"// " + keybindingsBeginMarker}
	for _, entry := range keybindingsBlockEntries {
		line := fmt.Sprintf(`  { "key": %q, "command": %q, "args": %s`, entry.key, entry.command, entry.args)
		if entry.when != "" {
			line += fmt.Sprintf(`, "when": %q`, entry.when)
		}
		lines = append(lines, line+" },")
	}
	lines = append(lines, "// "+keybindingsEndMarker)
	return strings.Join(lines, lineEnding)
}

// keybindingsMarker is one marker line comment found by the scan.
type keybindingsMarker struct {
	begin bool
	// start is the offset of the comment's leading slashes, end the offset just past its text.
	start, end int
	// directlyInArray is true when the marker sits at the top-level array's own depth.
	directlyInArray bool
}

// scanKeybindings walks the JSONC in content, skipping string contents and comments,
// and returns the top-level array's opening bracket offset (-1 when there is none) and every marker line comment.
func scanKeybindings(content []byte) (arrayOpen int, markers []keybindingsMarker) {
	arrayOpen = -1
	depth := 0
	arrayClosed := false
	for i := 0; i < len(content); i++ {
		switch c := content[i]; {
		case c == '"':
			for i++; i < len(content) && content[i] != '"'; i++ {
				if content[i] == '\\' {
					i++
				}
			}
		case c == '/' && i+1 < len(content) && content[i+1] == '*':
			closing := bytes.Index(content[i+2:], []byte("*/"))
			if closing < 0 {
				return arrayOpen, markers
			}
			i += 2 + closing + 1
		case c == '/' && i+1 < len(content) && content[i+1] == '/':
			lineEnd := bytes.IndexByte(content[i:], '\n')
			if lineEnd < 0 {
				lineEnd = len(content) - i
			}
			text := strings.TrimRight(string(content[i+2:i+lineEnd]), " \t\r")
			trimmed := strings.TrimLeft(text, " \t")
			if trimmed == keybindingsBeginMarker || trimmed == keybindingsEndMarker {
				markers = append(markers, keybindingsMarker{
					begin:           trimmed == keybindingsBeginMarker,
					start:           i,
					end:             i + 2 + len(text),
					directlyInArray: arrayOpen >= 0 && !arrayClosed && depth == 1,
				})
			}
			i += lineEnd - 1
		case c == '[' || c == '{':
			if arrayOpen < 0 {
				if c != '[' {
					return -1, markers
				}
				arrayOpen = i
			}
			depth++
		case c == ']' || c == '}':
			depth--
			if depth == 0 {
				arrayClosed = true
			}
		}
	}
	return arrayOpen, markers
}

// mergeKeybindings returns existing with the lym block replaced in place when the block is present.
// Otherwise it inserts the block after the top-level array's opening bracket.
// A file whose markers or array do not have exactly the expected shape is an error naming the shape.
func mergeKeybindings(existing []byte) ([]byte, error) {
	arrayOpen, markers := scanKeybindings(existing)
	if arrayOpen < 0 {
		return nil, errors.New("no top-level array")
	}

	lineEnding := "\n"
	if bytes.Contains(existing, []byte("\r\n")) {
		lineEnding = "\r\n"
	}
	var begins, ends []keybindingsMarker
	for _, marker := range markers {
		if !marker.directlyInArray {
			return nil, errors.New("a lym marker sits outside the top-level array")
		}
		if marker.begin {
			begins = append(begins, marker)
		} else {
			ends = append(ends, marker)
		}
	}
	switch {
	case len(begins) > 1 || len(ends) > 1:
		return nil, errors.New("a lym marker is repeated")
	case len(begins) == 1 && len(ends) == 0:
		return nil, errors.New("a lym:begin marker has no lym:end")
	case len(begins) == 0 && len(ends) == 1:
		return nil, errors.New("a lym:end marker has no lym:begin")
	case len(begins) == 1 && ends[0].start < begins[0].start:
		return nil, errors.New("the lym:end marker comes before the lym:begin marker")
	case len(begins) == 1:
		var merged bytes.Buffer
		merged.Write(existing[:begins[0].start])
		merged.WriteString(keybindingsBlock(lineEnding))
		merged.Write(existing[ends[0].end:])
		return merged.Bytes(), nil
	}

	// Inserted on its own lines: right after a line break that already follows the bracket, or on a fresh line otherwise.
	insertAt, prefix := arrayOpen+1, lineEnding
	if bytes.HasPrefix(existing[insertAt:], []byte(lineEnding)) {
		insertAt, prefix = insertAt+len(lineEnding), ""
	}
	var merged bytes.Buffer
	merged.Write(existing[:insertAt])
	merged.WriteString(prefix + keybindingsBlock(lineEnding) + lineEnding)
	merged.Write(existing[insertAt:])
	return merged.Bytes(), nil
}

// SeedKeybindings makes the file at path hold the lym block between its markers, creating the file when it is missing.
// It never fails the caller: any condition that stops the write is a KeybindingsSkipped result naming the reason.
// The file is then untouched.
// A symlinked path is written at its target, and an unchanged result writes nothing.
func SeedKeybindings(path string) KeybindingsResult {
	return seedKeybindings(path, func() string {
		return fmt.Sprintf(".%s.lym-%d-%d.tmp", filepath.Base(path), os.Getpid(), time.Now().UnixNano())
	})
}

// seedKeybindings makes the file at path hold the lym block, drawing the temporary file's name from temporaryName.
func seedKeybindings(path string, temporaryName func() string) KeybindingsResult {
	skip := func(format string, args ...any) KeybindingsResult {
		return KeybindingsResult{Outcome: KeybindingsSkipped, Reason: fmt.Sprintf(format, args...)}
	}

	target := path
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return skip("resolve symlink %s: %v", path, err)
		}
		target = resolved
	}

	var content []byte
	outcome := KeybindingsWritten
	mode := fs.FileMode(0o644)
	existing, err := os.ReadFile(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		outcome = KeybindingsCreated
		lineEnding := "\n"
		content = []byte("[" + lineEnding + keybindingsBlock(lineEnding) + lineEnding + "]" + lineEnding)
	case err != nil:
		return skip("read %s: %v", target, err)
	default:
		merged, err := mergeKeybindings(existing)
		if err != nil {
			return skip("%s: %v", target, err)
		}
		if bytes.Equal(merged, existing) {
			return KeybindingsResult{Outcome: KeybindingsUnchanged}
		}
		info, err := os.Stat(target)
		if err != nil {
			return skip("stat %s: %v", target, err)
		}
		mode = info.Mode().Perm()
		if mode&0o200 == 0 {
			return skip("%s is read-only", target)
		}
		content = merged
	}

	temporaryPath := filepath.Join(filepath.Dir(target), temporaryName())
	temporary, err := os.OpenFile(temporaryPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return skip("create temporary file beside %s: %v", target, err)
	}
	writeErr := writeAndClose(temporary, content, mode)
	if writeErr == nil {
		writeErr = os.Rename(temporaryPath, target)
	}
	if writeErr != nil {
		os.Remove(temporaryPath)
		return skip("write %s: %v", target, writeErr)
	}
	return KeybindingsResult{Outcome: outcome}
}

// writeAndClose writes content to file, gives it mode regardless of the umask, and closes it.
func writeAndClose(file *os.File, content []byte, mode fs.FileMode) error {
	_, writeErr := file.Write(content)
	chmodErr := file.Chmod(mode)
	closeErr := file.Close()
	return errors.Join(writeErr, chmodErr, closeErr)
}
