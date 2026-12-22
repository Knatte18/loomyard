// remove.go implements the removal behind `lym fabric remove`, which reconciles the slug's run against origin.
// It turns the reconcile report into a verdict, and the verdict picks between a local removal and the ordinary one.

package fabriccli

import (
	"context"
	"errors"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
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

	facts := fabriccore.RemoveRequestFacts{Slug: slug, Remote: remote, QuietWait: pairteardown.RemoveQuietWait, Gone: gone}
	choice := fabriccore.RemoveRequest(facts)
	// A gone worktree is reconciled with nothing, which reads as an unreachable origin.
	report := fabriclayout.OriginReport{Unreachable: true}
	if choice.Step == fabriccore.RemoveRequestReconcile {
		report, err = r.reconcile(slug)
		facts.Last, facts.Unreachable, facts.ReadErr = choice.Step, report.Unreachable, err
		choice = fabriccore.RemoveRequest(facts)
	}

	var local localReading
	if choice.Step == fabriccore.RemoveRequestLocalReading {
		local, err = r.local(slug)
		facts.Last, facts.ReadErr = choice.Step, err
		choice = fabriccore.RemoveRequest(facts)
	}
	if choice.Refusal != nil {
		return pairteardown.Result{}, choice.Refusal
	}

	verdict, err := removeVerdict(report, slug, local)
	if err != nil {
		return pairteardown.Result{}, err
	}
	facts.Last, facts.Verdict = choice.Step, verdict
	choice = fabriccore.RemoveRequest(facts)

	res, err := r.teardown(ctx, pairteardown.Request{
		Slug:            slug,
		Force:           force,
		Remote:          choice.Remote,
		Local:           choice.Local,
		Verdict:         choice.Verdict,
		QuietWait:       choice.QuietWait,
		RefuseWhenBusy:  choice.RefuseWhenBusy,
		QuietAtQuestion: choice.QuietAtQuestion,
	})
	if choice.RemoteSkippedReason != "" {
		res.Removal.RemoteSkippedReason = choice.RemoteSkippedReason
	}
	facts.Last, facts.PairNotFound = choice.Step, errors.Is(err, fabricengine.ErrPairNotFound)
	if fabriccore.RemoveRequest(facts).Step == fabriccore.RemoveRequestSettle {
		return r.settleGonePair(slug, err)
	}
	return res, err
}

// settleGonePair settles the unfinished teardown of slug, of whose pair nothing remains.
// A pending record names this removal as its re-run while nothing is left for the removal itself to do.
// notFound is the removal's refusal, returned unchanged when no record is settled.
func (r remover) settleGonePair(slug string, notFound error) (pairteardown.Result, error) {
	facts := fabriccore.RemoveRequestFacts{Last: fabriccore.RemoveRequestTeardown, Slug: slug, Remote: true, PairNotFound: true}
	choice := fabriccore.RemoveRequest(facts)
	removal, settled, err := r.settle(slug, choice.Rerun)
	facts.Last, facts.Settled, facts.ReadErr = choice.Step, settled, err
	choice = fabriccore.RemoveRequest(facts)
	if choice.Refusal != nil {
		// The result still carries what the failed settling changed.
		return pairteardown.Result{Removal: removal}, choice.Refusal
	}
	if choice.Step == fabriccore.RemoveRequestReturn {
		return pairteardown.Result{}, notFound
	}
	return pairteardown.Result{Removal: removal}, nil
}

// removeVerdict returns the verdict on the slug's entry from a reconcile report and the local reading, or the refusal.
// The empty verdict is the ordinary removal.
func removeVerdict(report fabriclayout.OriginReport, slug string, local localReading) (verdict fabriclayout.EntryState, refusal error) {
	state, text := fabriccore.RemoveVerdict(fabriccore.RemoveVerdictFacts{
		Slug: slug, Report: report, OwnedElsewhere: local.ownedElsewhere, Done: local.done,
	})
	if text != "" {
		return "", errors.New(text)
	}
	return fabriclayout.EntryState(state), nil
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
		_, readErr := gitrepo.New(repoPath).RemoteURL("origin")
		unreachable, refusal := fabriccore.RemoveOrigin(fabriccore.RemoveOriginFacts{
			Slug: slug, RepoPath: repoPath, ReadErr: readErr, NotConfigured: errors.Is(readErr, gitrepo.ErrRemoteNotConfigured),
		})
		if refusal != nil {
			return fabriclayout.OriginReport{}, refusal
		}
		if unreachable {
			logger.Info("fabriccli: no origin remote to reconcile against", "slug", slug, "repo", repoPath, "cause", readErr)
			return fabriclayout.OriginReport{Unreachable: true}, nil
		}
	}

	report, err := fabricengine.ReconcileOrigin(prime, fabriclayout.ReconcileScope{Run: slug}, td.OriginSeams(pairteardown.HubSeamOptions(prime)), fabricengine.ReconcileOptions{})
	for _, mutation := range report.Mutations.Entries() {
		logger.Info("fabriccli: origin reconcile mutation", "slug", slug, "kind", string(mutation.Kind), "target", mutation.Target, "detail", mutation.Detail)
	}
	return report, err
}
