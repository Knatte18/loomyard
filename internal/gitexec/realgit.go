// realgit.go resolves the git that the package's own spawns start.

package gitexec

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/tenting"
)

// RealGit returns the path of the first git on PATH that is no git shim.
// A process inside a tent finds a shim first on PATH, which a git call that must run git itself has to skip.
// A PATH entry that is not absolute is skipped too.
// It reads PATH on every call.
// It fails with an error wrapping exec.ErrNotFound when no entry that counts holds an executable git.
func RealGit() (string, error) {
	// An unresolved state directory leaves the root empty, and a shim is then known by its script alone.
	root, _ := tenting.GitShimRoot()
	pathValue := os.Getenv("PATH")
	for _, entry := range filepath.SplitList(pathValue) {
		// Joining a relative entry can yield the bare name git, which LookPath searches the whole PATH for.
		if !filepath.IsAbs(entry) || tenting.IsGitShimDir(entry, root) {
			continue
		}
		if git, err := exec.LookPath(filepath.Join(entry, "git")); err == nil {
			return git, nil
		}
	}
	return "", fmt.Errorf("gitexec: PATH %q holds no git outside the git shim root %q; way forward: put a directory holding git on PATH: %w",
		pathValue, root, exec.ErrNotFound)
}
