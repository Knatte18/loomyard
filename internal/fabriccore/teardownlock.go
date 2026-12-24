// teardownlock.go holds the rules of a pair's teardown lock:
// when a detached push yields to it and how a refusal for a held lock reads.

package fabriccore

import (
	"fmt"
	"slices"
)

// DetachedPushFacts is what a detached push child has read before it pushes.
// Each fact is read only once the earlier ones skip nothing,
// and an unread one skips nothing.
type DetachedPushFacts struct {
	// ParentLocked reports that the pair's parent lock was held when the child was spawned.
	ParentLocked bool
	// PauseCovers reports that a pause covers the push.
	PauseCovers bool
	// TeardownSlugSet reports that the child names a teardown lock to hold.
	TeardownSlugSet bool
	// LockTried reports that the teardown lock was tried shared, and LockWon that it was taken.
	LockTried bool
	LockWon   bool
	// PathsRead reports that the worktree paths given to the child were read.
	PathsRead bool
	// PathIsDir reports, per given path read so far, whether it is still a directory.
	PathIsDir []bool
}

// DetachedPushSkip returns why a detached push child exits with nothing pushed, or "" to push.
// The reason is the line the child logs.
// A pause that covers a child spawned without its pair's parent lock is judged first.
// A removal holding the teardown lock is judged second, and a gone worktree last.
func DetachedPushSkip(facts DetachedPushFacts) string {
	switch {
	case !facts.ParentLocked && facts.PauseCovers:
		return "fabricengine: a pause covers the push; exiting with the commits left local"
	case facts.TeardownSlugSet && facts.LockTried && !facts.LockWon:
		return "fabricengine: the pair is being removed; its push is not run"
	case facts.PathsRead && slices.Contains(facts.PathIsDir, false):
		return "fabricengine: a worktree of the push is gone; its push is not run"
	}
	return ""
}

// TeardownLockRefusal words the refusal for a teardown lock of slug that another holder kept.
// With try set it reports the one attempt that was made.
// Otherwise it reports a wait that ran out and names rerun, the re-run of the caller's command.
func TeardownLockRefusal(slug string, try bool, rerun string) string {
	if try {
		return fmt.Sprintf("the teardown lock of the pair %q is held by a push or another removal", slug)
	}
	return fmt.Sprintf("a push or removal of the pair %q is still running or waiting under a pause; %s once it finishes or the pause is resumed, or end the stuck push or teardown child, whose pid `lym tender status` lists under the pair's owner", slug, rerun)
}
