// buildsteps.go finds the build folders of the hub's worktrees that work only in the place the hub left.

package hubmove

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// findBoundBuilds reports each build folder in the hub's worktrees that still names the folder the hub left.
// It covers the build folders of every language, whatever languages the hub lists.
func findBoundBuilds(hub MovedHub) (Outcome, error) {
	worktrees, err := pairedWorktrees(hub.Path)
	if err != nil {
		return Outcome{}, err
	}
	builds := map[string]langtable.PathBoundBuild{}
	for _, row := range langtable.Shipped().Rows() {
		if build := row.Files.PathBoundBuild; build != nil {
			builds[build.Marker] = *build
		}
	}
	var outcome Outcome
	var failures []error
	for _, worktree := range worktrees {
		left, err := boundBuildsIn(worktree.WorktreePath(), builds, hub.Former, hub.Path)
		outcome.Left = append(outcome.Left, left...)
		failures = append(failures, err)
	}
	return outcome, errors.Join(failures...)
}

// boundBuildsIn returns the build folders under root that name one of former.
// It takes what describes such folders by marker, and the present folder of what was moved.
// A folder that this user may not read and an entry that vanishes during the search are passed over.
// A build folder whose files cannot be read is reported in the error, and the search goes on.
func boundBuildsIn(root string, builds map[string]langtable.PathBoundBuild, former []string, present string) ([]Unmended, error) {
	var left []Unmended
	var unread []error
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrPermission) && entry != nil && entry.IsDir() {
			return filepath.SkipDir
		}
		if errors.Is(err, fs.ErrNotExist) && path != root {
			return nil
		}
		if err != nil {
			return err
		}
		build, marked := builds[entry.Name()]
		if entry.IsDir() || !marked {
			return nil
		}
		folder := filepath.Dir(path)
		file, err := fileNaming(folder, build, former, present)
		if err != nil {
			unread = append(unread, err)
		} else if file != "" {
			left = append(left, unmendedBuild(folder, file, build.Remake))
		}
		return filepath.SkipDir
	})
	return left, errors.Join(append(unread, err)...)
}

// fileNaming returns the first file of the build folder that holds a path in one of former where it matters, "" for none.
func fileNaming(folder string, build langtable.PathBoundBuild, former []string, present string) (string, error) {
	for _, pattern := range build.Files {
		files, err := fs.Glob(os.DirFS(folder), pattern)
		if err != nil {
			return "", fmt.Errorf("list the files %s of %s: %w", pattern, folder, err)
		}
		for _, name := range files {
			file := filepath.Join(folder, filepath.FromSlash(name))
			// A link leads to a file of another place, such as the machine's own Python.
			if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
				continue
			}
			content, err := os.ReadFile(file)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return "", err
			}
			if slices.ContainsFunc(former, func(old string) bool {
				return namesFormer(content, build.BeforePath, old, present)
			}) {
				return file, nil
			}
		}
	}
	return "", nil
}

// namesFormer reports whether content holds a path in old right after a match of the regular expression beforePath.
// A path in present is none in old, also where present ends with old.
func namesFormer(content []byte, beforePath, old, present string) bool {
	separator := string(filepath.Separator)
	// Only then does a path in present hold old; where old ends with present, the removal would hide old.
	if strings.HasSuffix(present, old) {
		content = bytes.ReplaceAll(content, []byte(present+separator), nil)
	}
	return regexp.MustCompile("(?:" + beforePath + ")" + regexp.QuoteMeta(old+separator)).Match(content)
}

// unmendedBuild returns the report of the build folder whose file names the old place.
func unmendedBuild(folder, file string, remake langtable.Remake) Unmended {
	project := filepath.Dir(folder)
	shown := fabriclayout.CommandPath(folder)
	var wayForward string
	switch _, err := os.Stat(filepath.Join(project, remake.Beside)); {
	case filepath.Base(folder) != remake.Folder:
		// The command does not make this folder, and it may hold the project's own files.
		wayForward = fmt.Sprintf("remove what was built in the folder %s, the whole folder only when it holds nothing else, "+
			"then make it anew the way the project makes it", shown)
	case err != nil:
		wayForward = fmt.Sprintf("delete the folder %s, then make it anew the way the project makes it", shown)
	default:
		wayForward = fmt.Sprintf("delete the folder %s, then run `%s` in %s, with the options the folder was built with, "+
			"or run the project's own build step for it", shown, remake.Command, fabriclayout.CommandPath(project))
	}
	return Unmended{
		What:       folder,
		Cause:      fmt.Sprintf("it was built for the hub's old place, which %s still names, so programs in it may fail", file),
		WayForward: wayForward,
	}
}
