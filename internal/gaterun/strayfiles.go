// strayfiles.go lists a worktree's untracked, non-ignored files and names those a tier attempt left new there.

package gaterun

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
)

// strayFilesListed caps how many new untracked files the stray-file line names.
const strayFilesListed = 10

// UntrackedFiles returns the root-relative paths of the untracked, non-ignored files under root.
// It reports false when root is in no git worktree or git cannot list the files.
func UntrackedFiles(root string) (map[string]bool, bool) {
	out, err := gitexec.Run([]string{"ls-files", "--others", "--exclude-standard", "-z"}, root)
	if err != nil {
		logger.Info("gate test: cannot list the untracked files, so the run is not checked for files it leaves", "root", root, "cause", err)
		return nil, false
	}
	files := map[string]bool{}
	for _, path := range strings.Split(out, "\x00") {
		if path != "" {
			files[path] = true
		}
	}
	return files, true
}

// StrayLine lists the untracked, non-ignored files under root after a run of the tier named tier.
// It returns the line naming each such file that before, the listing taken ahead of the run, does not hold.
// It returns "" when there is no such file or git cannot list the files.
func StrayLine(before map[string]bool, root, tier string) string {
	after, listed := UntrackedFiles(root)
	if !listed {
		return ""
	}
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
