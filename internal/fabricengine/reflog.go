// reflog.go reads a remote-tracking ref's reflog and judges what origin did to a branch this machine pushed or fetched.
// It reports which local commits origin already holds, and whether origin rewound or rewrote the branch.

package fabricengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// trackingReflog returns the values of the remote-tracking ref trackingRef in repoDir, newest last.
// The values start at the entry of the last push lym recorded, and include that entry.
// A reflog holding no push entry, as for a branch this machine never pushed, returns every value it holds.
// A ref with no reflog returns none.
func trackingReflog(repoDir, trackingRef string) ([]string, error) {
	existing, err := gitexec.Run([]string{"for-each-ref", "--format=%(objectname)", trackingRef}, repoDir)
	if err != nil {
		return nil, fmt.Errorf("look up %s in %s: %w", trackingRef, repoDir, err)
	}
	if strings.TrimSpace(existing) == "" {
		return nil, nil
	}
	listing, err := gitexec.Run([]string{"reflog", "show", "--format=%H%x09%gs", trackingRef}, repoDir)
	if err != nil {
		return nil, fmt.Errorf("read the reflog of %s in %s: %w", trackingRef, repoDir, err)
	}
	return fabriccore.TrackingValues(listing, gitrepo.PushReflogSubject), nil
}

// classifyRewrite judges how origin's head relates to the earlier values of the tracking ref in repo.
// localTip is the local tip of the same branch.
func classifyRewrite(repo *gitrepo.Repo, localTip, originHead string, earlier []string) (kind fabriccore.RewriteKind, dropped []string, err error) {
	return fabriccore.ClassifyRewrite(localTip, originHead, earlier, repo.IsAncestor, repo.CommitsNotIn)
}
