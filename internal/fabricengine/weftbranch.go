// weftbranch.go implements resolveWeftBranch, the one place a verb decides where a pair's weft branch comes from.
// The order is fixed: the local branch, else the branch on origin adopted as a local tracking branch, else none.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// resolveWeftBranch finds weftBranch for a verb about to use it.
// A local branch returns exists=true, fromOrigin=false.
// Otherwise, with consultOrigin set and an origin remote, the branch is fetched into a local tracking branch.
// That records KindBranchCreated on rec, and it returns exists=true, fromOrigin=true.
// Otherwise it returns exists=false and the caller forks.
// A failed probe, fetch or branch creation returns an error naming origin and the branch, never exists=false.
// readOrigin runs each of the probe and the fetch, so the caller decides whether a failed one runs again.
func resolveWeftBranch(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, weftBranch string, consultOrigin bool, readOrigin func(side string, read func() error) error) (exists bool, fromOrigin bool, err error) {
	if weftBranchExists(reader, l, weftBranch) {
		return true, false, nil
	}
	if !consultOrigin {
		return false, false, nil
	}

	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return false, false, fmt.Errorf("resolve weft branch %q: resolve weft repo: %w", weftBranch, err)
	}
	weft := reader.repo(weftRepoRoot)
	if _, urlErr := weft.RemoteURL(originRemoteName); urlErr != nil {
		return false, false, nil
	}

	var tip string
	if err := readOrigin("weft", func() error {
		var err error
		tip, err = remoteHeadTip(weft, weftRepoRoot, weftBranch)
		return err
	}); err != nil {
		return false, false, err
	}
	if tip == "" {
		return false, false, nil
	}

	ns, err := originNamespaceAt(reader.repo(weftRepoRoot), weftRepoRoot)
	if err != nil {
		return false, false, err
	}
	trackingRef := originRemoteName + "/" + weftBranch
	if err := readOrigin("weft", func() error {
		_, err := weft.FetchWithArgs("--no-tags", originRemoteName, ns.Branch(weftBranch)+":refs/remotes/"+trackingRef)
		return err
	}); err != nil {
		return false, false, fmt.Errorf("fetch weft branch %q from %q: %w", weftBranch, originRemoteName, err)
	}
	if err := weft.CreateTrackingBranch(weftBranch, trackingRef); err != nil {
		return false, false, fmt.Errorf("create weft branch %q tracking %q: %w", weftBranch, trackingRef, err)
	}
	rec.AppendRef(fabriclayout.KindBranchCreated, weftBranch, refDetail("records", weftRepoRoot, originRemoteName))
	return true, true, nil
}

func readOriginOnce(_ string, read func() error) error {
	return read()
}
