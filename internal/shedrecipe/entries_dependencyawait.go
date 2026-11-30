// entries_dependencyawait.go implements dependencyAwaitEntry, the Constructor for the "DependencyAwait" registry row.

package shedrecipe

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// dependencyAwaitPhaseKey is the Config key naming the phase a DependencyAwait row runs in.
const dependencyAwaitPhaseKey = "phase"

// dependencyAwaitEntry is the Constructor for the "DependencyAwait" registry row.
// Its required "phase" key is loomshed.DependencyAwaitBeforePlan or loomshed.DependencyAwaitAfterPlan.
// The record and its lock must be absolute.
// The Pending, CommittedRecord, CommitRecord and SetAheadOf seams of Env.DependencyAwait must be non-nil.
// The row merges the parent through landingshed.MergeParent over Env.Landing, with the row's name as the producer.
// It sets the aligned tip in Env.Landing's merge record, writing that record anew when none is readable.
// It returns loomshed.NewDependencyAwait over those deps.
func dependencyAwaitEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	const entry = "DependencyAwait"
	if err := configRejectUnknown(cfg, dependencyAwaitPhaseKey); err != nil {
		return nil, err
	}
	phase, err := configString(cfg, dependencyAwaitPhaseKey, true)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: %s: row %q: %w", entry, row.Name, err)
	}
	if phase != loomshed.DependencyAwaitBeforePlan && phase != loomshed.DependencyAwaitAfterPlan {
		return nil, fmt.Errorf("shedrecipe: %s: row %q: config key %q is %q; way forward: set it to %q or %q",
			entry, row.Name, dependencyAwaitPhaseKey, phase, loomshed.DependencyAwaitBeforePlan, loomshed.DependencyAwaitAfterPlan)
	}
	deps := env.DependencyAwait
	for _, path := range []struct{ field, value string }{
		{"DependencyAwait.RecordPath", deps.RecordPath},
		{"DependencyAwait.RecordLockPath", deps.RecordLockPath},
		{"Landing.MergeRecordPath", env.Landing.MergeRecordPath},
	} {
		if err := requireAbsRoot(entry, path.field, path.value); err != nil {
			return nil, err
		}
	}
	for _, seam := range []struct {
		field string
		value any
	}{
		{"DependencyAwait.Pending", deps.Pending},
		{"DependencyAwait.CommittedRecord", deps.CommittedRecord},
		{"DependencyAwait.CommitRecord", deps.CommitRecord},
		{"DependencyAwait.SetAheadOf", deps.SetAheadOf},
	} {
		if err := requireSeam(entry, seam.field, seam.value); err != nil {
			return nil, err
		}
	}

	landing := env.Landing
	deps.MergeParent = func(ctx context.Context) (string, string, error) {
		return landingshed.MergeParent(ctx, landing, row.Name)
	}
	deps.AlignTip = func(tip string) error {
		// The merged-tip mark is committed and the merge record is not, so the record can be lost under the mark.
		// An unreadable record is replaced as a lost one is, since no later pass could read it either.
		_, found, err := landingshed.ReadMergeRecord(landing.MergeRecordPath)
		if err != nil || !found {
			return landingshed.WriteMergeRecord(landing.MergeRecordPath, landingshed.MergeRecord{ParentBranch: landing.ParentBranch, MergedTip: tip, AlignedTip: tip})
		}
		return landingshed.SetAlignedTip(landing.MergeRecordPath, tip)
	}
	return loomshed.NewDependencyAwait(row.Name, phase, deps), nil
}
