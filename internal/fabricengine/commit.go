// commit.go holds PartialCommitError, Fabric.Commit and the reads and actions of its flow.
// Fabric.Commit splits a mixed file list into a warp-side plain-git commit;
// the weft side is a commit that carries trailers.
// Both sides commit under one combined write lock whenever anything is committed,
// and the async push is spawned after that lock is released.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PartialCommitError reports Fabric.Commit's weft-side failure.
// weftCommitted is true when the weft commit landed but recording it in the correspondence index failed.
// It is false when the weft commit failed entirely.
// warpSHA and weftSHA report whatever landed; warpSHA is empty when no warp commit landed.
// The fields are unexported: callers match the type with errors.As and use only the Error message.
type PartialCommitError struct {
	warpSHA       string
	weftSHA       string
	weftCommitted bool
	Err           error
}

// Error implements the error interface.
// The warp clause appears only when warpSHA is set, since a tags-only call can fail weft-side with no warp commit.
func (e *PartialCommitError) Error() string {
	warpClause := "no warp commit"
	if e.warpSHA != "" {
		warpClause = fmt.Sprintf("warp commit %s landed", e.warpSHA)
	}
	if e.weftCommitted {
		return fmt.Sprintf("fabricengine: %s, weft commit %s landed but was not recorded in the correspondence index: %v", warpClause, e.weftSHA, e.Err)
	}
	return fmt.Sprintf("fabricengine: %s, weft commit failed: %v", warpClause, e.Err)
}

// Unwrap returns the wrapped error, so errors.Is/errors.As reach it.
func (e *PartialCommitError) Unwrap() error {
	return e.Err
}

// spawnDetachedPushFn starts the detached push that follows a commit.
var spawnDetachedPushFn = SpawnDetachedPush

// Commit classifies files into warp and weft paths against the repo-wide routing set, never a raw pathspec.
// It commits each side under one combined write lock, taken whenever a commit is about to land, warp-only included.
// The lock is released before the push is spawned.
//
// A never-committed path or a secret file is refused before any lock,
// so a rejected call mutates nothing and spawns no push.
// Commit(nil, msg, tags, opts) is a supported call: it records a baseline under those tags without weft content.
//
// Commit spawns the async, fire-and-forget push of whatever landed via spawnDetachedPushFn.
// It spawns that push only when something landed.
// The push covers both sides, or in the hub's prime the records side only;
// there the operator pushes the code branch.
// A call that lands nothing spawns no detached child.
// SpawnDetachedPush itself honors the skip environment variables.
func (f *Fabric) Commit(files []string, msg string, snapshotTags []string, opts SyncOptions) (res fabriclayout.CommitResult, err error) {
	return f.commit(files, msg, snapshotTags, nil, opts)
}

// CommitWithTrailers commits files as Commit does with no snapshot tags.
// The weft commit's message ends with one `Key: Value` line per trailer, in order, after its Warp-SHA trailer.
// The warp commit carries none of them.
// With a born warp and a trailer given, the weft commit always lands, empty when the files are unchanged,
// so the trailers have a commit to sit on.
// A trailer whose key falls outside [A-Za-z][A-Za-z0-9-]* is refused before anything is staged.
// So is one whose value is blank or spans lines.
func (f *Fabric) CommitWithTrailers(files []string, msg string, trailers []fabriclayout.Trailer, opts SyncOptions) (fabriclayout.CommitResult, error) {
	for _, trailer := range trailers {
		if err := fabriccore.ValidateTrailer(trailer); err != nil {
			return fabriclayout.CommitResult{}, err
		}
	}
	return f.commit(files, msg, nil, trailers, opts)
}

// UnstageRecords puts the records checkout's index entries of files back to HEAD's, leaving the working files.
// A Commit that fails can leave its files staged; a caller that puts them back calls this too.
// files are relative to the checkout root and must be records paths.
func (f *Fabric) UnstageRecords(files []string) error {
	if err := f.records.UnstagePaths(files); err != nil {
		return fmt.Errorf("fabricengine: unstage the records paths: %w", err)
	}
	return nil
}

// commit is the body of Commit and CommitWithTrailers: trailers end the weft commit's message and must already be valid.
func (f *Fabric) commit(files []string, msg string, snapshotTags []string, trailers []fabriclayout.Trailer, opts SyncOptions) (res fabriclayout.CommitResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	// Refuse before any classification or locking, as every sibling mutating verb refuses a recorded merge.
	// Foreign git-level merge state with no record, such as a plain git conflicted merge, is refused here too.
	// It pre-empts git's own "cannot do a partial commit during a merge" error.
	// The two refusals return different typed errors on purpose.
	// Fabric has no merge of its own in the foreign case, so *ErrMergeInProgress would misdirect the operator.
	// *ErrForeignMergeState names what clears that state, plain git, as every merge verb does.
	recordExists, err := f.mergeRecordExists()
	if err != nil {
		return fabriclayout.CommitResult{}, err
	}
	var foreignProbes fabriccore.ForeignProbes
	if !recordExists {
		if foreignProbes, err = f.readForeignProbes(); err != nil {
			return fabriclayout.CommitResult{}, err
		}
	}
	switch fabriccore.CommitGuard(recordExists, foreignProbes) {
	case fabriccore.CommitRefusalMergeInProgress:
		return fabriclayout.CommitResult{}, &ErrMergeInProgress{}
	case fabriccore.CommitRefusalForeignMergeState:
		return fabriclayout.CommitResult{}, &ErrForeignMergeState{}
	}

	read, snapshot, err := f.runCommit(rec, files, msg, snapshotTags, trailers, opts)
	if err != nil {
		return fabriclayout.CommitResult{}, err
	}
	facts := snapshot.Commit
	for _, readErr := range []error{facts.PathsErr, facts.SecretsErr} {
		if readErr != nil {
			return fabriclayout.CommitResult{}, readErr
		}
	}
	outcome := fabriccore.CommitVerdict(snapshot)
	failed, _ := fabriccore.LastFailure(snapshot)
	if outcome.WarpFailed {
		return fabriclayout.CommitResult{}, fmt.Errorf("fabricengine: warp commit: %w", failed.Err)
	}
	result := outcome.Result

	// A partial commit (below) still records whichever side landed.
	// The target is the worktree path the commit landed in; the detail is the SHA.
	if result.WarpCommitted {
		rec.Append(fabriclayout.KindCommitCreated, f.warpPath, result.WarpSHA)
	}
	if result.WeftCommitted {
		rec.Append(fabriclayout.KindCommitCreated, f.weftPath, result.WeftSHA)
	}

	if outcome.Landed {
		// The push is fire-and-forget: a child that cannot start leaves the commits local for the next push.
		_ = spawnDetachedPushFn(read.pushRequest)
	}

	if !outcome.WeftFailed {
		return result, nil
	}
	cause := failed.Err
	switch {
	case facts.WarpHeadErr != nil:
		cause = facts.WarpHeadErr
	case outcome.InvalidTag != nil:
		cause = outcome.InvalidTag
	}
	partialErr := &PartialCommitError{warpSHA: result.WarpSHA, weftCommitted: outcome.WeftLanded, Err: cause}
	if outcome.WeftLanded {
		partialErr.weftSHA = result.WeftSHA
	}
	return result, partialErr
}

// commitRead reads the facts of one commit and takes its lock.
type commitRead struct {
	f     *Fabric
	facts fabriccore.CommitFacts
	// config and pushRequest are read with the paths, before any lock.
	config      Config
	pushRequest fabriclayout.PushSpawn
}

// runCommit runs the flow of a commit, recording on rec, and returns what it read beside the snapshot it ended on.
// The write lock it takes is released when it returns.
func (f *Fabric) runCommit(rec *Mutations, files []string, msg string, snapshotTags []string, trailers []fabriclayout.Trailer, opts SyncOptions) (*commitRead, fabriccore.Snapshot, error) {
	read := &commitRead{f: f, facts: fabriccore.CommitFacts{
		Files: files, Message: msg, Tags: snapshotTags, Trailers: trailers, SkipGit: opts.SkipGit,
		Read: map[fabriccore.Field]bool{},
	}}
	start := fabriccore.CommitRule(fabriccore.Snapshot{Commit: read.facts})
	reader := read.reader()
	env := newRunEnv(nil, nil, rec, reader)
	env.fabric = f
	snapshot, err := runRule(fabriccore.CommitRule, start, reader, read.lock, env, nil)
	return read, snapshot, err
}

// runWeftCommit commits Paths in the records worktree of the run's pair under the write lock its verb holds.
// With AllowEmpty set and nothing staged, the commit is empty.
// It produces the commit and whether one landed.
func runWeftCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	sha, committed, err := env.fabric.commitWeftLocked(action.Paths, action.Message, action.AllowEmpty)
	return fabriccore.Produced{Commit: sha, Committed: committed}, err
}

// runCorrespondenceWrite records that the code commit SHA and the records commit RecordsSHA belong together.
// The record goes in the correspondence index of the run's pair.
func runCorrespondenceWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, env.fabric.RecordCorrespondence(action.SHA, action.RecordsSHA)
}

// lock takes the weft write lock for the phase under lock.
func (s *commitRead) lock(phase fabriccore.Phase) (func(), error) {
	if phase != fabriccore.PhaseUnderLock {
		return func() {}, nil
	}
	lockDir, err := s.f.ensureWeftLockDir()
	if err != nil {
		return nil, err
	}
	writeLock, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return nil, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	return func() { _ = writeLock.Release() }, nil
}

// reader returns the reader of the commit's fields.
// Each read keeps its error in the facts, and the facts are copied into the snapshot after every read.
func (s *commitRead) reader() *snapshotReader {
	reader := newSnapshotReader("", nil)
	reads := map[fabriccore.Field]func(){
		fabriccore.FieldCommitPaths:    func() { s.facts.PathsErr = s.readPaths() },
		fabriccore.FieldCommitSecrets:  func() { s.facts.SecretsErr = s.readSecrets() },
		fabriccore.FieldCommitWarpHead: func() { s.readWarpHead(reader) },
	}
	for field, read := range reads {
		reader.field(field, func(*fabriccore.Snapshot) error {
			read()
			s.facts.Read[field] = true
			return nil
		})
	}
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Commit = s.facts })
	return reader
}

// readPaths loads the config, builds the push request and classifies the files.
// The push request is built before any lock, so a failure here lands no commit and spawns no push.
func (s *commitRead) readPaths() error {
	l, err := lymcwd.ResolveWorktree(s.f.warpPath)
	if err != nil {
		return fmt.Errorf("fabricengine: resolve layout for %s: %w", s.f.warpPath, err)
	}
	s.config, err = LoadConfig(ConfigDirs(l))
	if err != nil {
		return err
	}
	s.pushRequest, err = statusPushRequest(l)
	if err != nil {
		return err
	}
	s.facts.WarpFiles, s.facts.WeftFiles, s.facts.NeverCommitted = fabriclayout.ClassifyPaths(
		l.AnchorRel, pathspecNames(s.config), fabriclayout.StructuralNeverCommittedDirs(), s.facts.Files)
	return nil
}

// readSecrets matches the paths the commit would add against the secret-file patterns.
// It stages nothing, so a refused commit leaves both indexes as it found them.
func (s *commitRead) readSecrets() error {
	matcher, err := s.config.SecretPathMatcher()
	if err != nil {
		return err
	}
	added, err := s.f.code.NewPathsIn(s.facts.WarpFiles)
	if err != nil {
		return fmt.Errorf("fabricengine: list the paths the warp commit would add: %w", err)
	}
	if s.facts.WeftSide() {
		weftAdded, err := s.f.records.NewPathsIn(s.facts.WeftFiles)
		if err != nil {
			return fmt.Errorf("fabricengine: list the paths the weft commit would add: %w", err)
		}
		added = append(added, weftAdded...)
	}
	s.facts.SecretKey = SecretPathsKey
	for _, hit := range matcher.Hits(added) {
		s.facts.SecretHits = append(s.facts.SecretHits, fabriccore.SecretHit(hit))
	}
	return nil
}

// readWarpHead reads, through reader, the warp HEAD and whether it is unborn.
// An unborn HEAD is no error.
func (s *commitRead) readWarpHead(reader *snapshotReader) {
	sha, err := reader.headCommit(s.f.warpPath)
	switch {
	case errors.Is(err, gitrepo.ErrNoCommits):
		s.facts.WarpHead, s.facts.WarpUnborn = "", true
	case err != nil:
		s.facts.WarpHeadErr = fmt.Errorf("fabricengine: warp CurrentSHA: %w", err)
	default:
		s.facts.WarpHead, s.facts.WarpUnborn = sha, false
	}
}
