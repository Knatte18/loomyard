// gitreads.go holds git reads a run needs:
// HEAD, the uncommitted paths, the merge state, the parent-merge check and the commit log.

package weaverengine

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/runplan"
)

// ParentBranchFunc gives the name of the branch the run merges its parent in from.
// A nil ParentBranchFunc means the run has no parent branch, so no merge commit qualifies.
type ParentBranchFunc func() (string, error)

// headSHA returns the SHA of worktree's HEAD commit.
func headSHA(worktree string) (string, error) {
	sha, err := gitrepo.New(worktree).CurrentSHA()
	if err != nil {
		return "", fmt.Errorf("weaver: head sha in %s: %w", worktree, err)
	}
	return sha, nil
}

// dirtyPaths returns the uncommitted and untracked paths of worktree, a rename's source after its new path.
// Each untracked file is named by its own path, never by its directory's.
// A nested repository is one path, without a trailing slash.
func dirtyPaths(worktree string) ([]string, error) {
	entries, err := gitrepo.New(worktree).Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll})
	if err != nil {
		return nil, fmt.Errorf("weaver: read the status of %s: %w", worktree, err)
	}
	var paths []string
	for _, entry := range entries {
		// An untracked nested repository ends in a slash, which it loses once staged.
		paths = append(paths, strings.TrimSuffix(entry.Path, "/"))
		// A copy leaves its source unchanged, so only a rename's source counts.
		if entry.Index == 'R' || entry.Worktree == 'R' {
			paths = append(paths, entry.From)
		}
	}
	return paths, nil
}

// mergeInProgress reports whether worktree has a git merge in progress.
func mergeInProgress(worktree string) (bool, error) {
	return gitrepo.New(worktree).MergeHeadPresent()
}

// commitParents returns the parent SHAs of commit in worktree's repository.
func commitParents(worktree, commit string) ([]string, error) {
	return gitrepo.New(worktree).CommitParents(commit)
}

// mergeRejection returns why commit does not qualify as a clean merge of the run's parent branch, or "" when it does.
func mergeRejection(worktree, commit string, parents []string, parentBranch ParentBranchFunc) string {
	repo := gitrepo.New(worktree)
	tips, err := resolveParentTips(repo, parentBranch)
	if err != nil {
		return err.Error()
	}
	return parentMergeRejection(repo, commit, parents, tips)
}

// resolveParentTips returns every tip a parent merge-in may merge from:
// the local branch and its origin remote-tracking ref, whichever exist.
func resolveParentTips(repo *gitrepo.Repo, parentBranch ParentBranchFunc) ([]string, error) {
	errUnknown := errors.New("the run has no known parent branch")
	if parentBranch == nil {
		return nil, errUnknown
	}
	branch, err := parentBranch()
	if err != nil {
		return nil, fmt.Errorf("resolve the run's parent branch: %w", err)
	}
	if branch == "" {
		return nil, errUnknown
	}
	var tips []string
	for _, ref := range []string{branch, "origin/" + branch} {
		if sha, err := repo.ResolveSHA(ref); err == nil {
			tips = append(tips, sha)
		}
	}
	if len(tips) == 0 {
		return nil, fmt.Errorf("the run's parent branch %q resolves neither locally nor on origin", branch)
	}
	return tips, nil
}

// parentMergeRejection returns why merge commit sha does not qualify as a clean parent merge, or "" when it does.
// It qualifies only when it has exactly two parents, its second parent is reachable from one of parentTips,
// and its tree equals the conflict-free merge of its two parents.
// Its first parent is not required to be on the parent branch.
func parentMergeRejection(repo *gitrepo.Repo, sha string, parents, parentTips []string) string {
	if len(parents) != 2 {
		return fmt.Sprintf("it has %d parents, and only a two-parent merge qualifies", len(parents))
	}
	onParentTip, err := onAnyTip(repo, parents[1], parentTips)
	if err != nil {
		return fmt.Sprintf("checking its merged-in parent %s against the parent branch failed: %v", parents[1], err)
	}
	if !onParentTip {
		return fmt.Sprintf("it merged %s, which is not on the run's parent branch", parents[1])
	}
	cleanTree, clean, err := repo.MergeTree(parents[0], parents[1])
	if err != nil {
		return fmt.Sprintf("computing the clean merge of its parents failed: %v", err)
	}
	if !clean {
		return "its parents do not merge cleanly, so it carries a hand-made conflict resolution"
	}
	tree, err := repo.CommitTree(sha)
	if err != nil {
		return fmt.Sprintf("reading its tree failed: %v", err)
	}
	if tree != cleanTree {
		return "its tree differs from the clean merge of its parents, so it carries changes beyond a clean merge"
	}
	return ""
}

// onAnyTip reports whether commit is reachable from one of tips.
func onAnyTip(repo *gitrepo.Repo, commit string, tips []string) (bool, error) {
	for _, tip := range tips {
		if ok, err := repo.IsAncestor(commit, tip); ok || err != nil {
			return ok, err
		}
	}
	return false, nil
}

// commitsNamedBy returns, sorted, the full SHA of each commit in worktree's repository
// whose object name starts with prefix.
// Only object names match, never ref names.
// It returns an empty slice when none does.
func commitsNamedBy(worktree, prefix string) ([]string, error) {
	stdout, err := gitexec.Run([]string{"rev-parse", "--disambiguate=" + prefix}, worktree)
	if err != nil {
		return nil, fmt.Errorf("weaver: git rev-parse --disambiguate=%s in %s: %w", prefix, worktree, err)
	}
	named := strings.Fields(stdout)
	if len(named) == 0 {
		return nil, nil
	}
	checked, err := gitexec.RunStdin([]string{"cat-file", "--batch-check"}, worktree, strings.Join(named, "\n")+"\n")
	if err != nil {
		return nil, fmt.Errorf("weaver: git cat-file --batch-check in %s: %w", worktree, err)
	}
	commits, err := commitsFromBatchCheck(checked)
	if err != nil {
		return nil, fmt.Errorf("weaver: git cat-file --batch-check in %s: %w", worktree, err)
	}
	sort.Strings(commits)
	return commits, nil
}

// commitsFromBatchCheck returns the object names typed commit in `git cat-file --batch-check` output.
// Each output line describes one object: `<name> <type> <size>`, or `<name> missing` when the repository lacks it.
func commitsFromBatchCheck(output string) ([]string, error) {
	var commits []string
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		switch {
		case len(fields) == 2 && fields[1] == "missing":
			return nil, fmt.Errorf("object %s is missing", fields[0])
		case len(fields) != 3:
			return nil, fmt.Errorf("malformed batch-check line %q", line)
		case fields[1] == "commit":
			commits = append(commits, fields[0])
		}
	}
	return commits, nil
}

// departureTrailerKey is the trailer key a commit message declares a PATTERN departure under.
const departureTrailerKey = "Pattern-Departure:"

// commitLog returns, oldest first, the non-merge commits on head's first-parent line after base.
// base must lie on head's first-parent line.
func commitLog(worktree, base, head string) ([]runplan.CommitLogEntry, error) {
	walked, err := gitrepo.New(worktree).Log(head, gitrepo.LogQuery{FirstParent: true})
	if err != nil {
		return nil, fmt.Errorf("weaver: log of %s in %s: %w", head, worktree, err)
	}
	var entries []runplan.CommitLogEntry
	metBase := false
	for _, commit := range walked {
		if commit.SHA == base {
			metBase = true
			break
		}
		if len(commit.Parents) >= 2 {
			continue
		}
		subject, _, _ := strings.Cut(commit.Message, "\n")
		entries = append(entries, runplan.CommitLogEntry{
			SHA:        commit.SHA,
			Subject:    strings.TrimSpace(subject),
			Departures: departureTrailers(commit.Message),
		})
	}
	if !metBase {
		return nil, fmt.Errorf("weaver: %s is not on the first-parent line of %s in %s", base, head, worktree)
	}
	slices.Reverse(entries)
	return entries, nil
}

// departureTrailers returns the values of the departure trailer lines in the last paragraph of message.
// Each value has its surrounding space trimmed and is otherwise unchanged.
// A message of one paragraph has no trailers.
func departureTrailers(message string) []string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(message, "\r\n", "\n"))
	cut := strings.LastIndex(trimmed, "\n\n")
	if cut < 0 {
		return nil
	}
	var values []string
	for _, line := range strings.Split(trimmed[cut+2:], "\n") {
		if len(line) >= len(departureTrailerKey) && strings.EqualFold(line[:len(departureTrailerKey)], departureTrailerKey) {
			values = append(values, strings.TrimSpace(line[len(departureTrailerKey):]))
		}
	}
	return values
}
