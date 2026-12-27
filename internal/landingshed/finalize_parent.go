// finalize_parent.go declares the seam through which Finalize reads and moves the parent pair.

package landingshed

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// parentMerger is the narrow seam that holds the opened parent pair's handle, so that a fake can stand in for it.
// Production opens the pair only through `deps.OpenParentFabric`.
type parentMerger interface {
	// HeadSHA reads the parent pair's own current head commit.
	HeadSHA() (string, error)
	// MidMerge reads the merge the parent pair has parked, if any.
	MidMerge() (fabriclayout.MidMergeState, error)
	// FastForwardPair moves the parent pair to its upstream as a fast-forward only.
	FastForwardPair(opts fabricengine.SyncOptions) (fabriclayout.FastForwardResult, error)
	// CodeDirtyPaths reads the parent pair's code checkout and its tracked uncommitted paths.
	CodeDirtyPaths() (checkout string, paths []string, err error)
	// MoveCodeTo fast-forwards the parent pair's code branch from base to tip, and reports whether it did.
	MoveCodeTo(base, tip string) (bool, error)
	// CurrentBranch reads the branch the parent pair's code checkout is on; a detached HEAD is an error.
	CurrentBranch() (string, error)
}

var _ parentMerger = (*fabricengine.Fabric)(nil)
