// clonechecks.go holds the checks a clone makes on its own arguments and on the code store it just cloned,
// and the name a hub takes from a code URL.

package fabriccore

import (
	"fmt"
	"strings"
)

// CloneDirectoryRefusal returns the refusal of the directory a clone creates its hub in, nil when it is usable.
// statErr is the failure to inspect cwd, and isDir whether what stands there is a directory.
func CloneDirectoryRefusal(cwd string, statErr error, isDir bool) error {
	// The refusal names the directory, because a git started in a missing directory fails as if git itself were missing.
	switch {
	case statErr != nil:
		return fmt.Errorf("the directory the hub is created in cannot be read: %w; way forward: create it, or pass --into an existing directory", statErr)
	case !isDir:
		return fmt.Errorf("%s, where the hub is created, is not a directory; way forward: pass --into an existing directory", cwd)
	}
	return nil
}

// UncheckedOutWarpCloneRefusal returns the refusal of a freshly cloned code store that has nothing checked out
// although its remote carries branches, and nil otherwise.
// headBorn is whether its HEAD names a commit, and remoteBranches the remote-tracking branches it holds.
// A remote whose default branch names a ref that does not exist still clones without error,
// into an empty worktree on an unborn branch that no later step would report.
// A remote with no branches at all is the empty-remote bootstrap.
func UncheckedOutWarpCloneRefusal(headBorn bool, remoteBranches []string, warpURL string) error {
	if headBorn || len(remoteBranches) == 0 {
		return nil
	}
	return fmt.Errorf(
		"project repository %s cloned with nothing checked out: its default branch (remote HEAD) names a ref that does not exist, while the remote does carry branches (%s) — point the remote's HEAD at a real branch (`git remote set-head origin --auto` against a working clone, or the repo host's default-branch setting) and re-run `lym fabric clone`",
		warpURL, strings.Join(remoteBranches, ", "),
	)
}

// DeriveWarpName extracts the repository basename from a raw URL or file path.
// The basename is the final segment between slashes, backslashes and colons, so a trailing slash or backslash is ignored.
// Those separators cover HTTPS URLs, file paths, and scp-form URLs like git@github.com:user/repo.git.
// A single trailing .git is stripped.
// It returns an empty string when no segment is left.
func DeriveWarpName(rawURL string) string {
	rawURL = strings.TrimSuffix(rawURL, "/")
	rawURL = strings.TrimSuffix(rawURL, "\\")

	segments := strings.FieldsFunc(rawURL, func(r rune) bool { return r == '/' || r == '\\' || r == ':' })
	if len(segments) == 0 {
		return ""
	}
	return strings.TrimSuffix(segments[len(segments)-1], ".git")
}
