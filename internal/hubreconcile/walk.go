// walk.go walks a hub's worktrees under the hub lock.
// It reconciles each worktree's config, commits what was written, and stamps the build.

package hubreconcile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
)

// walkHooks are test seams run at fixed points of the walk; a nil hook is skipped.
type walkHooks struct {
	// afterEnumerate runs after each listing of the hub's code worktrees.
	afterEnumerate func()
	// beforeCommit runs between a worktree's config write and its commit, with the worktree root.
	beforeCommit func(worktreePath string)
	// afterHubWideWrite runs in the board write once the hub-wide reconcile has written the files and the board marker.
	// A non-nil error fails the write as a commit failure would.
	afterHubWideWrite func() error
	// afterRunSettingsCarrySave runs in the board write once the run_settings carry has saved board.json.
	// A non-nil error fails the write as a render failure would.
	afterRunSettingsCarrySave func() error
}

// ensure brings the hub's config up to the running build, under the hub lock.
// It returns at once when the build stamp is current, except for a pair call, which reconciles only that pair.
// It writes nothing for a dev build in a hub that is not its sandbox.
func ensure(geom Geometry, opts Options, hooks walkHooks) error {
	running := runningStamp()
	pairCall := opts.Pair != ""

	if !pairCall {
		if _, current := readCurrentStamp(geom.StampPath(), running.BuildKey); current && !configAwaitsWalk(geom) {
			return nil
		}
	}
	if sandboxhub.DevBuildLeaves(filepath.Dir(geom.BoardDir)) {
		return nil
	}

	wait := opts.LockWait
	if wait == 0 {
		wait = DefaultLockWait
	}
	if err := os.MkdirAll(filepath.Dir(geom.LockPath()), 0o755); err != nil {
		return fmt.Errorf("hubreconcile: create lock dir: %w", err)
	}
	hubLock, acquired, err := lock.AcquireWriteLockWithin(geom.LockPath(), wait)
	if err != nil {
		return fmt.Errorf("hubreconcile: %w", err)
	}
	if !acquired {
		return &LockTimeoutError{Path: geom.LockPath(), Wait: wait, Holder: lock.HolderNote(geom.LockPath())}
	}
	defer func() { _ = hubLock.Release() }()

	revision := running.Identity.Label()

	if pairCall {
		return reconcilePair(geom, filepath.Clean(opts.Pair), revision, hooks)
	}

	previous, current := readCurrentStamp(geom.StampPath(), running.BuildKey)
	if current && !configAwaitsWalk(geom) {
		return nil
	}
	logger.Info("hubreconcile: reconciling hub config for a new build", "previous_revision", previous.Revision, "running_revision", running.Revision)

	skipped, err := walkHub(geom, revision, hooks)
	if err != nil {
		return err
	}
	if skipped {
		logger.Info("hubreconcile: the hub-wide config was not committed and pushed, a prime config file was not folded into the hub's or its removal not committed, the board's run_settings were not carried, a worktree is mid-merge or an account number's rename waits for its letter in the hub's list, so the build stamp stays stale and the next verb that loads a reconciled config retries")
		return nil
	}
	return writeStamp(geom.StampPath(), running)
}

// configAwaitsWalk reports whether the hub's config holds work for a walk whatever the build stamp names.
// It does when the board lacks a per-worktree module's repo default, which the walk reseeds.
// It does too when the prime's anchor holds a per-worktree module's file, which the walk folds.
// Such a file can come back after a walk, as when an older build's commit restores it.
// An empty PrimeAnchor skips the prime's check.
func configAwaitsWalk(geom Geometry) bool {
	for _, module := range perWorktreeModules() {
		if _, err := os.Stat(configengine.ConfigFile(geom.BoardDir, module.Name)); errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if geom.PrimeAnchor != "" && fileExists(configengine.ConfigFile(geom.PrimeAnchor, module.Name)) {
			return true
		}
	}
	return false
}

// readCurrentStamp returns the stamp at path and whether it names key.
// An unreadable or unparseable stamp is logged and counts as stale.
func readCurrentStamp(path, key string) (s stamp, current bool) {
	s, found, err := readStamp(path)
	if err != nil {
		logger.Warn("hubreconcile: ignoring unreadable build stamp", "path", path, "error", err)
		return stamp{}, false
	}
	return s, found && s.BuildKey == key
}

// walkHub reconciles the hub-wide config, the prime and every pair, including a pair that appears during the walk.
// It also carries the board entries' run_settings once the hub-wide write is committed.
// It reports skipped when the board cannot be brought up to date, which leaves the hub-wide config unwritten,
// or when a worktree is mid-merge, the carry fails, a prime config file's fold is held back or its removal not committed,
// or an older build's account number waits for its letter in the hub's account letter list
// or for the file holding that list to be free of uncommitted changes.
// It mails the lines of the old keys it moved and the renamed beam values it rewrote once it ends, after a failure too,
// since the next walk finds neither to report.
func walkHub(geom Geometry, revision string, hooks walkHooks) (skipped bool, err error) {
	worktrees, err := fabricengine.CodeWorktrees(geom.WorktreePath)
	if err != nil {
		return false, fmt.Errorf("hubreconcile: list code worktrees: %w", err)
	}
	if hooks.afterEnumerate != nil {
		hooks.afterEnumerate()
	}
	prime, found := findPrime(worktrees)
	if !found {
		return false, fmt.Errorf("hubreconcile: no main code worktree among the hub's worktrees listed from %s", geom.WorktreePath)
	}

	var moved []string
	defer func() { notifyMovedKeys(geom.BoardDir, fabricengine.BinaryLabel(), moved) }()

	var outcome walkOutcome
	var hubMoved []string
	var entryCarries []entryCarry
	outcome.hubWideSkipped, outcome.foldDeferred, hubMoved, entryCarries, err = reconcileHubWide(geom.BoardDir, prime, worktrees, fabricengine.BinaryLabel(), hooks)
	moved = append(moved, hubMoved...)
	if err != nil {
		return false, err
	}
	if outcome.carriesRunSettings() {
		outcome.carrySkipped = carryMovedRunSettings(geom.BoardDir, fabricengine.BinaryLabel(), hooks, entryCarries)
	}
	walked := map[string]bool{prime.Path: true}
	primeSkipped, primeMoved, err := reconcileWorktree(geom.BoardDir, prime, revision, hooks)
	moved = append(moved, primeMoved...)
	if err != nil {
		var failure *WorktreeError
		if errors.As(err, &failure) {
			failure.Prime = true
		}
		return false, err
	}
	outcome.worktreeSkipped = primeSkipped

	for {
		worktrees, err := fabricengine.CodeWorktrees(geom.WorktreePath)
		if err != nil {
			return false, fmt.Errorf("hubreconcile: list code worktrees: %w", err)
		}
		if hooks.afterEnumerate != nil {
			hooks.afterEnumerate()
		}
		foundNew := false
		for _, w := range worktrees {
			if walked[w.Path] {
				continue
			}
			foundNew = true
			walked[w.Path] = true
			pairSkipped, pairMoved, err := reconcileWorktree(geom.BoardDir, w, revision, hooks)
			moved = append(moved, pairMoved...)
			if err != nil {
				return false, err
			}
			outcome.worktreeSkipped = outcome.worktreeSkipped || pairSkipped
		}
		if !foundNew {
			if outcome.runsMachineCarries() {
				carryBeamTaskSettings(geom, worktrees, fabricengine.BinaryLabel())
				carryAutonomyUnattended(geom, worktrees, fabricengine.BinaryLabel())
				carryAutonomyLevels(geom, worktrees, fabricengine.BinaryLabel())
				carryLocalLayers(geom, worktrees, fabricengine.BinaryLabel())
			}
			return outcome.stampStale(), nil
		}
	}
}

// reconcilePair reconciles the one pair whose root is pairPath, whatever the stamp says.
// It mails nothing; the keys it moved are in the log.
func reconcilePair(geom Geometry, pairPath, revision string, hooks walkHooks) error {
	worktrees, err := fabricengine.CodeWorktrees(geom.WorktreePath)
	if err != nil {
		return fmt.Errorf("hubreconcile: list code worktrees: %w", err)
	}
	for _, w := range worktrees {
		if w.Path == pairPath {
			_, _, err := reconcileWorktree(geom.BoardDir, w, revision, hooks)
			return err
		}
	}
	return fmt.Errorf("hubreconcile: %s is not one of the hub's code worktrees", pairPath)
}

// findPrime returns the main code worktree of a listing.
func findPrime(worktrees []fabriclayout.CodeWorktree) (fabriclayout.CodeWorktree, bool) {
	for _, w := range worktrees {
		if w.Main {
			return w, true
		}
	}
	return fabriclayout.CodeWorktree{}, false
}

// spawnBoardSync starts the detached board sync of a board dir.
// It is a variable so a test can record the call.
var spawnBoardSync = boardengine.SpawnSync

// reconcileHubWide reconciles the board's hub-wide config, seeded from the prime's anchor, and commits what it wrote.
// The board is pulled first: when it cannot be brought up to date, nothing is written and skipped is true.
// Each config file in the prime's own tracked layer is folded into the board's file and removed.
// The prime's value wins on a key both set, and the prime commits the removal once the board's commit lands.
// A registered reinterpretation whose board marker is absent is judged against the hub's worktrees and applied,
// but a board with no module's config file after the fold gets every marker instead, so none is applied to it or mailed.
// The commit takes the folded board files, the markers, each seed-only template base written,
// and each heddle file at the board's root whose rendered bytes changed.
// The hub's account letter list, when set, takes each letter it lacks that an older build's account number is renamed to,
// so the commit lands before any rename to that letter.
// A failed board write restores the prime's files and the board's config and heddle files to their prior bytes,
// and removes each marker or template base it wrote.
// Once the commit lands, the hub's orch is mailed what the reinterpretations rewrote or flagged,
// and what the seed-only files took from their template or kept against it.
// A successful write, with or without a commit, starts a detached board sync that it never waits on,
// so a hub-wide commit an earlier run left unpushed is pushed too.
// A refused push reaches the orch as a failed-push record, and a sync that does not start is only logged.
// Once the commit lands, moved lists the lines of the old keys the board's files moved; a skipped write moves none.
// foldDeferred reports that a prime config file was held back, or that the prime's removal commit failed.
// Once the commit lands, entryCarries holds the entry carry of each change the commit marked as applied.
func reconcileHubWide(boardDir string, prime fabriclayout.CodeWorktree, worktrees []fabriclayout.CodeWorktree, label string, hooks walkHooks) (skipped, foldDeferred bool, moved []string, entryCarries []entryCarry, err error) {
	bolt := fabricengine.NewBolt(boardDir)
	var prior map[string][]byte
	primeBefore := map[string][]byte{}
	var fold primeFold
	var notices, followed, movedKeys []string
	var carries []entryCarry
	write := fabricengine.BoltWrite{
		Message: "lym: reconcile hub-wide config for build " + label,
		Write: func() ([]string, error) {
			var err error
			prior, err = snapshotConfig(boardDir)
			if err != nil {
				return nil, err
			}
			for _, file := range heddleengine.BoltFiles() {
				if err := snapshotFile(prior, filepath.Join(boardDir, file.Name)); err != nil {
					return nil, err
				}
			}
			if err := snapshotPrimeConfig(primeBefore, prime); err != nil {
				return nil, err
			}
			if fold, err = foldPrimeConfig(boardDir, prime); err != nil {
				return nil, err
			}
			marked, err := MarkReinterpretationsOnFirstWrite(boardDir)
			if err != nil {
				return nil, err
			}
			results, err := configsync.ReconcileHubWideAt(boardDir, prime.Anchor, configsync.HubWideOptions{Apply: true, SeedDefaults: true})
			if err != nil {
				return nil, err
			}
			written := append(append([]string(nil), fold.boardFiles...), marked...)
			followed, movedKeys = nil, nil
			for _, result := range results {
				followed = append(followed, followedLines(result)...)
				movedKeys = append(movedKeys, result.Moved...)
				files := result.ChangedFilesRel()
				if len(files) == 0 {
					continue
				}
				logResult(boardDir, result)
				written = appendMissing(written, files...)
			}
			reinterpreted, lines, applied, err := applyReinterpretations(reinterpretationModules(), boardDir, hubWorktrees(worktrees))
			if err != nil {
				return nil, err
			}
			carries = applied
			lettersWritten, letterLines, err := addRenamedAccountLetters(boardDir, worktrees)
			if err != nil {
				return nil, err
			}
			reinterpreted = append(reinterpreted, lettersWritten...)
			written = appendMissing(written, reinterpreted...)
			notices = append(append(lines, fold.lines...), letterLines...)
			written = append(written, renderHeddleFiles(boardDir)...)
			if hooks.afterHubWideWrite != nil {
				if err := hooks.afterHubWideWrite(); err != nil {
					return nil, err
				}
			}
			return written, nil
		},
	}
	res, err := bolt.PullThenCommitWritten(context.Background(), []fabricengine.BoltWrite{write}, fabricengine.NewMutations(filepath.Dir(boardDir)))
	if err != nil {
		failure := boardErrorFor(boardDir, err)
		if restoreErr := restoreConfig(primeBefore); restoreErr != nil {
			failure.Err = errors.Join(failure.Err, fmt.Errorf("restore the prime's config: %w", restoreErr))
		}
		return false, false, nil, nil, failRestoringConfig(prior, failure)
	}
	if res.Skipped != "" {
		if restoreErr := restoreConfig(primeBefore); restoreErr != nil {
			return false, false, nil, nil, &WorktreeError{Worktree: prime.Path, Err: fmt.Errorf("restore the prime's config: %w", restoreErr)}
		}
		return true, false, nil, nil, nil
	}
	foldDeferred = fold.deferred
	if err := commitPrimeFold(prime, fold.primeFiles, label); err != nil {
		logger.Warn("hubreconcile: the prime's folded config files are removed but not committed, so the build stamp stays stale", "worktree", prime.Path, "error", err,
			"way_forward", "fix the cause the error names; the next verb that loads a reconciled config commits the removal")
		foldDeferred = true
	}
	// The events are recorded here, since the board's write lock is held for the whole write.
	recordConfigChanges(boardDir, prime.Anchor, configengine.LayerWorktree, primeBefore)
	recordConfigChanges(boardDir, boardDir, configengine.LayerDefault, prior)
	recordConfigWriter(boardDir)
	notifyReinterpretations(boardDir, label, notices)
	notifyTemplateFollowed(boardDir, label, followed)
	if err := spawnBoardSync(boardDir); err != nil {
		logger.Warn("hubreconcile: the detached board sync did not start, so the board's commits wait for the board's next push", "board", boardDir, "committed", res.Committed, "error", err)
	}
	return false, foldDeferred, movedKeys, carries, nil
}

// recordConfigWriter writes the running build's identity to the config writer file of the hub at boardDir.
// A file that names a newer build is kept, so a build older than the one that wrote the hub's config never erases it.
// A failed write is logged and leaves the file as it was.
func recordConfigWriter(boardDir string) {
	running := buildvcs.Running()
	if configengine.ConfigWriterIsNewer(boardDir, running) {
		return
	}
	data, err := json.MarshalIndent(running, "", "  ")
	if err == nil {
		err = fsx.AtomicWriteBytes(configengine.ConfigWriterPath(boardDir), append(data, '\n'))
	}
	if err != nil {
		logger.Warn("hubreconcile: the config writer file was not written, so a newer build's config refusal is not told apart from a config at fault",
			"board", boardDir, "error", err)
	}
}

// renderHeddleFiles renders every file heddle shows at the root of boardDir afresh.
// It returns the names of those whose bytes changed.
// The shipped entries and the orch role they show change with a lym build while heddle.json stays as it is.
// A failed render, such as of a heddle store that does not load, is only logged and leaves its file as it was.
func renderHeddleFiles(boardDir string) []string {
	var changed []string
	for _, file := range heddleengine.BoltFiles() {
		written, err := file.Render(boardDir)
		if err != nil {
			logger.Warn("hubreconcile: a heddle file was not rendered and stays as it was", "board", boardDir, "file", file.Name, "error", err,
				"way_forward", "fix the cause the error names; the next `lym heddle set` or `lym heddle remove` renders it")
			continue
		}
		if written {
			changed = append(changed, file.Name)
		}
	}
	return changed
}

// WorktreeCommitSubjectPrefix opens the subject of the commit a walk makes of one worktree's reconciled config files.
// The build's revision follows it.
const WorktreeCommitSubjectPrefix = "lym: reconcile config for build "

// reconcileWorktree reconciles and commits one code worktree's config.
// It reports skipped when a merge in progress keeps the worktree from being written or committed.
// A skipped worktree leaves the build stamp stale.
// A pair that is incomplete or has been removed is passed over without being reported skipped.
// A failure after the reconcile returned restores the files the walk wrote to their prior bytes.
// Nothing written is then left uncommitted.
// A file another process wrote meanwhile, such as an operator's local override, keeps its bytes.
// Where that file is the worktree's beam.yaml, the marker of its autonomy cells' level names stays beside it.
// A failure inside the reconcile names no file it wrote, so it restores every config file under the worktree's anchor.
// Files in a commit that landed keep their new bytes, even when a later step of the commit fails.
// A renamed per-task value in the worktree's own beam.yaml is rewritten to the value that now means the same,
// and the same commit carries the file.
// So is an older build's account value there, except a number whose letter the hub's account letter list lacks,
// and every number while the board file holding that list has uncommitted changes.
// Such a number stays, and the worktree is reported skipped so a later walk renames it.
// The commit also carries the marker that the file's autonomy cells use the current level names, where it is absent.
// moved lists the lines of the old keys moved and the values renamed in files that keep their new bytes.
// A restore leaves none.
func reconcileWorktree(boardDir string, w fabriclayout.CodeWorktree, revision string, hooks walkHooks) (skipped bool, moved []string, err error) {
	if !w.Main {
		complete, reason, err := fabricengine.PairCompleteAt(w.Path)
		if err != nil {
			skipped, failure := passOverOrFail(w.Path, err)
			return skipped, nil, failure
		}
		if !complete {
			logger.Info("hubreconcile: skipping an incomplete pair", "worktree", w.Path, "reason", reason)
			return false, nil, nil
		}
	}

	f, err := fabricengine.OpenCodeWorktree(w.Path)
	if err != nil {
		skipped, failure := passOverOrFail(w.Path, err)
		return skipped, nil, failure
	}
	// The rendered files are git-excluded, so no commit or merge below touches them.
	// A failed render is only logged and never fails the walk.
	_ = fabricengine.NotifyWorktreeMadeAt(w.Path)
	blocked, err := f.MergeBlocked()
	if err != nil {
		return false, nil, &WorktreeError{Worktree: w.Path, Err: err}
	}
	if blocked {
		logger.Info("hubreconcile: skipping a worktree that is mid-merge", "worktree", w.Path)
		return true, nil, nil
	}

	prior, err := snapshotConfig(w.Anchor)
	if err != nil {
		return false, nil, &WorktreeError{Worktree: w.Path, Err: err}
	}
	results, err := configsync.ReconcileAll(w.Anchor, boardDir, configsync.Options{Apply: true})
	if err != nil {
		if _, statErr := os.Stat(w.Path); errors.Is(statErr, fs.ErrNotExist) {
			logger.Info("hubreconcile: skipping a worktree removed during the walk", "worktree", w.Path)
			return false, nil, nil
		}
		return false, nil, failRestoringConfig(prior, worktreeErrorFor(w.Path, err))
	}

	// From here a failure restores only the files this walk wrote that still hold the bytes it left,
	// so a file another process writes meanwhile, such as an operator's local override, keeps its bytes.
	written := map[string][]byte{}
	for _, result := range results {
		if !result.Applied {
			continue
		}
		if err := snapshotFile(written, appliedResultFile(w.Anchor, result)); err != nil {
			return false, nil, failRestoringConfig(prior, &WorktreeError{Worktree: w.Path, Err: err})
		}
	}

	anchorRel, err := filepath.Rel(w.Path, w.Anchor)
	if err != nil {
		return false, nil, failRestoringConfig(ownWrites(prior, written), &WorktreeError{Worktree: w.Path, Err: err})
	}
	var files []string
	for _, result := range results {
		if !result.Applied {
			continue
		}
		logResult(w.Path, result)
		moved = append(moved, result.Moved...)
		if result.Layer != configengine.LayerWorktree {
			continue
		}
		files = appendMissing(files, filepath.Join(anchorRel, configengine.ConfigFileRel(result.Module)))
	}
	letters, holdNumbers, err := accountLettersForRename(boardDir)
	if err != nil {
		return false, nil, failRestoringConfig(ownWrites(prior, written), &WorktreeError{Worktree: w.Path, Err: err})
	}
	beamModule := dobbyengine.ConfigSpec().Name
	beamFile := configengine.ConfigFile(w.Anchor, beamModule)
	renamed, held, err := dobbyengine.RenameWorktreeValues(boardDir, w.Anchor, letters, holdNumbers)
	if err != nil || len(renamed) > 0 {
		if snapshotErr := snapshotFile(written, beamFile); snapshotErr != nil {
			return false, nil, failRestoringConfig(prior, &WorktreeError{Worktree: w.Path, File: beamFile, Module: beamModule, Err: errors.Join(err, snapshotErr)})
		}
	}
	if err != nil {
		return false, nil, failRestoringConfig(ownWrites(prior, written), &WorktreeError{Worktree: w.Path, File: beamFile, Module: beamModule, Err: err})
	}
	if held {
		logger.Info("hubreconcile: an account number in the worktree's beam.yaml keeps its value until the hub's committed account letter list holds its letter",
			"worktree", w.Path, "list", accountLettersKeyName, "letters", letters, "list_uncommitted", holdNumbers)
	}
	if len(renamed) > 0 {
		logger.Info("hubreconcile: renamed beam values rewritten", "worktree", w.Path, "lines", renamed)
		moved = append(moved, renamed...)
		if beamRel := filepath.Join(anchorRel, configengine.ConfigFileRel(beamModule)); !slices.Contains(files, beamRel) {
			files = append(files, beamRel)
		}
	}
	markerRel, err := markCellNames(boardDir, w)
	if err == nil && markerRel != "" {
		files = append(files, filepath.Join(anchorRel, markerRel))
		err = snapshotFile(written, filepath.Join(w.Anchor, markerRel))
	}
	if err != nil {
		return false, nil, failRestoringConfig(ownWritesKeepingCellMarker(prior, written, w.Anchor), &WorktreeError{Worktree: w.Path, Err: err})
	}

	// The commit can take long, and another process may write a config file of the worktree meanwhile.
	// Such a file may be an operator's local override.
	// A failed commit restores only the files the walk wrote, so that write stands.
	if hooks.beforeCommit != nil {
		hooks.beforeCommit(w.Path)
	}
	if len(files) == 0 {
		recordConfigChanges(boardDir, w.Anchor, configengine.LayerWorktree, prior)
		return held, moved, nil
	}
	res, err := f.Commit(files, WorktreeCommitSubjectPrefix+revision, nil, fabricengine.SyncOptions{})
	if err != nil {
		switch classifyCommitFailure(res.Committed(), err) {
		case keepCommitted:
			recordConfigChanges(boardDir, w.Anchor, configengine.LayerWorktree, prior)
			return false, moved, &WorktreeError{Worktree: w.Path, Err: err}
		case restoreAndSkip:
			if restoreErr := restoreConfig(ownWritesKeepingCellMarker(prior, written, w.Anchor)); restoreErr != nil {
				return false, nil, &WorktreeError{Worktree: w.Path, Err: restoreErr}
			}
			logger.Info("hubreconcile: a merge began before the commit, so the config was restored", "worktree", w.Path)
			return true, nil, nil
		}
		return false, nil, failRestoringConfig(ownWritesKeepingCellMarker(prior, written, w.Anchor), &WorktreeError{Worktree: w.Path, Err: err})
	}
	recordConfigChanges(boardDir, w.Anchor, configengine.LayerWorktree, prior)
	return held, moved, nil
}

// carryMovedRunSettings moves the old keys of the run_settings held by the entries of the board at boardDir.
// It also renames a renamed beam.pull_request or beam.autonomy value there.
// Every later seed of the entry would refuse such a value.
// In the same write it renames an older build's value in each entry's account field, run_settings or not:
// default to auto, and an account number from 1 to 26 to the letter at that position.
// A number whose letter the hub's account letter list lacks stays.
// So does every number while the board file holding that list has uncommitted changes.
// The carry is then reported skipped, so a later walk renames it.
// It also runs each of carries, the entry carries of the changes this walk applied, over every entry's run_settings.
// Their markers are already committed, so a failed write leaves those values for the operator.
// An account letter list that does not read holds every account number and still runs the carries.
// It mails the hub's orch one line of what it moved and renamed.
// A failed read or write is logged and reported as skipped, so the next walk tries again.
func carryMovedRunSettings(boardDir, label string, hooks walkHooks, carries []entryCarry) (skipped bool) {
	letters, holdNumbers, err := accountLettersForRename(boardDir)
	lettersUnread := err != nil
	if lettersUnread {
		logger.Warn("hubreconcile: the board entries' account numbers were not renamed, since the hub's account letter list does not read", "board", boardDir, "error", err,
			"way_forward", "fix the cause the error names; the next verb that loads a reconciled config retries the rename")
		if len(carries) == 0 {
			return true
		}
		letters, holdNumbers = nil, true
	}
	held := false
	lines, err := boardengine.RewriteEntrySettings(boardDir, func(_ string, entry boardengine.EntrySettings) (boardengine.EntrySettings, []string, error) {
		var changes []string
		if len(entry.RunSettings) > 0 {
			settings, moved, err := configreg.MoveRunSettings(entry.RunSettings)
			if err != nil {
				return boardengine.EntrySettings{}, nil, err
			}
			settings, renamed := dobbyengine.RenameRunSettingsValues(settings)
			changes = append(moved, renamed...)
			for _, carry := range carries {
				var carried []string
				settings, carried = carry(settings)
				changes = append(changes, carried...)
			}
			entry.RunSettings = settings
		}
		account, line, accountHeld := dobbyengine.RenameEntryAccount(entry.Account, letters, holdNumbers)
		held = held || accountHeld
		if line != "" {
			entry.Account = account
			changes = append(changes, line)
		}
		return entry, changes, nil
	}, hooks.afterRunSettingsCarrySave)
	if err != nil {
		logger.Warn("hubreconcile: the board entries' run_settings were not carried to their new key names and values", "board", boardDir, "error", err,
			"way_forward", "fix the cause the error names; the next verb that loads a reconciled config retries the carry")
		if len(carries) > 0 {
			logger.Warn("hubreconcile: a reinterpretation's carry of the board entries' run_settings did not run and is not retried, since its marker is committed",
				"board", boardDir, "way_forward", "set the values its notice names with `lym board upsert` on each entry")
		}
		return true
	}
	if held {
		logger.Info("hubreconcile: an account number in a board entry's account field keeps its value until the hub's committed account letter list holds its letter",
			"board", boardDir, "list", accountLettersKeyName, "letters", letters, "list_uncommitted", holdNumbers)
	}
	if len(lines) == 0 {
		return held || lettersUnread
	}
	line := fmt.Sprintf("%s lym build %s moved the board entries' run_settings keys to their new names and renamed their retired values, account fields included: %s", noticePrefix, label, strings.Join(lines, "; "))
	logger.Info("hubreconcile: the board entries' run_settings were carried to their new keys and values", "board", boardDir, "lines", lines)
	mailOrch(boardDir, line)
	return held || lettersUnread
}

// notifyMovedKeys logs the lines of the old config keys a walk moved to their new names and the values it renamed.
// It mails them as one line to the hub's orch; with no lines, it sends nothing.
func notifyMovedKeys(boardDir, label string, lines []string) {
	if len(lines) == 0 {
		return
	}
	line := fmt.Sprintf("%s lym build %s moved config keys to their new names and renamed retired values in the worktrees' own files: %s", noticePrefix, label, strings.Join(lines, "; "))
	logger.Info("hubreconcile: old config keys were moved to their new names and renamed values rewritten", "board", boardDir, "lines", lines)
	mailOrch(boardDir, line)
}

// failRestoringConfig puts a snapshot back after a failure that followed the config write, and returns failure.
// A written file left uncommitted would match its template on the retry, so the retry would never commit it.
// A failed restore is joined into failure's cause.
func failRestoringConfig(prior map[string][]byte, failure *WorktreeError) *WorktreeError {
	if err := restoreConfig(prior); err != nil {
		failure.Err = errors.Join(failure.Err, fmt.Errorf("restore config: %w", err))
	}
	return failure
}

// passOverOrFail maps an error from opening a worktree.
// A path that no longer exists is passed over; any other error fails the walk.
func passOverOrFail(worktreePath string, err error) (skipped bool, failure error) {
	var missing *fabricengine.ErrMissingPath
	if errors.As(err, &missing) {
		logger.Info("hubreconcile: skipping a worktree that no longer exists", "worktree", worktreePath)
		return false, nil
	}
	return false, &WorktreeError{Worktree: worktreePath, Err: err}
}

// worktreeErrorFor wraps a reconcile failure, taking the file and module from a *configsync.FileError.
// A template base is not a file the module's editor repairs.
// A failure naming one carries no module, so its way forward is the file alone.
func worktreeErrorFor(worktree string, err error) *WorktreeError {
	var fileErr *configsync.FileError
	if errors.As(err, &fileErr) {
		module := fileErr.Module
		if configengine.IsTemplateBaseFile(fileErr.Path) {
			module = ""
		}
		return &WorktreeError{Worktree: worktree, File: fileErr.Path, Module: module, Err: fileErr.Err}
	}
	return &WorktreeError{Worktree: worktree, Err: err}
}

// boardErrorFor wraps a failure at the board dir, and marks the error so its way forward names the board.
func boardErrorFor(boardDir string, err error) *WorktreeError {
	failure := worktreeErrorFor(boardDir, err)
	failure.Board = true
	return failure
}

// followedLines renders one line per change a board result carried from the template into a present seed-only file.
// Each operator value kept against the template gets a line too, naming the module's file.
// Any other result renders none.
func followedLines(result configsync.Result) []string {
	module, ok := configreg.Lookup(result.Module)
	if !ok || !module.SeedOnly || result.Seed != configsync.SeedHub {
		return nil
	}
	file := result.Module + ".yaml"
	var lines []string
	for _, path := range result.Added {
		lines = append(lines, file+" added "+path)
	}
	for _, change := range result.Updated {
		lines = append(lines, file+" updated "+change)
	}
	for _, path := range result.Removed {
		lines = append(lines, file+" removed "+path)
	}
	for _, kept := range result.Differs {
		lines = append(lines, file+" kept the hub's "+kept)
	}
	return lines
}

// notifyTemplateFollowed logs what the walk carried into the hub's seed-only files and kept against the template.
// It mails the same, as one line, to the hub's orch.
// With no lines, it sends nothing.
func notifyTemplateFollowed(boardDir, label string, lines []string) {
	if len(lines) == 0 {
		return
	}
	line := fmt.Sprintf("%s lym build %s carried template changes into the hub's operator-owned config files, keeping every value the operator set: %s; each kept value is the operator's to settle with lym config <module>", noticePrefix, label, strings.Join(lines, "; "))
	logger.Info("hubreconcile: a seed-only config file followed its template", "board", boardDir, "lines", lines)
	mailOrch(boardDir, line)
}

// logResult logs one changed module.
func logResult(worktree string, result configsync.Result) {
	logger.Info("hubreconcile: config changed", "worktree", worktree, "module", result.Module,
		"added", result.Added, "removed", result.Removed, "updated", result.Updated, "differs", result.Differs, "templateBase", result.WroteTemplateBase,
		"preserved", result.Preserved, "keptExtra", result.KeptExtra, "dropped", result.Dropped, "moved", result.Moved)
}

// fileExists reports whether path names an existing file.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// appendMissing appends each of paths that list does not hold yet, in order.
func appendMissing(list []string, paths ...string) []string {
	for _, path := range paths {
		if !slices.Contains(list, path) {
			list = append(list, path)
		}
	}
	return list
}

// snapshotConfig returns the bytes of every file that a reconcile under anchor may write or remove,
// and maps an absent one to nil.
// These are every file in the config dir, every module's config and local override file,
// each seed-only module's template base and the reinterpretation markers under anchor.
// The config and local override file of every module a cross-module move names are covered too, retired modules included,
// so a restore puts back a file the move emptied and removes one it created.
func snapshotConfig(anchor string) (map[string][]byte, error) {
	prior := make(map[string][]byte)
	configDir := configengine.ConfigDir(anchor)
	entries, err := os.ReadDir(configDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("snapshot config dir %s: %w", configDir, err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(configDir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("snapshot %s: %w", path, err)
		}
		prior[path] = data
	}
	// The reinterpretation markers are snapshotted too, so a restore removes one a failed walk wrote.
	// The board then stays unmarked for the next walk.
	var paths []string
	for _, module := range configreg.Modules() {
		paths = append(paths, configengine.ConfigFile(anchor, module.Name), configengine.LocalFile(anchor, module.Name))
		if module.SeedOnly {
			paths = append(paths, configengine.TemplateBaseFile(anchor, module.Name))
		}
		for _, move := range module.Spec().CrossMoves {
			paths = append(paths, configengine.ConfigFile(anchor, move.Module), configengine.LocalFile(anchor, move.Module))
		}
	}
	for _, module := range reinterpretationModules() {
		for _, change := range module.Reinterpretations {
			paths = append(paths, configengine.ReinterpretedMarker(anchor, change.ID))
		}
	}
	for _, path := range paths {
		if err := snapshotFile(prior, path); err != nil {
			return nil, err
		}
	}
	return prior, nil
}

// snapshotFile records in prior the bytes of the file at path, or nil when it is absent.
func snapshotFile(prior map[string][]byte, path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		prior[path] = nil
		return nil
	}
	if err != nil {
		return fmt.Errorf("snapshot %s: %w", path, err)
	}
	prior[path] = data
	return nil
}

// appliedResultFile returns the path of the file under anchor that the applied reconcile result wrote.
func appliedResultFile(anchor string, result configsync.Result) string {
	if result.Layer == configengine.LayerLocal {
		return configengine.LocalFile(anchor, result.Module)
	}
	return configengine.ConfigFile(anchor, result.Module)
}

// ownWrites returns the part of the snapshot prior that a walk's own writes changed and no one has written since.
// written holds each file the walk wrote, with the bytes it left there, or nil for a file it removed.
// A file whose bytes on disk still equal those bytes is the walk's own write.
// A file another process wrote after the walk is left out, so a restore keeps that process's bytes.
func ownWrites(prior, written map[string][]byte) map[string][]byte {
	own := map[string][]byte{}
	for path, left := range written {
		before, snapshotted := prior[path]
		if !snapshotted {
			continue
		}
		current, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			current, err = nil, nil
		}
		if err == nil && sameSnapshotBytes(current, left) {
			own[path] = before
		}
	}
	return own
}

// ownWritesKeepingCellMarker returns the part of prior that ownWrites returns for the worktree at anchor.
// It leaves out the marker of the cell names when another process has changed the worktree's beam.yaml.
// A cell that process set at off counts only beside the marker.
func ownWritesKeepingCellMarker(prior, written map[string][]byte, anchor string) map[string][]byte {
	own := ownWrites(prior, written)
	beamFile := configengine.ConfigFile(anchor, dobbyengine.ConfigSpec().Name)
	if _, restored := own[beamFile]; restored {
		return own
	}
	current, err := os.ReadFile(beamFile)
	if errors.Is(err, fs.ErrNotExist) {
		current, err = nil, nil
	}
	if err == nil && !sameSnapshotBytes(current, prior[beamFile]) {
		delete(own, configengine.ReinterpretedMarker(anchor, dobbyengine.AutonomyOffOnReinterpretationID))
	}
	return own
}

// sameSnapshotBytes reports whether two snapshot entries hold the same file.
// They do when both are absent, or both are present with equal bytes.
func sameSnapshotBytes(a, b []byte) bool {
	return (a == nil) == (b == nil) && bytes.Equal(a, b)
}

// restoreConfig writes every file of a snapshot back to its prior bytes, removing the files it recorded as absent.
// It attempts every file and returns the failures joined, so one failed write does not skip the rest.
func restoreConfig(prior map[string][]byte) error {
	var errs []error
	for path, data := range prior {
		if data == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		if err := fsx.AtomicWriteBytes(path, data); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
