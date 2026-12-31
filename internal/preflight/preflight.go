// preflight.go implements Check and CheckResolved, the orchestrator-agnostic tier-1 and tier-2 preconditions:
// worktree geometry, worktree pair cleanliness, and fabric readiness and sync.
// A failed precondition is reported in the Report; only an infra failure is returned as an error.

package preflight

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// runStateExemptRels returns the anchor-relative pathspecs under `_lym` that the worktree-clean check ignores:
// the run-records root, the usage and kept directories, the friction directory and its reflection archives.
// Their writes, deletions and moves stay uncommitted until a later records commit or the run's removal.
// They are lym's own bookkeeping in flight, never work a run could lose,
// and counting them would let one halt's note cause the next halt.
// It is the one place that decides which lym state the check skips.
func runStateExemptRels() []string {
	return []string{
		shedrun.RunsRootRel(),
		shedrun.UsageDirRel(),
		shedrun.KeptDirRel(),
		loomengine.LoomFrictionDirRel(),
		loomengine.LoomFrictionArchivesRelPattern(),
	}
}

// Check resolves cwd into a *lymcwd.Location and validates the tier-1 and tier-2 preconditions against it.
// Unmet preconditions, a cwd outside a git repository among them, are a normal outcome in the Report, not an error.
// An error means no answer was determined: escalate it, and never treat the result as not ready.
//
// The Location is returned whenever cwd resolves, also alongside an error.
// Use it and never resolve cwd again: a second resolve would double the git spawns of every preflight.
func Check(cwd string) (Report, *lymcwd.Location, error) {
	l, err := lymcwd.Resolve(cwd)
	if err != nil {
		// Not being in a git repository is a determined verdict, not an infra failure.
		if errors.Is(err, lymcwd.ErrNotAGitRepo) {
			return Report{
				OK:       false,
				Failures: []Failure{{Check: CheckGeometry, Reason: "not inside a git repository"}},
			}, nil, nil
		}
		// Any other Resolve error is a genuine infra failure.
		return Report{}, nil, err
	}

	report, err := CheckResolved(l)
	return report, l, err
}

// CheckResolved runs the tier-1 and tier-2 checks against an already-resolved Location.
func CheckResolved(l *lymcwd.Location) (Report, error) {
	// Any PrimeName failure, even a failed git subprocess, is a geometry failure.
	// There is no coherent worktree to check, so it is reported, never returned as an error.
	if _, err := fabricengine.PrimeName(l); err != nil {
		return Report{
			OK:       false,
			Failures: []Failure{{Check: CheckGeometry, Reason: "no main worktree resolved"}},
		}, nil
	}
	// No at-the-anchor check is needed:
	// a resolved Location already proves cwd equals the anchor path.
	// A non-"." AnchorRel therefore means the repo is subpath-anchored, never that the caller stood in a subdirectory.
	// Rejecting it would fail every subpath-anchored hub unconditionally.

	var report Report

	// Worktree pair cleanliness: failures are collected, not short-circuited,
	// so a dirty side does not stop the remaining checks from reporting.
	clean, reason, err := fabricengine.Clean(l, runStateExemptRels()...)
	if err != nil {
		return Report{}, err
	}
	if !clean {
		report.AddFailure(CheckWorktreeClean, reason)
	}

	ready, err := fabricengine.Ready(l)
	if err != nil {
		return Report{}, err
	}
	if !ready {
		report.AddFailure(CheckFabricReady, "fabric not ready")
	} else {
		ok, reason, err := fabricengine.Healthy(l)
		if err != nil {
			return Report{}, err
		}
		if !ok {
			failure := Failure{Check: CheckJunction, Reason: reason.Detail}
			switch reason.Cause {
			case fabriclayout.CauseBranchMismatch:
				failure.Check = CheckFabricSync
			case fabriclayout.CauseCodeDetached:
				failure.Check, failure.Detached, failure.Branch = CheckFabricSync, true, reason.CodeBranch
			}
			report.Add(failure)
		}
	}

	report.OK = len(report.Failures) == 0
	return report, nil
}
