// realgit.go resolves the git that the package's own spawns start.

package gitexec

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// RealGit returns the path of the first git on PATH, skipping a PATH entry that is not absolute.
// It reads PATH on every call.
// It fails with an error wrapping exec.ErrNotFound when no entry that counts holds an executable git.
func RealGit() (string, error) {
	pathValue := os.Getenv("PATH")
	for _, entry := range filepath.SplitList(pathValue) {
		// Joining a relative entry can yield the bare name git, which LookPath searches the whole PATH for.
		if !filepath.IsAbs(entry) {
			continue
		}
		if git, err := exec.LookPath(filepath.Join(entry, "git")); err == nil {
			return git, nil
		}
	}
	return "", fmt.Errorf("gitexec: PATH %q holds no git; way forward: put a directory holding git on PATH: %w", pathValue, exec.ErrNotFound)
}
