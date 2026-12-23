// revwalk.go holds the commit walks that run git.
// They cover the commit list and count of a CommitQuery and the recent and first-parent messages.
// They also cover the paths commits add, the trailer scan, the commit subjects and the author of a commit.

package gitrepo

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// RefSet selects refs the way git's --glob option does, less the refs its Except patterns match.
type RefSet struct {
	// Glob is a full ref pattern such as `refs/heads/*`.
	Glob string

	// Except holds full ref patterns, such as `refs/heads/main`, whose refs the set leaves out.
	Except []string
}

// The ref sets of the local branches, the tags and the remote-tracking branches.
var (
	LocalBranches  = RefSet{Glob: "refs/heads/*"}
	Tags           = RefSet{Glob: "refs/tags/*"}
	RemoteBranches = RefSet{Glob: "refs/remotes/*"}
)

// CommitQuery selects the commits reachable from its tips and not from its hidden revisions.
type CommitQuery struct {
	// Tips and TipRefs name the revisions and the refs the walk starts from.
	Tips    []string
	TipRefs []RefSet

	// Hide and HideRefs name the revisions and the refs whose history the walk leaves out.
	Hide     []string
	HideRefs []RefSet

	// FirstParent follows only each commit's first parent.
	FirstParent bool

	// IgnoreMissing skips a tip or hidden revision that names no object instead of failing.
	IgnoreMissing bool
}

// args renders q as `git rev-list` arguments, with the revisions it names on standard input.
func (q CommitQuery) args(count bool) (args []string, stdin string, err error) {
	args = []string{"rev-list"}
	if count {
		args = append(args, "--count")
	}
	if q.FirstParent {
		args = append(args, "--first-parent")
	}
	if q.IgnoreMissing {
		args = append(args, "--ignore-missing")
	}
	// Revisions on standard input are read where --stdin stands, before any --not, so they keep their own sign.
	var revisions strings.Builder
	for _, rev := range q.Tips {
		if rev == "" || strings.HasPrefix(rev, "-") || strings.HasPrefix(rev, "^") {
			return nil, "", ErrInvalidSHA
		}
		revisions.WriteString(rev + "\n")
	}
	for _, rev := range q.Hide {
		if rev == "" || strings.HasPrefix(rev, "-") || strings.HasPrefix(rev, "^") {
			return nil, "", ErrInvalidSHA
		}
		revisions.WriteString("^" + rev + "\n")
	}
	if revisions.Len() > 0 {
		args = append(args, "--stdin")
	}
	refSets := func(sets []RefSet) {
		for _, set := range sets {
			for _, except := range set.Except {
				args = append(args, "--exclude="+except)
			}
			args = append(args, "--glob="+set.Glob)
		}
	}
	refSets(q.TipRefs)
	if len(q.HideRefs) > 0 {
		args = append(args, "--not")
		refSets(q.HideRefs)
	}
	return args, revisions.String(), nil
}

// Commits returns the full hex names of the commits q selects, newest first.
func (r *Repo) Commits(q CommitQuery) ([]string, error) {
	args, stdin, err := q.args(false)
	if err != nil {
		return nil, err
	}
	stdout, err := r.runCheckedStdin(stdin, args...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list commits in %s: %w", r.path, err)
	}
	return strings.Fields(stdout), nil
}

// CountCommits returns the number of commits q selects.
func (r *Repo) CountCommits(q CommitQuery) (int, error) {
	args, stdin, err := q.args(true)
	if err != nil {
		return 0, err
	}
	stdout, err := r.runCheckedStdin(stdin, args...)
	if err != nil {
		return 0, fmt.Errorf("gitrepo: count commits in %s: %w", r.path, err)
	}
	count, err := strconv.Atoi(strings.TrimSpace(stdout))
	if err != nil {
		return 0, fmt.Errorf("gitrepo: parse the commit count %q in %s: %w", stdout, r.path, err)
	}
	return count, nil
}

// CommitAdditions is a commit, by its full hex name, with the repository-relative paths it adds.
type CommitAdditions struct {
	Commit string
	Paths  []string
}

// AddedPaths returns each commit q selects that adds a path, newest first, with the paths it adds.
// A commit adds the paths its tree holds and none of its parents' trees does, and a root commit every path it holds.
// A path that another selected commit deletes still counts, and a renamed path counts as added under its new name.
func (r *Repo) AddedPaths(q CommitQuery) ([]CommitAdditions, error) {
	args, stdin, err := q.args(false)
	if err != nil {
		return nil, err
	}
	// Git shows no paths of a merge commit unless it is asked for a combined diff.
	log := []string{"log", "--no-show-signature", "--root", "--no-renames", "--diff-merges=combined", "--diff-filter=A", "--name-only", "-z", "--format=/%H"}
	stdout, err := r.runCheckedStdin(stdin, append(log, args[1:]...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the paths commits add in %s: %w", r.path, err)
	}
	return parseAddedPaths(stdout), nil
}

// parseAddedPaths parses NUL-separated fields, each a commit name behind a slash or a path of the commit before it.
// It leaves out a commit with no path.
func parseAddedPaths(stdout string) []CommitAdditions {
	var commits []CommitAdditions
	var commit string
	first := false
	for _, field := range strings.Split(stdout, "\x00") {
		if name, isCommit := strings.CutPrefix(field, "/"); isCommit {
			commit, first = name, true
			continue
		}
		if first {
			// Git writes a newline between a commit's own line and its first path.
			field = strings.TrimPrefix(field, "\n")
		}
		if field == "" {
			continue
		}
		if first {
			commits = append(commits, CommitAdditions{Commit: commit})
			first = false
		}
		last := &commits[len(commits)-1]
		last.Paths = append(last.Paths, field)
	}
	return commits
}

// RecentMessages returns the full messages of the newest limit commits reachable from rev, newest first.
func (r *Repo) RecentMessages(rev string, limit int) ([]string, error) {
	if strings.HasPrefix(rev, "-") {
		return nil, ErrInvalidSHA
	}
	stdout, err := r.runChecked("log", "--no-show-signature", "-z", "-n", strconv.Itoa(limit), "--format=%B", rev, "--")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read the messages of %s in %s: %w", rev, r.path, err)
	}
	var messages []string
	for _, message := range strings.Split(stdout, "\x00") {
		if message != "" {
			messages = append(messages, message)
		}
	}
	return messages, nil
}

// FirstParentMessages returns the SHA and full message of each commit on rev's first-parent chain, newest first.
// rev may be a range such as `A..B`, which leaves out the commits reachable from A.
// A range whose two ends resolve in process to one commit lists none, with no git.
func (r *Repo) FirstParentMessages(rev string) ([]CommitMessage, error) {
	if strings.HasPrefix(rev, "-") {
		return nil, ErrInvalidSHA
	}
	if r.rangeEndsMeetInProcess(rev) {
		return nil, nil
	}
	stdout, err := r.runChecked("log", "--first-parent", "--no-show-signature", "-z", "--format=%H%x00%B", rev, "--")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read the first-parent messages of %s in %s: %w", rev, r.path, err)
	}
	fields := strings.Split(stdout, "\x00")
	var commits []CommitMessage
	for i := 0; i+1 < len(fields); i += 2 {
		commits = append(commits, CommitMessage{SHA: fields[i], Message: fields[i+1]})
	}
	return commits, nil
}

// rangeEndsMeetInProcess reports whether rev is a two-dot range `A..B` whose ends resolve in process to one commit.
// Such a range holds no commit.
// It is false for any other revision and wherever either end does not resolve in process.
func (r *Repo) rangeEndsMeetInProcess(rev string) bool {
	from, to, isRange := strings.Cut(rev, "..")
	if !isRange || from == "" || to == "" || strings.HasPrefix(to, ".") {
		return false
	}
	fromSHA, err := r.ResolveSHA(from)
	if err != nil {
		return false
	}
	toSHA, err := r.ResolveSHA(to)
	return err == nil && fromSHA == toSHA
}

// CommitTrailers is one commit of a trailer scan: its SHA and the values of each scanned trailer key.
type CommitTrailers struct {
	SHA string

	// Values holds, for each key the scan asked for and in the same order, the values the commit carries for it.
	// A folded value is unfolded, every value is trimmed, and an empty one is dropped.
	Values [][]string
}

// TrailerScan returns the trailers keys of every commit reachable from HEAD, in topological order, newest first.
// An unborn HEAD yields none.
func (r *Repo) TrailerScan(keys []string) ([]CommitTrailers, error) {
	format := "--format=%H"
	for _, key := range keys {
		format += "%x1f%(trailers:key=" + key + ",valueonly,unfold,separator=%x1e)"
	}
	stdout, err := r.runChecked("log", "--topo-order", "--no-show-signature", "-z", format)
	var gitErr *gitexec.GitError
	switch {
	case errors.As(err, &gitErr) && strings.Contains(gitErr.Stderr, "does not have any commits yet"):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("gitrepo: scan the trailers of %s: %w", r.path, err)
	}

	var commits []CommitTrailers
	for _, record := range strings.Split(stdout, "\x00") {
		fields := strings.Split(strings.Trim(record, "\n"), "\x1f")
		if fields[0] == "" {
			continue
		}
		commit := CommitTrailers{SHA: fields[0], Values: make([][]string, len(keys))}
		for i := range keys {
			if i+1 >= len(fields) {
				break
			}
			for _, value := range strings.Split(fields[i+1], "\x1e") {
				if value = strings.TrimSpace(value); value != "" {
					commit.Values[i] = append(commit.Values[i], value)
				}
			}
		}
		commits = append(commits, commit)
	}
	return commits, nil
}

// CommitSubject is a commit's abbreviated SHA and its subject line.
type CommitSubject struct {
	ShortSHA string
	Subject  string
}

// CommitSubjects returns the abbreviated SHA and subject of each commit of shas, in the order given.
func (r *Repo) CommitSubjects(shas []string) ([]CommitSubject, error) {
	for _, sha := range shas {
		if !validSHA(sha) {
			return nil, ErrInvalidSHA
		}
	}
	stdout, err := r.runChecked(append([]string{"log", "--no-walk=unsorted", "--no-show-signature", "-z", "--format=%h%x1f%s"}, shas...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read the subjects of %d commits in %s: %w", len(shas), r.path, err)
	}
	var subjects []CommitSubject
	for _, record := range strings.Split(stdout, "\x00") {
		short, subject, found := strings.Cut(record, "\x1f")
		if found {
			subjects = append(subjects, CommitSubject{ShortSHA: short, Subject: subject})
		}
	}
	return subjects, nil
}

// CommitAuthor is a commit's author: name, email, and date in strict ISO 8601 form.
type CommitAuthor struct {
	Name  string
	Email string
	Date  string
}

// AuthorOf returns the author of the commit sha.
func (r *Repo) AuthorOf(sha string) (CommitAuthor, error) {
	if !validSHA(sha) {
		return CommitAuthor{}, ErrInvalidSHA
	}
	stdout, err := r.runChecked("show", "-s", "--no-show-signature", "--format=%an%x00%ae%x00%aI", sha)
	if err != nil {
		return CommitAuthor{}, fmt.Errorf("gitrepo: read the author of %s in %s: %w", sha, r.path, err)
	}
	fields := strings.Split(strings.TrimRight(stdout, "\n"), "\x00")
	if len(fields) != 3 {
		return CommitAuthor{}, fmt.Errorf("gitrepo: unreadable author of %s in %s: %q", sha, r.path, stdout)
	}
	return CommitAuthor{Name: fields[0], Email: fields[1], Date: fields[2]}, nil
}
