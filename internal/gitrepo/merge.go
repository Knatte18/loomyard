// merge.go holds the single-repo merge primitives: MergeStart and MergeConclude drive a merge.
// The other methods stage files, probe merge state, and resolve refs.
// They also read commits and compute a merge tree, and MergeFFOnly advances a repo fast-forward only.

package gitrepo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// MergeOutcome names the state a merge leaves a repo in.
type MergeOutcome int

// The four states a merge can leave a repo in.
const (
	MergeStaged          MergeOutcome = iota // merged into index/worktree, uncommitted
	MergeConflicted                          // unmerged index entries present
	MergeFastForwarded                       // HEAD moved; nothing staged, no MERGE_HEAD
	MergeAlreadyUpToDate                     // nothing to do
)

// MergeStart merges ref into the repo without committing, and classifies the resulting state.
// With squash false it runs `git merge --ff --no-commit <ref>`; with squash true it runs `git merge --squash <ref>`.
// The `--ff` is pinned on the command line, not left to config.
// Git's default changes when an operator sets `merge.ff` to `only` or `false`.
// Then every non-fast-forward merge aborts, or every fast-forward makes a merge commit.
// The classification below would otherwise read a state the caller never asked for.
// The squash form needs no pin, because `merge.ff` does not apply to `--squash`.
// A conflicted merge exits non-zero, so the error is a *gitexec.GitError.
// MergeStart classifies on repo state, never on the exit code alone.
// On a GitError it probes ConflictedFiles: a non-empty result means MergeConflicted,
// and an empty one returns the merge error.
// On success it probes the index with `git diff --cached --quiet` and the live merge via MergeHeadPresent.
// It also checks whether HEAD moved since before the call.
// A live MERGE_HEAD means MergeStaged, whatever the index diff says.
// The arm is not redundant: a real merge whose result tree equals HEAD's stages nothing and moves no HEAD,
// yet `git commit` would still land a two-parent commit for it.
// Such a merge happens when the same change reaches both branches independently.
// Classifying it as MergeAlreadyUpToDate would have the caller drop its merge record while MERGE_HEAD stays live.
// The squash form writes no MERGE_HEAD, so an empty squash result is MergeAlreadyUpToDate: there is nothing to commit.
// Otherwise HEAD moved with nothing staged means MergeFastForwarded;
// nothing staged, no MERGE_HEAD and an unmoved HEAD means MergeAlreadyUpToDate;
// anything else means MergeStaged.
// A ref with a leading '-' is rejected as ErrInvalidSHA before git runs.
func (r *Repo) MergeStart(ref string, squash bool) (MergeOutcome, error) {
	if squash {
		return r.mergeWithoutCommit(ref, "--squash")
	}
	return r.mergeWithoutCommit(ref, "--ff", "--no-commit")
}

// MergeStartNoFastForward merges ref into the repo without committing and never fast-forwards,
// so a ref that descends from HEAD still stages a merge to conclude with a message of the caller's.
// It runs `git merge --no-ff --no-commit <ref>` and classifies the resulting state as MergeStart does.
// A ref with a leading '-' is rejected as ErrInvalidSHA before git runs.
func (r *Repo) MergeStartNoFastForward(ref string) (MergeOutcome, error) {
	return r.mergeWithoutCommit(ref, "--no-ff", "--no-commit")
}

// mergeWithoutCommit runs `git merge <flags> <ref>`, flags being ones that commit nothing, and classifies the state.
func (r *Repo) mergeWithoutCommit(ref string, flags ...string) (MergeOutcome, error) {
	if strings.HasPrefix(ref, "-") {
		return MergeStaged, ErrInvalidSHA
	}

	headBefore, err := r.CurrentSHA()
	if err != nil {
		return MergeStaged, err
	}

	args := append(append([]string{"merge"}, flags...), ref)
	_, mergeErr := r.runChecked(args...)

	if mergeErr != nil {
		var gitErr *gitexec.GitError
		if !errors.As(mergeErr, &gitErr) {
			return MergeStaged, fmt.Errorf("gitrepo: merge %s in %s: %w", ref, r.path, mergeErr)
		}

		conflicted, probeErr := r.ConflictedFiles()
		if probeErr != nil {
			return MergeStaged, fmt.Errorf("gitrepo: merge %s in %s: %w", ref, r.path, mergeErr)
		}
		if len(conflicted) > 0 {
			return MergeConflicted, nil
		}
		return MergeStaged, fmt.Errorf("gitrepo: merge %s in %s: %w", ref, r.path, mergeErr)
	}

	_, stagedErr := r.runChecked("diff", "--cached", "--quiet", "--ignore-submodules=none")
	var gitErr *gitexec.GitError
	var staged bool
	switch {
	case stagedErr == nil:
		staged = false
	case errors.As(stagedErr, &gitErr) && gitErr.ExitCode == 1:
		staged = true
	default:
		return MergeStaged, fmt.Errorf("gitrepo: diff --cached --quiet in %s: %w", r.path, stagedErr)
	}

	mergeHeadPresent, err := r.MergeHeadPresent()
	if err != nil {
		return MergeStaged, err
	}

	headAfter, err := r.CurrentSHA()
	if err != nil {
		return MergeStaged, err
	}

	switch {
	case staged || mergeHeadPresent:
		return MergeStaged, nil
	case headAfter != headBefore:
		return MergeFastForwarded, nil
	default:
		return MergeAlreadyUpToDate, nil
	}
}

// MergeConclude commits a staged merge or staged squash.
// With a non-empty msg it runs `git commit -m <msg>`.
// With an empty one it runs `git commit --no-edit`, which takes the prepared MERGE_MSG or SQUASH_MSG.
// The `--no-edit` is mandatory: without it, `git commit` opens the configured editor.
// A non-interactive caller would then hang forever.
func (r *Repo) MergeConclude(msg string) error {
	var err error
	if msg != "" {
		_, err = r.runChecked("commit", "-m", msg)
	} else {
		_, err = r.runChecked("commit", "--no-edit")
	}
	if err != nil {
		return fmt.Errorf("gitrepo: merge conclude commit in %s: %w", r.path, err)
	}
	return nil
}

// ConflictedFiles lists the unmerged paths, relative to the repo root, via `git diff --name-only --diff-filter=U -z`.
// The `-z` is mandatory: without it git C-quotes any path with bytes outside core.quotepath's default ASCII set.
// A conflicted `ä.txt` then comes back as the literal `"\303\244.txt"`, quotes included, which is no worktree path.
// Callers could then never match that form against a real path.
// `-z` emits raw path bytes, NUL-separated, unconditionally.
// It returns an empty, never nil, slice when there are none.
// The paths are the index entries with a non-zero stage, each listed once, in index order, read in process.
// Git answers when this handle reads through git or the index cannot be decoded in process.
// It also answers when an unmerged entry is a submodule, since git's diff settings can hide a submodule conflict.
func (r *Repo) ConflictedFiles() ([]string, error) {
	if files, err := r.conflictedFilesInProcess(); err == nil {
		return files, nil
	}
	stdout, err := r.runChecked("diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: diff --name-only --diff-filter=U -z in %s: %w", r.path, err)
	}

	files := []string{}
	for _, entry := range strings.Split(stdout, "\x00") {
		if entry != "" {
			files = append(files, entry)
		}
	}
	return files, nil
}

// conflictedFilesInProcess lists the paths with an unmerged index entry, each once, in index order.
// It is errAskGit when the index cannot be read in process or an unmerged entry is a submodule.
func (r *Repo) conflictedFilesInProcess() ([]string, error) {
	entries, err := r.indexEntriesInProcess()
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, entry := range entries {
		if entry.Stage == mergedStage {
			continue
		}
		if entry.Mode == filemode.Submodule {
			return nil, errAskGit
		}
		if len(files) == 0 || files[len(files)-1] != entry.Name {
			files = append(files, entry.Name)
		}
	}
	return files, nil
}

// StageResolved stages the repo-root-relative paths a caller has resolved on disk mid-merge, including removals.
// An empty or nil paths slice is a no-op that never runs git.
// It runs `git add -A -- <paths>`, with `-A` pinned on the command line.
// The behavior then does not depend on the git version or config in use.
func (r *Repo) StageResolved(paths []string) error {
	if len(paths) == 0 {
		return nil
	}

	args := append([]string{"add", "-A", "--"}, paths...)
	if _, err := r.runChecked(args...); err != nil {
		return fmt.Errorf("gitrepo: git add -A in %s: %w", r.path, err)
	}
	return nil
}

// StageTrackedChanges stages every tracked modification and deletion, and nothing untracked, via `git add -u`.
// It lets a caller land edits to tracked files mid-merge.
// `-u` takes no pathspec, so it cannot be aimed at an untracked or ignored path, and it never force-adds.
// A tree with nothing tracked to stage is a successful no-op.
func (r *Repo) StageTrackedChanges() error {
	if _, err := r.runChecked("add", "-u"); err != nil {
		return fmt.Errorf("gitrepo: git add -u in %s: %w", r.path, err)
	}
	return nil
}

// MergeHeads returns every commit the live merge merges in, one SHA per MERGE_HEAD entry, in git's recorded order.
// It returns an empty, never nil, slice when no merge is live.
// It answers which merge is in progress, where MergeHeadPresent answers only whether one is.
// A caller concluding a recorded merge must compare these SHAs, since `git commit` commits whatever MERGE_HEAD names.
// Without that check, an operator's plain-git merge would be committed as the caller's own.
// It reads the file rather than shelling a rev-parse query, because MERGE_HEAD may hold several entries.
// Every rev-parse spelling collapses it to the first entry, and for-each-ref and show-ref print nothing for it.
// A first-entry answer would let an octopus merge pass an equality check against the expected SHA.
// The file itself is the only complete source.
// It lives in the per-worktree git directory, which GitDir names.
func (r *Repo) MergeHeads() ([]string, error) {
	gitDir, err := r.GitDir()
	if err != nil {
		return nil, err
	}
	mergeHeadPath := filepath.Join(gitDir, "MERGE_HEAD")

	content, err := os.ReadFile(mergeHeadPath)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read %s: %w", mergeHeadPath, err)
	}

	heads := []string{}
	for _, line := range strings.Split(string(content), "\n") {
		if entry := strings.TrimSpace(line); entry != "" {
			heads = append(heads, entry)
		}
	}
	return heads, nil
}

// MergeHeadPresent reports whether a merge is live: the MERGE_HEAD file in the per-worktree git directory holds an entry.
// It reads the file and never runs git; an unreadable file is an error.
func (r *Repo) MergeHeadPresent() (bool, error) {
	heads, err := r.MergeHeads()
	if err != nil {
		return false, err
	}
	return len(heads) > 0, nil
}

// HeadDetached reports whether HEAD points straight at a commit instead of at a branch.
// A merge concluded on a detached HEAD lands a commit no ref reaches, and the next checkout discards it silently.
// Callers need it as a precondition, since the other half of a two-sided merge may already have landed.
// Detachment is reported as a boolean rather than an error, so it is never mistaken for a failed read.
// This is a go-git read of on-disk state, so it stays off the gitrepo Client Boundary Invariant's pinned CLI list.
func (r *Repo) HeadDetached() (bool, error) {
	return readGoGit(r, func(repo *git.Repository) (bool, error) {
		head, err := repo.Reference(plumbing.HEAD, false)
		if err != nil {
			return false, fmt.Errorf("gitrepo: read HEAD reference in %s: %w", r.path, err)
		}
		return head.Type() != plumbing.SymbolicReference, nil
	})
}

// MergeFFOnly advances the repo to ref via `git merge --ff-only <ref>`.
// It fails rather than discarding local commits, as `reset --hard` would, when the advance is not a fast-forward.
// A ref with a leading '-' is rejected as ErrInvalidSHA before git runs.
func (r *Repo) MergeFFOnly(ref string) error {
	if strings.HasPrefix(ref, "-") {
		return ErrInvalidSHA
	}
	if _, err := r.runChecked("merge", "--ff-only", ref); err != nil {
		return fmt.Errorf("gitrepo: merge --ff-only %s in %s: %w", ref, r.path, err)
	}
	return nil
}

// CommitParents returns sha's parent SHAs in git's recorded order, first parent first.
// A merge's parents[0] is the branch it was made on, and parents[1:] are the merged-in tips.
// A root commit returns an empty, never nil, slice.
// Callers use exact parentage, not HEAD movement, to tell which merge a commit concludes.
// While a merge record is live, an operator may land an unrelated commit; parentage tells the two apart.
// Returns ErrInvalidSHA when sha is not a valid hex object name.
// This is a go-git read of on-disk state, so it stays off the gitrepo Client Boundary Invariant's pinned CLI list.
func (r *Repo) CommitParents(sha string) ([]string, error) {
	if !validSHA(sha) {
		return nil, ErrInvalidSHA
	}

	commit, err := readGoGit(r, func(repo *git.Repository) (*object.Commit, error) {
		return repo.CommitObject(plumbing.NewHash(sha))
	})
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read commit %s in %s: %w", sha, r.path, err)
	}

	parents := make([]string, 0, len(commit.ParentHashes))
	for _, parent := range commit.ParentHashes {
		parents = append(parents, parent.String())
	}
	return parents, nil
}

// ResolveSHA resolves a ref to a full SHA via go-git.
// The ref may be a branch, a remote-tracking ref such as `origin/<branch>`, or a SHA.
// A resolution failure returns a wrapped error that callers can treat as not found.
// This is a go-git read of on-disk state, so it stays off the gitrepo Client Boundary Invariant's pinned CLI list.
func (r *Repo) ResolveSHA(ref string) (string, error) {
	hash, err := readGoGit(r, func(repo *git.Repository) (*plumbing.Hash, error) {
		return repo.ResolveRevision(plumbing.Revision(ref))
	})
	if err != nil {
		return "", fmt.Errorf("gitrepo: resolve %s in %s: %w", ref, r.path, err)
	}
	return hash.String(), nil
}

// CommitTree returns the tree SHA that sha's commit records.
// It returns ErrInvalidSHA when sha is not a valid hex object name.
// This is a go-git read of on-disk state, so it stays off the gitrepo Client Boundary Invariant's pinned CLI list.
func (r *Repo) CommitTree(sha string) (string, error) {
	if !validSHA(sha) {
		return "", ErrInvalidSHA
	}

	commit, err := readGoGit(r, func(repo *git.Repository) (*object.Commit, error) {
		return repo.CommitObject(plumbing.NewHash(sha))
	})
	if err != nil {
		return "", fmt.Errorf("gitrepo: read commit %s in %s: %w", sha, r.path, err)
	}
	return commit.TreeHash.String(), nil
}

// MergeTree computes the merge of ours and theirs via `git merge-tree --write-tree`.
// It touches neither the index nor the working tree.
// It returns the resulting tree SHA and clean=true when the merge has no conflicts.
// A conflicted merge returns clean=false with an empty tree.
// The conflicted tree would carry markers that no commit should be compared against.
// ours and theirs are validated before git runs, and an invalid one returns ErrInvalidSHA.
// It runs the CLI, since go-git has no merge machinery.
// It is therefore on the gitrepo Client Boundary Invariant's pinned list.
// The process keeps git's answer for two full commit names of one repository and gives it again without running git.
// A change to the repository's merge config or attributes made while the process runs is not seen by a kept answer.
//
// Inside a tent, the objects the merge computes go to a private directory that is removed before the call returns,
// so the repository's object store is not written and the returned tree does not stay readable.
func (r *Repo) MergeTree(ours, theirs string) (tree string, clean bool, err error) {
	if !validSHA(ours) || !validSHA(theirs) {
		return "", false, ErrInvalidSHA
	}
	key, keyed := r.mergeTreeKey(ours, theirs)
	if keyed {
		mergeTreeAnswers.Lock()
		answer, kept := mergeTreeAnswers.answers[key]
		mergeTreeAnswers.Unlock()
		if kept {
			return answer.tree, answer.clean, nil
		}
		defer func() {
			if err == nil {
				keepMergeTreeAnswer(key, mergeTreeAnswer{tree: tree, clean: clean})
			}
		}()
	}

	var env []string
	if tenting.Inside() {
		privateEnv, remove, err := r.privateObjectDirEnv()
		if err != nil {
			return "", false, err
		}
		defer remove()
		env = privateEnv
	}
	stdout, err := r.runCheckedEnv(env, "merge-tree", "--write-tree", "--no-messages", ours, theirs)
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		tree = strings.TrimSpace(strings.SplitN(stdout, "\n", 2)[0])
		if !validSHA(tree) {
			return "", false, fmt.Errorf("gitrepo: merge-tree %s %s in %s: unexpected output %q", ours, theirs, r.path, stdout)
		}
		return tree, true, nil
	case errors.As(err, &gitErr) && gitErr.ExitCode == 1:
		return "", false, nil
	default:
		return "", false, fmt.Errorf("gitrepo: merge-tree %s %s in %s: %w", ours, theirs, r.path, err)
	}
}

// mergeTreeAnswerLimit bounds the MergeTree answers the process keeps; reaching it drops every kept answer.
const mergeTreeAnswerLimit = 256

// mergeTreeKey names one MergeTree question: the repository's common directory and the two commits, lower-cased.
type mergeTreeKey struct {
	commonDir, ours, theirs string
}

// mergeTreeAnswer is git's answer to one MergeTree question.
type mergeTreeAnswer struct {
	tree  string
	clean bool
}

// mergeTreeAnswers holds the MergeTree answers the process keeps.
// The merge of two commits is decided by the commits, so a kept answer stays true however refs move.
var mergeTreeAnswers = struct {
	sync.Mutex
	answers map[mergeTreeKey]mergeTreeAnswer
}{answers: map[mergeTreeKey]mergeTreeAnswer{}}

// mergeTreeKey returns the key the answer for ours and theirs is kept under.
// keyed is false when either is an abbreviated name, since a later object can make it ambiguous.
// It is false too when the handle's common directory cannot be read.
func (r *Repo) mergeTreeKey(ours, theirs string) (key mergeTreeKey, keyed bool) {
	if !sameFullSHA(ours, ours) || !sameFullSHA(theirs, theirs) {
		return mergeTreeKey{}, false
	}
	commonDir, err := r.CommonDir()
	if err != nil {
		return mergeTreeKey{}, false
	}
	return mergeTreeKey{commonDir: commonDir, ours: strings.ToLower(ours), theirs: strings.ToLower(theirs)}, true
}

// keepMergeTreeAnswer keeps answer under key, first dropping every kept answer once mergeTreeAnswerLimit is reached.
func keepMergeTreeAnswer(key mergeTreeKey, answer mergeTreeAnswer) {
	mergeTreeAnswers.Lock()
	defer mergeTreeAnswers.Unlock()
	if len(mergeTreeAnswers.answers) >= mergeTreeAnswerLimit {
		clear(mergeTreeAnswers.answers)
	}
	mergeTreeAnswers.answers[key] = answer
}

// privateObjectDirEnv returns the variables that make git write objects into a new temporary directory.
// Git still reads the repository's own objects under them.
// The returned remove function deletes the directory.
func (r *Repo) privateObjectDirEnv() (env []string, remove func(), err error) {
	commonDir, err := r.CommonDir()
	if err != nil {
		return nil, nil, err
	}
	dir, err := lymtemp.MkdirTemp("merge-tree-objects-*")
	if err != nil {
		return nil, nil, fmt.Errorf("gitrepo: make a private object directory: %w", err)
	}
	env = []string{"GIT_OBJECT_DIRECTORY=" + dir, "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + filepath.Join(commonDir, "objects")}
	return env, func() { _ = os.RemoveAll(dir) }, nil
}

// WriteCommitTree writes a commit holding tree and returns the new commit's SHA.
// The commit takes parents, in order, as its parents and message as its message.
// It moves no ref and touches neither the index nor the working tree.
// tree and every parent are validated before git runs, and an invalid one returns ErrInvalidSHA.
func (r *Repo) WriteCommitTree(tree string, parents []string, message string) (string, error) {
	args, err := commitTreeArgs(tree, parents, message)
	if err != nil {
		return "", err
	}
	stdout, err := r.runChecked(args...)
	if err != nil {
		return "", fmt.Errorf("gitrepo: commit-tree %s in %s: %w", tree, r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// WriteCommitTreeAs writes a commit holding tree, with parents in order, message and author, and returns its SHA.
// A zero author leaves git's configured author in place.
// It moves no ref and touches neither the index nor the working tree.
// tree and every parent are validated before git runs, and an invalid one returns ErrInvalidSHA.
func (r *Repo) WriteCommitTreeAs(tree string, parents []string, message string, author CommitAuthor) (string, error) {
	args, err := commitTreeArgs(tree, parents, message)
	if err != nil {
		return "", err
	}
	var env []string
	if author != (CommitAuthor{}) {
		env = []string{"GIT_AUTHOR_NAME=" + author.Name, "GIT_AUTHOR_EMAIL=" + author.Email, "GIT_AUTHOR_DATE=" + author.Date}
	}
	stdout, err := r.runCheckedEnv(env, args...)
	if err != nil {
		return "", fmt.Errorf("gitrepo: commit-tree %s in %s: %w", tree, r.path, err)
	}
	return strings.TrimSpace(stdout), nil
}

// commitTreeArgs returns the git arguments that commit tree with parents and message.
// It returns ErrInvalidSHA when tree or a parent is no valid object name.
func commitTreeArgs(tree string, parents []string, message string) ([]string, error) {
	if !validSHA(tree) {
		return nil, ErrInvalidSHA
	}
	args := []string{"commit-tree", tree}
	for _, parent := range parents {
		if !validSHA(parent) {
			return nil, ErrInvalidSHA
		}
		args = append(args, "-p", parent)
	}
	return append(args, "-m", message), nil
}
