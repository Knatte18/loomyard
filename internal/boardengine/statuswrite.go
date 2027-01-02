// statuswrite.go implements Board's writes of an entry's status and of its ahead_of list.
// The pushed writes and a run's own are among them.

package boardengine

import (
	"context"

	"github.com/Knatte18/loomyard/internal/fabricengine"
)

// SetStatus sets or clears the status field of the task identified by idOrSlug under the write lock;
// and renders the outputs.
// It is lym's own write: unlike one made for a user, it may set an entry that has a run to draft.
// In a run agent's session it may also release a draft task, change a run status and reopen a done task or project.
func (b *Board) SetStatus(idOrSlug any, status *string) error {
	own := *b
	own.ownStatusWrite = true
	_, _, err := own.boardCriticalSection(func(store *Store) (any, error) {
		return nil, store.SetStatus(idOrSlug, status)
	}, nil)
	return err
}

// SetStatusPushed sets or clears the status of the task slug names and pushes the change before it returns.
// It brings the Bolt up to date with origin first, then commits the write.
// It is for a status a run acts on only once origin holds it, such as a landing's done mark.
// An entry the board does not hold returns an error wrapping ErrTaskNotFound, and an action is refused.
// An unreachable origin returns an error wrapping ErrOwnerOriginUnreachable; a push that failed leaves the commit local.
// BOARD_SKIP_GIT writes board.json with no pull, commit or push, and BOARD_SKIP_PUSH commits with no pull or push.
// The pull and the push go through the network gate ctx carries, else the process's, and end with ctx.
func (b *Board) SetStatusPushed(ctx context.Context, slug string, status *string) error {
	return b.writePushed(ctx, "board: status of "+slug, "status", func(store *Store) (bool, error) {
		if err := refuseActionStatusPush(store, slug); err != nil {
			return false, err
		}
		return true, store.SetStatus(slug, status)
	})
}

// SetAheadOf sets the ahead_of list of the entry slug to the slugs in aheadOf, stored sorted and without duplicates.
// A nil or empty list clears it.
// It is the only writer of the field.
// The field is a run fact, so the change is pushed before the call returns.
// It brings the Bolt up to date with origin first, then commits the write.
// It writes and commits nothing when the entry already holds exactly that list.
// It refuses an absent entry, and a non-empty list on an entry whose status is not a run status.
// An unreachable origin returns an error wrapping ErrOwnerOriginUnreachable; a push that failed leaves the commit local.
// BOARD_SKIP_GIT writes board.json with no pull, commit or push, and BOARD_SKIP_PUSH commits with no pull or push.
func (b *Board) SetAheadOf(slug string, aheadOf []string) error {
	return b.writePushed(context.Background(), "board: ahead_of of "+slug, "ahead_of", func(store *Store) (bool, error) {
		return store.SetAheadOf(slug, aheadOf)
	})
}

// writePushed runs mutate over a freshly loaded store.
// It commits the saved board under message and pushes it before it returns.
// what names the write in the refusal returned when the board could not be brought up to date.
// A mutate that reports no change saves, renders and commits nothing.
// The pull and the push go through the network gate ctx carries, else the process's, and end with ctx.
func (b *Board) writePushed(ctx context.Context, message, what string, mutate func(store *Store) (changed bool, err error)) error {
	write := func() ([]string, error) {
		store := NewStore(b.boardPath)
		store.vocab = &b.vocab
		store.parentOf = b.parentOf
		store.pairExists = b.pairExists
		store.now = b.now
		if err := store.Load(); err != nil {
			return nil, err
		}
		changed, err := mutate(store)
		if err != nil || !changed {
			return nil, err
		}
		return saveAndRenderOwnerWrite(b.boardPath, store)
	}
	pushed := pushedWrite{boardDir: b.boardPath, message: message, write: write, subject: what + " write", actor: b.eventActor()}
	return pushed.commitAndPush(fabricengine.SyncOptions{SkipGit: b.skipGit, SkipPush: b.skipPush, BackoffSleep: b.backoffSleep, Context: ctx})
}

// SetRunStatus sets status on the entry slug under the write lock.
// It writes nothing when the entry is absent, done, a dossier, or already carries status.
// It makes no event in the hub's event record.
func (b *Board) SetRunStatus(slug, status string) error {
	return b.writeRunStatus(slug, status, func(*Store, Task) (bool, error) { return true, nil })
}

// ClaimRunStart sets the run status of a run about to start on the entry slug, as SetRunStatus does.
// A draft task is left as it is, and claimed is then false.
// The entry is judged and written under one hold of the write lock,
// so a draft set before the claim stands and one set after it meets a run status.
// A task's start is counted as one on each project above it whose goal is approved, done or not.
// It is left as it is, with a *GoalHoldError, while one of those projects is held.
func (b *Board) ClaimRunStart(slug, status string) (claimed bool, err error) {
	counting := *b
	counting.goalWrite = true
	claimed = true
	err = counting.writeRunStatus(slug, status, func(store *Store, task Task) (bool, error) {
		if claimed = !isDraftTask(task); !claimed {
			return false, nil
		}
		return true, store.countGoalRun(task, b.now())
	})
	return claimed && err == nil, err
}

// writeRunStatus sets status on the entry slug under the write lock when admits accepts the entry as it stands there.
// It writes nothing when the entry is absent, done, a dossier, or already carries status, and it makes no event.
func (b *Board) writeRunStatus(slug, status string, admits func(store *Store, task Task) (bool, error)) error {
	silent := *b
	silent.noEvent, silent.ownStatusWrite = true, true
	_, _, err := silent.boardCriticalSection(func(store *Store) (any, error) {
		task, found := store.GetTask(slug)
		if !found || isDone(task) || IsDossier(task.Kind, task.Labels) || (task.Status != nil && *task.Status == status) {
			return noWrite{}, nil
		}
		if admitted, err := admits(store, task); err != nil || !admitted {
			return noWrite{}, err
		}
		return nil, store.SetStatus(slug, &status)
	}, nil)
	return err
}
