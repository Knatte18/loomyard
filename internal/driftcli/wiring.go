// wiring.go resolves the worktree a drift verb runs in and builds the seams only a verb reads its way:
// the run status, the branch point, the dirty paths and the recipe's rows.

package driftcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// worktree is the task worktree a drift verb runs in, with its drift paths.
type worktree struct {
	location *lymcwd.Location
	paths    driftengine.Paths
}

// openWorktree resolves the worktree of the command's cwd.
func openWorktree(cmd *cobra.Command) (*worktree, error) {
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return nil, err
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, err
	}
	return &worktree{location: location, paths: driftengine.NewPaths(location.AnchorPath())}, nil
}

// openSlugWorktree resolves the worktree of the board slug in the hub the command's cwd is in,
// at the cwd's own anchor, so a verb acts on a run from any of the hub's worktrees.
func openSlugWorktree(cmd *cobra.Command, slug string) (*worktree, error) {
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return nil, err
	}
	here, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, err
	}
	root := fabricengine.WorktreePath(here, slug)
	info, statErr := os.Stat(root)
	if slug != filepath.Base(slug) || slug == "." || slug == ".." || errors.Is(statErr, fs.ErrNotExist) || (statErr == nil && !info.IsDir()) {
		return nil, fmt.Errorf("drift: the hub has no worktree %q; way forward: lym board list names the slug of each task", slug)
	}
	if statErr != nil {
		return nil, statErr
	}
	location, err := lymcwd.Resolve(filepath.Join(root, here.AnchorRel))
	if err != nil {
		return nil, err
	}
	return &worktree{location: location, paths: driftengine.NewPaths(location.AnchorPath())}, nil
}

// root returns the worktree root, which names the capture's job.
func (w *worktree) root() string {
	return w.location.WorktreePath()
}

// configDirs returns the directories the hub's config modules load under, with this machine's override.
func (w *worktree) configDirs() configengine.Dirs {
	return fabricengine.ConfigDirs(w.location)
}

// config loads the hub's drift config strictly.
func (w *worktree) config() (driftengine.Config, error) {
	return driftengine.LoadConfig(w.configDirs())
}

// verbStatus reads the run status under its lock and whether the capture lock is held.
func (w *worktree) verbStatus() (driftengine.VerbStatus, error) {
	status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(w.location, shedrun.SelfRunID), shedrun.StatusLock(w.location, shedrun.SelfRunID))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return driftengine.VerbStatus{}, err
	}
	if !found {
		return driftengine.VerbStatus{}, errors.New("drift: this worktree has no run status; way forward: lym drift verbs run inside a tapestry, darn or sampler run's worktree")
	}
	captureHeld, err := lock.Held(w.paths.CaptureLock)
	if err != nil {
		return driftengine.VerbStatus{}, err
	}
	return driftengine.VerbStatus{Status: status, CaptureHeld: captureHeld}, nil
}

// branchPoint reads the branch point of the code checkout.
// It is the run's merge record's merged tip when that record names one.
// Otherwise it is the merge base of HEAD with the parent branch the pair's origin record names.
func (w *worktree) branchPoint() (string, error) {
	origin, found, err := fabricengine.ReadOrigin(w.location)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errors.New("drift: this worktree has no origin record, so its branch point is unknown; way forward: lym fabric reconcile")
	}
	mergeBase := func() (string, error) {
		fabric, err := fabricengine.Open(w.location)
		if err != nil {
			return "", err
		}
		return fabric.MergeBase(origin.ParentBranch)
	}
	branchPoint, err := landingshed.BranchPoint(landingshed.MergeRecordPath(loomengine.LoomScratchDir(w.location)), mergeBase)
	if err != nil {
		return "", fmt.Errorf("drift: find the branch point against %s: %w", origin.ParentBranch, err)
	}
	return branchPoint, nil
}

// dirtyPaths reads the tracked dirty paths of the code checkout.
func (w *worktree) dirtyPaths() ([]string, error) {
	fabric, err := fabricengine.Open(w.location)
	if err != nil {
		return nil, err
	}
	_, dirty, err := fabric.CodeDirtyPaths()
	return dirty, err
}

// captureDeps returns the worktree's seams with those a main capture's precondition reads.
func (w *worktree) captureDeps() driftengine.Deps {
	deps := WorktreeDeps(w.location)
	deps.Status = func() (shedengine.Status, error) {
		verb, err := w.verbStatus()
		return verb.Status, err
	}
	deps.BranchPoint = w.branchPoint
	deps.DirtyPaths = w.dirtyPaths
	return deps
}

// checkDeps returns the seams the drift check reads over this worktree.
// Its row order is that of the recipe the run's seed names.
func (w *worktree) checkDeps() (driftengine.Deps, error) {
	seed, found, err := shedrun.ReadSeed(w.location, shedrun.SelfRunID)
	if err != nil {
		return driftengine.Deps{}, err
	}
	if !found {
		return driftengine.Deps{}, errors.New("drift: this worktree has no run seed; way forward: lym drift check runs inside a tapestry, darn or sampler run's worktree")
	}
	deps := w.captureDeps()
	if deps.Rows, err = loomrecipe.RowNames(seed.Recipe); err != nil {
		return driftengine.Deps{}, err
	}
	return deps, nil
}
