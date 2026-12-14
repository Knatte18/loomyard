// primeofhub.go resolves a hub path to the location of the hub's prime worktree.

package hubgeom

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PrimeOfHub returns the location of the prime worktree of the hub at hub.
// It asks the first worktree of the hub that resolves which worktree is the main one.
func PrimeOfHub(hub string) (*lymcwd.Location, error) {
	children, err := os.ReadDir(hub)
	if err != nil {
		return nil, fmt.Errorf("read the hub %s: %w", hub, err)
	}
	for _, child := range children {
		if !child.IsDir() || child.Name() == fabriclayout.BoltDirName {
			continue
		}
		location, err := lymcwd.ResolveWorktree(filepath.Join(hub, child.Name()))
		if err != nil {
			continue
		}
		primeName, err := fabricengine.PrimeName(location)
		if err != nil {
			continue
		}
		return lymcwd.NamedWorktree(hub, primeName)
	}
	return nil, fmt.Errorf("no worktree of the hub %s resolves, so its prime is unknown", hub)
}
