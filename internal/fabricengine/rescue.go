// rescue.go pushes the local tip of a pair's branch to a rescue branch on origin, beside the branch itself.

package fabricengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrRescueMoved is wrapped by the error of a push origin rejected onto a named rescue branch:
// the local tip no longer descends from the rescue branch's tip, so a new rescue branch has to carry it.
var ErrRescueMoved = errors.New("fabricengine: the rescue branch is not behind the local tip")

// ErrRescueDeferred is wrapped by the error of a rescue push that waits on something passing:
// an origin that cannot be reached, or a teardown lock another holder keeps.
var ErrRescueDeferred = errors.New("fabricengine: the rescue push is deferred")

// PushRescue pushes the tip of the pair l's branch on the repository side repo to a rescue branch on origin.
// slug names the pair's run, and repo is fabriclayout.RepoCode or fabriclayout.RepoRecords.
// It holds the slug's teardown lock shared, and returns an error wrapping ErrPairPushRunning when a removal holds it.
// name is the rescue branch to keep current; an empty name opens a new one, named from the branch and now.
// The push moves the rescue branch alone, fast-forward only: it never forces and never moves the pair's branch.
// A code worktree a detach marker holds rescues the marked branch's name with its HEAD.
// A rejected push returns an error wrapping ErrRescueMoved.
func PushRescue(l *lymcwd.Location, slug, repo, name string, now time.Time) (fabriclayout.Rescue, error) {
	release, acquired, err := acquireTeardownShared(l.HubPath, slug, 0)
	if err != nil {
		return fabriclayout.Rescue{}, err
	}
	if fabriccore.RescueChoice(fabriccore.RescueFacts{LockTaken: acquired}).Defer {
		return fabriclayout.Rescue{}, fmt.Errorf("%w: the pair %q: %w", ErrRescueDeferred, slug, ErrPairPushRunning)
	}
	defer release()
	reader := newSnapshotReader(l.HubPath, nil)
	dir := l.WorktreePath()
	if repo == fabriclayout.RepoRecords {
		dir = RecordsWorktree(l)
	}
	branch, err := rescuedBranch(reader, l, repo, dir)
	if err != nil {
		return fabriclayout.Rescue{}, err
	}
	store := reader.repo(dir)
	tip, err := store.CurrentSHA()
	if err != nil {
		return fabriclayout.Rescue{}, fmt.Errorf("fabricengine: read the tip of %s: %w", dir, err)
	}
	ns, err := originNamespaceAt(store, dir)
	if err != nil {
		return fabriclayout.Rescue{}, err
	}
	name = fabriccore.RescueChoice(fabriccore.RescueFacts{LockTaken: true, Name: name, Branch: branch, Now: now}).Name
	if err := store.PushCommit(originRemoteName, tip, name, ns); err != nil {
		answer := fabriccore.RescueChoice(fabriccore.RescueFacts{
			LockTaken:        true,
			PushRejected:     errors.Is(err, gitrepo.ErrPushRejected),
			TransportFailure: gitexec.IsTransportFailure(err),
		})
		if answer.Moved {
			return fabriclayout.Rescue{}, fmt.Errorf("%w: %s: %w", ErrRescueMoved, name, err)
		}
		if answer.Defer {
			err = fmt.Errorf("%w: %w", ErrRescueDeferred, err)
		}
		return fabriclayout.Rescue{}, fmt.Errorf("fabricengine: push the tip of %s to the rescue branch %s: %w", branch, name, err)
	}
	ref := fabriccore.RescueChoice(fabriccore.RescueFacts{
		LockTaken:     true,
		NamespacedRef: ns.Branch(name),
		PlainRef:      (gitrepo.RefNamespace{}).Branch(name),
	}).Ref
	return fabriclayout.Rescue{Repo: repo, Branch: branch, Name: name, Tip: tip, Ref: ref}, nil
}

// rescuedBranch returns the name of the branch of the pair l on the side repo, checked out at dir.
// The code side answers the branch a detach marker holds, when one stands.
func rescuedBranch(reader *snapshotReader, l *lymcwd.Location, repo, dir string) (string, error) {
	codeSide := repo == fabriclayout.RepoCode
	var marker, checkedOut string
	var marked, stands bool
	var err error
	if codeSide {
		if marker, stands, err = ReadDetachMarker(l); err != nil {
			return "", err
		}
		marked = true
	}
	if !stands {
		if checkedOut, err = reader.checkedOutBranch(dir); err != nil {
			return "", fmt.Errorf("fabricengine: read the branch of %s: %w", dir, err)
		}
	}
	return fabriccore.RescuedBranch(codeSide, marked, stands, marker, checkedOut), nil
}
