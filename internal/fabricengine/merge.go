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

// mergeRun reads what a merge or lifecycle flow asks for, and takes its lock.
type mergeRun struct {
	f   *Fabric
	rec *Mutations
	// facts are copied into the snapshot after every read.
	facts fabriccore.MergeFacts
}

// run runs rule from start through the registry, its runners acting on the merge's pair.
func (m *mergeRun) run(rule fabriccore.Rule, start fabriccore.Answer) (fabriccore.Snapshot, error) {
	reader := m.reader()
	env := newRunEnv(nil, nil, m.rec, reader)
	env.fabric = m.f
	return runRule(rule, start, reader, m.lock, env, nil)
}

// runMerge runs the flow of verb and returns the snapshot it ended on, beside the verb's result.
// toldSHA is the commit the code side merges instead of the source's own pick, empty for that pick.
func (f *Fabric) runMerge(verb, source, toldSHA string, opts fabriclayout.MergeOptions) (snapshot fabriccore.Snapshot, res fabriclayout.MergeResult, err error) {
	run := &mergeRun{f: f, rec: NewMutations(filepath.Dir(f.warpPath))}
	defer func() { finalizeMergeResult(&res, run.rec) }()
	run.facts = fabriccore.MergeFacts{
		Verb: verb, Source: source, ToldSHA: toldSHA,
		Squash: opts.Squash, NoFastForward: opts.NoFastForward, Message: opts.Message,
		Separator: os.PathSeparator, CodeDir: f.warpPath,
	}

	rule := fabriccore.MergeRule
	if verb == fabriclayout.MergeVerbMergeIn {
		rule = fabriccore.MergeInRule
	}
	snapshot, err = run.run(rule, rule(fabriccore.Snapshot{}))
	if err == nil {
		err = mergeActionError(snapshot)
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

// mergeActionError returns the error of the merge flow's failed action, nil when none failed.
// A failed sync fast-forward is worded as the sync step's.
// A failed merge start, which the flow undoes, is worded as the attempt's once its undo succeeded.
func mergeActionError(snapshot fabriccore.Snapshot) error {
	if failed, ok := fabriccore.LastFailure(snapshot); ok {
		if failed.Action.Kind == fabriccore.ActionUpstreamFastForward {
			return wrapMergeSyncError(failed.Err)
		}
		return failed.Err
	}
	for _, outcome := range snapshot.Outcomes {
		if outcome.Action.Kind == fabriccore.ActionMergeStart && outcome.Err != nil {
			// The error is the same whichever side failed; only the wrapped git cause varies.
			return fmt.Errorf("fabricengine: merge attempt failed: %w", outcome.Err)
		}
	}
	return nil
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

// reader returns the reader of the merge's fields, which copies the facts into the snapshot after every read.
// A field of the pair's own state is read into the pair of the phase being read:
// the early one before the write lock, and the locked one under it,
// so a read made before the wait never decides what is mutated.
// The conclude and the lost-merge probes are cursors, since each ask of one reads the next answer a judgement needs.
func (m *mergeRun) reader() *snapshotReader {
	reader := newSnapshotReader("", nil)
	pair := func() *fabriccore.MergePairFacts {
		if reader.phase == fabriccore.PhaseUnderLock {
			return &m.facts.Locked
		}
		return &m.facts.Early
	}
	reads := map[fabriccore.Field]func() error{
		fabriccore.FieldMergeGeometry:      m.readGeometry,
		fabriccore.FieldMergeRecord:        func() error { return m.readRecord(pair()) },
		fabriccore.FieldMergeForeign:       func() error { return m.readForeign(pair()) },
		fabriccore.FieldMergeDirty:         func() error { return m.readDirty(reader, pair()) },
		fabriccore.FieldMergeGuards:        func() error { return m.readGuards(reader) },
		fabriccore.FieldMergeUpToDate:      func() error { return m.readUpToDate(reader) },
		fabriccore.FieldMergeFetch:         func() error { return wrapMergeSyncRead(m.fetchForSync(reader)) },
		fabriccore.FieldMergeSync:          func() error { return wrapMergeSyncRead(m.readSync(reader)) },
		fabriccore.FieldMergeStarts:        func() error { return m.readStarts(reader) },
		fabriccore.FieldMergeConflicts:     m.readConflicts,
		fabriccore.FieldMergeHeads:         func() error { return m.readHeads(reader) },
		fabriccore.FieldMergeBothConflicts: m.readBothConflicts,
		fabriccore.FieldMergeRemaining: func() error {
			m.facts.RemainingRead = true
			m.facts.Remaining = m.f.unifiedRemainingConflicts(m.facts.CodeConflicts, m.facts.RecordsConflicts)
			return nil
		},
	}
	for field, read := range reads {
		reader.field(field, func(*fabriccore.Snapshot) error { return read() })
	}
	cursors := map[fabriccore.Field]func() error{
		fabriccore.FieldMergeConclude:      func() error { return m.readConclude(reader) },
		fabriccore.FieldMergeRecorded:      func() error { return m.readRecorded(reader) },
		fabriccore.FieldMergeLanded:        func() error { return m.readLanded(reader) },
		fabriccore.FieldMergeRecordsLanded: func() error { return m.readRecordsLanded(reader) },
	}
	for field, read := range cursors {
		reader.cursorField(field, func(*fabriccore.Snapshot) error { return read() })
	}
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Merge = m.facts })
	return reader
}

// readGeometry reads the anchor and the wired names that map a conflicted path.
func (m *mergeRun) readGeometry() error {
	warpPath := m.f.warpPath
	l, err := lymcwd.ResolveWorktree(warpPath)
	if err != nil {
		return fmt.Errorf("fabricengine: resolve layout for %s: %w", warpPath, err)
	}
	anchorRel, wiredNames, err := resolveMergeGeometry(l)
	if err != nil {
		return fmt.Errorf("fabricengine: resolve merge geometry for %s: %w", warpPath, err)
	}
	m.facts.GeometryRead, m.facts.AnchorRel, m.facts.WiredNames = true, anchorRel, wiredNames
	return nil
}

// readRecord reads the pair's merge record into pair.
func (m *mergeRun) readRecord(pair *fabriccore.MergePairFacts) error {
	record, err := m.f.loadMergeState()
	if err != nil {
		return err
	}
	pair.RecordRead, pair.Record = true, record
	return nil
}

// readForeign reads the git-level merge state of both sides into pair.
func (m *mergeRun) readForeign(pair *fabriccore.MergePairFacts) error {
	probes, err := m.f.readForeignProbes()
	if err != nil {
		return err
	}
	pair.ForeignRead, pair.Foreign = true, probes
	return nil
}

// readDirty reads, through reader, the code checkout's tracked dirty paths into pair.
func (m *mergeRun) readDirty(reader *snapshotReader, pair *fabriccore.MergePairFacts) error {
	_, paths, err := pairDirtyReasonThrough(reader, m.f)
	if err != nil {
		return err
	}
	pair.DirtyRead, pair.DirtyPaths = true, paths
	return nil
}

// readUpToDate reads, through reader, whether the code side already holds its source.
// The head is the one read before the merge, or the checkout's own when none was read yet.
func (m *mergeRun) readUpToDate(reader *snapshotReader) error {
	head := m.facts.CodeStart
	if !m.facts.StartsRead {
		var err error
		if head, err = reader.headCommit(m.f.warpPath); err != nil {
			return fmt.Errorf("fabricengine: resolve checkout HEAD: %w", err)
		}
	}
	upToDate, err := m.f.code.IsAncestor(m.facts.CodeSource, head)
	if err != nil {
		return fmt.Errorf("fabricengine: classify merge source: %w", err)
	}
	m.facts.UpToDate = &upToDate
	return nil
}

// readStarts reads, through reader, both sides' heads before the merge, and the time they were read.
func (m *mergeRun) readStarts(reader *snapshotReader) error {
	codeStart, err := reader.headCommit(m.f.warpPath)
	if err != nil {
		return fmt.Errorf("fabricengine: resolve checkout HEAD: %w", err)
	}
	recordsStart, err := reader.headCommit(m.f.weftPath)
	if err != nil {
		return fmt.Errorf("fabricengine: resolve checkout HEAD: %w", err)
	}
	m.facts.StartsRead, m.facts.CodeStart, m.facts.RecordsStart = true, codeStart, recordsStart
	m.facts.StartedAt = time.Now()
	return nil
}

// wrapMergeSyncRead adds the sync-step context to the error of a sync read, and passes nil through.
func wrapMergeSyncRead(err error) error {
	if err == nil {
		return nil
	}
	return wrapMergeSyncError(err)
}

// readConflicts reads the code side's conflicted paths.
func (m *mergeRun) readConflicts() error {
	conflicts, err := m.f.code.ConflictedFiles()
	if err != nil {
		return err
	}
	m.facts.ConflictsRead, m.facts.CodeConflicts = true, conflicts
	return nil
}

// readConclude reads, through reader, the next answer the code side's conclude needs.
func (m *mergeRun) readConclude(reader *snapshotReader) error {
	side := &m.facts.Conclude
	// A continue concludes the recorded merge; a merge, which holds no record at its recheck, its own attempt.
	if record := m.facts.Locked.Record; record != nil {
		*side = record.CodeSide(*side)
	} else {
		side.Start, side.Source, side.Squash = m.facts.CodeStart, m.facts.CodeSource, m.facts.Squash
	}
	if _, _, ask := fabriccore.JudgeConcludeAdoption(*side); ask != fabriccore.MergeAskNone {
		return readConcludeAnswer(reader, m.f.warpPath, ask, side)
	}
	return nil
}

// readHeads reads, through reader, both sides' heads after the conclude.
func (m *mergeRun) readHeads(reader *snapshotReader) error {
	wrap := func(err error) error {
		if m.facts.Verb == fabriccore.MergeVerbContinue {
			return fmt.Errorf("fabricengine: resolve checkout HEAD after merge: %w", err)
		}
		return err
	}
	codeHead, err := reader.headCommit(m.f.warpPath)
	if err != nil {
		return wrap(err)
	}
	recordsHead, err := reader.headCommit(m.f.weftPath)
	if err != nil {
		return wrap(err)
	}
	m.facts.HeadsRead, m.facts.CodeHead, m.facts.RecordsHead = true, codeHead, recordsHead
	return nil
}

// readBothConflicts reads the conflicted paths of both sides.
func (m *mergeRun) readBothConflicts() error {
	wrap := func(err error) error {
		if m.facts.Verb == fabriccore.MergeVerbStageResolved {
			return fmt.Errorf("fabricengine: read conflicted files: %w", err)
		}
		return err
	}
	code, err := m.f.code.ConflictedFiles()
	if err != nil {
		return wrap(err)
	}
	records, err := m.f.records.ConflictedFiles()
	if err != nil {
		return wrap(err)
	}
	m.facts.ConflictsRead, m.facts.CodeConflicts, m.facts.RecordsConflicts = true, code, records
	return nil
}

// readRecorded reads, through reader, the next answer the check for a lost recorded merge needs.
func (m *mergeRun) readRecorded(reader *snapshotReader) error {
	m.facts.Recorded = m.facts.Locked.Record.CodeSide(m.facts.Recorded)
	_, ask := fabriccore.JudgeRecordedMergeGone(m.facts.Recorded)
	return readRecordedMergeAnswer(reader, m.f.warpPath, ask, &m.facts.Recorded)
}

// readLanded reads, through reader, the next answer of the code side that the check for a landed conclude needs.
func (m *mergeRun) readLanded(reader *snapshotReader) error {
	m.facts.Conclude = m.facts.Locked.Record.CodeSide(m.facts.Conclude)
	_, ask := fabriccore.ConcludeMayHaveLanded(m.facts.Conclude)
	return readConcludeAnswer(reader, m.f.warpPath, ask, &m.facts.Conclude)
}

// readRecordsLanded reads, through reader, the same answer of the records side.
func (m *mergeRun) readRecordsLanded(reader *snapshotReader) error {
	m.facts.RecordsConclude = m.facts.Locked.Record.RecordsSide(m.facts.RecordsConclude)
	_, ask := fabriccore.ConcludeMayHaveLanded(m.facts.RecordsConclude)
	return readConcludeAnswer(reader, m.f.weftPath, ask, &m.facts.RecordsConclude)
}

// readGuards reads, through reader, the head's attachment first and the source commits last.
// A merge into a target reads the pre-fetch sync state between the two.
func (m *mergeRun) readGuards(reader *snapshotReader) error {
	f := m.f
	detached, err := detachedHeadReasonThrough(reader, f)
	if err != nil {
		return err
	}
	if m.facts.Verb == fabriclayout.MergeVerbMerge {
		notSynced, err := sideNotSyncedToUpstream(reader, f.warpPath)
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

// fetchForSync fetches the code checkout's upstream, best-effort, resolving the upstream through reader.
// A checkout with no upstream is not fetched.
// A fetch failure is logged and never fails the read.
func (m *mergeRun) fetchForSync(reader *snapshotReader) error {
	f := m.f
	_, hasUpstream, err := reader.upstream(f.warpPath)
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

// readSync classes the code checkout against its upstream as last fetched, resolving the upstream through reader.
func (m *mergeRun) readSync(reader *snapshotReader) error {
	f := m.f
	upstream, hasUpstream, err := reader.upstream(f.warpPath)
	if err != nil {
		return err
	}
	class, err := readSyncClass(reader.repo(f.warpPath), f.warpPath, fabriccore.SyncFacts{Fetched: true, HasUpstream: hasUpstream, Upstream: upstream})
	if err != nil {
		return err
	}
	m.facts.SyncClass, m.facts.SyncUpstream = class, upstream
	return nil
}

// runMergeRecordWrite saves the action's merge Record for the run's pair.
// A Ref is the conclude commit the record now holds, whose landing it records.
func runMergeRecordWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	if err := f.saveMergeState(action.Record); err != nil {
		return fabriccore.Produced{}, err
	}
	if action.Ref != "" {
		env.rec.Append(fabriclayout.KindMergeCommitted, f.warpPath, action.Ref)
	}
	return fabriccore.Produced{}, nil
}

// runMergeStart starts, in the code checkout of the run's pair, the merge of the code source its Record names.
// It squashes as the record says, and makes a merge commit where a fast-forward would do under NoFastForward.
// It produces the MergeOutcome string the start ended in; a failed start is logged, since the flow then undoes it.
func runMergeStart(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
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
		return fabriccore.Produced{}, err
	}
	if outcome != gitrepo.MergeAlreadyUpToDate {
		env.rec.Append(fabriclayout.KindMergeStaged, f.warpPath, source)
	}
	return fabriccore.Produced{Attempt: mergeOutcomeString(outcome)}, nil
}

// runMergeConclude commits the started merge in the code checkout of the run's pair with Message, git's own when empty.
// It produces the commit it made.
// A failed conclude rolls nothing back and fails with *ErrMergeIncomplete.
// The record stays, and a continue finishes the merge.
func runMergeConclude(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	if err := f.code.MergeConclude(action.Message); err != nil {
		logger.Warn("fabricengine: merge conclude failed", "side", "warp", "error", err)
		return fabriccore.Produced{}, &ErrMergeIncomplete{}
	}
	sha, err := f.code.CurrentSHA()
	if err != nil {
		logger.Warn("fabricengine: resolve warp HEAD after conclude failed", "error", err)
		return fabriccore.Produced{}, &ErrMergeIncomplete{}
	}
	return fabriccore.Produced{Commit: sha}, nil
}

// runMergeRecordDelete removes the merge record of the run's pair.
func runMergeRecordDelete(env *runEnv, _ fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, env.fabric.deleteMergeState()
}

// runStageResolved stages the resolved conflict Paths in the Store's checkout of the run's pair.
func runStageResolved(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	repo, checkout := f.code, f.warpPath
	if action.Store == fabriccore.StoreRecords {
		repo, checkout = f.records, f.weftPath
	}
	if err := repo.StageResolved(action.Paths); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("fabricengine: stage resolved paths: %w", err)
	}
	env.rec.Append(fabriclayout.KindMergeResolvedStaged, checkout, "")
	return fabriccore.Produced{}, nil
}

// runStageTracked stages every tracked change in the code checkout of the run's pair.
func runStageTracked(env *runEnv, _ fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	if err := f.code.StageTrackedChanges(); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("fabricengine: stage tracked changes: %w", err)
	}
	env.rec.Append(fabriclayout.KindMergeTrackedStaged, f.warpPath, "")
	return fabriccore.Produced{}, nil
}

// wrapMergeSyncError adds the sync-step context to an error from Merge's pre-merge sync step.
func wrapMergeSyncError(err error) error {
	return fmt.Errorf("fabricengine: sync checkout before merge: %w", err)
}
