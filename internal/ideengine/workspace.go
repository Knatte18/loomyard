// workspace.go holds the workspace-content hook that gives each VS Code workspace file its beam start task.

package ideengine

import (
	"encoding/json"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// WorkspaceContent is the workspace-content hook for the hub's and each beam's workspace file.
// It returns the file's beam start task, which runs lym beam start with the file's beam in the worktree's anchor.
// An empty beam, the hub's own file, names the prime's root.
// The lym path is the one LymBinary resolves, or bare lym when it cannot.
func WorkspaceContent(_, beam, anchorPath string) map[string]json.RawMessage {
	lymPath, _ := LymBinary()
	if beam == "" {
		beam = boardengine.RootSubject
	}
	name, value := vscode.WorkspaceTasks(lymPath, beam, anchorPath)
	return map[string]json.RawMessage{name: value}
}
