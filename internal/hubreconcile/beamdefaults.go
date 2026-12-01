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
// It moves one only where the prime leaves the key unset.
// A setting leaves the board's file only once the prime's upstream branch holds a beam.yaml that sets its key,
// so a machine whose build still reads the board's file keeps the value until the prime's commit reaches it.
// With no upstream on the prime's records branch, a setting leaves once the prime's own file sets it.
// A value its key does not take stays in the board's file, and its line says so.
// The prime tops every task's chain, so its value is the hub's, and the board's file decides no task.
// The prime's file is committed in the prime before the board's file is rewritten.
// A failure therefore leaves a value in both files, never in neither.
// A prime mid-merge leaves both files as they are, and the walk's prime step then leaves the build stamp stale.
// A prime beam.yaml with uncommitted changes, staged or untracked included, leaves both files as they are too,
// so the commit never takes in an edit of the operator's; deferred reports it.
// deferred also reports a setting kept until the prime's upstream holds it, so a later walk drops it.
// changed reports whether the board's beam.yaml was rewritten.
// lines names each setting moved, dropped or kept, except one the prime already sets that still waits for its upstream:
// every walk until then finds it again.
// While any setting waits, a refused setting's line is left out too and goes out on the walk where nothing waits.
func moveBeamDefaultsToPrime(boardDir string, prime fabriclayout.CodeWorktree, label string) (changed, deferred bool, lines []string, err error) {
	settings, err := dobbyengine.HubDefaultSettings(boardDir, prime.Anchor)
	if err != nil || len(settings) == 0 {
		return false, false, nil, err
	}
	module := dobbyengine.ConfigSpec().Name
	primeFile := configengine.ConfigFile(prime.Anchor, module)
	if !slices.ContainsFunc(settings, func(setting dobbyengine.HubDefaultSetting) bool { return !setting.Refused }) {
		return false, false, moveLines(settings, module, primeFile), nil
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
	upstream, hasUpstream, err := f.RecordsFileAtUpstream(primeRel)
	if err != nil {
		return false, false, nil, fmt.Errorf("read %s at the prime's upstream: %w", primeFile, err)
	}
	if settings, err = dobbyengine.MarkPublished(settings, upstream, hasUpstream); err != nil {
		return false, false, nil, err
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

	if slices.ContainsFunc(settings, dobbyengine.HubDefaultSetting.Leaves) {
		if err := dobbyengine.DropHubDefaults(boardDir, settings); err != nil {
			return false, false, nil, fmt.Errorf("drop the per-task settings from %s: %w", configengine.ConfigFile(boardDir, module), err)
		}
		changed = true
	}
	var waiting []string
	for _, setting := range settings {
		if setting.Waits() {
			waiting = append(waiting, setting.Key)
		}
	}
	if len(waiting) > 0 {
		logger.Info("hubreconcile: per-task beam settings stay in the board's beam.yaml until the prime's upstream branch holds the prime's beam.yaml that sets them", "keys", waiting, "file", primeFile,
			"way_forward", "the prime's push brings its commit to the upstream branch; the next verb that loads a reconciled config then drops them")
	}
	if len(waiting) > 0 {
		// The stamp stays stale while a key waits, so every walk finds a refused value again;
		// its line goes out on the walk that finishes.
		settings = slices.DeleteFunc(slices.Clone(settings), func(setting dobbyengine.HubDefaultSetting) bool { return setting.Refused })
	}
	return changed, len(waiting) > 0, moveLines(settings, module, primeFile), nil
}

// moveLines returns the line of each setting a reconcile notice reports, opening with module's file name.
// primeFile is the prime's own beam.yaml.
func moveLines(settings []dobbyengine.HubDefaultSetting, module, primeFile string) []string {
	var lines []string
	for _, setting := range settings {
		if setting.Reported() {
			lines = append(lines, module+".yaml "+setting.MoveLine(primeFile))
		}
	}
	return lines
}
