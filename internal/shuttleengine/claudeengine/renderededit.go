// renderededit.go holds Claude's side of the deny on an edit of a file heddle rendered:
// the PreToolUse deny on the file-writing tools, and the reading of the file such a call edits.

package claudeengine

import (
	"encoding/json"
	"fmt"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.EditedFilesReader = (*Claude)(nil)

// renderedEditDeny returns the deny of an edit of a file heddle rendered, which every run installs.
// Its command asks the lym binary at lymPath, whose output is the hook's.
// A binary that is missing or fails lets the call run.
func renderedEditDeny(lymPath string) standingDeny {
	return standingDeny{
		matcher:   fileWritingToolsMatcher,
		command:   shell.Posix().Quote(lymPath) + " shuttle " + shuttleengine.RenderedEditHookVerb + " " + engineName + " 2>/dev/null; true",
		steer:     shuttleengine.RenderedEditSteer,
		installed: func(denyInputs) bool { return true },
	}
}

// EditedFiles implements shuttleengine.EditedFilesReader.
func (c *Claude) EditedFiles(payload []byte) ([]string, error) {
	var input struct {
		Cwd       string `json:"cwd"`
		ToolInput struct {
			FilePath     string `json:"file_path"`
			NotebookPath string `json:"notebook_path"`
		} `json:"tool_input"`
	}
	if err := json.Unmarshal(payload, &input); err != nil {
		return nil, fmt.Errorf("claudeengine: parse the rendered-edit hook input: %w", err)
	}
	var files []string
	for _, file := range []string{input.ToolInput.FilePath, input.ToolInput.NotebookPath} {
		if file != "" {
			files = append(files, file)
		}
	}
	return shuttleengine.FilesFrom(input.Cwd, files), nil
}
