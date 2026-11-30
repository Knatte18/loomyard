// aheadscope.go reads the snapshots of the dependencies a run plans ahead of, for its Plan rows.
// Plan-Write reads the snapshot directories as design context,
// and the plan gate reads what the snapshot plans create as present.

package loomshed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// AheadSnapshotDirs returns the snapshot directories under anchorPath in slug order.
// There is one per dependency the run plans ahead of.
// It returns none when no plan-ahead record exists there or the record is marked merged:
// the dependencies' work is then in the tree, and the plan reads it there.
func AheadSnapshotDirs(anchorPath string) ([]string, error) {
	record, found, err := ReadPlanAhead(loomengine.PlanAheadRecordAt(anchorPath), loomengine.PlanAheadRecordLockAt(anchorPath))
	if err != nil {
		return nil, fmt.Errorf("loomshed: read the plan-ahead record: %w", err)
	}
	if !found || record.Merged {
		return nil, nil
	}
	snapshotsDir := loomengine.AheadSnapshotsAt(anchorPath)
	slugs, err := snapshotSlugs(snapshotsDir)
	if err != nil {
		return nil, fmt.Errorf("loomshed: %w", err)
	}
	dirs := make([]string, len(slugs))
	for i, slug := range slugs {
		dirs[i] = loomengine.AheadSnapshotDir(snapshotsDir, slug)
	}
	return dirs, nil
}

// aheadScope returns what the snapshot plans under anchorPath create, nil when AheadSnapshotDirs returns none.
// A snapshot holding no plan file adds nothing.
// A snapshot plan that does not parse is an error whose way forward takes the snapshots again.
func aheadScope(anchorPath string) (*planparser.AheadScope, error) {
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
			return nil, fmt.Errorf("loomshed: list the snapshot plan in %s: %w", planDir, err)
		}
		plan, err := planparser.ParsePlan(planDir)
		if err != nil {
			return nil, fmt.Errorf("loomshed: the snapshot plan in %s does not parse: %w; way forward: run \"lym loom goto --to %s\" to take the snapshots again, then \"lym loom resume\"", planDir, err, NameAheadCheck)
		}
		plans = append(plans, plan)
	}
	return planparser.AheadCreates(plans), nil
}
