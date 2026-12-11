// gitexclude.go owns every read-modify-write of a repository's `.git/info/exclude`, which is repo-wide, not per-worktree.
// Edits are locked and replaced atomically.
// A truncating write would let a concurrent reader write back an empty file and destroy the operator's exclude patterns.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
)

// gitExcludeLockFileName is the flock file beside `.git/info/exclude`, in the common gitdir.
const gitExcludeLockFileName = "exclude.lym.lock"

// resolveGitExcludePath returns the absolute path of the `.git/info/exclude` of the repository checked out at repoDir.
// It joins onto the common gitdir, so a linked worktree resolves to the shared file rather than a private one.
func resolveGitExcludePath(repo *gitrepo.Repo, repoDir string) (string, error) {
	commonDir, err := repo.CommonDir()
	if err != nil {
		return "", fmt.Errorf("resolve git exclude path for %q: %w", repoDir, err)
	}
	return filepath.Join(commonDir, "info", "exclude"), nil
}

// mutateGitExclude applies rewrite to the `.git/info/exclude` of the repository checked out at repoDir.
// The edit is serialised against every other fabric process editing the same repo, and the file is replaced atomically.
// It returns the exclude file's resolved path wherever it is known, error returns included.
// It also returns whether the content changed: a rewrite that returns its input unchanged writes nothing.
// rewrite is called with the file's current content ("" when absent) under the lock,
// so any decision it makes about the repo's state is made under the same serialisation as the write it feeds.
func mutateGitExclude(repo *gitrepo.Repo, repoDir string, rewrite func(content string) (string, error)) (excludePath string, changed bool, err error) {
	excludePath, err = resolveGitExcludePath(repo, repoDir)
	if err != nil {
		return "", false, err
	}

	excludeDir := filepath.Dir(excludePath)
	if err := os.MkdirAll(excludeDir, 0o755); err != nil {
		return excludePath, false, fmt.Errorf("mkdir for exclude file: %w", err)
	}

	excludeLock, err := lock.AcquireWriteLock(filepath.Join(excludeDir, gitExcludeLockFileName))
	if err != nil {
		return excludePath, false, fmt.Errorf("lock exclude file: %w", err)
	}
	defer func() { _ = excludeLock.Release() }()

	existing, err := os.ReadFile(excludePath)
	if err != nil && !os.IsNotExist(err) {
		return excludePath, false, fmt.Errorf("read exclude file: %w", err)
	}

	updated, err := rewrite(string(existing))
	if err != nil {
		return excludePath, false, err
	}
	if updated == string(existing) {
		return excludePath, false, nil
	}

	if err := writeFileAtomically(excludePath, []byte(updated), 0o644); err != nil {
		return excludePath, false, err
	}
	return excludePath, true, nil
}

// ExcludeAnchoredDir makes git ignore the directory dirName at the anchor subpath anchorRel of the
// repository checked out at worktreeDir.
// It returns the exclude file's resolved path and whether it wrote anything.
// Nothing is written when `git check-ignore` reports the directory ignored from any source.
// Otherwise it appends `/<anchorRel>/<dirName>/` to the shared `info/exclude`:
// the leading slash anchors the entry to this anchor's own directory, where a bare name would match at any depth;
// the trailing slash is kept because dirName is a real directory, not a junction.
// git reports a directory holding tracked content as not ignored even when a rule covers it,
// so the caller must not reach this function in that case.
// It takes no mutation recorder, since it is not a fabric CLI verb.
func ExcludeAnchoredDir(worktreeDir, anchorRel, dirName string) (excludePath string, changed bool, err error) {
	relDir, entry := fabriccore.AnchoredDirExclude(anchorRel, dirName)

	repo := newSnapshotReader("", nil).repo(worktreeDir)
	ignored, err := repo.IgnoredPaths([]string{relDir + "/"}, gitrepo.IgnoreQuery{})
	if err != nil {
		return "", false, fmt.Errorf("check-ignore %q in %q: %w", relDir, worktreeDir, err)
	}
	if len(ignored) > 0 {
		return "", false, nil
	}

	return mutateGitExclude(repo, worktreeDir, func(content string) (string, error) {
		return fabriccore.WithExcludeLines(content, []string{entry}), nil
	})
}

// scratchDirName is the directory name agents keep scratch files under, at a warp worktree's anchor.
// It is agent scratch, not lym state, so it is declared here and not in `internal/lymdirs`.
const scratchDirName = ".scratch"

// writeFileAtomically replaces path with content at mode through a same-directory temp file and a rename.
// A concurrent reader observes either the whole old file or the whole new one.
func writeFileAtomically(path string, content []byte, mode os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".lym-*")
	if err != nil {
		return fmt.Errorf("create temp file beside %s: %w", path, err)
	}
	tempPath := temp.Name()

	if _, err := temp.Write(content); err != nil {
		_ = temp.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("write temp file %s: %w", tempPath, err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("close temp file %s: %w", tempPath, err)
	}
	if err := os.Chmod(tempPath, mode); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("chmod temp file %s: %w", tempPath, err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
