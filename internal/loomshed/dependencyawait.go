// dependencyawait.go implements the DependencyAwait producer, the engine of the Ahead-Await and Dependency-Await rows.
// A row on it parks a run planning ahead while a dependency is pending.
// It merges the parent once none is, and it records each step's mark in the plan-ahead record.

package loomshed

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// The phases a DependencyAwait row runs in, which decide what it acts on.
const (
	// DependencyAwaitBeforePlan is the phase of a row before any plan is written: it acts on a wait verdict alone.
	DependencyAwaitBeforePlan = "before-plan"
	// DependencyAwaitAfterPlan is the phase of a row after the plan's approval: it acts on any verdict.
	DependencyAwaitAfterPlan = "after-plan"
)

// ParsePlanAhead parses the bytes of a plan-ahead record, as a commit stores it.
// A key the type does not declare is accepted.
// Bytes that do not decode return an error wrapping state.ErrDecode.
func ParsePlanAhead(data []byte) (PlanAheadRecord, error) {
	var record PlanAheadRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return PlanAheadRecord{}, fmt.Errorf("loomshed: decode the plan-ahead record: %w: %w", state.ErrDecode, err)
	}
	return record, nil
}

// DependencyAwaitDeps are the told paths and seams of a DependencyAwait producer.
type DependencyAwaitDeps struct {
	// RecordPath and RecordLockPath are the plan-ahead record and its lock.
	RecordPath     string
	RecordLockPath string
	// Pending returns the slugs of the dependencies of the run's board entry, as it stands now, that are still pending.
	Pending func() ([]string, error)
	// CommittedRecord reads the plan-ahead record at the committed HEAD of the run's records checkout.
	// found is false when that commit holds none.
	CommittedRecord func() (record PlanAheadRecord, found bool, err error)
	// CommitRecord commits the plan-ahead record alone with message; a record with no change commits nothing.
	CommitRecord func(message string) error
	// SetAheadOf writes the run's board entry's plan-ahead mark; nil clears it.
	SetAheadOf func(slugs []string) error
	// MergeParent merges the parent's upstream tip into the run's code branch and writes the merge record.
	// It returns the tip merged, or the reason it did not merge, which names the way forward.
	MergeParent func(ctx context.Context) (mergedTip, stuckReason string, err error)
	// AlignTip sets the merge record's aligned tip to tip.
	AlignTip func(tip string) error
}

// dependencyAwait is the DependencyAwait producer.
type dependencyAwait struct {
	name  string
	phase string
	deps  DependencyAwaitDeps
}

// NewDependencyAwait returns the producer of a DependencyAwait row, identified as name and running in phase.
// It is Done at once with no plan-ahead record, or one marked settled.
// In the after-plan phase it clears the plan-ahead mark first in both cases.
// In the before-plan phase it is also Done at once on any verdict but wait.
// Otherwise, while a dependency is pending, it yields.
// Before its first such yield it commits the park mark, which names the row.
// It skips that commit when the records checkout's committed record already holds the mark.
// Once none is pending, it clears the park mark and commits that clear alone.
// It then merges the parent and commits the merged tip mark.
// A merge that does not run is Stuck, with its reason.
// It then sets the merge record's aligned tip to the merged tip and clears the plan-ahead mark.
// Last, it marks the record merged and settled and is Done.
// A re-entry skips each step whose mark the record holds.
func NewDependencyAwait(name, phase string, deps DependencyAwaitDeps) shedengine.ShedProducer {
	return &dependencyAwait{name: name, phase: phase, deps: deps}
}

// Call runs one pass of the row; see NewDependencyAwait.
func (p *dependencyAwait) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	record, found, err := ReadPlanAhead(p.deps.RecordPath, p.deps.RecordLockPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the plan-ahead record: %w", p.name, err)
	}
	if !found || record.Settled {
		if p.phase == DependencyAwaitAfterPlan {
			if err := p.deps.SetAheadOf(nil); err != nil {
				return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: clear the plan-ahead mark: %w", p.name, err)
			}
		}
		return shedengine.Done, shedengine.OutputPointer{}, nil
	}
	if p.phase == DependencyAwaitBeforePlan && record.Verdict != AheadVerdictWait {
		return shedengine.Done, shedengine.OutputPointer{}, nil
	}

	if record.MergedTip == "" {
		pending, err := p.deps.Pending()
		if err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the pending dependencies: %w", p.name, err)
		}
		if len(pending) > 0 {
			return p.park(pending)
		}
		if err := p.unpark(record); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		tip, reason, err := p.deps.MergeParent(ctx)
		if err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: merge the parent: %w", p.name, err)
		}
		if reason != "" {
			if err := cancelErr(ctx, p.name); err != nil {
				return "", shedengine.OutputPointer{}, err
			}
			return shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
		}
		if err := p.mark(fmt.Sprintf("loom: %s merged the parent at %s", p.name, tip), func(current *PlanAheadRecord) { current.MergedTip = tip }); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		record.MergedTip = tip
	}

	if err := p.deps.AlignTip(record.MergedTip); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: set the aligned tip: %w", p.name, err)
	}
	if err := p.deps.SetAheadOf(nil); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: clear the plan-ahead mark: %w", p.name, err)
	}
	if err := p.mark(fmt.Sprintf("loom: %s settled the plan-ahead record", p.name), func(current *PlanAheadRecord) {
		current.Merged, current.Settled = true, true
	}); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Done, shedengine.OutputPointer{Path: p.deps.RecordPath}, nil
}

// park yields on the pending dependencies.
// Before it does, it writes and commits the park mark naming this row, unless the committed record already holds it.
func (p *dependencyAwait) park(pending []string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	committed, found, err := p.deps.CommittedRecord()
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the committed plan-ahead record: %w", p.name, err)
	}
	if !found || committed.Parked != p.name {
		message := fmt.Sprintf("loom: %s parked on %s", p.name, strings.Join(pending, ", "))
		if err := p.mark(message, func(current *PlanAheadRecord) { current.Parked = p.name }); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
	}
	return shedengine.Yield, shedengine.OutputPointer{}, nil
}

// unpark clears the park mark and commits the clear on its own.
// It commits when the working record or the committed one still holds the mark.
// A clear that a crash left uncommitted is therefore committed.
func (p *dependencyAwait) unpark(record PlanAheadRecord) error {
	committed, found, err := p.deps.CommittedRecord()
	if err != nil {
		return fmt.Errorf("loomshed: %s: read the committed plan-ahead record: %w", p.name, err)
	}
	if record.Parked == "" && (!found || committed.Parked == "") {
		return nil
	}
	return p.mark(fmt.Sprintf("loom: %s cleared the park mark", p.name), func(current *PlanAheadRecord) { current.Parked = "" })
}

// mark rewrites the plan-ahead record through change and commits it alone with message.
func (p *dependencyAwait) mark(message string, change func(current *PlanAheadRecord)) error {
	err := UpdatePlanAhead(p.deps.RecordPath, p.deps.RecordLockPath, func(current PlanAheadRecord, _ bool) (PlanAheadRecord, error) {
		change(&current)
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("loomshed: %s: write the plan-ahead record: %w", p.name, err)
	}
	if err := p.deps.CommitRecord(message); err != nil {
		return fmt.Errorf("loomshed: %s: commit the plan-ahead record: %w", p.name, err)
	}
	return nil
}
