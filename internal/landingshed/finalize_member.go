// finalize_member.go judges whether a landing batch may land one queued run, from reads over that run's own seams.

package landingshed

import (
	"context"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pullrequest"
)

// memberFacts is what has been read about one queued run to decide whether a batch may land it.
// A field not yet read holds its zero value, which is never a reason to leave the run out.
type memberFacts struct {
	slug        string
	fixerChange bool
	// origin is the report of the run's origin reconcile.
	origin          fabriclayout.OriginReport
	parentElsewhere bool
	landBlockers    int
	ownedElsewhere  bool
	needsGitHub     bool
	pullRequest     PullRequestDecision
}

// memberMayLand reports whether a batch may land the run the facts describe.
// It may not land a run that holds a fixer change, or whose origin is unreachable.
// Nor one with an entry that ended, stopped or is owned by another machine, or a task branch behind origin.
// Nor one whose parent or own run another machine owns, whose landing is blocked, or whose landing goes through GitHub.
// A pull request decision that halts leaves the run out too.
func memberMayLand(facts memberFacts) bool {
	if facts.fixerChange || facts.origin.Unreachable {
		return false
	}
	for _, entry := range facts.origin.Entries {
		switch entry.State {
		case fabriclayout.EntryEnded, fabriclayout.EntryStopped, fabriclayout.EntryOwnedElsewhere:
			return false
		}
	}
	// A task branch behind origin would be fast-forwarded by the run's own reconcile first.
	for _, branch := range facts.origin.Branches {
		if branch.Slug == facts.slug && branch.Repo == fabriclayout.RepoCode && branch.State == fabriclayout.BranchFastForward {
			return false
		}
	}
	if facts.parentElsewhere || facts.landBlockers > 0 || facts.ownedElsewhere || facts.needsGitHub {
		return false
	}
	return !facts.pullRequest.Open && facts.pullRequest.Halt == ""
}

// judgeMember reports whether the caller may land member's run, from reads over that run's own seams alone.
// The reads run in a fixed order and end at the first fact that leaves the run out,
// so no later seam is called for such a run.
// A failed read is returned as the error, with false.
func (fz *Finalize) judgeMember(ctx context.Context, member batchMember) (bool, error) {
	deps := member.deps
	run := &Finalize{deps: deps}
	facts := memberFacts{slug: member.entry.Slug}
	reads := []func() error{
		func() (err error) {
			facts.fixerChange, err = run.holdsFixerChange()
			return err
		},
		func() (err error) {
			if deps.Reconcile != nil {
				facts.origin, err = reconcileReport(ctx, finalizeName, deps.Reconcile)
			}
			return err
		},
		func() error {
			if deps.ParentOwner == nil {
				return nil
			}
			parent, err := deps.ParentOwner()
			facts.parentElsewhere = !parent.Here
			return err
		},
		func() error {
			if deps.LandBlockers == nil {
				return nil
			}
			blockers, err := deps.LandBlockers()
			facts.landBlockers = len(blockers)
			return err
		},
		func() (err error) {
			if deps.OwnedElsewhere != nil && !deps.PushSkipped {
				_, _, facts.ownedElsewhere, err = deps.OwnedElsewhere()
			}
			return err
		},
		func() (err error) {
			facts.needsGitHub, err = run.needsGitHubOnDisk()
			return err
		},
		func() (err error) {
			facts.pullRequest, err = run.memberPullRequest(ctx)
			return err
		},
	}
	for _, read := range reads {
		if err := read(); err != nil {
			return false, err
		}
		if !memberMayLand(facts) {
			return false, nil
		}
	}
	return true, nil
}

// memberPullRequest decides whether the run's landing goes through a pull request.
// The decision includes GitHub's rules for the parent branch.
// With no mode seam wired it decides on none.
func (fz *Finalize) memberPullRequest(ctx context.Context) (PullRequestDecision, error) {
	pr := fz.deps.PullRequest
	if pr.Mode == nil {
		return PullRequestDecision{}, nil
	}
	mode, err := pr.Mode()
	if err != nil {
		return PullRequestDecision{}, err
	}
	origin, err := pr.Origin()
	if err != nil {
		return PullRequestDecision{}, err
	}
	hasCommits, err := pr.TaskHasCommits()
	if err != nil {
		return PullRequestDecision{}, err
	}
	_, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil {
		return PullRequestDecision{}, err
	}
	beam := NotABeam
	if pr.BeamRecord != nil {
		beam = BeamWithoutPullRequest
	}
	return resolveWithParentRule(ctx, finalizeName, fz.deps, mode, beam, origin, hasCommits, found)
}
