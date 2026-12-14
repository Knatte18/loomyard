// firstparentreads.go holds the walks of a first-parent history that run git instead of go-git.
// go-git decodes every commit in process and diffs whole trees to find a path's changes,
// so its walk of a history of many thousand commits takes tens of seconds where git's takes a fraction of one.

package gitrepo

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CommitMessage is one commit's SHA and its full message.
type CommitMessage struct {
	SHA     string
	Message string
}

// ChainCommit is one commit of a first-parent chain:
// its tree, its author, its committer, its dates in UTC and its full message.
// The dates hold whole seconds, as git stores them.
type ChainCommit struct {
	SHA            string
	Tree           string
	AuthorName     string
	AuthorEmail    string
	Authored       time.Time
	CommitterName  string
	CommitterEmail string
	Committed      time.Time
	Message        string
}

// chainFieldCount is the number of fields of one commit record that FirstParentChain asks git for.
const chainFieldCount = 9

// FirstParentChain returns tip's first-parent chain, the root first and tip last.
// tip must be a valid hex object name, else ErrInvalidSHA.
func (r *Repo) FirstParentChain(tip string) ([]ChainCommit, error) {
	if !validSHA(tip) {
		return nil, ErrInvalidSHA
	}

	// -z ends each commit's record with a NUL, which no commit message holds,
	// and the unit separator splits the fields, of which only the last, the message, may hold one.
	// A user's log.showSignature would print signature lines ahead of each record.
	stdout, err := r.runChecked("log", "--first-parent", "--reverse", "--no-show-signature", "-z",
		"--format=%H%x1f%T%x1f%an%x1f%ae%x1f%cn%x1f%ce%x1f%at%x1f%ct%x1f%B", tip)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: log --first-parent %s in %s: %w", tip, r.path, err)
	}
	var chain []ChainCommit
	for _, record := range strings.Split(stdout, "\x00") {
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, "\x1f", chainFieldCount)
		if len(fields) != chainFieldCount {
			return nil, fmt.Errorf("gitrepo: read the first-parent chain of %s in %s: unreadable commit record %q", tip, r.path, record)
		}
		authored, err := strconv.ParseInt(fields[6], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read the author date of %s in %s: %w", fields[0], r.path, err)
		}
		committed, err := strconv.ParseInt(fields[7], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: read the committer date of %s in %s: %w", fields[0], r.path, err)
		}
		chain = append(chain, ChainCommit{
			SHA:            fields[0],
			Tree:           fields[1],
			AuthorName:     fields[2],
			AuthorEmail:    fields[3],
			Authored:       time.Unix(authored, 0).UTC(),
			CommitterName:  fields[4],
			CommitterEmail: fields[5],
			Committed:      time.Unix(committed, 0).UTC(),
			Message:        fields[8],
		})
	}
	return chain, nil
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
// A positive limit returns at most that many of the newest, and git stops its walk once it has found them;
// a limit of zero returns them all.
// A non-empty floor leaves out every commit reachable from it, so the walk stops there.
// tip and a non-empty floor must be valid hex object names, else ErrInvalidSHA.
func (r *Repo) FirstParentPathCommits(tip, relPath string, limit int, floor string) ([]string, error) {
	if !validSHA(tip) || (floor != "" && !validSHA(floor)) {
		return nil, ErrInvalidSHA
	}

	// A user's log.showSignature would print signature lines among the SHAs.
	args := []string{"log", "--first-parent", "--no-show-signature", "--format=%H"}
	if limit > 0 {
		args = append(args, "--max-count="+strconv.Itoa(limit))
	}
	args = append(args, tip)
	if floor != "" {
		args = append(args, "^"+floor)
	}
	stdout, err := r.runChecked(append(args, "--", ":(literal)"+relPath)...)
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
