// teardownpush.go starts the pushers of a resumed run and fills the push and level halves of the Worktree-Teardown row.

package battencli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
)

// startRunPushers starts the pusher of the prime and, when the pair of slug stands here, the pair's, each through start.
// A review pair gets none.
// A failed read or start only warns, since the next commit, tick or resume starts the pusher again.
func startRunPushers(location *lymcwd.Location, slug string, locateTask func() (*lymcwd.Location, error), start func(runpusher.Target) (bool, error)) {
	restartPusher(location, "", start)
	present, err := taskWorktreePresent(location, slug)
	if err != nil {
		logger.Warn("battencli: whether the pair stands is unreadable, so its pusher is not started; the next commit, tick or resume starts one", "slug", slug, "error", err)
		return
	}
	if !present {
		return
	}
	// The board and the run record answer for a review pair whose add was killed before its own record was written.
	review, err := pairteardown.IsReview(location, slug)
	if err != nil {
		logger.Warn("battencli: whether the pair reviews a branch is unreadable, so its pusher is not started; the next commit, tick or resume starts one", "slug", slug, "error", err)
		return
	}
	if review {
		return
	}
	taskLocation, err := locateTask()
	if err != nil {
		logger.Warn("battencli: locate the pair to start its pusher failed; the next commit, tick or resume starts one", "slug", slug, "error", err)
		return
	}
	restartPusher(taskLocation, slug, start)
}

// teardownPushSeams returns the Push and Level halves of the Worktree-Teardown row for the pair of slug.
// Push marks the pair's push as wanted now and starts or wakes its pusher through start, without waiting for it.
// Level reads whether origin holds the pair's tips and no landing of it is still owed.
// A review pair pushes nothing and, with pushes on, never reads level, with no network read,
// so the row ends with the pair standing for the dobby, which judges whether what it reviews still stands.
// A pair already gone pushes nothing and reads level.
// With git or pushes off, as syncOptions reports, nothing is pushed and the pair reads level,
// so the row removes the pair as it does with no pusher.
func teardownPushSeams(location *lymcwd.Location, slug string, locateTask func() (*lymcwd.Location, error), syncOptions func() fabricengine.SyncOptions, start func(runpusher.Target) (bool, error)) (push func(context.Context) error, level func() (bool, error)) {
	pushesOff := func() bool {
		options := syncOptions()
		return options.SkipGit || options.SkipPush
	}
	push = func(context.Context) error {
		if pushesOff() {
			return nil
		}
		present, err := taskWorktreePresent(location, slug)
		if err != nil || !present {
			return err
		}
		if review, err := fabricengine.IsReviewPair(location.HubPath, slug); err != nil || review {
			return err
		}
		taskLocation, err := locateTask()
		if err != nil {
			return err
		}
		key := pushledger.RecordsKey(fabricengine.RecordsWorktree(taskLocation))
		err = pushledger.Update(taskLocation.HubPath, key, func(entry pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
			entry.Worktree, entry.Slug, entry.PushNow = taskLocation.WorktreePath(), slug, true
			return entry, true, nil
		})
		if err != nil {
			return fmt.Errorf("battencli: mark the push of the pair of %q: %w", slug, err)
		}
		target := runpusher.Target{Location: taskLocation, Slug: slug, Pair: true}
		runpusher.RestartPusher(func() (bool, error) { return start(target) }, taskLocation.WorktreePath())
		return nil
	}
	level = func() (bool, error) {
		if pushesOff() {
			return true, nil
		}
		present, err := taskWorktreePresent(location, slug)
		if err != nil || !present {
			return true, err
		}
		if review, err := fabricengine.IsReviewPair(location.HubPath, slug); err != nil || review {
			return false, err
		}
		taskLocation, err := locateTask()
		if err != nil {
			return false, err
		}
		onOrigin, err := fabricengine.TipsOnOrigin(taskLocation)
		if err != nil || !onOrigin {
			return false, err
		}
		stands, err := pairteardown.LandingStands(taskLocation.HubPath, slug, taskLocation)
		return !stands, err
	}
	return push, level
}
