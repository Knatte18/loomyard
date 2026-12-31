// merge.go implements the merge verbs MergeIn, MergeInAt and Merge: their reads, their lock and their actions.
// Every verb merges the warp checkout alone; the weft is not a merge participant.
// A finished merge leaves an empty weft commit whose trailer names the merged warp head.

package fabricengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// lockWaitHook is a test seam, nil in production, called with a lock's path just before a verb waits for it.
// An atomic pointer lets parallel tests read it without a race.
var lockWaitHook atomic.Pointer[func(lockPath string)]

// acquireWeftWriteLock takes the weft write lock in lockDir.
// It waits while another holder has the lock.
func acquireWeftWriteLock(lockDir string) (*lock.FileLock, error) {
	return acquireHookedLock(context.Background(), filepath.Join(lockDir, weftWriteLockFile))
}

// acquireHookedLock takes the lock at lockPath and reports that path to the test hook first.
// It waits while another holder has the lock, until ctx ends.
func acquireHookedLock(ctx context.Context, lockPath string) (*lock.FileLock, error) {
	signalLockWait(lockPath)
	return lock.AcquireWriteLockContext(ctx, lockPath)
}

// signalLockWait reports lockPath to the test hook, when one is set.
func signalLockWait(lockPath string) {
	if hook := lockWaitHook.Load(); hook != nil {
		(*hook)(lockPath)
	}
}

// mergeNoConflicts is the empty, non-nil Conflicts value of a MergeResult with no conflicts.
// It keeps the conflicts field from encoding to JSON as "null".
var mergeNoConflicts = []string{}

// finalizeMergeResult stamps the mutation record and a non-nil Conflicts slice on res.
// An error result needs them too, since its nil Conflicts would marshal as "conflicts": null.
func finalizeMergeResult(res *fabriclayout.MergeResult, rec *Mutations) {
	res.Mutations = rec.Snapshot()
	if res.Conflicts == nil {
		res.Conflicts = mergeNoConflicts
	}
}

// MergeIn merges source into f's current pair's warp checkout and never squashes.
// Conflicts are a result state, not an error: the call returns them with a nil error and leaves the pair mid-merge.
// MergeContinue or MergeAbort resolves them.
func (f *Fabric) MergeIn(source string) (res fabriclayout.MergeResult, err error) {
	_, res, err = f.runMerge(fabriclayout.MergeVerbMergeIn, source, "", fabriclayout.MergeOptions{})
	return res, err
}

// MergeInAt merges the commit warpSHA into f's current pair's warp checkout.
// The code side takes warpSHA instead of the pick made for source, which still names the merge in the merge state.
func (f *Fabric) MergeInAt(source, warpSHA string) (res fabriclayout.MergeResult, err error) {
	_, res, err = f.runMerge(fabriclayout.MergeVerbMergeIn, source, warpSHA, fabriclayout.MergeOptions{})
	return res, err
}

// Merge merges source into f's target pair's warp checkout.
// The caller opens f on the target pair's worktree.
// Merge can squash (opts.Squash) and expects a conflict-free merge.
// A warp-side conflict aborts the warp side back to its pre-merge SHA and returns *ErrMergeInRequired,
// to be resolved by MergeIn in the source pair's worktree.
// Before merging, it fetches and fast-forwards the target's warp side to its upstream, so a merely-behind target merges.
func (f *Fabric) Merge(source string, opts fabriclayout.MergeOptions) (res fabriclayout.MergeResult, err error) {
	_, res, err = f.runMerge(fabriclayout.MergeVerbMerge, source, "", opts)
	return res, err
}

// mergeRun is one run of a merge flow, the source of what that flow reads and of its lock.
type mergeRun struct {
	f   *Fabric
	rec *Mutations
	// facts are copied into the snapshot after every read.
	facts fabriccore.MergeFacts
}

// run runs the merge flow of rule, beginning with start, and returns the flow's last snapshot.
func (m *mergeRun) run(rule fabriccore.Rule, start fabriccore.Answer) (fabriccore.Snapshot, error) {
	reader := m.reader()
	env := newRunEnv(nil, nil, m.rec, reader)
	env.fabric = m.f
	return runRule(rule, start, reader, m.lock, env, nil)
}

// runMerge runs the merge verb on source and returns the flow's last snapshot and the merge's result.
// toldSHA is the commit the code side merges instead of the source's own pick, empty for that pick.
func (f *Fabric) runMerge(verb, source, toldSHA string, opts fabriclayout.MergeOptions) (snapshot fabriccore.Snapshot, res fabriclayout.MergeResult, err error) {
	run := &mergeRun{f: f, rec: NewMutations(filepath.Dir(f.warpPath))}
	defer func() { finalizeMergeResult(&res, run.rec) }()
	run.facts = fabriccore.MergeFacts{
		Verb: verb, Source: source, ToldSHA: toldSHA,
		Squash: opts.Squash, Message: opts.Message,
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

// stopError returns the error a stopped merge verdict stands for, or nil when it did not stop.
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
	case fabriccore.MergeStopLaterCommits:
		return f.laterCommitsError(verdict.Commits)
	case fabriccore.MergeStopDropped:
		return &ErrMergeDropped{}
	}
	return nil
}

// laterCommitsError returns the refusal of an abort under a live git merge.
// The branch it refuses has moved since the recorded merge started.
// commits are the ones an abort would drop, and may be none.
func (f *Fabric) laterCommitsError(commits []string) error {
	moved := "the branch no longer stands where the merge started"
	if len(commits) > 0 {
		moved = "the branch has moved since the merge started, and an abort would drop its later commits:\n" +
			f.describeCommits(commits) + "\n"
	}
	return fmt.Errorf("fabricengine: %s"+
		"; a git merge is also in progress in this worktree: conclude or abort that one with plain git, "+
		`then run "lym fabric merge --abort" again, which leaves the branch where it is`, moved)
}

// lock takes the weft write lock for the under-lock phase and returns the function that releases it.
// In every other phase it takes no lock, and the returned function does nothing.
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

// reader returns the reader of the merge's fields.
// A read of the pair's own state made before the wait for the write lock never decides what is mutated.
// Each ask for a conclude, lost-merge or dropped-merge probe reads the next answer a judgement needs.
func (m *mergeRun) reader() *snapshotReader {
	reader := newSnapshotReader()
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
		fabriccore.FieldMergeCodeHead:      func() error { return m.readCodeHead(reader) },
		fabriccore.FieldMergeBothConflicts: m.readBothConflicts,
		fabriccore.FieldMergeLaterCommits:  m.readLaterCommits,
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
		fabriccore.FieldMergeConclude: func() error { return m.readConclude(reader) },
		fabriccore.FieldMergeRecorded: func() error { return m.readRecorded(reader) },
		fabriccore.FieldMergeLanded:   func() error { return m.readLanded(reader) },
	}
	for field, read := range cursors {
		reader.cursorField(field, func(*fabriccore.Snapshot) error { return read() })
	}
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Merge = m.facts })
	return reader
}

// readGeometry reads the merge geometry of the code checkout into the facts.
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

// readForeign reads the probes for foreign merge state into pair.
func (m *mergeRun) readForeign(pair *fabriccore.MergePairFacts) error {
	probes, err := m.f.readForeignProbes()
	if err != nil {
		return err
	}
	pair.ForeignRead, pair.Foreign = true, probes
	return nil
}

// readDirty reads the code checkout's tracked dirty paths into pair.
func (m *mergeRun) readDirty(reader *snapshotReader, pair *fabriccore.MergePairFacts) error {
	_, paths, err := pairDirtyReasonThrough(reader, m.f)
	if err != nil {
		return err
	}
	pair.DirtyRead, pair.DirtyPaths = true, paths
	return nil
}

// readUpToDate reads whether the code side already holds its source.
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

// readStarts reads the code checkout's HEAD commit into the facts as the merge's start, along with the start time.
func (m *mergeRun) readStarts(reader *snapshotReader) error {
	codeStart, err := reader.headCommit(m.f.warpPath)
	if err != nil {
		return fmt.Errorf("fabricengine: resolve checkout HEAD: %w", err)
	}
	m.facts.StartsRead, m.facts.CodeStart, m.facts.StartedAt = true, codeStart, time.Now()
	return nil
}

// wrapMergeSyncRead adds the sync-before-merge context to err, and returns nil for a nil err.
func wrapMergeSyncRead(err error) error {
	if err == nil {
		return nil
	}
	return wrapMergeSyncError(err)
}

// readConflicts reads the code checkout's conflicted files into the facts.
func (m *mergeRun) readConflicts() error {
	conflicts, err := m.f.code.ConflictedFiles()
	if err != nil {
		return err
	}
	m.facts.ConflictsRead, m.facts.CodeConflicts = true, conflicts
	return nil
}

// readConclude reads into the facts the next answer that judging an adoption of the conclude needs, if any.
func (m *mergeRun) readConclude(reader *snapshotReader) error {
	side := &m.facts.Conclude
	// A continue concludes the recorded merge; a merge, which holds no record at its recheck, its own attempt.
	if record := m.facts.Locked.Record; record != nil {
		*side = record.CodeSide(*side)
	} else {
		side.Start, side.Source, side.Squash = m.facts.CodeStart, m.facts.CodeSource, m.facts.Squash
	}
	_, _, ask := fabriccore.JudgeConcludeAdoption(*side)
	if ask == fabriccore.MergeAskNone {
		return nil
	}
	return readConcludeAnswer(reader, m.f.warpPath, ask, side)
}

// readCodeHead reads the code checkout's HEAD commit after the merge into the facts.
func (m *mergeRun) readCodeHead(reader *snapshotReader) error {
	head, err := reader.headCommit(m.f.warpPath)
	if err != nil {
		return fmt.Errorf("fabricengine: resolve checkout HEAD after merge: %w", err)
	}
	m.facts.CodeHead = head
	return nil
}

// readBothConflicts reads the conflicted files of both checkouts into the facts.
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

// readRecorded reads into the facts the next answer that judging a lost or dropped recorded merge needs.
// The merge record must have been read under the lock.
func (m *mergeRun) readRecorded(reader *snapshotReader) error {
	m.facts.Recorded = m.facts.Locked.Record.CodeSide(m.facts.Recorded)
	_, ask := fabriccore.JudgeRecordedMergeGone(m.facts.Recorded)
	if ask == fabriccore.MergeAskNone {
		_, ask = fabriccore.JudgeMergeDropped(m.facts.Recorded)
	}
	return readRecordedMergeAnswer(reader, m.f.warpPath, ask, &m.facts.Recorded)
}

// readLanded reads into the facts the next answer that classing the code side for an abort needs.
// The merge record must have been read under the lock.
func (m *mergeRun) readLanded(reader *snapshotReader) error {
	m.facts.Conclude = m.facts.Locked.Record.CodeSide(m.facts.Conclude)
	_, ask := fabriccore.JudgeMergeAbort(m.facts.Conclude)
	return readConcludeAnswer(reader, m.f.warpPath, ask, &m.facts.Conclude)
}

// readLaterCommits reads into the facts the commits made on the code side since the recorded merge started.
// The merge record and the code side's head must have been read under the lock.
func (m *mergeRun) readLaterCommits() error {
	record := m.facts.Locked.Record
	later, err := m.f.code.CommitsNotIn(m.facts.Conclude.Head, record.WarpStart)
	if err != nil {
		return fmt.Errorf("fabricengine: list the commits made since the merge started: %w", err)
	}
	merged, err := m.f.code.CommitsNotIn(record.WarpSource, record.WarpStart)
	if err != nil {
		return fmt.Errorf("fabricengine: list the commits the merge brought in: %w", err)
	}
	m.facts.LaterCommitsRead = true
	m.facts.LaterCommits = slices.DeleteFunc(later, func(sha string) bool { return slices.Contains(merged, sha) })
	return nil
}

// readGuards reads the head's attachment and the source commit for the merge guards.
// For a merge into a target, it also reads the sync state as it stands before the source fetch.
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
	source, sourceFound, err := resolveMergeSource(f, m.facts.Source)
	if err != nil {
		return err
	}
	m.facts.GuardsRead, m.facts.Detached = true, len(detached) > 0
	m.facts.SourceFound, m.facts.CodeSource = sourceFound, source
	if told := m.facts.ToldSHA; told != "" {
		if _, err := f.code.CommitTree(told); err == nil {
			m.facts.ToldResolved, m.facts.CodeSource = true, told
		}
	}
	return nil
}

// fetchForSync fetches the code checkout's upstream, best-effort: a failure is logged and never fails the read.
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

// readSync reads the code checkout's sync class and upstream SHA into the facts.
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
// It produces the MergeOutcome string the start ended in; a failed start is logged and not undone here.
func runMergeStart(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	source := action.Record.WarpSource
	outcome, err := f.code.MergeStart(source, action.Record.Squash)
	if err != nil {
		logger.Warn("fabricengine: merge attempt failed mid-way; self-aborting", "side", "warp", "error", err)
		return fabriccore.Produced{}, err
	}
	if outcome != gitrepo.MergeAlreadyUpToDate {
		env.rec.Append(fabriclayout.KindMergeStaged, f.warpPath, source)
	}
	return fabriccore.Produced{Attempt: mergeOutcomeString(outcome)}, nil
}

// runMergeConclude commits the started merge in the code checkout of the run's pair and produces the commit.
func runMergeConclude(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	if err := f.code.MergeConclude(action.Message); err != nil {
		logger.Warn("fabricengine: merge conclude failed", "side", "warp", "error", err)
		return fabriccore.Produced{}, &ErrMergeIncomplete{Cause: err}
	}
	sha, err := f.code.CurrentSHA()
	if err != nil {
		logger.Warn("fabricengine: resolve warp HEAD after conclude failed", "error", err)
		return fabriccore.Produced{}, &ErrMergeIncomplete{Cause: err}
	}
	return fabriccore.Produced{Commit: sha}, nil
}

// runMergeRecordDelete deletes the merge record of the run's pair.
func runMergeRecordDelete(env *runEnv, _ fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, env.fabric.deleteMergeState()
}

// runStageResolved stages the action's resolved paths in the checkout of the run's pair that its Store names.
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

// runStageTracked stages the tracked changes in the code checkout of the run's pair.
func runStageTracked(env *runEnv, _ fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	if err := f.code.StageTrackedChanges(); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("fabricengine: stage tracked changes: %w", err)
	}
	env.rec.Append(fabriclayout.KindMergeTrackedStaged, f.warpPath, "")
	return fabriccore.Produced{}, nil
}

// wrapMergeSyncError adds the sync-before-merge context to err.
func wrapMergeSyncError(err error) error {
	return fmt.Errorf("fabricengine: sync checkout before merge: %w", err)
}
