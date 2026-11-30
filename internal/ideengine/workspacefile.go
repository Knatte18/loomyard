// workspacefile.go builds the bytes of a hub's VS Code workspace files from fabric's description of each.

package ideengine

import (
	"encoding/json"
	"fmt"
	"path"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// Workspace is the workspace builder a process installs so that fabric writes VS Code workspace files.
var Workspace = fabricengine.WorkspaceBuilder{
	Check: CheckPrimeSettings,
	Build: BuildWorkspaceFile,
	Written: []string{
		path.Join(vscode.ConfigDirName, vscode.SettingsFileName),
		path.Join(vscode.ConfigDirName, vscode.TasksFileName),
	},
}

// CheckPrimeSettings returns an error when the prime's .vscode/settings.json under primeAnchor cannot be read.
// A missing file is no error.
func CheckPrimeSettings(primeAnchor string) error {
	if _, err := vscode.ReadSettings(primeAnchor); err != nil {
		return fmt.Errorf("read prime settings: %w", err)
	}
	return nil
}

// BuildWorkspaceFile returns the bytes of the workspace file that file describes.
// The file splices the .vscode/settings.json of its worktree with the workspace look set.
// A beam with no settings of its own, an unreadable one or no readable anchor splices the prime's,
// and an unreadable prime settings file is an error.
// A file with an anchor carries one "beam start" task that runs in it, for the beam or for the root subject.
func BuildWorkspaceFile(file fabriclayout.WorkspaceFile) ([]byte, error) {
	var settings []byte
	var err error
	if file.Beam != "" && file.Anchor != "" {
		settings, err = vscode.ReadSettings(file.Anchor)
		if err != nil {
			logger.Warn("ide: a beam's own settings could not be read, so its workspace file splices the prime's", "beam", file.Beam, "error", err)
			settings = nil
		}
	}
	if settings == nil {
		settings, err = vscode.ReadSettings(file.PrimeAnchor)
		if err != nil {
			return nil, fmt.Errorf("read prime settings: %w", err)
		}
	}
	if file.Beam == "" {
		if keys := vscode.RelativeSettingKeys(settings); len(keys) > 0 {
			logger.Warn("prime settings hold relative paths that now resolve against the hub directory, where the workspace file sits", "keys", keys)
		}
	}
	spliced, err := vscode.WorkspaceSettings(settings, file.Title)
	if err != nil {
		return nil, fmt.Errorf("set the workspace look: %w", err)
	}

	members := map[string]json.RawMessage{}
	if file.Anchor != "" {
		// A binary that does not resolve leaves the path empty, and the task then runs bare "lym".
		lymPath, _ := LymBinary()
		subject := file.Beam
		if subject == "" {
			subject = boardengine.RootSubject
		}
		name, tasks := vscode.WorkspaceTasks(lymPath, subject, file.Anchor)
		members[name] = tasks
	}
	if _, marked := members[fabriclayout.BeamWorkspaceMark]; marked {
		return nil, fmt.Errorf("a workspace member is named %q, the mark fabric owns on a beam's workspace file", fabriclayout.BeamWorkspaceMark)
	}

	folders := make([]vscode.WorkspaceFolder, len(file.Folders))
	for i, folder := range file.Folders {
		folders[i] = vscode.WorkspaceFolder{Name: folder.Name, Path: folder.Path}
	}
	return vscode.BuildWorkspace(folders, spliced, members)
}
