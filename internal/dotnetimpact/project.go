// project.go finds the project of one file in the working tree.

package dotnetimpact

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// NearestProject returns the worktree-relative slash path of the `.csproj` of rel's project.
// That is the `.csproj` in the nearest directory above rel that holds one.
// The search starts in rel's own directory and reads the working tree under root.
// A directory that does not exist is climbed past.
// The reason is non-empty when no directory holds one or when the nearest holds more than one.
// It is non-empty when a directory cannot be read too.
func NearestProject(root, rel string) (project, reason string) {
	for dir := path.Dir(rel); ; dir = path.Dir(dir) {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Sprintf("cannot read %s, so the project of %s cannot be told: %v", dir, rel, err)
		}
		var projects []string
		for _, entry := range entries {
			if !entry.IsDir() && strings.EqualFold(path.Ext(entry.Name()), ".csproj") {
				projects = append(projects, path.Join(dir, entry.Name()))
			}
		}
		switch {
		case len(projects) == 1:
			return projects[0], ""
		case len(projects) > 1:
			return "", fmt.Sprintf("%s holds more than one .csproj, so the project of %s cannot be told", dir, rel)
		case dir == ".":
			return "", fmt.Sprintf("no .csproj holds %s", rel)
		}
	}
}
