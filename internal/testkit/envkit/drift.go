// drift.go fills the drift engine's seams with no-ops for the Env the kit builds.

package envkit

import (
	"context"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// driftDeps returns the drift engine's seams over root, with no-op seams.
// It leaves the seat runner and the clock unset for the registry entries to fill from the Env.
func driftDeps(root string) driftengine.Deps {
	table := func() (seatengine.Table, error) { return seatengine.Table{}, nil }
	return driftengine.Deps{
		Paths:        driftengine.NewPaths(root),
		WorktreeRoot: root,
		Config:       func() (driftengine.Config, error) { return driftengine.Config{}, nil },
		Status:       func() (shedengine.Status, error) { return shedengine.Status{}, nil },
		Rows:         darnRowNames(),
		Head:         func() (string, error) { return "head", nil },
		BranchPoint:  func() (string, error) { return "branch-point", nil },
		DirtyPaths:   func() ([]string, error) { return nil, nil },
		Commit:       func([]string) error { return nil },
		CommitWithTrailers: func([]string, []fabriclayout.Trailer) error {
			return nil
		},
		TrailerCommit: func(string, bool) (fabriclayout.TrailerCommit, bool, error) {
			return fabriclayout.TrailerCommit{}, false, nil
		},
		FileAt:       func(string, string) ([]byte, bool, error) { return nil, false, nil },
		CommitsSince: func(string) ([]string, error) { return nil, nil },
		ChangedFiles: func(string) ([]fabriclayout.FileDiff, error) { return nil, nil },
		RangeDiff:    func(string) (string, error) { return "", nil },
		CommitMessages: func(string) ([]string, error) {
			return nil, nil
		},
		ExpectTable:  func(string) (seatengine.Table, error) { return table() },
		StartCapture: func() error { return nil },
		RunCapture: func(context.Context) (driftengine.CaptureRecord, error) {
			return driftengine.CaptureRecord{}, nil
		},
		CaptureCurrent: func(context.Context) (driftengine.CurrentCapture, error) {
			return driftengine.CurrentCapture{Passed: true}, nil
		},
		Sleep: func(context.Context, time.Duration) error { return nil },
		Compare: func(context.Context) (driftengine.CompareResult, error) {
			return driftengine.CompareResult{Passed: true}, nil
		},
		JudgeTable: func(string) (seatengine.Table, error) { return table() },
		Checkouts: func() (fabriclayout.CheckoutState, fabriclayout.CheckoutState, error) {
			return fabriclayout.CheckoutState{}, fabriclayout.CheckoutState{}, nil
		},
		RecordsChangedSince: func(string) ([]string, error) { return nil, nil },
		RecordsCommitsSince: func(string) ([]driftengine.RecordsCommit, error) { return nil, nil },
		RecordsFileAt:       func(string, string) ([]byte, bool, error) { return nil, false, nil },
		LockDecisionRecord: func() (func() error, error) {
			return func() error { return nil }, nil
		},
		ReplacedDecisionRecord: func(string) ([]byte, bool, error) { return nil, false, nil },
		EndRoles:               func([]string) error { return nil },
		JudgeSnapshotDir:       filepath.Join(root, "judge-snapshot"),
		JudgeParent:            &driftengine.JudgeParentSeat{},
	}
}
