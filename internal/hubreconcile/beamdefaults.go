// beamdefaults.go moves the per-task beam settings the board's beam.yaml still holds into the prime's own beam.yaml.

package hubreconcile

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
)

// moveBeamDefaultsToPrime moves each per-task beam setting the board's beam.yaml holds into the prime's own beam.yaml.
// It then drops each from the board's file.
// A setting the prime's file already sets is only dropped.
// A value its key does not take stays in the board's file, and its line says so.
// The prime tops every task's chain, so its value is the hub's, and the board's file decides no task.
// The prime's file is committed in the prime before the board's file is rewritten.
// A failure therefore leaves a value in both files, never in neither, and the next walk only drops it from the board.
// A prime mid-merge leaves both files as they are, and the walk's prime step then leaves the build stamp stale.
// A prime beam.yaml with uncommitted changes, staged or untracked included, leaves both files as they are too,
// so the commit never takes in an edit of the operator's; deferred reports it.
// changed reports whether the board's beam.yaml was rewritten, and lines names each setting moved, dropped or kept.
func moveBeamDefaultsToPrime(boardDir string, prime fabriclayout.CodeWorktree, label string) (changed, deferred bool, lines []string, err error) {
	settings, err := dobbyengine.HubDefaultSettings(boardDir, prime.Anchor)
	if err != nil || len(settings) == 0 {
		return false, false, nil, err
	}
	module := dobbyengine.ConfigSpec().Name
	for _, setting := range settings {
		lines = append(lines, module+".yaml "+setting.MoveLine())
	}
	if !slices.ContainsFunc(settings, dobbyengine.HubDefaultSetting.Leaves) {
		return false, false, lines, nil
	}

	f, err := fabricengine.OpenCodeWorktree(prime.Path)
	if err != nil {
		return false, false, nil, fmt.Errorf("open the prime %s: %w", prime.Path, err)
	}
	blocked, err := f.MergeBlocked()
	if err != nil {
		return false, false, nil, fmt.Errorf("check the prime %s for a merge: %w", prime.Path, err)
	}
	if blocked {
		logger.Info("hubreconcile: the prime is mid-merge, so the hub's beam settings stay in the board's beam.yaml until the next walk", "worktree", prime.Path)
		return false, false, nil, nil
	}

	primeFile := configengine.ConfigFile(prime.Anchor, module)
	anchorRel, err := filepath.Rel(prime.Path, prime.Anchor)
	if err != nil {
		return false, false, nil, fmt.Errorf("locate %s in the prime: %w", primeFile, err)
	}
	primeRel := filepath.Join(anchorRel, configengine.ConfigFileRel(module))
	uncommitted, err := f.RecordsFileUncommitted(primeRel)
	if err != nil {
		return false, false, nil, fmt.Errorf("check %s for uncommitted changes: %w", primeFile, err)
	}
	if uncommitted {
		logger.Info("hubreconcile: the prime's beam.yaml has uncommitted changes, so the hub's beam settings stay in the board's beam.yaml until a later walk", "file", primeFile,
			"way_forward", "commit or discard the changes; the next verb that loads a reconciled config retries the move")
		return false, true, nil, nil
	}

	prior := map[string][]byte{}
	if err := snapshotFile(prior, primeFile); err != nil {
		return false, false, nil, err
	}
	fail := func(err error) error {
		if restoreErr := restoreConfig(prior); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore %s: %w", primeFile, restoreErr))
		}
		return fmt.Errorf("move the hub's beam settings into %s: %w", primeFile, err)
	}
	wrote, err := dobbyengine.MoveHubDefaultsToPrime(boardDir, prime.Anchor, settings)
	if err != nil {
		return false, false, nil, fail(err)
	}
	if wrote {
		res, err := f.Commit([]string{primeRel}, "lym: move the hub's beam settings into the prime for build "+label, nil, fabricengine.SyncOptions{})
		switch {
		case err != nil && !res.Committed():
			// A commit that failed after staging would read as the operator's uncommitted change on every later walk.
			if unstageErr := f.UnstageRecords([]string{primeRel}); unstageErr != nil {
				err = errors.Join(err, unstageErr)
			}
			return false, false, nil, fail(err)
		case err != nil:
			// The commit holds the written file, so a restore would dirty the tree against it.
			return false, false, nil, fmt.Errorf("move the hub's beam settings into %s: %w", primeFile, err)
		}
	}

	if err := dobbyengine.DropHubDefaults(boardDir, settings); err != nil {
		return false, false, nil, fmt.Errorf("drop the per-task settings from %s: %w", configengine.ConfigFile(boardDir, module), err)
	}
	return true, false, lines, nil
}
