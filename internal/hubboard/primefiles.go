// primefiles.go tells which repository paths are files in the hub's prime worktree.

package hubboard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PrimeFileReader returns a function that reports whether a slash-separated repository path is a file.
// It looks in the prime worktree of the hub at location.
// A read that fails for any reason but a missing path is logged, and the path is reported as no file.
// It returns nil when location is nil, where no hub resolves.
func PrimeFileReader(location *lymcwd.Location) func(path string) bool {
	if location == nil {
		return nil
	}
	return func(path string) bool {
		prime, err := fabricengine.PrimeName(location)
		if err != nil {
			warnPrimeFileUnread(path, err)
			return false
		}
		info, err := os.Stat(filepath.Join(location.HubPath, prime, filepath.FromSlash(path)))
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				warnPrimeFileUnread(path, err)
			}
			return false
		}
		return !info.IsDir()
	}
}

// warnPrimeFileUnread logs that the prime worktree's path did not read, so it counts as no file.
func warnPrimeFileUnread(path string, err error) {
	logger.Warn("hubboard: a path of the prime worktree did not read, so it counts as no file", "path", path, "error", err)
}
