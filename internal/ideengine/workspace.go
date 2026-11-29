// workspace.go gives the hub's and each beam's workspace file its beam start task.
// The task reaches the file through fabric's workspace-content hook.

package ideengine

import (
	"encoding/json"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// WorkspaceContent is the workspace-content hook fabric installs.
// It returns the one beam start task a workspace file carries, which runs `lym beam start <beam>` in anchorPath.
// An empty beam names the hub's own file, whose task starts the root.
// The lym path is LymBinary's, or bare lym when it errors.
func WorkspaceContent(_, beam, anchorPath string) map[string]json.RawMessage {
	if beam == "" {
		beam = boardengine.RootSubject
	}
	lymPath, err := LymBinary()
	if err != nil {
		lymPath = ""
	}
	name, value := vscode.WorkspaceTasks(lymPath, beam, anchorPath)
	return map[string]json.RawMessage{name: value}
}
