// strayfiles.go lists a worktree's untracked, non-ignored files and names those an attempt left new or wrote there.

package gaterun

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// strayFilesListed caps how many new untracked files the stray-file line names.
const strayFilesListed = 10

// UntrackedFiles returns the root-relative paths of the untracked, non-ignored files under root.
// It fails when root is in no git worktree or git cannot list the files.
func UntrackedFiles(root string) (map[string]bool, error) {
	out, err := gitexec.Run([]string{"ls-files", "--others", "--exclude-standard", "-z"}, root)
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for _, path := range strings.Split(out, "\x00") {
		if path != "" {
			files[path] = true
		}
	}
	return files, nil
}

// StrayLine lists the untracked, non-ignored files under root after a run of the tier named tier.
// It returns the line naming each such file that before, the listing taken ahead of the run, does not hold.
// It returns "" when there is no such file.
// It fails when git cannot list the files, so the run is not checked.
func StrayLine(before map[string]bool, root, tier string) (string, error) {
	after, err := UntrackedFiles(root)
	if err != nil {
		return "", err
	}
	return strayLineOf(before, after, tier), nil
}

// strayLineOf returns the line naming each file of after that before does not hold, for a run of the tier named tier.
// after is the listing taken after the run, and before the one taken ahead of it.
// It returns "" when there is no such file.
func strayLineOf(before, after map[string]bool, tier string) string {
	var stray []string
	for path := range after {
		if !before[path] {
			stray = append(stray, path)
		}
	}
	if len(stray) == 0 {
		return ""
	}
	sort.Strings(stray)
	return strayFilesLine(tier, stray)
}

// fileStamp is what a listing records of one file, by which a later listing tells that the file was written.
type fileStamp struct {
	size int64
	// modified is the modification time in nanoseconds since the epoch.
	modified int64
	mode     fs.FileMode
}

// stampOf returns the stamp of the file that info describes.
func stampOf(info fs.FileInfo) fileStamp {
	return fileStamp{size: info.Size(), modified: info.ModTime().UnixNano(), mode: info.Mode()}
}

// stampFiles returns the stamp of each of files, root-relative slash paths under root.
// A file whose stat fails is left out, so a later listing counts it as written.
func stampFiles(root string, files map[string]bool) map[string]fileStamp {
	stamps := make(map[string]fileStamp, len(files))
	for path := range files {
		if info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path))); err == nil {
			stamps[path] = stampOf(info)
		}
	}
	return stamps
}

// writtenFiles returns, sorted, the regular files of after, root-relative slash paths under root, written since stamps:
// those stamps holds no stamp of, and those whose size, modification time or mode changed.
// uncarried counts the other changes: the entries of after written that way that are no regular file,
// and the files of stamps that after lacks and that are gone from root.
// A file that only left the listing, such as one the commands had git ignore, is not counted.
func writtenFiles(root string, stamps map[string]fileStamp, after map[string]bool) (written []string, uncarried int) {
	for path := range after {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			continue
		}
		if stamp, held := stamps[path]; held && stamp == stampOf(info) {
			continue
		}
		if !info.Mode().IsRegular() {
			uncarried++
			continue
		}
		written = append(written, path)
	}
	for path := range stamps {
		if after[path] {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path))); err != nil {
			uncarried++
		}
	}
	sort.Strings(written)
	return written, uncarried
}

// UncheckedLine returns the warning that a run of the tier named tier is not checked for the files it leaves under root.
// cause is why git could not list the untracked files there; each of its line breaks becomes a space,
// so the warning stays one line.
// The run's outcome stays its own: the warning fails no run.
func UncheckedLine(tier, root string, cause error) string {
	return fmt.Sprintf("gate test: %s is not checked for files it leaves in the worktree %s, since git cannot list its untracked files: %s; "+
		"way forward: read the cause, make git able to list the untracked files there, then re-run the same command",
		tier, root, strings.ReplaceAll(cause.Error(), "\n", " "))
}

// strayFilesLine returns the line naming the new untracked files a tier run left, sorted, and its way forward.
// It names at most strayFilesListed files and counts the rest.
// Each name is a quoted string, so a name with a newline or comma stays one item.
func strayFilesLine(tier string, stray []string) string {
	named := stray
	rest := ""
	if len(stray) > strayFilesListed {
		named = stray[:strayFilesListed]
		rest = fmt.Sprintf(" and %d more", len(stray)-strayFilesListed)
	}
	quoted := make([]string, len(named))
	for i, path := range named {
		quoted[i] = strconv.Quote(path)
	}
	return fmt.Sprintf("gate test: %s left new untracked files in the worktree: %s%s; a test wrote outside its own temp directory, often through a path built from an empty or relative directory; way forward: make the test write under its temp directory, remove the files named here, then re-run the same command", tier, strings.Join(quoted, ", "), rest)
}
