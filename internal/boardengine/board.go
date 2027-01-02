// board.go implements Board, the facade over a board directory, and its writes of whole entries.
// It also holds the write of an entry's dependencies, the re-render and the sync.

package boardengine

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Knatte18/loomyard/internal/actionconfig"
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
	// isFile reports whether a repository-relative path is a file; nil reports none.
	isFile func(path string) bool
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
	// So do the refusals of a run agent's status changes.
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
		isFile:          cfg.IsFile,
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

// UpsertTask creates or updates the task identified by fields["slug"] under the write lock.
// fields must hold only allowlisted fields and a well-shaped slug.
func (b *Board) UpsertTask(fields map[string]any) (Task, error) {
	result, err := b.UpsertTaskReporting(fields)
	return result.Task, err
}

// RemoveTask removes the entry that idOrSlug names under the write lock, and renders the outputs.
func (b *Board) RemoveTask(idOrSlug any) error {
	_, err := b.RemoveTaskReporting(idOrSlug)
	return err
}

// RemoveTaskReporting removes the entry that idOrSlug names under the write lock, and renders the outputs.
// The report holds only the closed mentions and the warning of a render that failed after the save.
func (b *Board) RemoveTaskReporting(idOrSlug any) (WriteReport, error) {
	_, report, err := b.writeNamingClosed(func(store *Store) (any, error) {
		return nil, store.RemoveTask(idOrSlug)
	})
	return report, err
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
// It also returns the write's report.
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
// It returns the write's report.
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
