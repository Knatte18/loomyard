// reflog.go reads a remote-tracking ref's reflog and judges whether origin rewound or rewrote a pushed branch.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// trackingReflog returns the values of the remote-tracking ref trackingRef in repoDir, newest last.
// The values start at the entry of the last push lym recorded, and include that entry.
// A reflog holding no push entry, as for a branch this machine never pushed, returns every value it holds.
func trackingReflog(repo *gitrepo.Repo, repoDir, trackingRef string) ([]string, error) {
	_, found, err := repo.RefObject(trackingRef)
	if err != nil {
		return nil, fmt.Errorf("look up %s in %s: %w", trackingRef, repoDir, err)
	}
	if !found {
		return nil, nil
	}
	reflog, err := repo.Reflog(trackingRef)
	if err != nil {
		return nil, fmt.Errorf("read the reflog of %s in %s: %w", trackingRef, repoDir, err)
	}
	entries := make([]fabriccore.TrackingEntry, len(reflog))
	for i, entry := range reflog {
		entries[i] = fabriccore.TrackingEntry{Value: entry.Value, Subject: entry.Subject}
	}
	return fabriccore.TrackingValues(entries, gitrepo.PushReflogSubject), nil
}

// classifyRewrite judges how originHead, origin's head of a branch, relates in repo to the branch's tracking ref values.
// earlier holds those values, and localTip is the local tip of the same branch.
// dropped lists the commits a rewind left out of originHead that localTip holds.
func classifyRewrite(repo *gitrepo.Repo, localTip, originHead string, earlier []string) (kind fabriccore.RewriteKind, dropped []string, err error) {
	relation := func(a, b string) (aInB, bInA bool, err error) {
		counts, err := repo.AheadBehind(a, b)
		return counts.Ahead == 0, counts.Behind == 0, err
	}
	return fabriccore.ClassifyRewrite(localTip, originHead, earlier, relation, repo.IsAncestor, repo.CommitsNotIn)
}
