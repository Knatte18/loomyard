// rescue.go pushes the local tip of a pair's branch to a rescue branch on origin, beside the branch itself.

package fabricengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrRescueMoved is wrapped by the error of a push origin rejected onto a named rescue branch:
// the local tip no longer descends from the rescue branch's tip, so a new rescue branch has to carry it.
var ErrRescueMoved = errors.New("fabricengine: the rescue branch is not behind the local tip")

// ErrRescueDeferred is wrapped by the error of a rescue push that waits on something passing:
// an origin that cannot be reached, a push its context ended, or a teardown lock another holder keeps.
var ErrRescueDeferred = errors.New("fabricengine: the rescue push is deferred")

// PushRescue pushes the tip of the pair l's branch on the repository side repo to a rescue branch on origin.
// slug names the pair's run, and repo is fabriclayout.RepoCode or fabriclayout.RepoRecords.
// It holds the slug's teardown lock shared, and returns an error wrapping ErrPairPushRunning when a removal holds it.
// name is the rescue branch to keep current; an empty name opens a new one, named from the branch and now.
// The push moves the rescue branch alone, fast-forward only: it never forces and never moves the pair's branch.
// A code worktree a detach marker holds rescues the marked branch's name with its HEAD.
// A rejected push returns an error wrapping ErrRescueMoved.
// A code tip that would publish a secret file is not pushed, and returns an error wrapping ErrSecretFile.
// The push goes through the network gate ctx carries, ahead of the process's installed gate, and ends with ctx.
func PushRescue(ctx context.Context, l *lymcwd.Location, slug, repo, name string, now time.Time) (fabriclayout.Rescue, error) {
	release, acquired, err := acquireTeardownShared(l.HubPath, slug, 0)
	if err != nil {
		return fabriclayout.Rescue{}, err
	}
	if !acquired {
		return fabriclayout.Rescue{}, fmt.Errorf("%w: the pair %q: %w", ErrRescueDeferred, slug, ErrPairPushRunning)
	}
	defer release()
	reader := newSnapshotReader(l.HubPath, nil)
	reader.network = ctx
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
	if repo == fabriclayout.RepoCode {
		if err := refuseSecretFiles(store, dir, tip); err != nil {
			return fabriclayout.Rescue{}, err
		}
	}
	ns, err := originNamespaceAt(store, dir)
	if err != nil {
		return fabriclayout.Rescue{}, err
	}
	if name == "" {
		name = fabriclayout.RescueBranchName(branch, now)
	}
	if err := store.PushCommit(originRemoteName, tip, name, ns); err != nil {
		if errors.Is(err, gitrepo.ErrPushRejected) {
			return fabriclayout.Rescue{}, fmt.Errorf("%w: %s: %w", ErrRescueMoved, name, err)
		}
		if gitexec.IsTransportFailure(err) || callEnded(err) {
			err = fmt.Errorf("%w: %w", ErrRescueDeferred, err)
		}
		return fabriclayout.Rescue{}, fmt.Errorf("fabricengine: push the tip of %s to the rescue branch %s: %w", branch, name, err)
	}
	rescue := fabriclayout.Rescue{Repo: repo, Branch: branch, Name: name, Tip: tip}
	if ref := ns.Branch(name); ref != (gitrepo.RefNamespace{}).Branch(name) {
		rescue.Ref = ref
	}
	return rescue, nil
}

// rescuedBranch returns the name of the branch of the pair l on the side repo, checked out at dir.
// The code side answers the branch a detach marker holds, when one stands.
func rescuedBranch(reader *snapshotReader, l *lymcwd.Location, repo, dir string) (string, error) {
	if repo == fabriclayout.RepoCode {
		marked, stands, err := ReadDetachMarker(l)
		if err != nil {
			return "", err
		}
		if stands {
			return marked, nil
		}
	}
	branch, err := reader.checkedOutBranch(dir)
	if err != nil {
		return "", fmt.Errorf("fabricengine: read the branch of %s: %w", dir, err)
	}
	return branch, nil
}
