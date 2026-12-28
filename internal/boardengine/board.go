// board.go implements Board, the facade over a board directory.

package boardengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	flock "github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// Board is the high-level facade over a board directory.
// Every mutating method acquires an exclusive file lock, mutates the store, renders output files and commits them;
// the push is left to the board's background pusher.
type Board struct {
	boardPath string
	out       Outputs
	vocab     Vocabulary
	skipGit   bool
	skipPush  bool
	now       func() time.Time
	// backoffSleep sleeps one delay of the push backoff of a pushed write; nil sleeps for real.
	backoffSleep func(time.Duration)
	// pushLockWait bounds the background pusher's wait for the board's push lock; zero is the default wait.
	pushLockWait time.Duration
	parentOf     func(slug string) (string, error)
	pairExists   func(slug string) bool
	// runUnfinished reports a run the board status may no longer show; nil reports none.
	runUnfinished func(slug string) bool
	// validateSlug is applied to the task and project slugs a write makes.
	validateSlug func(slug string) error
	// strandName is the writing session's agent name.
	strandName string
	// hubShortname is the shortname of the board's hub.
	hubShortname string
	// sandboxOwnerRun reports whether the session is a run of a hub that owns this one as a sandbox; nil reports false.
	sandboxOwnerRun func() (bool, error)
	// intakeListing reads the intake agent's record for an intake strand's board, nil for every other board.
	intakeListing func() (IntakeListing, bool, error)
	// triageListing reads the triage agent's record for a triage strand's board, nil for every other board.
	triageListing func() (TriageRecord, bool, error)
	// foreignHub refuses a hub shortname `lym creel hubs` does not list; nil refuses every one.
	foreignHub func(hub string) error
	// foreignEntries reads the board of another hub; nil reads none.
	foreignEntries func(hub string) ([]Task, error)
	// gateCallRefused reports whether the hub's gate refuses a run's agent a `lym gate test` call; nil refuses none.
	gateCallRefused func(words []string) bool
	// runPaths reads the paths a started run is expected to change; nil reads none.
	runPaths func(task Task) []string
	// actionScripts reads the hub's scripts, which a write to an action is checked against; nil reads none.
	actionScripts func() (actionconfig.Config, error)
	// expected is the entry revision the write section checks, nil for a board that expects none.
	expected *expectedRevision
	// why is the reason the hub's event record keeps beside each write.
	why string
	// noEvent keeps the write section's writes out of the hub's event record, as a run's own status writes are.
	noEvent bool
	// actionRunWrite marks the writes lym makes for the run of an action's script.
	// The rules on who writes an action, on its status and on its release judge the writes of others.
	actionRunWrite bool
	// releaseCommit is the one commit the operator's release of an action holds for, empty when it holds for any.
	releaseCommit string
	// goalWrite marks the writes that set a project's goal facts: its approval, its counted starts, its accepted checks.
	// Every other write leaves those facts as they stood.
	goalWrite bool
	// ownStatusWrite marks the status writes lym makes itself, such as the draft that ends a cancelled run.
	// The refusal of a draft on an entry that has a run judges the writes of others.
	ownStatusWrite bool
	// recordReplaced is the slug of the entry whose stored decision record the write changes, empty for none.
	recordReplaced string
}

// New returns a Board that runs with cfg, and uses the wall clock when cfg.Clock is nil.
func New(cfg Config) *Board {
	now := cfg.Clock
	if now == nil {
		now = time.Now
	}
	return &Board{
		boardPath:       cfg.Path,
		out:             cfg.Outputs(),
		vocab:           cfg.Vocabulary(),
		skipGit:         cfg.SkipGit,
		skipPush:        cfg.SkipPush,
		now:             now,
		backoffSleep:    cfg.BackoffSleep,
		pushLockWait:    cfg.PushLockWait,
		parentOf:        cfg.ParentOf,
		pairExists:      cfg.PairExists,
		runUnfinished:   cfg.RunUnfinished,
		validateSlug:    cfg.ValidateSlug,
		strandName:      cfg.StrandName,
		hubShortname:    cfg.HubShortname,
		sandboxOwnerRun: cfg.SandboxOwnerRun,
		intakeListing:   cfg.IntakeListing,
		triageListing:   cfg.TriageListing,
		foreignHub:      cfg.ForeignHub,
		foreignEntries:  cfg.ForeignEntries,
		gateCallRefused: cfg.GateCallRefused,
		runPaths:        cfg.RunPaths,
		actionScripts:   cfg.ActionScripts,
	}
}

// SandboxOwnerRun reports whether the writing session is a run of another hub that owns this board's hub as a sandbox.
// True lifts a run session's refusal of a write the board itself does not guard.
// A board built with no such check reports false.
func (b *Board) SandboxOwnerRun() (bool, error) {
	if b.sandboxOwnerRun == nil {
		return false, nil
	}
	return b.sandboxOwnerRun()
}

// RecipeOf returns the recipe task runs: its own recipe field, or board.default_recipe when the field is empty.
func (b *Board) RecipeOf(task Task) string {
	return b.out.recipeOf(task)
}

// noWrite is returned as a mutation's result to end the write without a save, render or sync;
// result is what the caller receives.
type noWrite struct{ result any }

// rerenderOnly is returned as a mutation's result by a write whose only job is the render,
// so a failed render fails that write: with nothing changed, a retry meets no saved entry.
type rerenderOnly struct{}

// promoted is returned as a mutation's result when it turns a note into a task,
// and the promotion keeps the note's dates.
type promoted struct{ task Task }

// renderFailedWarning names a render that failed after the write's save, and the command that writes the files again.
const renderFailedWarning = "the write is saved, but writing the board files failed; `lym board rerender` writes them again"

// boardCriticalSection runs fn as one locked write of the board, with no rollback when afterSave fails.
// It returns the write's result and the warning of a render that failed after the save.
func (b *Board) boardCriticalSection(fn func(store *Store) (any, error), afterSave func() error) (any, string, error) {
	return b.boardCriticalSectionRollingBack(fn, afterSave, nil)
}

// boardCriticalSectionRollingBack runs the locked write scaffolding shared by every mutating Board method.
// It takes the write lock and loads the store.
// A board made by Expecting then checks its entry's revision and refuses a stale one before anything is written.
// It then calls fn to mutate the store,
// and it gives a new task the draft status bar a promoted raddle task and a task a raddle or recurring filing releases.
// It releases each never-released draft task the raddle store lists as filed whose park the write lifts.
// A part held for a beam stays draft while its project is no beam.
// It refuses a write that lifts a park over a never-released draft task while that store is unreadable.
// It stamps the release of each task the write releases and the entry dates.
// It assigns the handles the mutation left missing or of another letter;
// it refuses a net change to a run-held entry's scope and a run agent's new task.
// It refuses to set an entry that has a run to draft, bar in lym's own status write.
// It refuses a new wait on a raddle task, and a new wait on another hub's entry of a hub `lym creel hubs` does not list.
// It records what that hub's board holds of each new wait it passes.
// It refuses a change to a park from any session but the operator's or an orch's, and the release of a task under a park.
// It refuses the release of an arras task with no stored decision record.
// It keeps the facts of each project's goal, and refuses every session but the operator's a change to an approved goal.
// From any such session it also refuses a task made of a note that can wait.
// It judges what the write does to the actions, and stamps the operator's release on them.
// From any such session it also refuses making a note recur, reopening a done recurring note and changing what one files.
// It refuses an intake strand's net change its listing does not allow.
// It refuses a triage strand's net change its record does not allow.
// The strand its record names may then make the one task of its create write.
// It files the follow-up note of each research task the write releases.
// It refuses a run's own session that closes or removes the note of its task.
// It refuses a write whose entries the board cannot render, so nothing is saved for it.
// It saves board.json and runs afterSave when non-nil.
// It then moves or removes the decision record files of the entries the write renamed or removed,
// and it renders the outputs.
// It commits, still under the lock, every file of the board that holds an uncommitted change,
// so the checkout never holds a render that a later pull of the board trips on.
// A write that changed an entry appends one event to the hub's event record, with the board's why, and commits it;
// it then starts the board's background pusher.
// A fn returning a RenameResult has its dates and run lock judged against the loaded entries with that rename applied.
// afterSave runs under the lock after the save and before the render.
// When afterSave fails, a non-nil rollback runs before the lock is released,
// and its own failure is joined to the returned error.
// A render that fails after the save fails nothing, since board.json and the decision records already hold the write:
// the write returns its result and logs a warning naming `lym board rerender`,
// and it returns that warning with the render's cause, empty when the render wrote the files.
// A fn returning a rerenderOnly changed nothing, so its failed render is returned as the write's error.
// A *DecisionRecordError does not stop the render or the sync;
// it is returned last, with the write saved and the mutation's result.
// A fn returning a noWrite skips every step after the mutation.
func (b *Board) boardCriticalSectionRollingBack(fn func(store *Store) (any, error), afterSave, rollback func() error) (any, string, error) {
	// A Board built without output filenames, the --board-path shape, carries only the data dir;
	// it can sync and read but must not write.
	// Otherwise the store would be saved and then the render would fail on an empty filename;
	// that would leave a half-applied write that is never synced.
	if b.out.Readme == "" {
		return nil, "", fmt.Errorf("board outputs not configured; write commands require board config (not --board-path)")
	}

	if err := os.MkdirAll(b.boardPath, 0o755); err != nil {
		return nil, "", fmt.Errorf("mkdir board: %w", err)
	}

	lockPath, err := fabricengine.BoltLockPath(b.boardPath, writeLockFile)
	if err != nil {
		return nil, "", err
	}
	lock, err := flock.AcquireWriteLock(lockPath)
	if err != nil {
		return nil, "", fmt.Errorf("acquire lock: %w", err)
	}
	defer lock.Release()

	store := NewStore(b.boardPath)
	store.vocab = &b.vocab
	store.parentOf = b.parentOf
	store.pairExists = b.pairExists
	if err := store.Load(); err != nil {
		return nil, "", err
	}

	loaded := cloneTasks(store.Tasks())
	if err := b.checkExpected(loaded, store.primeOwner); err != nil {
		return nil, "", err
	}
	// Read before fn mutates, so the slug rule judges the raddle store as it stood before the write.
	raddleStore, raddleStoreErr := ReadRaddleStore(b.boardPath)

	result, err := fn(store)
	if err != nil {
		return nil, "", err
	}
	if skipped, ok := result.(noWrite); ok {
		return skipped.result, "", nil
	}

	now := b.now()
	promotedSlug := ""
	var released []string
	if p, ok := result.(promoted); ok {
		promotedSlug = p.task.Slug
		// A decision record promoted to a raddle run's entry is released in its own write,
		// so its parent's dobby starts the run.
		if p.task.Recipe == shedrun.RecipeRaddle {
			released = []string{p.task.Slug}
		}
		result = p.task
	}
	filing, isFiling := result.(releasedFiling)
	if isFiling {
		released = filing.released
		result = nil
	}
	// A renamed slug is the same entry, so the loaded entries are judged under the new slug.
	renamedFrom, renamedTo := "", ""
	if r, ok := result.(RenameResult); ok {
		renameSlug(loaded, r.From, r.Task.Slug)
		renamedFrom, renamedTo = r.From, r.Task.Slug
	}
	unparked, err := releaseUnparkedRaddleParts(loaded, store.tasks, raddleStore, raddleStoreErr)
	if err != nil {
		return nil, "", err
	}
	released = append(released, unparked...)
	// A merge moves waits and holds by itself, so the rules on who changes one judge the entries with those moved.
	// The run locks still judge the moved waits as changes.
	holdsMoved, waitsMoved := loaded, loaded
	if merge, ok := result.(mergeResult); ok {
		if err := checkMovedHolds(loaded, store.tasks, merge.removed, merge.task.Slug); err != nil {
			return nil, "", err
		}
		holdsMoved = slices.Clone(loaded)
		moveHolds(holdsMoved, loaded, merge.removed, merge.task.Slug)
		waitsMoved = slices.Clone(holdsMoved)
		moveWaits(waitsMoved, loaded, merge.removed, merge.task.Slug)
		if err := checkMovedWaits(loaded, store.tasks); err != nil {
			return nil, "", err
		}
	}
	if err := b.settleActions(waitsMoved, store.tasks, isFiling, renamedTo); err != nil {
		return nil, "", err
	}
	applyDraftRule(loaded, store.tasks, released)
	if !b.actionRunWrite {
		stampReleases(loaded, store.tasks, now)
	}
	if !b.goalWrite {
		keepGoalFacts(loaded, store.tasks)
	}
	stampDates(loaded, store.tasks, now, promotedSlug)
	stampRecurSet(loaded, store.tasks, now)
	stampFiledBy(b.strandName, b.hubShortname, loaded, store.tasks)
	assignHandles(store.tasks, store.vocab)
	importedIssue := 0
	if r, ok := result.(ImportResult); ok {
		importedIssue = r.issue
	}
	if err := b.checkIntakeStrand(loaded, store, importedIssue, renamedFrom); err != nil {
		return nil, "", err
	}
	triageStrand, err := b.checkTriageStrand(loaded, store.tasks, renamedFrom)
	if err != nil {
		return nil, "", err
	}
	result = rereadResult(store, result)

	// A filing moves waits onto its parts by itself, which the locks on actions pass.
	var ownWait func(slug string) bool
	if isFiling {
		ownWait = func(string) bool { return true }
	}
	if err := checkRunLocks(holdsMoved, store.Tasks(), b.vocab, isOperatorOrOrchSession(b.strandName), ownWait); err != nil {
		return nil, "", err
	}
	if !b.ownStatusWrite {
		if err := checkRunDrafts(loaded, store.Tasks(), b.runUnfinished); err != nil {
			return nil, "", err
		}
	}
	if err := checkProjectRules(loaded, store.Tasks(), store.pairExists); err != nil {
		return nil, "", err
	}
	if err := checkDiscussedPromotion(loaded, store.Tasks(), b.recordStored); err != nil {
		return nil, "", err
	}
	if err := checkRaddleWaits(waitsMoved, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := checkForeignWaits(loaded, store.Tasks(), b.foreignHub); err != nil {
		return nil, "", err
	}
	b.seedForeignWaits(loaded, store)
	if err := checkNewSlugs(loaded, store.Tasks(), renamedTo, b.validateSlug, raddleStore, raddleStoreErr); err != nil {
		return nil, "", err
	}
	if err := checkTaskCreation(b.strandName, triageStrand, b.sandboxOwnerRun, loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := checkRelayWrite(b.strandName, loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := checkModuleWrite(b.strandName, loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := b.checkTidyWaits(loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := checkParkChanges(b.strandName, loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := checkGoalChanges(b.strandName, loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := checkWaitingNotes(b.strandName, loaded, store.Tasks(), result); err != nil {
		return nil, "", err
	}
	if err := checkRecurChanges(b.strandName, loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := checkMotifReasons(b.strandName, loaded, store.Tasks(), b.out.recipeOf); err != nil {
		return nil, "", err
	}
	if !b.actionRunWrite {
		if err := checkParkedReleases(loaded, store.Tasks()); err != nil {
			return nil, "", err
		}
	}
	if err := checkArrasReleases(loaded, store.Tasks(), b.out.recipeOf, b.recordStored); err != nil {
		return nil, "", err
	}
	// The guards above judge the session's own change, so lym's note is filed after them.
	if _, ok := result.(rerenderOnly); !ok {
		if err := b.settleFollowups(loaded, store, now); err != nil {
			return nil, "", err
		}
		result = rereadResult(store, result)
	}
	if err := checkRenders(store.Tasks(), store.primeOwner, store.holds, b.out, now); err != nil {
		return nil, "", err
	}

	// A save over a half-moved board file would build on it, so the check runs before the save.
	if !b.skipGit {
		if err := fabricengine.NewBolt(b.boardPath).RefuseHalfMove(); err != nil {
			return nil, "", err
		}
	}
	// Save before the derived .md view (JSON is authoritative).
	if err := store.Save(); err != nil {
		return nil, "", fmt.Errorf("save store: %w", err)
	}

	rolledBack := func(failure error) error {
		if rollback == nil {
			return failure
		}
		if err := rollback(); err != nil {
			return errors.Join(failure, fmt.Errorf("roll back the saved store: %w", err))
		}
		return failure
	}
	if afterSave != nil {
		if err := afterSave(); err != nil {
			return nil, "", rolledBack(err)
		}
	}

	recordErr := followDecisionRecords(b.boardPath, loaded, store.Tasks(), renamedFrom, renamedTo)

	renderWarning := ""
	if err := RenderToDisk(b.boardPath, store.Tasks(), store.primeOwner, store.holds, b.out, now); err != nil {
		if _, ok := result.(rerenderOnly); ok {
			return nil, "", fmt.Errorf("render: %w", err)
		}
		// An error here would send the caller to retry a write that already landed,
		// and the retry would meet the saved entry as already there or already gone.
		logger.Warn("boardengine: "+renderFailedWarning, "cause", err)
		renderWarning = fmt.Sprintf("%s (cause: %v)", renderFailedWarning, err)
	}

	if !b.skipGit {
		b.commitBoardFiles()
	}

	if !b.noEvent {
		if draft, changed := b.boardWriteDraft(loaded, store.Tasks(), result, renamedFrom, renamedTo); changed {
			// The pusher start below pushes the event's commit, so the append starts none.
			eventRecorder(b.boardPath, b.skipGit, false).AppendHeld(draft)
		}
	}

	if !b.skipGit {
		_ = spawnSync(b.boardPath)
	}

	return result, renderWarning, recordErr
}

// checkRenders refuses entries the board cannot render into files in its directory:
// a render that fails, or one that names a file outside the board directory.
// A write that saved such entries would fail at its render after the save, and so would every later write.
func checkRenders(tasks []Task, primeOwner string, holds []Hold, out Outputs, now time.Time) error {
	files, err := Render(tasks, primeOwner, holds, out, now)
	if err != nil {
		return fmt.Errorf("render: %w: nothing was saved", err)
	}
	for relPath := range files {
		if err := fsx.PathGuard(relPath); err != nil {
			return fmt.Errorf("render: write %s: %w: nothing was saved; rename or remove the entry whose slug names that file", relPath, err)
		}
	}
	return nil
}

// UpsertTask creates or updates the task identified by fields["slug"] under the write lock.
// fields must hold only allowlisted fields and a well-shaped slug.
func (b *Board) UpsertTask(fields map[string]any) (Task, error) {
	result, err := b.UpsertTaskReporting(fields)
	return result.Task, err
}

// SetStatus sets or clears the status field of the task identified by idOrSlug under the write lock,
// and renders the outputs.
// It is lym's own write: unlike one made for a user, it may set an entry that has a run to draft.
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
	opts := fabricengine.SyncOptions{SkipGit: b.skipGit, SkipPush: b.skipPush, BackoffSleep: b.backoffSleep, Context: ctx}
	bolt := fabricengine.NewBolt(b.boardPath)
	write := func() ([]string, error) {
		store := NewStore(b.boardPath)
		store.vocab = &b.vocab
		store.parentOf = b.parentOf
		store.pairExists = b.pairExists
		if err := store.Load(); err != nil {
			return nil, err
		}
		changed, err := mutate(store)
		if err != nil {
			return nil, err
		}
		if !changed {
			return nil, nil
		}
		if err := store.Save(); err != nil {
			return nil, fmt.Errorf("save store: %w", err)
		}
		rendered, err := renderOwnerWrite(b.boardPath, store)
		if err != nil {
			return nil, err
		}
		return append([]string{boardFile}, rendered...), nil
	}

	if b.skipGit || b.skipPush {
		_, _, err := bolt.CommitWritten(message, write, opts)
		return err
	}
	rec := fabricengine.NewMutations(filepath.Dir(b.boardPath))
	result, err := bolt.PullThenCommitWritten(ctx, []fabricengine.BoltWrite{{Message: message, Write: write}}, rec)
	AppendReplayLosses(b.boardPath, b.eventActor(), rec.TakeReplayLosses())
	if err != nil {
		return err
	}
	switch result.Skipped {
	case "":
	case fabriclayout.BoltSkipFetchFailed:
		return fmt.Errorf("%w: %s", ErrOwnerOriginUnreachable, result.SkipDetail)
	default:
		return fmt.Errorf("board: the %s write was refused, since the board could not be brought up to date: %s", what, result.SkipDetail)
	}
	return pushOwnerCommit(b.boardPath, bolt, result.Head, opts, rec, time.Sleep, false)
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

// RemoveTask removes the entry that idOrSlug names under the write lock, and renders the outputs.
func (b *Board) RemoveTask(idOrSlug any) error {
	_, err := b.RemoveTaskReporting(idOrSlug)
	return err
}

// RemoveTaskReporting removes the entry that idOrSlug names under the write lock, and renders the outputs.
// It returns the warning of a render that failed after the save, which names the cause and `lym board rerender`,
// and it is empty when the render wrote the files.
func (b *Board) RemoveTaskReporting(idOrSlug any) (string, error) {
	_, renderWarning, err := b.boardCriticalSection(func(store *Store) (any, error) {
		return nil, store.RemoveTask(idOrSlug)
	}, nil)
	return renderWarning, err
}

// RemoveCommand returns the `lym board remove` command line that removes the entry slug names.
// The JSON payload is single-quoted for a shell.
func RemoveCommand(slug string) string {
	payload, _ := json.Marshal(map[string]string{"slug": slug})
	return "lym board remove '" + string(payload) + "'"
}

// MergeTasks atomically removes slugs, upserts one task, and optionally applies a status update.
// setStatus carries the pre-resolved task selector and status value;
// pass nil to skip the status step.
// A status update that targets a missing task fails the entire merge.
// A merge that would leave a decision id of a removed raddle part in no part's record is refused.
// It also returns the merge's report: the siblings it created and the steps warning of the task it upserted.
// The report also carries the warning of a render that failed after the save,
// and the project the board chose for a run agent's new note that neither names one nor takes a removed entry's.
func (b *Board) MergeTasks(removeSlugs []string, upsert map[string]any, setStatus *MergeStatusUpdate) (Task, WriteReport, error) {
	result, report, err := b.writeReporting(func(store *Store) (any, error) {
		if kept, ok := upsert["slug"].(string); ok {
			if err := store.checkMergeKeepsDecisionIDs(removeSlugs, kept); err != nil {
				return nil, err
			}
		}
		task, err := store.MergeTasks(removeSlugs, upsert, setStatus)
		return mergeResult{task: task, removed: removeSlugs}, err
	}, upsert)
	if err != nil {
		return Task{}, WriteReport{}, err
	}
	return result.(mergeResult).task, report, nil
}

// mergeResult is a merge's result inside the write section.
// It holds the entry the merge upserted, which every entry the merge removed was folded into, and the slugs it removed.
type mergeResult struct {
	task    Task
	removed []string
}

// SetDeps replaces the depends_on of the task identified by selector under the write lock.
// It returns the write's report: the siblings it created and the warning of a render that failed after its save.
func (b *Board) SetDeps(selector any, dependsOn []string) (WriteReport, error) {
	_, report, err := b.writeReporting(func(store *Store) (any, error) {
		return nil, store.SetDeps(selector, dependsOn)
	})
	return report, err
}

// UpsertTasksBatch upserts every task in tasks in one write under the write lock.
// It returns the write's report: the siblings it created and the steps warning of each task it left warning.
// The report also carries the warning of a render that failed after the save,
// and the project the board chose for each new note of a run's agent that names none.
func (b *Board) UpsertTasksBatch(tasks []map[string]any) (WriteReport, error) {
	_, report, err := b.writeReporting(func(store *Store) (any, error) {
		return nil, store.UpsertTasksBatch(tasks)
	}, tasks...)
	return report, err
}

// Rerender re-renders the board's output files under the write lock, without changing any entry.
// It returns the render's error, so a caller learns the files were not written.
func (b *Board) Rerender() error {
	_, _, err := b.boardCriticalSection(func(*Store) (any, error) {
		return rerenderOnly{}, nil
	}, nil)
	return err
}

// Sync backs up every pending local change to the remote (commit and push) before it returns.
// With pushes off it only commits, and with git off it does nothing.
func (b *Board) Sync() error {
	return Sync(context.Background(), b.boardPath, b.skipGit, b.skipPush)
}

// HealthCheck verifies the board directory exists and holds a readable board.json.
// A syntactically corrupt but readable file passes the health check.
func (b *Board) HealthCheck() error {
	if _, err := os.Stat(b.boardPath); err != nil {
		return err
	}
	_, err := os.ReadFile(filepath.Join(b.boardPath, boardFile))
	return err
}

// loadStore returns the store loaded for a read, with the board's vocabulary, parent lookup and pair check,
// and this machine's unread marks of other hubs.
// It persists nothing.
func (b *Board) loadStore() (*Store, error) {
	store := NewStore(b.boardPath)
	store.vocab = &b.vocab
	store.parentOf = b.parentOf
	store.pairExists = b.pairExists
	store.now = b.now
	if err := store.Load(); err != nil {
		return nil, err
	}
	store.foreign = store.foreign.withUnread(readForeignMarks(b.boardPath).Unread)
	return store, nil
}

// Dependencies indexes entries of this board, judging each dependency on another hub's entry by the board's record.
func (b *Board) Dependencies(entries []Task) Dependencies {
	return DependenciesAt(b.boardPath, entries)
}

// Goals returns the goals of entries, judging the dependencies on other hubs' entries by the board's record of them.
func (b *Board) Goals(entries []Task) Goals {
	return GoalsAt(b.boardPath, entries)
}

// View returns the board's view projection as a write would see the board: loaded, with nothing saved.
// An entry whose decision record file is missing reads as undiscussed, as the render treats it.
func (b *Board) View() (BoardView, error) {
	store, err := b.loadStore()
	if err != nil {
		return BoardView{}, err
	}
	tasks := store.Tasks()
	out := b.out
	out.Foreign = store.foreign
	modes := readBeamModes(b.boardPath, tasks, out)
	return buildView(tasks, withMissingRecordsUndiscussed(b.boardPath, tasks), store.primeOwner, out, b.now(), modes)
}

// GetTask returns the task identified by idOrSlug and reports whether one was found.
// A missing board directory yields no task and no error.
func (b *Board) GetTask(idOrSlug any) (Task, bool, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return Task{}, false, nil
	}

	store, err := b.loadStore()
	if err != nil {
		return Task{}, false, err
	}

	task, found := store.GetTask(idOrSlug)
	return task, found, nil
}

// EffectiveOwner returns the owner machine the entry slug reads as; "" means owned by no other machine.
// It persists nothing.
func (b *Board) EffectiveOwner(slug string) (string, error) {
	store, err := b.loadStore()
	if err != nil {
		return "", err
	}
	return store.effectiveOwner(slug)
}

// PrimeOwner returns the machine that board.json records as owning the hub's prime.
// It returns "" when none is recorded or the board directory is absent, and it persists nothing.
func (b *Board) PrimeOwner() (string, error) {
	store, err := b.loadStore()
	if err != nil {
		return "", err
	}
	return store.primeOwner, nil
}

// checkFilterLabels refuses a filter label that is in neither list of the vocabulary and that no entry carries.
// A path-only Board has no config to check against and accepts every label.
func (b *Board) checkFilterLabels(store *Store, labels []string) error {
	if b.out.Readme == "" {
		return nil
	}
	for _, label := range labels {
		if !b.vocab.Known(label) && !store.anyEntryCarries(label) {
			return fmt.Errorf("filter label %q is in neither %s nor %s in board.yaml and no entry carries it: add it to one of them, or filter by a configured label", label, typesName(), labelsName())
		}
	}
	return nil
}

// ListTasksBrief returns the tasks carrying every label in labels, or all tasks when labels is empty.
func (b *Board) ListTasksBrief(labels []string) ([]BriefTask, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return nil, nil
	}

	store, err := b.loadStore()
	if err != nil {
		return nil, err
	}
	if err := b.checkFilterLabels(store, labels); err != nil {
		return nil, err
	}

	return store.ListTasksBrief(labels), nil
}

// ListMembersBrief returns the members of project that carry every label in labels, in README order.
// A member is an entry whose project field names project.
// RootSubject names the root, whose members name no project or a project the board no longer holds.
// A done member of a removed project is such a member, and an action, which stands outside every project, is none.
// It refuses a project that is neither RootSubject nor the slug of a project entry.
func (b *Board) ListMembersBrief(project string, labels []string) ([]BriefTask, error) {
	store := NewStore("")
	if _, statErr := os.Stat(b.boardPath); !os.IsNotExist(statErr) {
		loadedStore, err := b.loadStore()
		if err != nil {
			return nil, err
		}
		store = loadedStore
	}
	projectSlugs := make(map[string]bool)
	for _, task := range store.Tasks() {
		if task.Kind == KindProject {
			projectSlugs[task.Slug] = true
		}
	}
	isMember := func(brief BriefTask) bool { return brief.Project == project }
	if project == RootSubject {
		isMember = func(brief BriefTask) bool { return !projectSlugs[brief.Project] && brief.Kind != KindAction }
	} else if !projectSlugs[project] {
		return nil, fmt.Errorf("%q names no project on the board: name a project's slug, or %s for the entries under no project; `lym board list --text` lists the projects", project, RootSubject)
	}
	if err := b.checkFilterLabels(store, labels); err != nil {
		return nil, err
	}
	members := []BriefTask{}
	for _, brief := range store.ListTasksBrief(labels) {
		if isMember(brief) {
			members = append(members, brief)
		}
	}
	return members, nil
}

// ListTasksFull returns every task with all its fields, or nil when the board directory is absent.
func (b *Board) ListTasksFull() ([]Task, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return nil, nil
	}

	store, err := b.loadStore()
	if err != nil {
		return nil, err
	}

	return store.ListTasksFull(), nil
}

// PromoteResult is what a promote wrote.
// It holds the task, the siblings the write created, and warnings about its decision record and its body.
type PromoteResult struct {
	Task     Task
	Siblings []Sibling
	// RecordWarning is set when the promoted entry was a Sketch whose body changed after its decision record was stored;
	// it names the upsert that brings the record up to the body.
	// It is empty otherwise, and for an entry with no record_body_sha256 stamp.
	RecordWarning string
	// StepsWarning is set when the promote made an entry a task whose body names what a run may not do:
	// a step a run's session is refused, or a gate call the hub's gate refuses a run's agents.
	// It names the ways forward for each.
	StepsWarning string
	// RenderWarning is set when the promote is saved but writing the board files failed;
	// it names the cause and `lym board rerender`.
	RenderWarning string
}

// PromoteTo makes the entry identified by idOrSlug a task under the write lock.
// It returns the task with the siblings the write created.
// It also returns a warning for a Sketch whose decision record was stored against a different body.
// The body compared is the one loaded before the write.
// It also warns when the new task's body names a step a run's session is refused, such as cloning a hub.
// A gate call the body asks of its run that the hub's gate refuses a run's agents warns too.
// It warns too when the promote is saved and writing the board files failed.
// No warning refuses the promote.
// When recipe is not empty, the same write sets the task's recipe to recipe.
// When account is not empty, the same write sets the task's account; with none the task keeps the note's.
// A non-nil dependsOn replaces the task's depends_on in the same write,
// so a task the write releases is never started ahead of its dependencies.
// An entry that is already a task is returned unchanged without a write;
// a non-nil dependsOn that differs from its depends_on, or an account other than its own, is refused.
// When recipe is empty, a discussed note takes the raddle recipe if its decision record is stored.
// The same holds for a note that carries the sketch label.
// Promoting a note whose record is stored with the raddle recipe keeps the record and the flag.
// It restores the sketch label that a note write dropped, and it releases the task in the same write.
// A Sketch becomes a task only through that promotion; a promotion of it with any other recipe is refused.
func (b *Board) PromoteTo(idOrSlug any, recipe, account string, dependsOn []string) (PromoteResult, error) {
	var warning string
	result, report, err := b.writeReporting(func(store *Store) (any, error) {
		if current, found := store.GetTask(idOrSlug); found && IsSketch(current.Kind, current.Labels) && recordBodyChanged(current) {
			warning = fmt.Sprintf("the body of Sketch %q changed after its decision record was stored, so the record may not cover it; "+
				"to bring the record up to the body before its raddle run starts, run `lym board upsert '{\"slug\":\"%s\"}' --record-file <record.md>`",
				current.Slug, current.Slug)
		}
		task, changed, err := store.promoteTo(idOrSlug, recipe, account, dependsOn, b.recordStored)
		if err != nil {
			return nil, err
		}
		if !changed {
			return noWrite{result: task}, nil
		}
		return promoted{task: task}, nil
	})
	if err != nil {
		return PromoteResult{}, err
	}
	return PromoteResult{
		Task: result.(Task), Siblings: report.Siblings,
		RecordWarning: warning, StepsWarning: report.StepsWarning, RenderWarning: report.RenderWarning,
	}, nil
}

// PruneResult is what a prune removed or, in a dry run, would remove.
type PruneResult struct {
	// Removed holds the slugs of the removed entries.
	Removed []string
	// RaddleStores holds the Sketch slug of each removed raddle store directory.
	RaddleStores []string
	// RenderWarning is set when the prune is saved but writing the board files failed;
	// it names the cause and `lym board rerender`.
	RenderWarning string
}

// Prune removes every done entry under the write lock, except an abandoned entry and a project a kept entry names.
// It also keeps an action for a week after it settled.
// It then removes the raddle store directory of every Sketch whose own entry and filed entries are all off the board.
// That store's done marker and slug guard then guard nothing.
// The render that follows drops the removed entries' design docs.
// A raddle store that cannot be read is logged and kept whole, so the entries still prune.
// A store directory that cannot be removed is logged with its path, left out of the result, and the prune goes on.
// With apply false it is a dry run:
// the entries and stores a pruning run would remove are reported, and nothing is saved, removed or rendered.
// A dry run still takes the board write lock, creating the board directory and the lock file when they are absent.
func (b *Board) Prune(apply bool) (PruneResult, error) {
	var result PruneResult
	_, renderWarning, err := b.boardCriticalSection(func(store *Store) (any, error) {
		result.Removed = store.Prune(b.now())
		raddleStore, err := ReadRaddleStore(b.boardPath)
		if err != nil {
			logger.Warn("boardengine: prune keeps every raddle store, since the store cannot be read", "cause", err)
		}
		result.RaddleStores = raddleStore.offBoard(store.Tasks())
		if !apply {
			return noWrite{}, nil
		}
		return nil, nil
	}, func() error {
		// A failed removal fails nothing: board.json is saved by now,
		// and the decision records, render and sync of the pruned entries must still run.
		removed := make([]string, 0, len(result.RaddleStores))
		for _, sketch := range result.RaddleStores {
			dir := RaddleStoreDir(b.boardPath, sketch)
			if err := os.RemoveAll(dir); err != nil {
				logger.Warn("boardengine: prune left a raddle store it could not remove; remove the directory by hand", "sketch", sketch, "path", dir, "cause", err)
				continue
			}
			removed = append(removed, sketch)
		}
		result.RaddleStores = removed
		return nil
	})
	if err != nil {
		return PruneResult{}, err
	}
	result.RenderWarning = renderWarning
	return result, nil
}

// Find returns the entries whose slug, title, brief or body contains text and that carry every label in labels.
// It persists nothing.
func (b *Board) Find(text string, labels []string) ([]BriefTask, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return nil, nil
	}

	store, err := b.loadStore()
	if err != nil {
		return nil, err
	}
	if err := b.checkFilterLabels(store, labels); err != nil {
		return nil, err
	}
	return store.Find(text, labels), nil
}
