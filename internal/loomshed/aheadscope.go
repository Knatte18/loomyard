// aheadscope.go reads the snapshots of the dependencies a run plans ahead of:
// their directories, and what their plans create, which counts as present in a plan check.

package loomshed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// retakeSnapshots is the way-forward step that has the run take its dependency snapshots again.
const retakeSnapshots = `run "lym loom goto --to ` + NameAheadCheck + `" to take the snapshots again, then "lym loom resume"`

// AheadSnapshotDirs returns the snapshot directories under anchorPath in slug order.
// There is one per dependency the run plans ahead of.
// It returns none when no plan-ahead record exists there or the record is marked merged:
// the dependencies' work is then in the tree.
func AheadSnapshotDirs(anchorPath string) ([]string, error) {
	recordPath := loomengine.PlanAheadRecordAt(anchorPath)
	record, found, err := ReadPlanAhead(recordPath, loomengine.PlanAheadRecordLockAt(anchorPath))
	if err != nil {
		// The move back reads the record too, so the record is restored first.
		// A status commit may already hold the unreadable bytes, so HEAD alone is not enough.
		dir, name := filepath.Dir(recordPath), filepath.Base(recordPath)
		return nil, fmt.Errorf("loomshed: read the plan-ahead record %s: %w; way forward: restore it with `git -C %s checkout HEAD -- %s`; "+
			"when HEAD holds the unreadable bytes too, pick an earlier commit from `git -C %s log -- %s` and run `git -C %s checkout <commit> -- %s`; then %s",
			recordPath, err, dir, name, dir, name, dir, name, retakeSnapshots)
	}
	if !found || record.Merged {
		return nil, nil
	}
	snapshotsDir := loomengine.AheadSnapshotsAt(anchorPath)
	slugs, err := snapshotSlugs(snapshotsDir)
	if err != nil {
		return nil, fmt.Errorf("loomshed: %w; way forward: %s", err, retakeSnapshots)
	}
	dirs := make([]string, len(slugs))
	for i, slug := range slugs {
		dirs[i] = loomengine.AheadSnapshotDir(snapshotsDir, slug)
	}
	return dirs, nil
}

// setAheadScope sets plan.Ahead to what the snapshot plans under anchorPath create.
// With skip set, or no snapshot to read, it sets nil, so a scope an earlier check left never carries over.
func setAheadScope(plan *planparser.Plan, anchorPath string, skip bool) error {
	plan.Ahead = nil
	if skip {
		return nil
	}
	scope, err := aheadScope(plan.LanguageDefault, anchorPath)
	plan.Ahead = scope
	return err
}

// aheadScope returns what the snapshot plans under anchorPath create.
// It returns nil when no plan-ahead record exists there, the record is marked merged or there is no snapshot.
// A snapshot holding no plan file adds nothing.
// planDefault says which language a snapshot plan that names none is of.
func aheadScope(planDefault langtable.PlanDefault, anchorPath string) (*planparser.AheadScope, error) {
	dirs, err := AheadSnapshotDirs(anchorPath)
	if err != nil || len(dirs) == 0 {
		return nil, err
	}
	var plans []*planparser.Plan
	for _, dir := range dirs {
		planDir := loomengine.AheadSnapshotPlanDir(dir)
		entries, err := os.ReadDir(planDir)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && len(entries) == 0) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("loomshed: list the snapshot plan in %s: %w; way forward: %s", planDir, err, retakeSnapshots)
		}
		plan, err := planparser.ParsePlan(planDefault, planDir)
		if err != nil {
			return nil, fmt.Errorf("loomshed: the snapshot plan in %s does not parse: %w; way forward: %s", planDir, err, retakeSnapshots)
		}
		plans = append(plans, plan)
	}
	return planparser.AheadCreates(plans), nil
}
