// reconcile.go — the lym config reconcile verb.
//
// Reconciles a worktree's own and local config files against their templates and reports the result as a JSON envelope.

package configcli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
)

// runReconcile is the package-private handler for the lym config reconcile subcommand.
//
// With no layer it reconciles the worktree's own and local config files against their templates.
// With layer default it reconciles every file under the Bolt checkout instead, guarded and committed there on apply.
// Any other layer is refused.
// A run whose worktree is the Bolt checkout itself is refused too.
// It would reconcile the hub's files as a worktree's.
// It emits a JSON envelope.
// When apply is false (dry-run) no files are written.
// An apply that rewrote a file of a module holding a setting the board shows re-renders the board.
// Returns exit code 0 on success, 1 on any error.
func runReconcile(ctx context.Context, out io.Writer, apply bool, layer string) int {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("getwd: %v", err))
	}

	l, err := lymcwd.Resolve(cwd)
	if err != nil {
		// The resolve error is already self-describing, so it is passed through without a prefix.
		return output.Err(out, err.Error())
	}

	boltDir := fabriclayout.BoltDir(l.HubPath)
	if filepath.Clean(l.WorktreePath()) == filepath.Clean(boltDir) {
		return output.Err(out, fmt.Sprintf("reconcile is refused in the board dir %s, whose files are the hub's, not a worktree's; way forward: run \"lym config reconcile --layer default\" from the hub's prime worktree", boltDir))
	}
	if layer != "" && layer != string(configengine.LayerDefault) {
		return output.Err(out, fmt.Sprintf("reconcile takes --layer %s alone, for the files under the hub's board dir; way forward: run it with no --layer to reconcile this worktree's own and local files", configengine.LayerDefault))
	}
	if layer != "" {
		guard := realHubWriteGuard(l)
		return reconcileDefaultLayer(l, out, apply, func() (string, error) { return guard("") })
	}

	baseDir := baseDirOf(l)

	results, err := configsync.ReconcileAll(baseDir, boltDir, configsync.Options{Apply: apply, PruneUnknown: true})
	if err != nil {
		return output.Err(out, fmt.Sprintf("reconcile: %v", err))
	}
	refreshBoardAfterReconcile(l, results)
	return output.Ok(out, reconcileEnvelope(apply, results))
}

// refreshBoardAfterReconcile re-renders the board of l's hub after a reconcile.
// It renders once, and only when the reconcile rewrote a file of a module holding a setting the board shows.
// A dry run rewrites none.
func refreshBoardAfterReconcile(l *lymcwd.Location, results []configsync.Result) {
	shown := slices.IndexFunc(results, func(result configsync.Result) bool {
		return result.Applied && touchesBoardSetting(result.Module, nil)
	})
	if shown >= 0 {
		refreshBoardAfterWrite(l, results[shown].Module, nil)
	}
}

// reconcileEnvelope builds the reconcile verb's success fields: the aggregate applied flag and one object per result.
func reconcileEnvelope(apply bool, results []configsync.Result) map[string]any {
	modules := make([]map[string]any, len(results))
	for i, result := range results {
		m := map[string]any{
			"module":  result.Module,
			"added":   result.Added,
			"removed": result.Removed,
			"applied": result.Applied,
			"layer":   string(result.Layer),
		}
		// keptExtra is set only by a module with per-name maps whose file holds a name the template lacks.
		if len(result.KeptExtra) > 0 {
			m["keptExtra"] = result.KeptExtra
		}
		// dropped is set only by a module with per-name maps whose base file holds a name with the template's value.
		if len(result.Dropped) > 0 {
			m["dropped"] = result.Dropped
		}
		// updated and differs are set only by a seed-only module's board file that follows its template.
		if len(result.Updated) > 0 {
			m["updated"] = result.Updated
		}
		if len(result.Differs) > 0 {
			m["differs"] = result.Differs
		}
		// moved is set only by a file holding an old key name.
		if len(result.Moved) > 0 {
			m["moved"] = result.Moved
		}
		// seed is set only by a reconcile of the board dir's files.
		if result.Seed != "" {
			m["seed"] = result.Seed
		}
		modules[i] = m
	}
	fields := map[string]any{
		"applied": apply,
		"modules": modules,
	}
	return fields
}
