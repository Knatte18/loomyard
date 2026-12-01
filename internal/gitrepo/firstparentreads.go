// firstparentreads.go holds the walks of a first-parent history that run git instead of go-git.
// go-git decodes every commit in process and diffs whole trees to find a path's changes,
// so its walk of a history of many thousand commits takes tens of seconds where git's takes a fraction of one.

package gitrepo

import (
	"fmt"
	"strings"
)

// CommitMessage is one commit's SHA and its full message.
type CommitMessage struct {
	SHA     string
	Message string
}

// FirstParentSHAs returns the SHAs of tip's first-parent chain, tip first and the root last.
// tip must be a valid hex object name, else ErrInvalidSHA.
func (r *Repo) FirstParentSHAs(tip string) ([]string, error) {
	if !validSHA(tip) {
		return nil, ErrInvalidSHA
	}

	stdout, err := r.runChecked("rev-list", "--first-parent", tip)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: rev-list --first-parent %s in %s: %w", tip, r.path, err)
	}
	return strings.Fields(stdout), nil
}

// FirstParentPathCommits returns the SHAs of the commits of tip's first-parent chain that change relPath, newest first.
// A commit changes the path when the path, or a file under it, differs from the commit's first parent;
// a deletion counts, and a root commit changes every path it holds.
// relPath is slash-separated and repo-relative, and is matched literally, never as a glob.
// tip must be a valid hex object name, else ErrInvalidSHA.
func (r *Repo) FirstParentPathCommits(tip, relPath string) ([]string, error) {
	if !validSHA(tip) {
		return nil, ErrInvalidSHA
	}

	// A user's log.showSignature would print signature lines among the SHAs.
	stdout, err := r.runChecked("log", "--first-parent", "--no-show-signature", "--format=%H", tip, "--", ":(literal)"+relPath)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: log --first-parent %s -- %s in %s: %w", tip, relPath, r.path, err)
	}
	return strings.Fields(stdout), nil
}

// FirstParentMessagesContaining returns the commits of tip's first-parent chain whose message contains text.
// The commits run newest first.
// The match is literal and case-sensitive, and text that spans a line break matches nothing.
// tip must be a valid hex object name, else ErrInvalidSHA.
func (r *Repo) FirstParentMessagesContaining(tip, text string) ([]CommitMessage, error) {
	if !validSHA(tip) {
		return nil, ErrInvalidSHA
	}

	// -z ends each commit's SHA and message with a NUL, which no commit message holds.
	// A user's log.showSignature would print signature lines ahead of each SHA.
	stdout, err := r.runChecked("log", "--first-parent", "--no-show-signature", "--fixed-strings", "--grep="+text, "--format=%H%x00%B", "-z", tip)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: log --first-parent --grep %q %s in %s: %w", text, tip, r.path, err)
	}
	fields := strings.Split(stdout, "\x00")
	var commits []CommitMessage
	for i := 0; i+1 < len(fields); i += 2 {
		commits = append(commits, CommitMessage{SHA: fields[i], Message: fields[i+1]})
	}
	return commits, nil
}
