// snapshotpushowed.go holds the snapshot reader's local reads that judge whether a worktree still owes origin a push,
// and the exported reads built on them;
// none makes a network call.

package fabricengine

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// branchQuestion is the ancestry answer a caller needs of a branch against its tracking ref.
type branchQuestion int

const (
	askAhead branchQuestion = iota
	askHeld
	askCeiling
)

// localBranch is the checked-out branch of one worktree against its tracking ref, as last fetched.
type localBranch struct {
	fabriccore.BranchReading
	repo        *gitrepo.Repo
	upstreamTip string
}

// localBranch reads the checked-out branch of the worktree at path against its tracking ref.
// A code worktree with a detach marker is read at the marker's branch, whatever its HEAD holds.
// It reads only the ancestry answer question asks for, and only of a tracked upstream.
// ceiling is the commit askCeiling asks about, and empty for the other questions.
func (r *snapshotReader) localBranch(path string, question branchQuestion, ceiling string) (localBranch, error) {
	branch := localBranch{repo: r.repo(path)}
	branch.Upstream, branch.Ceiling = fabriccore.PushUpstreamNone, ceiling
	l, marked, stands, err := markedWorktree(path)
	if err != nil {
		return localBranch{}, err
	}
	var tip, upstreamTip string
	if stands {
		tip, err = markedBranchTip(r, l, marked)
	} else {
		tip, err = r.headCommit(path)
	}
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return branch, nil
	}
	if err != nil {
		return localBranch{}, fmt.Errorf("fabricengine: read the tip of %s: %w", path, err)
	}
	branch.Tip = tip
	if stands {
		// The upstream ref is named even when it is pruned, which reading the ref then tells.
		var ref string
		ref, err = branch.repo.BranchUpstreamRef(marked)
		switch {
		case err != nil:
		case ref == "":
			err = gitrepo.ErrNoUpstream
		default:
			upstreamTip, err = branch.repo.RefSHA(ref)
		}
	} else {
		upstreamTip, err = branch.repo.UpstreamSHA()
	}
	var upstreamErr error
	branch.Upstream, upstreamErr = upstreamStateOf(err)
	if upstreamErr != nil {
		return localBranch{}, fmt.Errorf("fabricengine: read the upstream of %s: %w", path, upstreamErr)
	}
	if branch.Upstream != fabriccore.PushUpstreamTracked {
		return branch, nil
	}
	branch.upstreamTip = upstreamTip

	switch question {
	case askAhead:
		var notOnOrigin []string
		notOnOrigin, err = branch.repo.CommitsNotIn(branch.Tip, branch.upstreamTip)
		branch.LacksCommit = len(notOnOrigin) > 0
	case askHeld:
		branch.HoldsTip, err = branch.repo.IsAncestor(branch.Tip, branch.upstreamTip)
	case askCeiling:
		var onOrigin bool
		onOrigin, err = branch.repo.IsAncestor(ceiling, branch.upstreamTip)
		branch.LacksCeiling = !onOrigin
	}
	if err != nil {
		return localBranch{}, err
	}
	return branch, nil
}

// upstreamStateOf maps the error of reading a branch's upstream tip to the upstream's state;
// any other error is returned as readErr.
func upstreamStateOf(err error) (state fabriccore.PushUpstream, readErr error) {
	switch {
	case err == nil:
		return fabriccore.PushUpstreamTracked, nil
	case errors.Is(err, gitrepo.ErrNoUpstream):
		return fabriccore.PushUpstreamNone, nil
	case errors.Is(err, gitrepo.ErrRefNotFound):
		return fabriccore.PushUpstreamPruned, nil
	default:
		return "", err
	}
}

// heldCeiling returns the first parent of the held commit hold, the newest commit a push may send while hold is held.
func (r *snapshotReader) heldCeiling(path, hold string) (string, error) {
	parents, err := r.repo(path).CommitParents(hold)
	if err != nil {
		return "", fmt.Errorf("fabricengine: read the held commit %s: %w", hold, err)
	}
	if len(parents) == 0 {
		return "", fmt.Errorf("fabricengine: the held commit %s in %s has no parent to push up to", hold, path)
	}
	return parents[0], nil
}

// checkedOutBranch returns the branch that HEAD of the worktree at dir is on.
func (r *snapshotReader) checkedOutBranch(dir string) (string, error) {
	branch, detached, err := r.headRef(dir)
	if err != nil {
		return "", err
	}
	if detached {
		return "", fmt.Errorf("HEAD of %s is detached, not on a branch", dir)
	}
	return branch, nil
}

// RunCommitsAhead reports whether the worktree l holds commits origin lacks, reading local refs only.
// l is the hub's prime or a task pair's code worktree.
// The prime is ahead when its records branch is, since its code branch is the operator's.
// A records commit held back from every push counts only up to its first parent.
// A review pair is never ahead, since none of its commits ever goes to origin.
func RunCommitsAhead(l *lymcwd.Location) (bool, error) {
	reader := newSnapshotReader(l.HubPath, nil)
	prime, err := IsPrimeWorktree(l)
	if err != nil {
		return false, err
	}
	question, ceiling := askAhead, ""
	if !prime {
		if review, err := IsReviewPair(l.HubPath, l.WorktreeName); err != nil || review {
			return false, err
		}
		hold, held, err := recordsPushCeiling(reader, l.HubPath, l.WorktreeName)
		if err != nil {
			return false, err
		}
		if held {
			question = askCeiling
			if ceiling, err = reader.heldCeiling(RecordsWorktree(l), hold); err != nil {
				return false, err
			}
		}
	}
	records, err := reader.localBranch(RecordsWorktree(l), question, ceiling)
	if err != nil {
		return false, err
	}
	ahead := fabriccore.RunAhead(prime, records.BranchReading, fabriccore.BranchReading{})
	if ahead || prime {
		return ahead, nil
	}
	code, err := reader.localBranch(l.WorktreePath(), askAhead, "")
	if err != nil {
		return false, err
	}
	return fabriccore.RunAhead(prime, records.BranchReading, code.BranchReading), nil
}

// RefusedPushStands reports whether a refused-push record stands for a branch of l.
// Records are keyed by repo side and branch.
// A refused push of the prime's records branch therefore stands for every run whose commits that branch carries.
func RefusedPushStands(l *lymcwd.Location) (bool, error) {
	return refusedPushStands(l, false)
}

// PairRefusalStands reports whether a refused-push record that holds a pair's pusher stands for a branch of the pair l.
// A refusal of a branch origin moved past this machine's tip, rewound or no longer has holds none:
// the pair's tips then go to rescue branches.
func PairRefusalStands(l *lymcwd.Location) (bool, error) {
	return refusedPushStands(l, true)
}

// refusedPushStands reports whether a refused-push record stands for a branch of l.
// With rescued set it leaves out the refusals a rescue branch carries past.
func refusedPushStands(l *lymcwd.Location, rescued bool) (bool, error) {
	reader := newSnapshotReader(l.HubPath, nil)
	recordsBranch, err := reader.checkedOutBranch(RecordsWorktree(l))
	if err != nil {
		return false, fmt.Errorf("fabricengine: read the records branch of %s: %w", l.WorktreePath(), err)
	}
	prime, err := IsPrimeWorktree(l)
	if err != nil {
		return false, err
	}
	codeBranch := ""
	if !prime {
		marked, stands, err := ReadDetachMarker(l)
		if err != nil {
			return false, err
		}
		if codeBranch = marked; !stands {
			codeBranch, err = reader.checkedOutBranch(l.WorktreePath())
			if err != nil {
				return false, fmt.Errorf("fabricengine: read the code branch of %s: %w", l.WorktreePath(), err)
			}
		}
	}
	records, err := ListFailedPushes(l.HubPath)
	if err != nil {
		return false, err
	}
	if rescued {
		records = slices.DeleteFunc(records, func(record fabriclayout.FailedPush) bool { return fabriccore.RescuesPast(record.Class) })
	}
	return fabriccore.RefusedPushStands(records, recordsBranch, codeBranch), nil
}

// TipsOnOrigin reports whether origin's tracking refs hold the local records tip of l.
// For a pair they must also hold its local code tip.
// A branch whose upstream is set and whose tracking ref is absent reads held:
// origin ended it, so it has nothing to push.
// A review pair reads held, since none of its commits ever goes to origin.
func TipsOnOrigin(l *lymcwd.Location) (bool, error) {
	if review, err := IsReviewPair(l.HubPath, l.WorktreeName); err != nil || review {
		return review, err
	}
	reader := newSnapshotReader(l.HubPath, nil)
	records, err := reader.localBranch(RecordsWorktree(l), askHeld, "")
	if err != nil || !fabriccore.BranchHeldOnOrigin(records.BranchReading) {
		return false, err
	}
	prime, err := IsPrimeWorktree(l)
	if err != nil || prime {
		return true, err
	}
	code, err := reader.localBranch(l.WorktreePath(), askHeld, "")
	if err != nil {
		return false, err
	}
	return fabriccore.TipsHeldOnOrigin(prime, records.BranchReading, code.BranchReading), nil
}
