// statusreads.go holds the porcelain status read of a checkout: Status and the StatusEntry it returns.

package gitrepo

import (
	"fmt"
	"strings"
)

// UntrackedMode selects which untracked files a status read lists.
type UntrackedMode string

// The untracked modes of a status read, named after git's --untracked-files values.
const (
	// UntrackedDefault passes no mode, so the checkout's status.showUntrackedFiles setting decides.
	UntrackedDefault UntrackedMode = ""
	// UntrackedNone lists no untracked file.
	UntrackedNone UntrackedMode = "no"
	// UntrackedNormal lists untracked files, a wholly untracked directory as one entry.
	UntrackedNormal UntrackedMode = "normal"
	// UntrackedAll lists every untracked file.
	UntrackedAll UntrackedMode = "all"
)

// StatusQuery shapes a status read.
type StatusQuery struct {
	Untracked UntrackedMode

	// Pathspec, when non-empty, limits the read to the paths it matches, pathspec magic included.
	Pathspec []string
}

// StatusEntry is one changed path of a status read.
type StatusEntry struct {
	// Index and Worktree are the two status letters git shows for the path: ' ', 'M', 'A', 'D', 'R', 'C', 'U', '?' or '!'.
	Index    byte
	Worktree byte

	// Path is the slash-separated path relative to the checkout root.
	Path string

	// From is the source path of a rename or copy, and empty otherwise.
	From string
}

// Untracked reports whether the entry is an untracked file.
func (e StatusEntry) Untracked() bool {
	return e.Index == '?'
}

// String renders the entry the way `git status --porcelain` prints it: the two letters, a space and the path.
// A rename or copy shows its source, an arrow and its new path.
func (e StatusEntry) String() string {
	path := e.Path
	if e.From != "" {
		path = e.From + " -> " + e.Path
	}
	return string([]byte{e.Index, e.Worktree}) + " " + path
}

// Status lists the checkout's uncommitted changes, as `git status --porcelain` judges them, in git's order.
// An empty result means the checkout matches HEAD within the query's scope.
func (r *Repo) Status(q StatusQuery) ([]StatusEntry, error) {
	args := []string{"status", "--porcelain", "-z"}
	if q.Untracked != UntrackedDefault {
		args = append(args, "--untracked-files="+string(q.Untracked))
	}
	if len(q.Pathspec) > 0 {
		args = append(append(args, "--"), q.Pathspec...)
	}
	stdout, err := r.runChecked(args...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: git status in %s: %w", r.path, err)
	}

	var entries []StatusEntry
	records := strings.Split(stdout, "\x00")
	for i := 0; i < len(records); i++ {
		record := records[i]
		if len(record) < 4 {
			continue
		}
		entry := StatusEntry{Index: record[0], Worktree: record[1], Path: record[3:]}
		// The source of a rename or copy follows in a record of its own, which carries no status letters.
		if strings.ContainsAny(record[:2], "RC") && i+1 < len(records) {
			i++
			entry.From = records[i]
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
