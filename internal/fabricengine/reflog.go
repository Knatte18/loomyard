// reflog.go reads a remote-tracking ref's reflog and judges what origin did to a branch this machine pushed or fetched.
// It reports which local commits origin already holds, and whether origin rewound or rewrote the branch.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// trackingReflog returns the values of the remote-tracking ref trackingRef in repoDir, newest last.
// The values start at the entry of the last push lym recorded, and include that entry.
// A reflog holding no push entry, as for a branch this machine never pushed, returns every value it holds.
// A ref with no reflog returns none.
// repo is the handle on repoDir.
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

// classifyRewrite judges how origin's head relates to the earlier values of the tracking ref in repo.
// localTip is the local tip of the same branch.
func classifyRewrite(repo *gitrepo.Repo, localTip, originHead string, earlier []string) (kind fabriccore.RewriteKind, dropped []string, err error) {
	relation := func(a, b string) (aInB, bInA bool, err error) {
		counts, err := repo.AheadBehind(a, b)
		return counts.Ahead == 0, counts.Behind == 0, err
	}
	return fabriccore.ClassifyRewrite(localTip, originHead, earlier, relation, repo.IsAncestor, repo.CommitsNotIn)
}
