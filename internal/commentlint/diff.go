// diff.go lists the source files that differ between the base and the new side, and reads both sides of each.

package commentlint

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// fileChange is one changed source file.
type fileChange struct {
	// path is the slash-separated path of the new side, relative to the worktree.
	path string
	// basePath is the path of the base side, empty when the file has no base side.
	basePath string
}

// changedSourceFiles lists the files of worktree that differ from baseRevision and whose extension is in extensions.
// They are sorted by path.
// With workingTree it diffs the working tree against baseRevision and adds the untracked files;
// otherwise it diffs HEAD against baseRevision.
// A deleted file is not listed, and a rename keeps its old path as the base side.
// An untracked file that baseRevision holds keeps its own path as the base side.
// Only the lines it changed count as new.
func changedSourceFiles(worktree, baseRevision string, workingTree bool, extensions []string) ([]fileChange, error) {
	isSource := func(name string) bool { return slices.Contains(extensions, path.Ext(name)) }
	diffArgs := []string{"diff", "--name-status", "-z", "--find-renames", baseRevision}
	if !workingTree {
		diffArgs = append(diffArgs, "HEAD")
	}
	diffOutput, err := gitexec.Run(diffArgs, worktree)
	if err != nil {
		return nil, fmt.Errorf("commentlint: list the changed files: %w", err)
	}
	changes := parseNameStatus(diffOutput)

	if workingTree {
		untrackedOutput, err := gitexec.Run([]string{"ls-files", "--others", "--exclude-standard", "-z"}, worktree)
		if err != nil {
			return nil, fmt.Errorf("commentlint: list the untracked files: %w", err)
		}
		for _, untracked := range strings.Split(untrackedOutput, "\x00") {
			if !isSource(untracked) {
				continue
			}
			//gitexec:raw cat-file -e signals a missing path through its exit code, which is the answer sought here
			_, _, exitCode, err := gitexec.RunGit([]string{"cat-file", "-e", baseRevision + ":" + untracked}, worktree)
			if err != nil {
				return nil, fmt.Errorf("commentlint: look for %s at %s: %w", untracked, baseRevision, err)
			}
			change := fileChange{path: untracked}
			if exitCode == 0 {
				change.basePath = untracked
			}
			changes = append(changes, change)
		}
	}

	var sourceChanges []fileChange
	for _, change := range changes {
		if isSource(change.path) {
			sourceChanges = append(sourceChanges, change)
		}
	}
	sort.Slice(sourceChanges, func(i, j int) bool { return sourceChanges[i].path < sourceChanges[j].path })
	return sourceChanges, nil
}

// parseNameStatus reads `git diff --name-status -z` output: a status, then one path, or two for a rename or copy.
func parseNameStatus(output string) []fileChange {
	fields := strings.Split(output, "\x00")
	var changes []fileChange
	for i := 0; i < len(fields) && fields[i] != ""; {
		status := fields[i][0]
		switch status {
		case 'R', 'C':
			if i+2 >= len(fields) {
				return changes
			}
			changes = append(changes, fileChange{path: fields[i+2], basePath: fields[i+1]})
			i += 3
		case 'D':
			i += 2
		case 'A':
			if i+1 >= len(fields) {
				return changes
			}
			changes = append(changes, fileChange{path: fields[i+1]})
			i += 2
		default:
			if i+1 >= len(fields) {
				return changes
			}
			changes = append(changes, fileChange{path: fields[i+1], basePath: fields[i+1]})
			i += 2
		}
	}
	return changes
}

// readChange returns the base text and the new text of one changed file.
// The base side comes from git at baseRevision;
// the new side comes from the working tree with workingTree, and from HEAD otherwise.
// A file with no base side has an empty base text.
func readChange(worktree, baseRevision string, workingTree bool, change fileChange) (baseText, newText string, err error) {
	if change.basePath != "" {
		baseText, err = gitexec.Run([]string{"show", baseRevision + ":" + change.basePath}, worktree)
		if err != nil {
			return "", "", fmt.Errorf("commentlint: read %s at %s: %w", change.basePath, baseRevision, err)
		}
	}
	if workingTree {
		data, err := os.ReadFile(filepath.Join(worktree, filepath.FromSlash(change.path)))
		if err != nil {
			return "", "", fmt.Errorf("commentlint: read %s: %w", change.path, err)
		}
		return baseText, string(data), nil
	}
	newText, err = gitexec.Run([]string{"show", "HEAD:" + change.path}, worktree)
	if err != nil {
		return "", "", fmt.Errorf("commentlint: read %s at HEAD: %w", change.path, err)
	}
	return baseText, newText, nil
}
