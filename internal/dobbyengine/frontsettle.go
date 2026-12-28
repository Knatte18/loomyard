// frontsettle.go implements the dobby's step that settles its worktree's front tasks and tells the orch when it fails.
// A failure the dobby retries by itself is told only once it has lasted; any other is told at once.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// RetriedFaultError is a failure of a step the dobby runs again by itself, which names no step to take by hand.
type RetriedFaultError struct {
	Err error
}

// Error implements error.
func (e *RetriedFaultError) Error() string { return e.Err.Error() }

// Unwrap returns the failure's cause.
func (e *RetriedFaultError) Unwrap() error { return e.Err }

// FrontFaultState is the memory of a retried fault of the front settle step, kept until the step settles again.
type FrontFaultState struct {
	// Since is when the step first failed with such a fault in a row.
	Since time.Time `json:"since"`
	// Noticed reports whether the notice of the fault went out.
	Noticed bool `json:"noticed,omitempty"`
}

// toldFrontFault returns fault when its notice went out, else nil.
func toldFrontFault(fault *FrontFaultState) *FrontFaultState {
	if fault == nil || !fault.Noticed {
		return nil
	}
	return fault
}

// settleFronts settles the worktree's front tasks and stops nothing on its error.
// A retried fault is logged at its first failure and posted once it has lasted.
// Any other error is posted to the nearest live orch at the first of its episode, which a clean settle ends.
func (d *daemon) settleFronts(ctx context.Context, now time.Time) {
	if d.deps.SettleFronts == nil {
		return
	}
	err := d.deps.SettleFronts()
	if err != nil {
		d.frontFailures.Fail("dobbyengine: settling the front tasks failed", "worktree", d.geom.WorktreeName, "error", err)
	}
	var retried *RetriedFaultError
	if errors.As(err, &retried) {
		d.noticeLastingFrontFault(ctx, now, err)
		return
	}
	d.clearFrontFault()
	if err == nil {
		d.frontFailures.Recover("dobbyengine: the front tasks settle again", "worktree", d.geom.WorktreeName)
		d.frontNoticed = false
		return
	}
	if !d.frontNoticed {
		d.frontNoticed = true
		d.post(ctx, runNoticePrefix+" front task: "+err.Error())
	}
}

// noticeLastingFrontFault records the retried fault err, and posts it once it has lasted in awake time.
func (d *daemon) noticeLastingFrontFault(ctx context.Context, now time.Time, err error) {
	var fault FrontFaultState
	var sleeps []pauserecord.Interval
	began := false
	if updateErr := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.FrontFault == nil {
			s.FrontFault, began = &FrontFaultState{Since: now}, true
		}
		fault, sleeps = *s.FrontFault, s.Sleeps
		return nil
	}); updateErr != nil {
		logger.Warn("dobbyengine: the front settle fault could not be recorded", "worktree", d.geom.WorktreeName, "error", updateErr)
		return
	}
	if began {
		d.logLine(now, "front task settle failing: "+oneLine(err.Error()))
	}
	lasted := pauserecord.AwakeSince(fault.Since, now, sleeps)
	if fault.Noticed || lasted < retriedFaultNotice {
		return
	}
	line := fmt.Sprintf("%s front task: settling has failed for %d minutes: %v; way forward: fix the cause the error names, and the dobby retries on its own", runNoticePrefix, int(lasted.Minutes()), err)
	if !d.post(ctx, line) {
		return
	}
	if updateErr := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.FrontFault != nil {
			s.FrontFault.Noticed = true
		}
		return nil
	}); updateErr != nil {
		logger.Warn("dobbyengine: the notice of the front settle fault could not be recorded", "worktree", d.geom.WorktreeName, "error", updateErr)
	}
}

// clearFrontFault drops the recorded retried fault, when there is one.
func (d *daemon) clearFrontFault() {
	record, _, err := ReadState(d.geom.StatePath)
	if err == nil && record.FrontFault == nil {
		return
	}
	if err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.FrontFault = nil
		return nil
	}); err != nil {
		logger.Warn("dobbyengine: the front settle fault could not be cleared", "worktree", d.geom.WorktreeName, "error", err)
	}
}
