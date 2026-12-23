// teardownlock_test.go tests when a detached push yields to a pause, a teardown or a gone worktree.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTeardownLockRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		paused  = "fabricengine: a pause covers the push; exiting with the commits left local"
		removal = "fabricengine: the pair is being removed; its push is not run"
		gone    = "fabricengine: a worktree of the push is gone; its push is not run"
	)
	skips := []struct {
		name  string
		facts fabriccore.DetachedPushFacts
		want  string
	}{
		{"CoveredChild", fabriccore.DetachedPushFacts{PauseCovers: true, TeardownSlugSet: true}, paused},
		{"ParentLockedChildIgnoresThePause", fabriccore.DetachedPushFacts{ParentLocked: true, PauseCovers: true}, ""},
		{"PauseComesBeforeTheLock", fabriccore.DetachedPushFacts{PauseCovers: true, TeardownSlugSet: true, LockTried: true}, paused},
		{"LockNotYetTried", fabriccore.DetachedPushFacts{TeardownSlugSet: true}, ""},
		{"LockHeldByARemoval", fabriccore.DetachedPushFacts{TeardownSlugSet: true, LockTried: true}, removal},
		{"LockWon", fabriccore.DetachedPushFacts{TeardownSlugSet: true, LockTried: true, LockWon: true}, ""},
		{"LockComesBeforeThePaths",
			fabriccore.DetachedPushFacts{TeardownSlugSet: true, LockTried: true, PathsRead: true, PathIsDir: []bool{false}}, removal},
		{"PathsNotYetRead", fabriccore.DetachedPushFacts{PathIsDir: []bool{false}}, ""},
		{"EveryWorktreeThere", fabriccore.DetachedPushFacts{PathsRead: true, PathIsDir: []bool{true, true}}, ""},
		{"AWorktreeGone", fabriccore.DetachedPushFacts{PathsRead: true, PathIsDir: []bool{true, false}}, gone},
	}
	for _, tt := range skips {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.DetachedPushSkip(tt.facts); got != tt.want {
				t.Errorf("DetachedPushSkip(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
		})
	}
}
