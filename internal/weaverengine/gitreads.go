// gitreads.go holds git reads behind the real Git: HEAD, the merge state, the parent-merge check and the commit log.
// A read goes through gitrepo, and through a checked gitexec call where gitrepo has no method for it.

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

// ParentBranchFunc names the branch the run merges its parent in from, resolved only when a check needs it.
// A nil ParentBranchFunc means the run has no parent branch, so no merge commit is ever accepted.
type ParentBranchFunc func() (string, error)

// headSHA returns the SHA of worktree's HEAD commit.
// An unborn HEAD returns an error that wraps gitrepo.ErrNoCommits.
func headSHA(worktree string) (string, error) {
	sha, err := gitrepo.New(worktree).CurrentSHA()
	if err != nil {
		return "", fmt.Errorf("weaver: head sha in %s: %w", worktree, err)
	}
	return sha, nil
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
// A parentBranch that cannot be resolved is itself a rejection, so no merge is accepted without one.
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
// A nil parentBranch, an empty branch name, or a branch with neither ref resolving is an error, so no merge is accepted.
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
// The first parent is not checked here; the walk that calls this continues from it.
// Any git error is itself a rejection, so the check fails closed.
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

// commitsNamedBy returns, sorted, the full SHA of each commit whose object name starts with prefix.
// The search covers worktree's repository, and only object names match, never ref names.
// It returns an empty slice when none does.
// `git rev-parse --disambiguate` lists every object the prefix names,
// and it prints nothing, exiting 0, for a prefix that names none.
// The listed objects are classified in one `git cat-file --batch-check` run, and only the commits are kept.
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
// Each output line is `<name> <type> <size>`, one per object.
// A `<name> missing` line is an error naming the object, since the caller just listed it,
// and any other malformed line is an error too.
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

// addedPaths returns, sorted, the repository-relative paths that a commit in base..head adds over its first parent.
// A commit reachable from the run's parent branch is left out, unless that branch cannot be resolved.
func addedPaths(worktree, base, head string, parentBranch ParentBranchFunc) ([]string, error) {
	repo := gitrepo.New(worktree)
	// An unresolved parent branch gives no tips, which leaves the wider range: it still holds every commit of the batch.
	tips, _ := resolveParentTips(repo, parentBranch)
	paths, err := repo.AddedFilesInCommits(base, head, tips...)
	if err != nil {
		return nil, fmt.Errorf("weaver: paths added between %s and %s in %s: %w", base, head, worktree, err)
	}
	return paths, nil
}

// departureTrailerKey is the trailer key a commit message declares a PATTERN departure under.
const departureTrailerKey = "Pattern-Departure:"

// commitLog returns, oldest first, the non-merge commits on head's first-parent line after base.
// It walks head's first-parent line through gitrepo and stops at base.
// A walk that reaches the root without meeting base is an error.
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

// departureTrailers returns the values of the departure trailer lines in message's last paragraph.
// Git reads trailers from that paragraph.
// Each value is trimmed and otherwise verbatim.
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
