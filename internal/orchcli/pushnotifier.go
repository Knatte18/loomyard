// pushnotifier.go installs the process-wide route for failed-push notices.
// The route mails each notice to the hub's prime orch, signed as the FABRIC program and carrying the notice's tags.

package orchcli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/preflight"
)

// fabricProgram is the program name a failed-push notice is signed with.
const fabricProgram = "FABRIC"

// InstallPushNotifier installs fabricengine's push notifier for this process,
// so a push the origin refuses reaches the prime orch as creel mail.
// The hub is the one the context's working directory lies in.
// A detached push child starts in the hub's board worktree, which resolves as a worktree root.
// Outside a hub nothing is installed.
// The notifier posts only for that hub,
// and it reports a failure from another hub as not posted.
func InstallPushNotifier(ctx context.Context) {
	location, inHub := hubLocation(ctx)
	if !inHub {
		return
	}
	hubPath := filepath.Clean(location.HubPath)
	fabricengine.InstallPushNotifier(func(failedHubPath string, notice fabriclayout.PushNotice) (bool, error) {
		if !noticeForHub(noticeHubFacts{own: hubPath, named: filepath.Clean(failedHubPath)}) {
			return false, nil
		}
		sender, err := drivableLocation(location)
		if err != nil {
			return false, err
		}
		tags := creelengine.PostTags{Topic: notice.Topic, Run: notice.Run}
		return postNotice(sender, "", fabricProgram, notice.Line, tags, func() (string, bool, error) { return PrimeOrchStrand(sender) })
	})
}

// hubLocation resolves the hub the context's working directory lies in, and reports false outside a hub.
func hubLocation(ctx context.Context) (*lymcwd.Location, bool) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, false
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		location, err = lymcwd.ResolveWorktree(cwd)
	}
	if err != nil || !preflight.BoardLymPresent(location) {
		return nil, false
	}
	return location, true
}

// drivableLocation returns location when a lym verb can run from it.
// Otherwise it returns the first worktree of its hub that a lym verb can run from.
// The board worktree and a records sibling cannot resolve the hub's prime, since that scan reads the code repository.
func drivableLocation(location *lymcwd.Location) (*lymcwd.Location, error) {
	if fabricengine.RequireDrivableWorktree(location) == nil {
		return location, nil
	}
	entries, err := os.ReadDir(location.HubPath)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !drivableEntry(hubEntryFacts{name: entry.Name(), isDir: entry.IsDir()}) {
			continue
		}
		candidate, err := lymcwd.ResolveWorktree(filepath.Join(location.HubPath, entry.Name()))
		if err == nil && fabricengine.RequireDrivableWorktree(candidate) == nil {
			return candidate, nil
		}
	}
	return nil, fmt.Errorf("orch: the hub at %s has no worktree to resolve its prime from; way forward: run lym from a worktree of the hub", location.HubPath)
}
