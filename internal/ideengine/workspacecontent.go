// workspacecontent.go supplies the members ide adds to the workspace files of the hub and its beams.

package ideengine

import (
	"encoding/json"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// WorkspaceContent returns the extra top-level members of one workspace file:
// the tasks member with its "beam start" task.
// beam is the slug of the beam the file belongs to, or "" for the hub's own file, whose task starts the root.
// anchorPath is the directory the task runs in.
// The task names the absolute lym path, or "lym" when that path does not resolve.
// It takes no lock.
func WorkspaceContent(_, beam, anchorPath string) map[string]json.RawMessage {
	// The path is the empty string on error, so the task's bare-name fallback applies.
	lymPath, _ := LymBinary()
	if beam == "" {
		beam = boardengine.RootSubject
	}
	name, value := vscode.WorkspaceTasks(lymPath, beam, anchorPath)
	return map[string]json.RawMessage{name: value}
}
