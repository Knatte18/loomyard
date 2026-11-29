// teardownlock_test.go tests when a detached push yields to a teardown and how a held teardown lock is refused.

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
		{"NothingRead", fabriccore.DetachedPushFacts{}, ""},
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

	refusals := []struct {
		name string
		try  bool
		want string
	}{
		{"OneTry", true, `the teardown lock of the pair "pair" is held by a push or another removal`},
		{"AfterTheWait", false, "a push or removal of the pair \"pair\" is still running or waiting under a pause; " +
			"re-run it once it finishes or the pause is resumed, " +
			"or end the stuck push or teardown child, whose pid `lym tender status` lists under the pair's owner"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.TeardownLockRefusal("pair", tt.try, "re-run it"); got != tt.want {
				t.Errorf("TeardownLockRefusal(pair, %v) = %q; want %q", tt.try, got, tt.want)
			}
		})
	}
}
