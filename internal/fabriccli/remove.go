// remove.go implements the removal behind `lym fabric remove`, which reconciles the slug's run against origin.
// It turns the reconcile report into a verdict, and the verdict picks between a local removal and the ordinary one.

package fabriccli

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
)

// The repository sides a branch outcome names, as the reconcile fills them.
const (
	sideRecords = "records"
	sideBolt    = "bolt"
)

// localReading is what the local board says about a slug's run, read when origin cannot judge it.
// ownedElsewhere is whether the entry's effective owner is another machine.
// done is whether the entry's task status is done.
type localReading struct {
	ownedElsewhere bool
	done           bool
}

// remover carries the seams `lym fabric remove` wires and its test fakes.
// exemptAll lets every live pause entry pass this process's network gate and returns the restore.
// gone reports whether the slug's task worktree is gone.
// reconcile runs the run-scope origin reconcile of the slug.
// local reads what the local board says about the slug.
// teardown removes the pair.
// settle drops the slug's pending-teardown record once nothing of its pair remains.
// It reports whether it dropped one, with the removal result of that settling,
// and its refusal of a held lock names rerun.
type remover struct {
	exemptAll func() (restore func())
	gone      func(slug string) (bool, error)
	reconcile func(slug string) (fabriclayout.OriginReport, error)
	local     func(slug string) (localReading, error)
	teardown  func(ctx context.Context, req pairteardown.Request) (pairteardown.Result, error)
	settle    func(slug, rerun string) (fabriclayout.RemoveResult, bool, error)
}

// run removes the pair of slug.
// The gate exemption is taken first and restored on return, so the removal's own network calls pass under any pause.
// A pair whose task worktree is gone takes no reconcile, since there is no pair worktree to reconcile:
// the local board decides its verdict, as for an unreachable origin.
// An ended or owned_elsewhere verdict removes the pair locally.
// A requested --remote is dropped, and the result names it.
// Any other verdict removes it with the quiet wait, passing force and remote through unchanged.
// A pair whose agents are idle at a question skips that wait.
// A refusal or a reconcile error returns before the removal starts.
// With remote, a slug of which nothing remains settles the unfinished teardown a pending record names,
// and the result's one step is that settling; with no record to settle, the removal's pair-not-found refusal stands.
func (r remover) run(ctx context.Context, slug string, force, remote bool) (pairteardown.Result, error) {
	restore := r.exemptAll()
	defer restore()

	gone, err := r.gone(slug)
	if err != nil {
		return pairteardown.Result{}, err
	}

	var report fabriclayout.OriginReport
	if gone {
		report.Unreachable = true
	} else {
		report, err = r.reconcile(slug)
		if err != nil {
			return pairteardown.Result{}, fmt.Errorf("origin reconcile of %q failed: %w; fix the cause it names, then run lym fabric remove %s again", slug, err, slug)
		}
	}

	var local localReading
	if report.Unreachable {
		local, err = r.local(slug)
		if err != nil {
			return pairteardown.Result{}, fmt.Errorf("read the local board for %q: %w; fix the cause it names, then run lym fabric remove %s again", slug, err, slug)
		}
	}

	verdict, err := removeVerdict(report, slug, local)
	if err != nil {
		return pairteardown.Result{}, err
	}

	var res pairteardown.Result
	if verdict != fabriclayout.EntryEnded && verdict != fabriclayout.EntryOwnedElsewhere {
		res, err = r.teardown(ctx, pairteardown.Request{
			Slug:            slug,
			Force:           force,
			Remote:          remote,
			QuietWait:       pairteardown.RemoveQuietWait,
			RefuseWhenBusy:  true,
			QuietAtQuestion: true,
		})
	} else {
		res, err = r.teardown(ctx, pairteardown.Request{
			Slug:           slug,
			Force:          force,
			Local:          true,
			Verdict:        verdict,
			RefuseWhenBusy: true,
		})
		if remote {
			res.Removal.RemoteSkippedReason = fmt.Sprintf("the origin reconcile read the entry %s, so the removal was local and --remote was dropped", verdict)
		}
	}
	if remote && errors.Is(err, fabricengine.ErrPairNotFound) {
		return r.settleGonePair(slug, err)
	}
	return res, err
}

// settleGonePair settles the unfinished teardown of slug, of whose pair nothing remains.
// A pending record names this removal as its re-run while nothing is left for the removal itself to do.
// notFound is the removal's refusal, returned unchanged when no record is settled.
func (r remover) settleGonePair(slug string, notFound error) (pairteardown.Result, error) {
	rerun := "lym fabric remove " + slug + " --remote"
	removal, settled, err := r.settle(slug, rerun)
	if err != nil {
		// The result still carries what the failed settling changed.
		return pairteardown.Result{Removal: removal}, fmt.Errorf("settle the unfinished teardown of %q: %w; fix the cause it names, then run %s again", slug, err, rerun)
	}
	if !settled {
		return pairteardown.Result{}, notFound
	}
	return pairteardown.Result{Removal: removal}, nil
}

// removeVerdict turns a reconcile report into the verdict on the slug's entry.
// An ended or owned_elsewhere entry is returned as it is.
// An active entry, or none, gives the empty verdict, which is the ordinary removal.
// A stopped entry is refused with the way forward of the first branch that stops it, then the re-run of the removal.
// A stop that no branch refuses gives the empty verdict.
// A gone branch of the slug is one such stop, since the removal clears it.
// With an unreachable origin the local reading decides.
// Ownership by another machine gives owned_elsewhere, a done entry gives ended, and otherwise the verdict is empty.
func removeVerdict(report fabriclayout.OriginReport, slug string, local localReading) (verdict fabriclayout.EntryState, refusal error) {
	if report.Unreachable {
		switch {
		case local.ownedElsewhere:
			return fabriclayout.EntryOwnedElsewhere, nil
		case local.done:
			return fabriclayout.EntryEnded, nil
		}
		return "", nil
	}

	for _, entry := range report.Entries {
		if entry.Slug != slug {
			continue
		}
		switch entry.State {
		case fabriclayout.EntryEnded, fabriclayout.EntryOwnedElsewhere:
			return entry.State, nil
		case fabriclayout.EntryStopped:
			return "", stoppedRemoveRefusal(slug, report.Branches)
		}
		return "", nil
	}
	return "", nil
}

// stoppedRemoveRefusal builds the refusal for a stopped entry from the first branch that stops it.
// It returns nil when no branch refuses the removal.
// The entry's own way forward is never used: it can hold the gone branch's text, which names the refused verb.
// A busy records branch of the slug and a busy shared branch stop nothing here, as the reconcile judges them.
func stoppedRemoveRefusal(slug string, branches []fabriclayout.BranchOutcome) error {
	for _, branch := range branches {
		if !stopsRemoval(branch.State) {
			continue
		}
		own := branch.Slug == slug
		shared := branch.Repo == sideBolt || (branch.Repo == sideRecords && branch.Prime)
		if !own && !shared {
			continue
		}
		if branch.State == fabriclayout.BranchBusy && ((own && branch.Repo == sideRecords) || shared) {
			continue
		}
		if branch.State == fabriclayout.BranchGone && own {
			continue
		}
		return fmt.Errorf("cannot remove %q: branch %s is %s against origin; %s; then run lym fabric remove %s again", slug, branch.Branch, branch.State, branch.WayForward, slug)
	}
	return nil
}

// stopsRemoval reports whether a branch in this state stops its entry.
func stopsRemoval(state fabriclayout.BranchState) bool {
	switch state {
	case fabriclayout.BranchRewound, fabriclayout.BranchRewritten, fabriclayout.BranchDiverged, fabriclayout.BranchGone,
		fabriclayout.BranchDirty, fabriclayout.BranchBusy, fabriclayout.BranchLive, fabriclayout.BranchAnchorStopped:
		return true
	}
	return false
}

// readLocalReading reads the local board for slug.
// It reports whether the effective owner of the entry is another machine, and whether the entry reads done.
// An unreadable board, or an owner the board cannot resolve, is returned as an error.
func readLocalReading(prime *lymcwd.Location, slug string) (localReading, error) {
	options := pairteardown.HubSeamOptions(prime)
	machine, err := options.Machine()
	if err != nil {
		return localReading{}, err
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return localReading{}, err
	}
	owner, err := owners.Effective(slug, options.ParentOf)
	if err != nil {
		return localReading{}, err
	}
	board, err := boardengine.OpenHub(prime.HubPath)
	if err != nil {
		return localReading{}, err
	}
	task, found, err := board.GetTask(slug)
	if err != nil {
		return localReading{}, err
	}
	return localReading{
		ownedElsewhere: boardengine.OwnedElsewhere(owner, owners.Registry, machine),
		done:           found && task.Status != nil && *task.Status == "done",
	}, nil
}

// reconcileForRemove runs the run-scope origin reconcile of slug from the prime.
// It uses the seams pairteardown builds for a hub and logs each entry of the report's mutation record.
// A hub whose warp or weft repository has no origin remote has nothing to judge against,
// so it reads as an unreachable origin and the local board decides.
// Any other failure to read the remote, such as a config git cannot parse, fails the removal.
// The run scope tears no pair down, so the report never shows the slug's pair already removed.
func reconcileForRemove(prime *lymcwd.Location, td *pairteardown.Teardown, slug string) (fabriclayout.OriginReport, error) {
	recordsRoot, err := fabricengine.RecordsRepoRoot(prime)
	if err != nil {
		return fabriclayout.OriginReport{}, err
	}
	for _, repoPath := range []string{prime.WorktreePath(), recordsRoot} {
		_, err := gitrepo.New(repoPath).RemoteURL("origin")
		if errors.Is(err, gitrepo.ErrRemoteNotConfigured) {
			logger.Info("fabriccli: no origin remote to reconcile against", "slug", slug, "repo", repoPath, "cause", err)
			return fabriclayout.OriginReport{Unreachable: true}, nil
		}
		if err != nil {
			return fabriclayout.OriginReport{}, fmt.Errorf("read the origin remote of %s to reconcile %s against origin: %w", repoPath, slug, err)
		}
	}

	report, err := fabricengine.ReconcileOrigin(prime, fabriclayout.ReconcileScope{Run: slug}, td.OriginSeams(pairteardown.HubSeamOptions(prime)), fabricengine.ReconcileOptions{})
	for _, mutation := range report.Mutations.Entries() {
		logger.Info("fabriccli: origin reconcile mutation", "slug", slug, "kind", string(mutation.Kind), "target", mutation.Target, "detail", mutation.Detail)
	}
	return report, err
}
