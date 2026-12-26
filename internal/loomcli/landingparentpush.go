// landingparentpush.go reads the tips and the push state of the parent branch a run lands on:
// whether its landing tips are still owed to origin, whether a refused push stands, and that refusal's way forward.
// It also resolves that parent's push target and ledger key.
// The landing's readers of the paths that commits of the task pair hold are built here too.

package loomcli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
)

// parentTipsReader returns the reader of the tips of parentBranch, over the task pair of l.
// The pair is opened at call time.
// When fetch is true, the reader fetches the remotes first.
func parentTipsReader(l *lymcwd.Location, parentBranch string) func(fetch bool) (fabriclayout.ParentTips, error) {
	return func(fetch bool) (fabriclayout.ParentTips, error) {
		f, err := fabricengine.Open(l)
		if err != nil {
			return fabriclayout.ParentTips{}, err
		}
		return f.ReadParentTips(parentBranch, fetch)
	}
}

// changedPathsReader returns the reader of the paths that differ between two commits of the task pair of l.
// The pair is opened at call time.
func changedPathsReader(l *lymcwd.Location) func(from, to string) ([]string, error) {
	return func(from, to string) ([]string, error) {
		f, err := fabricengine.Open(l)
		if err != nil {
			return nil, err
		}
		return f.ChangedPaths(from, to)
	}
}

// pathsAtReader returns the reader of which of the given paths a commit's tree holds, over the task pair of l.
// The pair is opened at call time.
func pathsAtReader(l *lymcwd.Location) func(commit string, paths []string) ([]string, error) {
	return func(commit string, paths []string) ([]string, error) {
		f, err := fabricengine.Open(l)
		if err != nil {
			return nil, err
		}
		return f.PathsAt(commit, paths)
	}
}

// parentAheadByOwed returns the seam that reads the parent branch of the run of l.
// The seam reports whether that branch is ahead of origin by none but landing tips whose push is still owed.
func parentAheadByOwed(l *lymcwd.Location) func() (bool, error) {
	return func() (bool, error) {
		parent, err := landingParentTarget(l)
		if err != nil {
			return false, err
		}
		tips, err := pushledger.OwedTips(l.HubPath, parentLedgerKey(parent))
		if err != nil {
			return false, err
		}
		return fabricengine.AheadByOnly(parent.Location, tips)
	}
}

// parentPushState returns the seam that reads the state of the push the parent branch of the run of l owes.
// A refusal of any class counts for the parent, since a landing cannot reach origin past one.
func parentPushState(l *lymcwd.Location) func() (landingshed.ParentPush, error) {
	return func() (landingshed.ParentPush, error) {
		parent, err := landingParentTarget(l)
		if err != nil {
			return landingshed.ParentPush{}, err
		}
		tips, err := pushledger.OwedTips(l.HubPath, parentLedgerKey(parent))
		if err != nil {
			return landingshed.ParentPush{}, err
		}
		read := runpusher.DecideParentPushRead(parent, tips)
		state := landingshed.ParentPush{Owed: read.Owed}
		if read.AnyRefusal {
			state.Refused, err = fabricengine.RefusedPushStands(parent.Location)
		} else {
			state.Refused, err = runpusher.TargetRefused(parent)
		}
		if err != nil || !state.Refused {
			return state, err
		}
		state.WayForward, err = parentFailedPushWayForward(parent, false)
		return state, err
	}
}

// parentFailedPushWayForward returns the way forward of a failed-push record that stands for the parent target.
// With owed set it reads a record of a push still owed, and otherwise one of a refused push.
// The prime's target reads its code branch's record alone, and a beam pair's also its records branch's.
// It is empty when no such record stands.
func parentFailedPushWayForward(parent runpusher.Target, owed bool) (string, error) {
	codeBranch, err := gitrepo.New(parent.Location.WorktreePath()).CurrentBranch()
	if err != nil {
		return "", fmt.Errorf("read the branch of the parent pair %s: %w", parent.Location.WorktreePath(), err)
	}
	recordsBranch := ""
	if parent.Kind != runpusher.KindLanding {
		if recordsBranch, err = gitrepo.New(fabricengine.RecordsWorktree(parent.Location)).CurrentBranch(); err != nil {
			return "", fmt.Errorf("read the records branch of the parent pair %s: %w", parent.Location.WorktreePath(), err)
		}
	}
	records, err := fabricengine.ListFailedPushes(parent.Location.HubPath)
	if err != nil {
		return "", err
	}
	record, found := runpusher.StandingFailedPush(records, codeBranch, recordsBranch, owed)
	if !found {
		return "", nil
	}
	return fabricengine.FailedPushWayForward(record), nil
}

// errNoParentPair is the failure of a landing step for a run whose hub records no parent pair.
var errNoParentPair = errors.New("loomcli: the hub records no parent pair for this run; way forward: re-create the parent pair, then run `lym loom resume`")

// landingParentTarget returns the pusher target of the parent branch that the run of l lands on.
func landingParentTarget(l *lymcwd.Location) (runpusher.Target, error) {
	prime, err := primeOfHub(l)
	if err != nil {
		return runpusher.Target{}, err
	}
	parent, err := parentPairLocation(l)
	if err != nil {
		return runpusher.Target{}, err
	}
	if parent == nil {
		return runpusher.Target{}, errNoParentPair
	}
	return runpusher.ParentTarget(prime, parent)
}

// parentLedgerKey returns the push ledger key under which the landings of the parent target are recorded.
func parentLedgerKey(parent runpusher.Target) pushledger.Key {
	if parent.Kind == runpusher.KindLanding {
		return pushledger.LandingKey
	}
	return pushledger.RecordsKey(fabricengine.RecordsWorktree(parent.Location))
}
