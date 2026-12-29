// originseams.go builds the seams of the origin reconcile.
// They tell whether a pair is live and whether the prime branch's parent lock is free,
// tear down an ended entry's pair and say who owns an entry.

package pairteardown

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// SeamOptions carries what the origin reconcile needs and the teardown does not know.
// HubPaused reports whether a live hub pause entry covers slug, whose driver is then interrupted;
// a pause lifted meanwhile reads as lifted at the next live-pair check.
// PrimeParentLockFree reports, without waiting, whether the prime branch's parent lock record is free;
// nil reads as free.
// WakeHeld reports whether a live wake-written pair pause entry of slug exists, and LiftWakeHold lifts it;
// both nil read as no wake hold.
// Machine reads this machine's name, and with a nil Machine every entry reads as owned here.
// ParentOf names the slug of the pair slug was forked from, or "" for the prime;
// nil reads every entry's parent as the prime.
type SeamOptions struct {
	HubPaused           func(slug string) (bool, error)
	PrimeParentLockFree func() (bool, error)
	WakeHeld            func(slug string) (bool, error)
	LiftWakeHold        func(slug string) error
	Machine             func() (machinename.Identity, error)
	ParentOf            func(slug string) (string, error)
}

// HubSeamOptions returns the options that the prime's location alone can fill.
// HubPaused reads the hub's current pause record.
// PrimeParentLockFree reads, without waiting, whether the parent lock of the prime's branch is free.
// Machine reads this machine's identity.
// ParentOf resolves an entry's parent slug.
// WakeHeld and LiftWakeHold are left nil, which read as no wake hold, for a caller that knows one to fill.
func HubSeamOptions(prime *lymcwd.Location) SeamOptions {
	return SeamOptions{
		Machine: machinename.ReadIdentity,
		ParentOf: func(slug string) (string, error) {
			return hubgeom.ParentOf(prime, slug)
		},
		HubPaused: func(slug string) (bool, error) {
			geometry, err := hubgeom.PauseGeometry(prime)
			if err != nil {
				return false, err
			}
			record, err := pauserecord.Read(geometry.RecordPath)
			if err != nil {
				return false, err
			}
			_, covered := record.Covering(slug)
			return covered, nil
		},
		PrimeParentLockFree: func() (bool, error) {
			branch, err := gitrepo.New(prime.WorktreePath()).CurrentBranch()
			if err != nil {
				return false, fmt.Errorf("read the prime's branch: %w", err)
			}
			store := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(prime.HubPath))}
			entries, err := store.List()
			if err != nil {
				return false, err
			}
			for _, entry := range entries {
				if entry.Record.Branch == branch && (entry.Alive || entry.Err != "") {
					return false, nil
				}
			}
			return true, nil
		},
	}
}

// OwnerReader returns the reader of a slug's owner from one `board.json`:
// the effective owner, the subject `lym adopt` takes to move it, and whether that owner is another machine.
// The subject is empty for a slug no other machine owns.
// The owner is compared with this machine's identity through the board's machine registry.
// parentOf names the slug of a pair's parent in the hub at hubPath, or "" for the prime.
func OwnerReader(identity func() (machinename.Identity, error), parentOf func(hubPath, slug string) (string, error)) fabricengine.OwnerReader {
	return func(hubPath string, boardJSON []byte, slug string) (string, string, bool, error) {
		here, err := identity()
		if err != nil {
			return "", "", false, fmt.Errorf("read this machine's name: %w", err)
		}
		owners, err := boardengine.ParseOwners(boardJSON)
		if err != nil {
			return "", "", false, fmt.Errorf("read the board's owners: %w", err)
		}
		ownership, err := owners.OwnershipOf(slug, here, func(entry string) (string, error) { return parentOf(hubPath, entry) })
		return ownership.Owner, ownership.Subject, ownership.Elsewhere, err
	}
}

// OriginSeams returns the seams of the origin reconcile.
// LivePair reports a pair as live when the quiet rule does not read it as quiet,
// except that a slug a live hub pause entry covers reads not live.
// OwnerOf reads a slug's owner by the options' Machine and ParentOf, and is nil when Machine is nil.
// Teardown removes an ended entry's pair in local mode under the ended verdict.
// That verdict skips the driver checks.
// A driver lock or run lock still held after the owned processes are ended counts as busy.
// A busy driver or a busy lock sets the report's busy flag.
// A pair with a wake-written pause entry or an earlier snapshot tag is forced instead.
// Forcing ends the driver, snapshots the pair's uncommitted paths, and, once they are kept, lifts the wake hold.
// While a submodule of a forced pair holds work found nowhere else, the pair and its wake hold stay.
// The error then wraps ErrSubmoduleWork.
func (t *Teardown) OriginSeams(opts SeamOptions) fabricengine.OriginSeams {
	var ownerOf fabricengine.OwnerReader
	if opts.Machine != nil {
		ownerOf = OwnerReader(opts.Machine, func(_, slug string) (string, error) {
			if opts.ParentOf == nil {
				return "", nil
			}
			return opts.ParentOf(slug)
		})
	}
	return fabricengine.OriginSeams{
		OwnerOf: ownerOf,
		LivePair: func(slug string) (bool, error) {
			if opts.HubPaused != nil {
				paused, err := opts.HubPaused(slug)
				if err != nil {
					return false, err
				}
				if paused {
					return false, nil
				}
			}
			state, err := t.quiet(slug)
			if err != nil {
				return false, err
			}
			return !state.quiet, nil
		},
		PrimeParentLockFree: opts.PrimeParentLockFree,
		Teardown: func(request fabriclayout.EndedTeardown) (fabriclayout.TeardownReport, error) {
			return t.teardownEnded(opts, request)
		},
	}
}

// teardownEnded runs the local removal of one ended entry's pair.
func (t *Teardown) teardownEnded(opts SeamOptions, ended fabriclayout.EndedTeardown) (fabriclayout.TeardownReport, error) {
	wakeHeld := false
	if opts.WakeHeld != nil {
		var err error
		if wakeHeld, err = opts.WakeHeld(ended.Slug); err != nil {
			return fabriclayout.TeardownReport{}, err
		}
	}

	request := Request{Slug: ended.Slug, Local: true, RefuseWhenBusy: true, Verdict: fabriclayout.EntryEnded}
	if wakeHeld || ended.EarlierSnapshot {
		request.RefuseWhenBusy = false
		request.Force = true
		request.Snapshot = true
		request.KeepSubmoduleWork = true
	}
	if wakeHeld && opts.LiftWakeHold != nil {
		request.AfterSnapshot = func() error { return opts.LiftWakeHold(ended.Slug) }
	}

	result, err := t.Run(context.Background(), request)
	if len(result.Session.Survivors) > 0 {
		logger.Warn("pairteardown: a forced teardown went on past surviving processes", "slug", ended.Slug, "survivors", survivorNames(result.Session.Survivors))
	}
	report := fabriclayout.TeardownReport{MutationRecord: result.Removal.MutationRecord}
	if result.Removal.SnapshotTag != "" {
		report.Tags = append(report.Tags, result.Removal.SnapshotTag)
	}
	if result.Removal.SetAsideTag != "" {
		report.Tags = append(report.Tags, result.Removal.SetAsideTag)
	}
	removal := result.Removal
	for _, reason := range []string{removal.CodeBranchKeptReason, removal.OwnBranchKeptReason, removal.OwnSiblingBranchKeptReason} {
		if reason != "" {
			report.Kept = append(report.Kept, reason)
		}
	}

	switch {
	case errors.Is(err, ErrDriverBusy):
		report.Busy, report.BusyOn = true, fabriclayout.BusyOnDriver
		return report, nil
	case errors.Is(err, fabricengine.ErrPairBusy):
		report.Busy, report.BusyOn = true, fabriclayout.BusyOnLock
		return report, nil
	case errors.Is(err, ErrSubmoduleWork):
		logger.Warn("pairteardown: an ended run's pair is left standing, since removing it would lose work only its submodules hold", "slug", ended.Slug, "cause", err)
	}
	return report, err
}
