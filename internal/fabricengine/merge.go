// merge.go implements the merge verbs MergeIn, MergeInAt and Merge: their reads, their lock and their actions.
// Every verb merges the warp checkout alone; the weft is not a merge participant.
// MergeIn merges a source branch into the current pair's own warp checkout;
// it leaves any conflicts there for resolution.
// Merge merges a source branch into a target pair the caller opened a handle on.
// It can squash and expects no conflicts.
// A warp-side conflict self-aborts and returns *ErrMergeInRequired.
// Conflicts resolve in the source pair's own worktree, not the target's.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// lockWaitHook is a test seam, nil in production.
// When set, it is called with a lock's path just before a verb waits to acquire a lock the package signals its wait on.
// An atomic pointer lets parallel tests read it without a race.
var lockWaitHook atomic.Pointer[func(lockPath string)]

// acquireWeftWriteLock takes the weft write lock in lockDir for a merge verb.
func acquireWeftWriteLock(lockDir string) (*lock.FileLock, error) {
	return acquireHookedLock(filepath.Join(lockDir, weftWriteLockFile))
}

// acquireHookedLock takes the lock at lockPath, waiting while another holder has it.
// When lockWaitHook is installed, it is called with the lock's path before the wait starts.
func acquireHookedLock(lockPath string) (*lock.FileLock, error) {
	signalLockWait(lockPath)
	return lock.AcquireWriteLock(lockPath)
}

// signalLockWait calls lockWaitHook, when it is installed, with the path of a lock a verb is about to wait for.
func signalLockWait(lockPath string) {
	if hook := lockWaitHook.Load(); hook != nil {
		(*hook)(lockPath)
	}
}

// mergeNoConflicts is the empty, non-nil Conflicts value of a MergeResult with no conflicts.
// It keeps a caller's JSON from ever seeing a "null" conflicts field.
var mergeNoConflicts = []string{}

// finalizeMergeResult stamps the two envelope fields every merge verb result carries on each return:
// the accumulated mutation record, and a non-nil Conflicts slice.
// Each verb calls it from a deferred call on its named result, so it runs on every return, error returns included.
// Without it, error returns would marshal a nil slice as "conflicts": null.
func finalizeMergeResult(res *fabriclayout.MergeResult, rec *Mutations) {
	res.Mutations = rec.Snapshot()
	if res.Conflicts == nil {
		res.Conflicts = mergeNoConflicts
	}
}

// MergeIn merges source into f's current pair's warp checkout; the weft side is not a merge participant.
// Conflicts are a result state, not an error.
// A call that produces conflicts returns (MergeResult{Conflicts: […]}, nil) and leaves the pair mid-merge.
// The caller resolves that merge with MergeContinue or MergeAbort. MergeIn never squashes.
func (f *Fabric) MergeIn(source string) (res fabriclayout.MergeResult, err error) {
	_, res, err = f.runMerge(fabriclayout.MergeVerbMergeIn, source, "", fabriclayout.MergeOptions{})
	return res, err
}

// MergeInAt merges the commit warpSHA into f's current pair's warp checkout.
// The code side takes warpSHA, not the pick the freshness rule makes for source.
// source still names the merge: the merge state records it as the merged branch.
// So MergeContinue and MergeAbort treat the call as a merge-in of source.
// A warpSHA that names no commit in the pair's code repository fails the source-not-found guard.
// Nothing is merged in that case.
// The records side and every other guard still resolve from source.
func (f *Fabric) MergeInAt(source, warpSHA string) (res fabriclayout.MergeResult, err error) {
	_, res, err = f.runMerge(fabriclayout.MergeVerbMergeIn, source, warpSHA, fabriclayout.MergeOptions{})
	return res, err
}

// Merge merges source into f's target pair's warp checkout.
// The caller opens f on that pair's worktree with lymcwd.ResolveWorktree and fabricengine.Open.
// Fabric never picks the target pair's topology itself.
// The weft side is not a merge participant.
// Merge can squash (opts.Squash) and expects a conflict-free merge.
// A warp-side conflict aborts the warp side back to its pre-merge SHA and returns *ErrMergeInRequired.
// Conflicts resolve in the source pair's worktree, not the target's.
// The caller runs MergeIn there, then retries Merge.
// Before merging, Merge syncs the target's warp side to its upstream by fetching, then fast-forwarding only.
// A target merely behind its upstream therefore merges cleanly instead of being refused.
// The guard stage checks the not-synced precondition before anything is fetched,
// so it cannot see a divergence the checkout has not learned about yet.
// The sync step checks it again after the fetch and refuses with the same not-synced reason.
// The fetch runs before the weft write lock is taken, and the check and fast-forward run inside it.
// The fast-forward mutates the warp checkout while no merge record exists yet, so only the lock serializes it.
func (f *Fabric) Merge(source string, opts fabriclayout.MergeOptions) (res fabriclayout.MergeResult, err error) {
	_, res, err = f.runMerge(fabriclayout.MergeVerbMerge, source, "", opts)
	return res, err
}

// mergeRun is one run of a merge or lifecycle flow: its facts, and what its actions leave for the reads after them.
type mergeRun struct {
	f     *Fabric
	rec   *Mutations
	facts fabriccore.MergeFacts
	// attempt is the outcome of the merge start, and startErr the error it failed with.
	attempt   string
	startErr  error
	concluded string
	last      error
}

// runMerge runs the flow of verb and returns the snapshot it ended on, beside the verb's result.
// toldSHA is the commit the code side merges instead of the source's own pick, empty for that pick.
func (f *Fabric) runMerge(verb, source, toldSHA string, opts fabriclayout.MergeOptions) (snapshot fabriccore.Snapshot, res fabriclayout.MergeResult, err error) {
	run := &mergeRun{f: f, rec: NewMutations(filepath.Dir(f.warpPath))}
	defer func() { finalizeMergeResult(&res, run.rec) }()
	run.facts = fabriccore.MergeFacts{
		Verb: verb, Source: source, ToldSHA: toldSHA,
		Squash: opts.Squash, NoFastForward: opts.NoFastForward, Message: opts.Message,
		Separator: os.PathSeparator,
	}

	rule := fabriccore.MergeRule
	if verb == fabriclayout.MergeVerbMergeIn {
		rule = fabriccore.MergeInRule
	}
	snapshot, err = runRule(rule, rule(fabriccore.Snapshot{}), snapshotRead(run.read), run.lock, keepingLastError(&run.last, run.runners()), nil)
	if err == nil {
		if lastFailed(snapshot) {
			err = run.last
		} else if run.startErr != nil {
			// The error is the same whichever side failed; only the wrapped git cause varies.
			err = fmt.Errorf("fabricengine: merge attempt failed: %w", run.startErr)
		}
	}
	if err != nil {
		return snapshot, fabriclayout.MergeResult{}, err
	}

	verdict := fabriccore.MergeVerdict(snapshot)
	if err := f.stopError(verdict, source); err != nil {
		return snapshot, fabriclayout.MergeResult{}, err
	}
	return snapshot, fabriclayout.MergeResult{
		AlreadyUpToDate: verdict.AlreadyUpToDate,
		Conflicts:       verdict.Conflicts,
		Committed:       verdict.Committed,
	}, nil
}

// lastFailed reports whether the last action of snapshot's flow did not finish done.
func lastFailed(snapshot fabriccore.Snapshot) bool {
	n := len(snapshot.Outcomes)
	return n > 0 && snapshot.Outcomes[n-1].Class != fabriccore.OutcomeDone
}

// stopError returns the error a merge verdict that stopped on a refusal stands for, or nil when it did not stop.
// source names the branch a merge-in-required stop asks the caller to merge in.
func (f *Fabric) stopError(verdict fabriccore.MergeOutcome, source string) error {
	switch verdict.Stop {
	case fabriccore.MergeStopForeign:
		return &ErrForeignMergeState{}
	case fabriccore.MergeStopNoMerge:
		return &ErrNoMergeInProgress{}
	case fabriccore.MergeStopGuard:
		return newMergeGuardError(verdict.Reasons).withDirt(f.warpPath, verdict.DirtyPaths)
	case fabriccore.MergeStopMergeInRequired:
		return &ErrMergeInRequired{Source: source}
	case fabriccore.MergeStopNotConflicted:
		return fmt.Errorf("fabricengine: %s", fabriccore.NotConflictedText(verdict.Path))
	}
	return nil
}

// lock takes the weft write lock for the phase under lock.
func (m *mergeRun) lock(phase fabriccore.Phase) (func(), error) {
	if phase != fabriccore.PhaseUnderLock {
		return func() {}, nil
	}
	lockDir, err := m.f.ensureWeftLockDir()
	if err != nil {
		return nil, err
	}
	fileLock, err := acquireWeftWriteLock(lockDir)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	return func() { _ = fileLock.Release() }, nil
}

// read fills the snapshot of a merge.
// Under the lock every part is read again, so a read made before the wait never decides what is mutated.
func (m *mergeRun) read(phase fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	pair := &m.facts.Early
	if phase == fabriccore.PhaseUnderLock {
		pair = &m.facts.Locked
	}
	for _, field := range fields {
		if err := m.readField(field, pair); err != nil {
			return err
		}
	}
	snapshot.Merge = m.facts
	return nil
}

// readField reads one part of a merge, the pair's own state into pair.
func (m *mergeRun) readField(field fabriccore.Field, pair *fabriccore.MergePairFacts) error {
	f := m.f
	switch field {
	case fabriccore.FieldMergeGeometry:
		l, err := lymcwd.ResolveWorktree(f.warpPath)
		if err != nil {
			return fmt.Errorf("fabricengine: resolve layout for %s: %w", f.warpPath, err)
		}
		anchorRel, wiredNames, err := resolveMergeGeometry(l)
		if err != nil {
			return fmt.Errorf("fabricengine: resolve merge geometry for %s: %w", f.warpPath, err)
		}
		m.facts.GeometryRead, m.facts.AnchorRel, m.facts.WiredNames = true, anchorRel, wiredNames
	case fabriccore.FieldMergeRecord:
		record, err := f.loadMergeState()
		if err != nil {
			return err
		}
		pair.RecordRead, pair.Record = true, record
	case fabriccore.FieldMergeForeign:
		probes, err := f.readForeignProbes()
		if err != nil {
			return err
		}
		pair.ForeignRead, pair.Foreign = true, probes
	case fabriccore.FieldMergeDirty:
		_, paths, err := pairDirtyReason(f)
		if err != nil {
			return err
		}
		pair.DirtyRead, pair.DirtyPaths = true, paths
	case fabriccore.FieldMergeGuards:
		return m.readGuards()
	case fabriccore.FieldMergeUpToDate:
		head := m.facts.CodeStart
		if !m.facts.StartsRead {
			var err error
			if head, err = f.code.CurrentSHA(); err != nil {
				return fmt.Errorf("fabricengine: resolve checkout HEAD: %w", err)
			}
		}
		upToDate, err := f.code.IsAncestor(m.facts.CodeSource, head)
		if err != nil {
			return fmt.Errorf("fabricengine: classify merge source: %w", err)
		}
		m.facts.UpToDate = &upToDate
	case fabriccore.FieldMergeFetch:
		if err := m.fetchForSync(); err != nil {
			return wrapMergeSyncError(err)
		}
	case fabriccore.FieldMergeSync:
		if err := m.readSync(); err != nil {
			return wrapMergeSyncError(err)
		}
	case fabriccore.FieldMergeStarts:
		codeStart, err := f.code.CurrentSHA()
		if err != nil {
			return fmt.Errorf("fabricengine: resolve checkout HEAD: %w", err)
		}
		recordsStart, err := f.records.CurrentSHA()
		if err != nil {
			return fmt.Errorf("fabricengine: resolve checkout HEAD: %w", err)
		}
		m.facts.StartsRead, m.facts.CodeStart, m.facts.RecordsStart = true, codeStart, recordsStart
		m.facts.StartedAt = time.Now()
	case fabriccore.FieldMergeAttempt:
		m.facts.Attempt = m.attempt
	case fabriccore.FieldMergeConflicts:
		conflicts, err := f.code.ConflictedFiles()
		if err != nil {
			return err
		}
		m.facts.ConflictsRead, m.facts.CodeConflicts = true, conflicts
	case fabriccore.FieldMergeConclude:
		m.facts.Concluded = m.concluded
		side := &m.facts.Conclude
		// A continue concludes the recorded merge; a merge, which holds no record at its recheck, its own attempt.
		if record := m.facts.Locked.Record; record != nil {
			*side = record.CodeSide(*side)
		} else {
			side.Start, side.Source, side.Squash = m.facts.CodeStart, m.facts.CodeSource, m.facts.Squash
		}
		if _, _, ask := fabriccore.JudgeConcludeAdoption(*side); ask != fabriccore.MergeAskNone {
			return readConcludeAnswer(f.code, ask, side)
		}
	case fabriccore.FieldMergeHeads:
		wrap := func(err error) error {
			if m.facts.Verb == fabriccore.MergeVerbContinue {
				return fmt.Errorf("fabricengine: resolve checkout HEAD after merge: %w", err)
			}
			return err
		}
		codeHead, err := f.code.CurrentSHA()
		if err != nil {
			return wrap(err)
		}
		recordsHead, err := f.records.CurrentSHA()
		if err != nil {
			return wrap(err)
		}
		m.facts.HeadsRead, m.facts.CodeHead, m.facts.RecordsHead = true, codeHead, recordsHead
	case fabriccore.FieldMergeBothConflicts:
		wrap := func(err error) error {
			if m.facts.Verb == fabriccore.MergeVerbStageResolved {
				return fmt.Errorf("fabricengine: read conflicted files: %w", err)
			}
			return err
		}
		code, err := f.code.ConflictedFiles()
		if err != nil {
			return wrap(err)
		}
		records, err := f.records.ConflictedFiles()
		if err != nil {
			return wrap(err)
		}
		m.facts.ConflictsRead, m.facts.CodeConflicts, m.facts.RecordsConflicts = true, code, records
	case fabriccore.FieldMergeRemaining:
		m.facts.RemainingRead = true
		m.facts.Remaining = f.unifiedRemainingConflicts(m.facts.CodeConflicts, m.facts.RecordsConflicts)
	case fabriccore.FieldMergeRecorded:
		m.facts.Recorded = m.facts.Locked.Record.CodeSide(m.facts.Recorded)
		_, ask := fabriccore.JudgeRecordedMergeGone(m.facts.Recorded)
		return readRecordedMergeAnswer(f.code, f.warpPath, ask, &m.facts.Recorded)
	case fabriccore.FieldMergeLanded:
		m.facts.Conclude = m.facts.Locked.Record.CodeSide(m.facts.Conclude)
		_, ask := fabriccore.ConcludeMayHaveLanded(m.facts.Conclude)
		return readConcludeAnswer(f.code, ask, &m.facts.Conclude)
	case fabriccore.FieldMergeRecordsLanded:
		m.facts.RecordsConclude = m.facts.Locked.Record.RecordsSide(m.facts.RecordsConclude)
		_, ask := fabriccore.ConcludeMayHaveLanded(m.facts.RecordsConclude)
		return readConcludeAnswer(f.records, ask, &m.facts.RecordsConclude)
	default:
		return fmt.Errorf("fabricengine: a merge reads no %q", field)
	}
	return nil
}

// readGuards reads the head's attachment first and the source commits last.
// A merge into a target reads the pre-fetch sync state between the two.
func (m *mergeRun) readGuards() error {
	f := m.f
	detached, err := detachedHeadReason(f)
	if err != nil {
		return err
	}
	if m.facts.Verb == fabriclayout.MergeVerbMerge {
		notSynced, err := sideNotSyncedToUpstream(f.code, f.warpPath)
		if err != nil {
			return err
		}
		m.facts.NotSynced = notSynced
	}
	sources, sourceFound, err := resolveMergeSources(f, m.facts.Source)
	if err != nil {
		return err
	}
	m.facts.GuardsRead, m.facts.Detached = true, len(detached) > 0
	m.facts.SourceFound = sourceFound
	m.facts.CodeSource, m.facts.RecordsSource = sources.warpSHA, sources.weftSHA
	if told := m.facts.ToldSHA; told != "" {
		if _, err := f.code.CommitTree(told); err == nil {
			m.facts.ToldResolved, m.facts.CodeSource = true, told
		}
	}
	return nil
}

// fetchForSync fetches the code checkout's upstream, best-effort.
// A checkout with no upstream is not fetched.
// A fetch failure is logged and never fails the read.
func (m *mergeRun) fetchForSync() error {
	f := m.f
	_, hasUpstream, err := upstreamSHAAt(f.warpPath)
	if err != nil {
		return err
	}
	if hasUpstream {
		if err := f.code.Fetch(); err != nil {
			logger.Warn("fabricengine: best-effort fetch before merge sync failed", "side", "warp", "error", err)
		}
	}
	m.facts.Fetched = true
	return nil
}

// readSync classes the code checkout against its upstream as last fetched.
func (m *mergeRun) readSync() error {
	f := m.f
	upstream, hasUpstream, err := upstreamSHAAt(f.warpPath)
	if err != nil {
		return err
	}
	class, err := readSyncClass(f.code, f.warpPath, fabriccore.SyncFacts{Fetched: true, HasUpstream: hasUpstream, Upstream: upstream})
	if err != nil {
		return err
	}
	m.facts.SyncClass, m.facts.SyncUpstream = class, upstream
	return nil
}

// runners returns the runners of the merge and lifecycle flows' actions.
func (m *mergeRun) runners() map[fabriccore.ActionKind]actionRunner {
	f := m.f
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionFastForward: func(action fabriccore.Action) error {
			if err := f.code.MergeFFOnly(action.SHA); err != nil {
				return wrapMergeSyncError(err)
			}
			m.rec.Append(fabriclayout.KindRepoAdvanced, f.warpPath, action.SHA)
			return nil
		},
		fabriccore.ActionMergeRecordWrite: func(action fabriccore.Action) error {
			if err := f.saveMergeState(action.Record); err != nil {
				return err
			}
			if action.Ref != "" {
				m.rec.Append(fabriclayout.KindMergeCommitted, f.warpPath, action.Ref)
			}
			return nil
		},
		fabriccore.ActionMergeStart: func(action fabriccore.Action) error {
			source := action.Record.WarpSource
			var outcome gitrepo.MergeOutcome
			var err error
			if action.NoFastForward {
				outcome, err = f.code.MergeStartNoFastForward(source)
			} else {
				outcome, err = f.code.MergeStart(source, action.Record.Squash)
			}
			if err != nil {
				logger.Warn("fabricengine: merge attempt failed mid-way; self-aborting", "side", "warp", "error", err)
				m.startErr = err
				return err
			}
			m.attempt = mergeOutcomeString(outcome)
			if outcome != gitrepo.MergeAlreadyUpToDate {
				m.rec.Append(fabriclayout.KindMergeStaged, f.warpPath, source)
			}
			return nil
		},
		// A failed conclude rolls nothing back: the record stays, and a continue finishes the merge.
		fabriccore.ActionMergeConclude: func(action fabriccore.Action) error {
			if err := f.code.MergeConclude(action.Message); err != nil {
				logger.Warn("fabricengine: merge conclude failed", "side", "warp", "error", err)
				return &ErrMergeIncomplete{}
			}
			sha, err := f.code.CurrentSHA()
			if err != nil {
				logger.Warn("fabricengine: resolve warp HEAD after conclude failed", "error", err)
				return &ErrMergeIncomplete{}
			}
			m.concluded = sha
			return nil
		},
		fabriccore.ActionMergeReset: func(action fabriccore.Action) error {
			return f.resetMergeSides(m.rec, action.SHA)
		},
		fabriccore.ActionMergeRecordDelete: func(fabriccore.Action) error {
			return f.deleteMergeState()
		},
		fabriccore.ActionCorrespondenceWrite: func(action fabriccore.Action) error {
			return f.RecordCorrespondence(action.SHA, action.RecordsSHA)
		},
		fabriccore.ActionStageResolved: func(action fabriccore.Action) error {
			repo, checkout := f.code, f.warpPath
			if action.Store == fabriccore.StoreRecords {
				repo, checkout = f.records, f.weftPath
			}
			if err := repo.StageResolved(action.Paths); err != nil {
				return fmt.Errorf("fabricengine: stage resolved paths: %w", err)
			}
			m.rec.Append(fabriclayout.KindMergeResolvedStaged, checkout, "")
			return nil
		},
		fabriccore.ActionStageTracked: func(fabriccore.Action) error {
			if err := f.code.StageTrackedChanges(); err != nil {
				return fmt.Errorf("fabricengine: stage tracked changes: %w", err)
			}
			m.rec.Append(fabriclayout.KindMergeTrackedStaged, f.warpPath, "")
			return nil
		},
	}
}

// wrapMergeSyncError adds the sync-step context to an error from Merge's pre-merge sync step.
func wrapMergeSyncError(err error) error {
	return fmt.Errorf("fabricengine: sync checkout before merge: %w", err)
}
