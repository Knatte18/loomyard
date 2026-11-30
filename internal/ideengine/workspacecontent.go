// workspacecontent.go supplies the extra members of the hub's and each beam's .code-workspace file.

package ideengine

import (
	"encoding/json"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// WorkspaceContent returns the extra members of one workspace file: the tasks member holding its "beam start" task.
// An empty beam is the hub's own file, whose task starts the root beam.
// The task runs in anchorPath and names the absolute lym path, or bare "lym" when that path cannot be resolved.
// The hub path is unused: the task depends on the beam and its anchor alone.
func WorkspaceContent(_, beam, anchorPath string) map[string]json.RawMessage {
	lymPath, err := LymBinary()
	if err != nil {
		lymPath = ""
	}
	if beam == "" {
		beam = boardengine.RootSubject
	}
	name, value := vscode.WorkspaceTasks(lymPath, beam, anchorPath)
	return map[string]json.RawMessage{name: value}
}
