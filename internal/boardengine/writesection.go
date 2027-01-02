// writesection.go implements the locked write every mutating Board method runs through:
// the checks and stamps between the mutation and the save, then the render, the commit and the event.

package boardengine

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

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
// Bar in such a write, it also refuses a run agent that takes a task out of draft or changes a run status but to done.
// Bar in such a write too, it refuses a run agent that gives a done task or project another status or kind.
// It refuses a new wait on a raddle task, and a new wait on another hub's entry of a hub `lym creel hubs` does not list.
// It records what that hub's board holds of each new wait it passes.
// It refuses a change to a park from any session but the operator's or an orch's, and the release of a task under a park.
// It refuses the release of an arras task with no stored decision record.
// It keeps the facts of each project's goal, and refuses every session but the operator's a change to an approved goal.
// From any such session it also refuses a task made of a note that can wait.
// It judges what the write does to the actions, and stamps the operator's release on them.
// From any such session it also refuses making a note recur, reopening a done one and changing what one files or sends.
// It refuses a new receiver of another hub for a chore's mail.
// It refuses an intake strand's net change its listing does not allow.
// It refuses a triage strand's net change its record does not allow.
// The strand its record names may then make the one task of its create write.
// It files the follow-up note of each research task the write releases.
// It refuses a run's own session that closes or removes the note of its task.
// It refuses a new link to a dossier the board does not know, and a slug the report of a dossier is stored under.
// It marks a dossier done once a task or a project names it, and moves the waits on it onto that work.
// It stores the report of every dossier an entry names before the save.
// It refuses a write whose entries the board cannot render, so nothing is saved for it.
// It copies a renamed entry's decision record to the new slug's name, and refuses the write when that fails.
// It saves board.json and runs afterSave when non-nil.
// It then removes the decision record files of the slugs the write renamed or removed,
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
	lock, err := fabricengine.AcquireBoardWriteLock(lockPath)
	if err != nil {
		return nil, "", fmt.Errorf("acquire lock: %w", err)
	}
	defer lock.Release()

	store := NewStore(b.boardPath)
	store.vocab = &b.vocab
	store.parentOf = b.parentOf
	store.pairExists = b.pairExists
	store.now = b.now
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
		keepGoalFacts(loaded, store.tasks, now)
	}
	stampDates(loaded, store.tasks, now, promotedSlug)
	stampRecurSet(loaded, store.tasks, now)
	stampFiledBy(b.strandName, b.hubShortname, loaded, store.tasks)
	store.assignHandles()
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
	if err := b.checkDossierLinks(loaded, store.Tasks(), renamedFrom, renamedTo); err != nil {
		return nil, "", err
	}
	if err := checkTaskCreation(b.strandName, triageStrand, b.sandboxOwnerRun, loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if !b.ownStatusWrite {
		if err := checkStatusChanges(b.strandName, triageStrand, b.sandboxOwnerRun, loaded, store.Tasks()); err != nil {
			return nil, "", err
		}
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
	if err := checkRecurReceivers(b.hubShortname, loaded, store.Tasks()); err != nil {
		return nil, "", err
	}
	if err := checkMotifReasons(b.strandName, loaded, store.Tasks(), b.out.recipeOf); err != nil {
		return nil, "", err
	}
	if err := checkLeanQuotes(loaded, store.Tasks()); err != nil {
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
	// The guards above judge the session's own change, so lym's marks are set and its note is filed after them.
	var dossierReports map[string]string
	if _, ok := result.(rerenderOnly); !ok {
		startPolishRounds(loaded, store.tasks, now)
		if err := b.settleFollowups(loaded, store, now); err != nil {
			return nil, "", err
		}
		if dossierReports, err = b.settleDossiers(loaded, store); err != nil {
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
	// The record stands under both slugs across the save, so a stop on either side of it leaves the entry its record.
	formerRecordPath := ""
	if renamedFrom != "" {
		if formerRecordPath, err = copyDecisionRecord(b.boardPath, renamedFrom, renamedTo); err != nil {
			return nil, "", err
		}
	}
	// The reports go before the save, so a stop between the two never leaves a closed dossier without its report.
	if err := b.writeDossierReports(dossierReports); err != nil {
		return nil, "", err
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

	if formerRecordPath != "" {
		removeDecisionFile(formerRecordPath)
	}
	removeDroppedDecisionRecords(b.boardPath, loaded, store.Tasks())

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

	return result, renderWarning, nil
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
