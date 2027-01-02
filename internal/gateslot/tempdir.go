// tempdir.go gives the builds and tests of a hub one directory for temporary files,
// so that what a killed one leaves there can be found and removed.

package gateslot

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
)

// TempDirEnv names the variable that holds a process's directory for temporary files.
const TempDirEnv = "TMPDIR"

// SharedTempDir returns the directory for temporary files that the builds and tests of owner share.
// It makes the directory when absent.
// owner is the absolute path of a hub, or of a worktree outside every hub, and its life bounds the directory's.
// Every call for one owner returns the same path.
func SharedTempDir(owner string) (string, error) {
	// A directory whose leftovers cannot be judged would only grow.
	if _, err := proc.PathsInUse(nil); err != nil {
		return "", fmt.Errorf("read which files processes use: %w", err)
	}
	return lymtemp.SessionDir(owner)
}

// WithTempDir returns a copy of env whose one TempDirEnv entry, last, names dir.
func WithTempDir(env []string, dir string) []string {
	kept := slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return strings.HasPrefix(entry, TempDirEnv+"=") })
	return append(kept, TempDirEnv+"="+dir)
}

// withTempDir returns env with the directory for temporary files that the lease's pool names.
// It returns env as it is when the pool names none, and when env sets another directory than this process inherited.
func (l *Lease) withTempDir(env []string) []string {
	if l.tempDir == nil {
		return env
	}
	inherited := TempDirEnv + "=" + os.Getenv(TempDirEnv)
	if slices.ContainsFunc(env, func(entry string) bool { return strings.HasPrefix(entry, TempDirEnv+"=") && entry != inherited }) {
		return env
	}
	dir := l.tempDir()
	if dir == "" {
		return env
	}
	return WithTempDir(env, dir)
}
