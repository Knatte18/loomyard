// gitrepo.go defines the Repo type and the read, stage and commit primitives that run git through gitexec and go-git.

package gitrepo

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/utils/merkletrie"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/gitexec"
)

// ErrNoCommits is returned by CurrentSHA when the repository has no commits.
var ErrNoCommits = errors.New("gitrepo: repository has no commits")

// ErrInvalidSHA is returned when a caller-supplied SHA is not a valid hex object name.
// The check runs before git is reached.
var ErrInvalidSHA = errors.New("gitrepo: invalid SHA")

// ErrIndexNotEmpty is returned by CommitEmpty when the index has staged changes.
var ErrIndexNotEmpty = errors.New("gitrepo: index is not empty")

// shaPattern matches a plain abbreviated-or-full hex object name (4-64 digits).
var shaPattern = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// validSHA reports whether sha is a valid hex object name.
func validSHA(sha string) bool {
	return shaPattern.MatchString(sha)
}

// Repo is a typed handle on one local git checkout.
// Methods on a single Repo are not goroutine-safe for concurrent writes;
// callers must serialize.
type Repo struct {
	path string

	// goGitMu guards the open of the go-git handle; the reads through it lock its object store instead.
	goGitMu   sync.Mutex
	goGitRepo *git.Repository
	goGitOK   bool

	// geometryOnce guards the one dotgit.Read of this handle's checkout.
	// geometryValue and geometryErr hold its result for the handle's life.
	// Nothing else is cached: HEAD and refs change under a process, the git and common dirs do not.
	geometryOnce  sync.Once
	geometryValue dotgit.Geometry
	geometryErr   error

	// gitDirArgs are the global options every git run of this handle starts with.
	// A bare repository's handle names its directory with --git-dir: lym's git takes no bare repository a call does not name.
	gitDirArgs []string

	// pushSleep replaces the production backoff sleep of the plain push primitives;
	// it is nil in every handle New and NewBare return and set only by this package's tests.
	pushSleep func(time.Duration)

	// wrapped, when set, runs every local git of this handle through a wrapper program, such as a confinement.
	// It takes a command's arguments, directory, standard input and extra variables.
	// It answers stdout, with a *gitexec.GitError for a non-zero exit.
	// It is nil in every handle New and NewBare return.
	wrapped func(args []string, cwd, stdin string, extraEnv []string) (string, error)

	// ctx carries the network gate this handle's remote calls and lock admissions go through; nil carries none.
	ctx context.Context
}

// bareGitDirArgs name the directory git runs in as the repository, which every git run in a bare repository needs.
var bareGitDirArgs = []string{"--git-dir=."}

// New returns a Repo wrapping the git checkout at path. It performs no I/O.
func New(path string) *Repo {
	return &Repo{path: path}
}

// NewContext returns a Repo wrapping the git checkout at path, for work whose network calls a gate on ctx holds.
// Its remote calls and the pause admissions of its remote-refs and push round locks go through the gate ctx carries.
// That gate comes ahead of the process's installed gate.
// A wait there that the carried gate's context ends fails the call with that context's error, and no git runs.
// It performs no I/O.
func NewContext(ctx context.Context, path string) *Repo {
	return &Repo{path: path, ctx: ctx}
}

// callContext returns the context the handle's network calls go out under, the background when it carries none.
func (r *Repo) callContext() context.Context {
	if r.ctx == nil {
		return context.Background()
	}
	return r.ctx
}

// NewBare returns a Repo wrapping the bare repository at path. It performs no I/O.
// Every git run of the handle names path as the repository.
// lym's git takes no bare repository a call does not name.
func NewBare(path string) *Repo {
	return &Repo{path: path, gitDirArgs: bareGitDirArgs}
}

// NewThroughRunner returns a Repo wrapping the git checkout at path whose every local git run goes through runner.
// The runner's wrapper start runs them, one after another.
// It performs no I/O.
func NewThroughRunner(path string, runner *gitexec.Runner) *Repo {
	return &Repo{path: path, wrapped: runner.Run}
}

// NewAtGitDir returns a Repo on the git directory gitDir, which every git run names with --git-dir and runs in.
// Its git dir and common dir are both gitDir, so it serves a common git dir, whose HEAD is the main worktree's.
// It performs no I/O.
func NewAtGitDir(gitDir string) *Repo {
	r := &Repo{path: gitDir, gitDirArgs: []string{"--git-dir=" + gitDir}}
	// A git dir holds no .git entry for the geometry read to start from.
	r.geometryOnce.Do(func() {
		r.geometryValue = dotgit.Geometry{GitDir: gitDir, CommonDir: gitDir}
	})
	return r
}

// run executes a git subcommand against this Repo's checkout.
// Through a wrapper, a successful run answers no stderr.
func (r *Repo) run(args ...string) (stdout, stderr string, code int, err error) {
	if r.wrapped == nil {
		//gitexec:raw — the raw half of the gitrepo checked/raw pair, by design; each of its callers carries its own justification
		return gitexec.RunGitContext(r.callContext(), slices.Concat(r.gitDirArgs, args), r.path)
	}
	stdout, err = r.wrapped(slices.Concat(r.gitDirArgs, args), r.path, "", nil)
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		return stdout, "", 0, nil
	case errors.As(err, &gitErr):
		return stdout, gitErr.Stderr, gitErr.ExitCode, nil
	default:
		return "", "", -1, err
	}
}

// runChecked executes a git subcommand against this Repo's checkout.
// A non-zero exit is a failure;
// it returns *gitexec.GitError, recoverable via errors.As, when git ran and rejected the command.
func (r *Repo) runChecked(args ...string) (string, error) {
	if r.wrapped != nil {
		return r.wrapped(slices.Concat(r.gitDirArgs, args), r.path, "", nil)
	}
	return gitexec.RunContext(r.callContext(), slices.Concat(r.gitDirArgs, args), r.path)
}

// runCheckedStdin executes a git subcommand against this Repo's checkout with stdin on its standard input.
// It fails as runChecked does.
func (r *Repo) runCheckedStdin(stdin string, args ...string) (string, error) {
	if r.wrapped != nil {
		return r.wrapped(slices.Concat(r.gitDirArgs, args), r.path, stdin, nil)
	}
	return gitexec.RunStdin(slices.Concat(r.gitDirArgs, args), r.path, stdin)
}

// runCheckedEnv executes a git subcommand against this Repo's checkout with env added to its environment.
// It fails as runChecked does.
func (r *Repo) runCheckedEnv(env []string, args ...string) (string, error) {
	if r.wrapped != nil {
		return r.wrapped(slices.Concat(r.gitDirArgs, args), r.path, "", env)
	}
	return gitexec.RunWithEnv(slices.Concat(r.gitDirArgs, args), r.path, env)
}

// runCheckedWithin executes a remote git subcommand against this Repo's checkout, bounded by deadline.
// It fails as runChecked does.
func (r *Repo) runCheckedWithin(deadline time.Duration, args ...string) (string, error) {
	return gitexec.RunWithinContext(r.callContext(), slices.Concat(r.gitDirArgs, args), r.path, deadline)
}

// geometry reads the checkout's git dir and common dir through dotgit on first use.
// It returns the same result for the handle's life.
func (r *Repo) geometry() (dotgit.Geometry, error) {
	r.geometryOnce.Do(func() {
		r.geometryValue, r.geometryErr = dotgit.Read(r.path)
	})
	return r.geometryValue, r.geometryErr
}

// GitDir returns the absolute directory holding this checkout's HEAD and per-worktree state.
// It is the checkout's own `.git` directory.
// For a linked worktree it is the directory under the common dir's `worktrees/` that its gitfile names.
func (r *Repo) GitDir() (string, error) {
	g, err := r.geometry()
	if err != nil {
		return "", fmt.Errorf("gitrepo: git dir of %s: %w", r.path, err)
	}
	return g.GitDir, nil
}

// CommonDir returns the absolute directory holding this checkout's objects and refs.
// A linked worktree shares it with its primary.
func (r *Repo) CommonDir() (string, error) {
	g, err := r.geometry()
	if err != nil {
		return "", fmt.Errorf("gitrepo: common dir of %s: %w", r.path, err)
	}
	return g.CommonDir, nil
}

// CurrentSHA returns the SHA of HEAD, or ErrNoCommits if no commits exist.
func (r *Repo) CurrentSHA() (string, error) {
	return readGoGit(r, func(repo *git.Repository) (string, error) {
		head, err := repo.Head()
		if err != nil {
			if errors.Is(err, plumbing.ErrReferenceNotFound) {
				return "", ErrNoCommits
			}
			return "", fmt.Errorf("gitrepo: resolve HEAD: %w", err)
		}
		return head.Hash().String(), nil
	})
}

// StageAndCommit stages the given files and commits them with msg.
// It returns ("", false, nil) when no staged changes exist (not an error).
// Returns the new HEAD SHA with committed=true on a successful commit.
// Files must be plain relative paths;
// files is never wildcard-staged.
func (r *Repo) StageAndCommit(msg string, files []string) (sha string, committed bool, err error) {
	if len(files) == 0 {
		return "", false, nil
	}

	addArgs := []string{"add", "--"}
	addArgs = append(addArgs, files...)
	if _, err := r.runChecked(addArgs...); err != nil {
		return "", false, fmt.Errorf("gitrepo: git add: %w", err)
	}

	diffArgs := append([]string{"diff", "--cached", "--quiet", "--ignore-submodules=none", "--"}, files...)
	_, diffErr := r.runChecked(diffArgs...)
	var gitErr *gitexec.GitError
	switch {
	case diffErr == nil:
		return "", false, nil
	case errors.As(diffErr, &gitErr) && gitErr.ExitCode == 1:
	default:
		return "", false, fmt.Errorf("gitrepo: git diff --cached --quiet: %w", diffErr)
	}

	commitArgs := append([]string{"commit", "-m", msg, "--"}, files...)
	if _, err := r.runChecked(commitArgs...); err != nil {
		return "", false, fmt.Errorf("gitrepo: git commit: %w", err)
	}

	sha, err = r.CurrentSHA()
	if err != nil {
		return "", false, err
	}
	return sha, true, nil
}

// NewPathsIn returns, sorted, every path under pathspec that staging and committing it would add as a new file:
// an untracked file git does not ignore, and a path already staged as added.
// Paths are relative to the checkout root, and a pathspec that matches nothing yields none.
func (r *Repo) NewPathsIn(pathspec []string) ([]string, error) {
	if len(pathspec) == 0 {
		return nil, nil
	}
	untracked, err := r.runChecked(append([]string{"ls-files", "--others", "--exclude-standard", "-z", "--"}, pathspec...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: git ls-files --others: %w", err)
	}
	staged, err := r.runChecked(append([]string{"diff", "--cached", "--name-only", "--no-renames", "--ignore-submodules=none", "--diff-filter=A", "-z", "--"}, pathspec...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: git diff --cached --diff-filter=A: %w", err)
	}
	var paths []string
	for _, p := range strings.Split(untracked+"\x00"+staged, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// CommitEmpty records an empty commit whose tree is identical to its parent's.
// It uses `git commit --allow-empty`.
// It returns ErrIndexNotEmpty when the index is dirty.
// On success it always records a commit.
func (r *Repo) CommitEmpty(msg string) (sha string, err error) {
	_, err = r.CurrentSHA()
	switch {
	case err == nil:
		_, diffErr := r.runChecked("diff", "--cached", "--quiet", "--ignore-submodules=none")
		var gitErr *gitexec.GitError
		switch {
		case diffErr == nil:
		case errors.As(diffErr, &gitErr) && gitErr.ExitCode == 1:
			return "", ErrIndexNotEmpty
		default:
			return "", fmt.Errorf("gitrepo: git diff --cached --quiet: %w", diffErr)
		}
	case errors.Is(err, ErrNoCommits):
		stdout, lsErr := r.runChecked("ls-files", "--cached")
		if lsErr != nil {
			return "", fmt.Errorf("gitrepo: git ls-files --cached: %w", lsErr)
		}
		if strings.TrimSpace(stdout) != "" {
			return "", ErrIndexNotEmpty
		}
	default:
		return "", err
	}

	_, err = r.runChecked("commit", "--allow-empty", "-m", msg)
	if err != nil {
		return "", fmt.Errorf("gitrepo: git commit --allow-empty: %w", err)
	}

	sha, err = r.CurrentSHA()
	if err != nil {
		return "", err
	}
	return sha, nil
}

// CommitPathAllowEmpty commits the working tree's copy of relPath alone with msg, via `git commit --allow-empty`.
// It lands a commit even when relPath has no change against HEAD, so such a commit has its parent's tree.
// Any other path already staged in the index stays staged and stays out of the commit.
// git refuses a relPath that matches no tracked or present file, and that error is returned wrapped.
// It returns the new HEAD SHA.
func (r *Repo) CommitPathAllowEmpty(msg, relPath string) (sha string, err error) {
	if _, err := r.runChecked("commit", "--allow-empty", "-m", msg, "--", relPath); err != nil {
		return "", fmt.Errorf("gitrepo: git commit --allow-empty: %w", err)
	}

	return r.CurrentSHA()
}

// CommitPaths commits paths as the working tree and index hold them, with msg.
// Each path is read literally, never as a pattern, and any other staged path stays staged and out of the commit.
func (r *Repo) CommitPaths(msg string, paths []string) error {
	args := append([]string{"commit", "-q", "-m", msg, "--"}, paths...)
	if _, err := r.runCheckedEnv([]string{"GIT_LITERAL_PATHSPECS=1"}, args...); err != nil {
		return fmt.Errorf("gitrepo: git commit: %w", err)
	}
	return nil
}

// MovePath renames the tracked path src to dst in the working tree and stages the rename.
// Both paths are relative to the checkout.
func (r *Repo) MovePath(src, dst string) error {
	if _, err := r.runChecked("mv", "--", src, dst); err != nil {
		return fmt.Errorf("gitrepo: git mv %s %s: %w", src, dst, err)
	}
	return nil
}

// StageAllAndCommit stages every change via `git add -A` and commits with msg.
// It returns ("", false, nil) when nothing is staged after that, otherwise the new HEAD SHA with committed=true.
func (r *Repo) StageAllAndCommit(msg string) (sha string, committed bool, err error) {
	if _, err := r.runChecked("add", "-A"); err != nil {
		return "", false, fmt.Errorf("gitrepo: git add -A: %w", err)
	}

	_, diffErr := r.runChecked("diff", "--cached", "--quiet", "--ignore-submodules=none")
	var gitErr *gitexec.GitError
	switch {
	case diffErr == nil:
		return "", false, nil
	case errors.As(diffErr, &gitErr) && gitErr.ExitCode == 1:
	default:
		return "", false, fmt.Errorf("gitrepo: git diff --cached --quiet: %w", diffErr)
	}

	if _, err := r.runChecked("commit", "-m", msg); err != nil {
		return "", false, fmt.Errorf("gitrepo: git commit: %w", err)
	}

	sha, err = r.CurrentSHA()
	if err != nil {
		return "", false, err
	}
	return sha, true, nil
}

// SHAExists reports whether sha names a reachable commit.
// Errors and invalid SHAs fold into false, treating it as a staleness signal.
func (r *Repo) SHAExists(sha string) bool {
	if !validSHA(sha) {
		return false
	}

	_, err := readGoGit(r, func(repo *git.Repository) (*object.Commit, error) {
		return commitByHash(repo, sha)
	})
	return err == nil
}

// commitByHash resolves sha to its commit object, peeling it as `git rev-parse <sha>^{commit}` does.
// Tree or blob hashes report an error.
func commitByHash(repo *git.Repository, sha string) (*object.Commit, error) {
	if len(sha) == hex.EncodedLen(len(plumbing.ZeroHash)) {
		return repo.CommitObject(plumbing.NewHash(sha))
	}

	hash, err := repo.ResolveRevision(plumbing.Revision(sha))
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return nil, plumbing.ErrObjectNotFound
		}
		return nil, err
	}
	return repo.CommitObject(*hash)
}

// CurrentBranch returns the short name of the branch HEAD points to, or an error if HEAD is detached.
func (r *Repo) CurrentBranch() (string, error) {
	return readGoGit(r, func(repo *git.Repository) (string, error) {
		head, err := repo.Reference(plumbing.HEAD, false)
		if err != nil {
			return "", fmt.Errorf("gitrepo: read HEAD reference: %w", err)
		}
		if head.Type() != plumbing.SymbolicReference {
			return "", fmt.Errorf("gitrepo: HEAD is detached at %s, not on a branch", head.Hash())
		}
		return head.Target().Short(), nil
	})
}

// ChangedFilesSince returns the repo-relative paths that differ between sha and HEAD in committed history.
// It ignores uncommitted changes.
// It returns ErrInvalidSHA if sha is invalid.
// The returned order is not contractual.
func (r *Repo) ChangedFilesSince(sha string) ([]string, error) {
	if !validSHA(sha) {
		return nil, ErrInvalidSHA
	}

	return readGoGit(r, func(repo *git.Repository) ([]string, error) {
		fromTree, err := treeForRev(repo, sha)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: resolve tree for %s: %w", sha, err)
		}

		head, err := repo.Head()
		if err != nil {
			return nil, fmt.Errorf("gitrepo: resolve HEAD: %w", err)
		}

		headTree, err := treeForRev(repo, head.Hash().String())
		if err != nil {
			return nil, fmt.Errorf("gitrepo: resolve tree for HEAD: %w", err)
		}

		changes, err := object.DiffTree(fromTree, headTree)
		if err != nil {
			return nil, fmt.Errorf("gitrepo: diff trees: %w", err)
		}

		var files []string
		for _, change := range changes {
			action, err := change.Action()
			if err != nil {
				return nil, fmt.Errorf("gitrepo: classify change: %w", err)
			}
			switch action {
			case merkletrie.Delete:
				files = append(files, change.From.Name)
			default:
				// Insert and Modify both carry the current path on the To side.
				// DiffTree reports no renames, so the From and To names of a Modify are always identical.
				files = append(files, change.To.Name)
			}
		}
		return files, nil
	})
}

// AddedFilesInCommits returns, sorted and without duplicates, every repo-relative path that a commit in base..head adds.
// The range is the commits reachable from head and not from base.
// A commit adds the paths its tree holds over its first parent's, and a root commit adds every path it holds.
// A path a later commit in the range deletes still counts, because the commit that added it keeps it in history.
// A path a commit renames counts as added under its new name, and a merge commit adds none.
// It returns ErrInvalidSHA if either SHA is invalid.
func (r *Repo) AddedFilesInCommits(base, head string) ([]string, error) {
	if !validSHA(base) || !validSHA(head) {
		return nil, ErrInvalidSHA
	}

	out, err := r.runChecked("log", "--no-renames", "--diff-filter=A", "--name-only", "--format=", "-z", base+".."+head, "--")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: git log %s..%s: %w", base, head, err)
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// treeForRev resolves rev to its commit's tree.
func treeForRev(repo *git.Repository, rev string) (*object.Tree, error) {
	commit, err := commitByHash(repo, rev)
	if err != nil {
		return nil, err
	}
	return commit.Tree()
}
