// headfiles.go writes named files of a code worktree back as its HEAD holds them.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// RestoreHeadFiles writes each file of paths in the code worktree l as HEAD holds it, a deleted one included.
// The uncommitted changes of those files are lost, and the index and every other file stay as they are.
// paths are slash-separated, clean and relative to the worktree root.
// When one of them is no file HEAD holds, or lies behind a symbolic link, no file is written,
// and the error wraps a *gitrepo.HeadFileError.
func RestoreHeadFiles(l *lymcwd.Location, paths []string) error {
	worktree := l.WorktreePath()
	req := pathRequest{
		what:      "write files back as HEAD holds them",
		container: l.HubPath,
		target:    worktree,
		ownership: ownedWarpCheckout(worktree),
		dirtiness: dirtinessNA("the caller names each file whose uncommitted changes it gives up"),
	}
	if err := checkPathRequest(req); err != nil {
		return err
	}
	if err := newSnapshotReader().repo(worktree).RestoreHeadFiles(paths); err != nil {
		return fmt.Errorf("fabricengine: write files of %s back: %w", worktree, err)
	}
	return nil
}
