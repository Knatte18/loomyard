// renderededit.go holds Codex's side of the deny on an edit of a file heddle rendered:
// the PreToolUse command on apply_patch, and the reading of the files a patch edits.

package codexengine

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.EditedFilesReader = (*Codex)(nil)

// patchFileMarkers open the patch lines that name a file, each followed by the file's path.
var patchFileMarkers = []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "}

// renderedEditDenyCommand returns the hook command of the deny on a patch of a file heddle rendered.
// It asks the lym binary at lymPath.
// It prints the deny, or the empty hook output when that binary prints none, is missing or fails, and exits 0 either way.
func renderedEditDenyCommand(lymPath string) string {
	return verbOutputCommand(shell.Posix().Quote(lymPath) + " shuttle " + shuttleengine.RenderedEditHookVerb + " " + engineName + " 2>/dev/null")
}

// EditedFiles implements shuttleengine.EditedFilesReader.
func (c *Codex) EditedFiles(payload []byte) ([]string, error) {
	var input struct {
		Cwd       string `json:"cwd"`
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	if err := json.Unmarshal(payload, &input); err != nil {
		return nil, fmt.Errorf("codexengine: parse the rendered-edit hook input: %w", err)
	}
	if input.ToolName != toolNameApplyPatch {
		return nil, nil
	}
	return shuttleengine.FilesFrom(input.Cwd, patchedFiles(input.ToolInput.Command)), nil
}

// patchedFiles returns the paths the file lines of patch name, in order, a move's old and new path both.
func patchedFiles(patch string) []string {
	var files []string
	for line := range strings.Lines(patch) {
		// Codex takes a file line with space around it.
		line = strings.TrimSpace(line)
		for _, marker := range patchFileMarkers {
			if file, found := strings.CutPrefix(line, marker); found {
				files = append(files, file)
			}
		}
	}
	return files
}
