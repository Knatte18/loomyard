// workspacemembers.go tells which npm or uv workspace a folder of the worktree belongs to, as the tool itself decides it.
// The workspace's folder holds the one lock file of all its members.

package farmcaller

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// npmWorkspacePatterns are the globs of a package.json's workspaces, relative to its folder.
// One after `!` takes out what an earlier one matched.
type npmWorkspacePatterns []string

// UnmarshalJSON implements json.Unmarshaler: the globs are an array, or the packages array of an object.
func (p *npmWorkspacePatterns) UnmarshalJSON(data []byte) error {
	var patterns []string
	if err := json.Unmarshal(data, &patterns); err == nil {
		*p = patterns
		return nil
	}
	var table struct {
		Packages []string `json:"packages"`
	}
	if err := json.Unmarshal(data, &table); err != nil {
		return err
	}
	*p = table.Packages
	return nil
}

// hold reports whether the package in folder, a slash path below the workspace's own, is a member.
func (p npmWorkspacePatterns) hold(folder string) bool {
	member := false
	for _, pattern := range p {
		pattern, negated := strings.CutPrefix(pattern, "!")
		if slices.ContainsFunc(expandBraces(pattern), func(choice string) bool { return matchesFolder(choice, folder) }) {
			member = !negated
		}
	}
	return member
}

// braceGroup matches a `{x,y}` group of a glob that holds no further group.
var braceGroup = regexp.MustCompile(`\{[^{}]*,[^{}]*\}`)

// expandBraces returns the globs that pattern stands for, one for each choice of each of its `{x,y}` groups.
func expandBraces(pattern string) []string {
	group := braceGroup.FindStringIndex(pattern)
	if group == nil {
		return []string{pattern}
	}
	var expanded []string
	for _, choice := range strings.Split(pattern[group[0]+1:group[1]-1], ",") {
		expanded = append(expanded, expandBraces(pattern[:group[0]]+choice+pattern[group[1]:])...)
	}
	return expanded
}

// npmWorkspaceOf returns the folder of the workspace that npm takes a command run in folder to be of.
// Both are slash paths in the worktree at root, and "" stands for a folder of no workspace.
func npmWorkspaceOf(root, folder string) (string, error) {
	folders := foldersUp(folder)
	nearest := slices.IndexFunc(folders, func(dir string) bool {
		return isRegularFile(filepath.Join(root, filepath.FromSlash(dir), npmManifestName))
	})
	if nearest < 0 {
		return "", nil
	}
	member := folders[nearest]
	var own npmWorkspacePatterns
	for _, dir := range folders[nearest:] {
		patterns, err := readNPMWorkspaces(root, path.Join(dir, npmManifestName))
		if err != nil {
			return "", err
		}
		if dir == member {
			own = patterns
		} else if patterns.hold(folderBelow(dir, member)) {
			return dir, nil
		}
	}
	// npm takes a workspace above over the member's own.
	if len(own) > 0 {
		return member, nil
	}
	return "", nil
}

// readNPMWorkspaces returns the workspaces of the package.json at the slash path file in the worktree at root.
// A file that is missing, or that does not parse, names none.
func readNPMWorkspaces(root, file string) (npmWorkspacePatterns, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the worktree holds no readable %s (%v), so the workspace its runs are of is unknown", file, err)
	}
	var manifest struct {
		Workspaces npmWorkspacePatterns `json:"workspaces"`
	}
	// npm passes over a manifest above the package that does not parse.
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, nil
	}
	return manifest.Workspaces, nil
}

// uvWorkspace is the tool.uv.workspace table of a pyproject.toml, whose globs are relative to its folder.
type uvWorkspace struct {
	Members []string `toml:"members"`
	Exclude []string `toml:"exclude"`
}

// holds reports whether the project in folder, a slash path below the workspace's own, is a member.
func (w *uvWorkspace) holds(folder string) bool {
	member := slices.ContainsFunc(w.Members, func(pattern string) bool { return matchesFolder(pattern, folder) })
	return member && !slices.ContainsFunc(w.Exclude, func(pattern string) bool { return uvExcludes(pattern, folder) })
}

// uvExcludes reports whether pattern, a glob of a uv workspace's exclude, takes out the folder at the slash path folder.
// uv lets a `*` or `?` of such a glob match a slash too.
func uvExcludes(pattern, folder string) bool {
	if matchesFolder(pattern, folder) {
		return true
	}
	// With no slash left in either, path.Match lets every wildcard cross a segment.
	flat := func(slashed string) string { return strings.ReplaceAll(slashed, "/", "\x00") }
	matched, err := path.Match(flat(strings.TrimPrefix(path.Clean(pattern), "/")), flat(folder))
	return err == nil && matched
}

// uvWorkspaceOf returns the folder of the workspace that uv takes a command run in folder to be of.
// Both are slash paths in the worktree at root, and "" stands for a folder of no workspace.
func uvWorkspaceOf(root, folder string) (string, error) {
	project := ""
	for _, dir := range foldersUp(folder) {
		file := path.Join(dir, uvManifestName)
		if !isRegularFile(filepath.Join(root, filepath.FromSlash(file))) {
			continue
		}
		workspace, err := readUVWorkspace(root, file)
		if err != nil {
			return "", err
		}
		if project == "" {
			if workspace != nil {
				return dir, nil
			}
			project = dir
			continue
		}
		// uv looks no further than the first project file above the project's own.
		if workspace != nil && workspace.holds(folderBelow(dir, project)) {
			return dir, nil
		}
		return "", nil
	}
	return "", nil
}

// readUVWorkspace returns the workspace table of the pyproject.toml at the slash path file in the worktree at root.
// It returns nil for a file with no such table.
func readUVWorkspace(root, file string) (*uvWorkspace, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return nil, fmt.Errorf("the worktree holds no readable %s (%v), so the workspace its runs are of is unknown", file, err)
	}
	var manifest struct {
		Tool struct {
			UV struct {
				Workspace *uvWorkspace `toml:"workspace"`
			} `toml:"uv"`
		} `toml:"tool"`
	}
	if _, err := toml.Decode(string(data), &manifest); err != nil {
		return nil, fmt.Errorf("the worktree's %s does not parse: %v", file, err)
	}
	return manifest.Tool.UV.Workspace, nil
}
