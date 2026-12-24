// Package gitoracle is the differential-parity harness's CLI oracle for internal/gitrepo.
// It reads through the git CLI what gitrepo reads through go-git.
// It calls no gitrepo method: the duplication is deliberate.
//
// # Why an oracle, not a copy
//
// A parity harness that takes its reference from gitrepo's own methods compares go-git against go-git.
// Such a harness asserts nothing while it stays green, which is worse than no test because it looks like coverage.
// This package keeps a second, independent implementation of the CLI parsing conventions.
// Replacing it with calls into gitrepo would silently turn every parity test into a tautology.
//
// The package imports stdlib and internal/gitexec only, never internal/gitrepo or internal/gitkit;
// leaf_enforcement_test.go enforces that.
//
// Each function takes an explicit worktree directory, never a stored path,
// so it can read either side of a linked-worktree fixture.
package gitoracle

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// ErrNoCommits is the sentinel for a repository with no commits yet.
// It is defined here rather than shared, so the oracle does not depend on the code it checks.
var ErrNoCommits = errors.New("oracle: repository has no commits")

// CurrentSHA returns the SHA that HEAD resolves to in dir, from `git rev-parse HEAD`.
// An unborn HEAD gives ErrNoCommits.
func CurrentSHA(t testing.TB, dir string) (string, error) {
	t.Helper()

	//gitexec:raw the oracle reads the exit code and stderr to classify unborn HEAD
	stdout, stderr, code, err := gitexec.RunGit([]string{"rev-parse", "HEAD"}, dir)
	if err != nil {
		return "", err
	}
	if code != 0 {
		if strings.Contains(stderr, "ambiguous argument 'HEAD'") || strings.Contains(stderr, "unknown revision") {
			return "", ErrNoCommits
		}
		return "", fmt.Errorf("oracle: git rev-parse HEAD: %s", stderr)
	}
	return strings.TrimSpace(stdout), nil
}

// SHAExists reports whether sha names a commit in dir, by running `git rev-parse --verify --quiet <sha>^{commit}`.
// The `^{commit}` peel is contractual, not incidental:
// it makes a tree or blob SHA resolve as absent rather than present.
// Exit 0 means present and exit 1 means absent;
// any other exit is an oracle failure that the calling test must not swallow.
// A silent third case would hide a real oracle bug behind a bool.
func SHAExists(t testing.TB, dir, sha string) bool {
	t.Helper()

	//gitexec:raw the oracle reads the exit code: 0 present, 1 absent, anything else fatal
	_, stderr, code, err := gitexec.RunGit([]string{"rev-parse", "--verify", "--quiet", sha + "^{commit}"}, dir)
	if err != nil {
		t.Fatalf("oracle: git rev-parse --verify --quiet %s^{commit} spawn error = %v", sha, err)
	}
	switch code {
	case 0:
		return true
	case 1:
		return false
	default:
		t.Fatalf("oracle: git rev-parse --verify --quiet %s^{commit} exited %d: %s", sha, code, stderr)
		return false
	}
}

// ChangedFilesSince lists the paths that differ between sha and HEAD in dir.
// It runs `git diff --name-only -z --no-renames <sha>..HEAD`.
// A non-ASCII filename comes back verbatim,
// and a rename is reported as a delete plus an add, not folded into one entry.
func ChangedFilesSince(t testing.TB, dir, sha string) ([]string, error) {
	t.Helper()

	//gitexec:raw the oracle reads the exit code and stderr itself
	stdout, stderr, code, err := gitexec.RunGit([]string{"diff", "--name-only", "-z", "--no-renames", sha + "..HEAD"}, dir)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("oracle: git diff --name-only -z --no-renames %s..HEAD: %s", sha, stderr)
	}

	var files []string
	for _, path := range strings.Split(stdout, "\x00") {
		if path == "" {
			continue
		}
		files = append(files, path)
	}
	return files, nil
}

// GitDir returns the git directory of the repository at dir, from `git rev-parse --git-dir`.
// It joins the result onto dir when git prints a relative path.
func GitDir(t testing.TB, dir string) (string, error) {
	t.Helper()
	return revParsePath(dir, "--git-dir")
}

// CommonDir returns the common git directory of the repository at dir, from `git rev-parse --git-common-dir`.
// It joins the result onto dir when git prints a relative path.
func CommonDir(t testing.TB, dir string) (string, error) {
	t.Helper()
	return revParsePath(dir, "--git-common-dir")
}

// BranchExists reports whether refs/heads/<branch> exists in dir, from `git rev-parse --verify --quiet` on that ref.
func BranchExists(t testing.TB, dir, branch string) bool {
	t.Helper()

	_, found := verifyQuiet(t, dir, "refs/heads/"+branch)
	return found
}

// RefSHA returns the SHA that ref resolves to in dir, from `git rev-parse --verify --quiet <ref>`.
// The bool is false when the ref does not resolve.
func RefSHA(t testing.TB, dir, ref string) (string, bool) {
	t.Helper()
	return verifyQuiet(t, dir, ref)
}

// HeadRef returns the branch name HEAD points to in dir, and reports whether HEAD is detached,
// from `git rev-parse --abbrev-ref HEAD`, or from `git branch --show-current` on an unborn branch.
func HeadRef(t testing.TB, dir string) (branch string, detached bool, err error) {
	t.Helper()

	//gitexec:raw the oracle reads the exit code to tell an unborn HEAD from a branch with a commit
	stdout, stderr, code, runErr := gitexec.RunGit([]string{"rev-parse", "--abbrev-ref", "HEAD"}, dir)
	if runErr != nil {
		return "", false, runErr
	}
	if code == 0 {
		name := strings.TrimSpace(stdout)
		if name == "HEAD" {
			return "", true, nil
		}
		return name, false, nil
	}
	if !strings.Contains(stderr, "ambiguous argument 'HEAD'") && !strings.Contains(stderr, "unknown revision") {
		return "", false, fmt.Errorf("oracle: git rev-parse --abbrev-ref HEAD: %s", stderr)
	}

	current, err := gitexec.Run([]string{"branch", "--show-current"}, dir)
	if err != nil {
		return "", false, fmt.Errorf("oracle: git branch --show-current: %w", err)
	}
	return strings.TrimSpace(current), false, nil
}

// RefTree returns the tree SHA of ref in dir, from `git rev-parse <ref>^{tree}`.
func RefTree(t testing.TB, dir, ref string) (string, error) {
	t.Helper()

	stdout, err := gitexec.Run([]string{"rev-parse", ref + "^{tree}"}, dir)
	if err != nil {
		return "", fmt.Errorf("oracle: git rev-parse %s^{tree}: %w", ref, err)
	}
	return strings.TrimSpace(stdout), nil
}

// Upstream returns the SHA of the branch that branch tracks in dir,
// from `git rev-parse --verify --quiet <branch>@{upstream}`.
// The bool is false when git reports no upstream or one that does not resolve.
func Upstream(t testing.TB, dir, branch string) (string, bool) {
	t.Helper()
	return verifyQuiet(t, dir, branch+"@{upstream}")
}

// verifyQuiet returns the SHA that rev resolves to in dir, from `git rev-parse --verify --quiet <rev>`.
// The bool is false when rev does not resolve.
func verifyQuiet(t testing.TB, dir, rev string) (string, bool) {
	t.Helper()

	//gitexec:raw the oracle reads the exit code: 0 present, 1 absent, anything else fatal
	stdout, stderr, code, err := gitexec.RunGit([]string{"rev-parse", "--verify", "--quiet", rev}, dir)
	if err != nil {
		t.Fatalf("oracle: git rev-parse --verify --quiet %s spawn error = %v", rev, err)
	}
	switch code {
	case 0:
		return strings.TrimSpace(stdout), true
	case 1:
		return "", false
	default:
		t.Fatalf("oracle: git rev-parse --verify --quiet %s exited %d: %s", rev, code, stderr)
		return "", false
	}
}

// revParsePath returns the path that `git rev-parse <flag>` prints in dir.
// It joins the path onto dir when git prints it relative.
func revParsePath(dir, flag string) (string, error) {
	stdout, err := gitexec.Run([]string{"rev-parse", flag}, dir)
	if err != nil {
		return "", fmt.Errorf("oracle: git rev-parse %s: %w", flag, err)
	}
	path := strings.TrimSpace(stdout)
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return path, nil
}

// CurrentBranch returns the branch name HEAD points to in dir, from `git symbolic-ref --short HEAD`.
// An unborn or orphan HEAD gives its branch name too.
func CurrentBranch(t testing.TB, dir string) (string, error) {
	t.Helper()

	//gitexec:raw the oracle reads the exit code and stderr itself
	stdout, stderr, code, err := gitexec.RunGit([]string{"symbolic-ref", "--short", "HEAD"}, dir)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("oracle: git symbolic-ref --short HEAD: %s", stderr)
	}
	return strings.TrimSpace(stdout), nil
}
