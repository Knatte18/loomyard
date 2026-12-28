// commit.go holds PartialCommitError, Fabric.Commit and the reads and actions of its flow.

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
// warpSHA is empty when no warp commit landed.
// Match the type with errors.As and use only the Error message.
type PartialCommitError struct {
	warpSHA       string
	weftSHA       string
	weftCommitted bool
	Err           error
}

// Error implements the error interface.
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

// Unwrap returns the wrapped error.
func (e *PartialCommitError) Unwrap() error {
	return e.Err
}

var spawnDetachedPushFn = SpawnDetachedPush

// Commit classifies files into warp and weft paths against the repo-wide routing set, never a raw pathspec.
// It commits each side under one combined write lock.
// Commit(nil, msg, tags, opts) records a baseline under those tags without weft content.
// When something landed it starts an async, fire-and-forget push;
// in the hub's prime that push covers the records side only.
func (f *Fabric) Commit(files []string, msg string, snapshotTags []string, opts SyncOptions) (res fabriclayout.CommitResult, err error) {
	return f.commit(files, msg, snapshotTags, nil, opts)
}

// CommitWithTrailers commits files as Commit does with no snapshot tags.
// The weft commit's message ends with one `Key: Value` line per trailer, after its Warp-SHA trailer;
// the warp commit has none.
// With a born warp and a trailer given, the weft commit always lands, empty when the files are unchanged.
func (f *Fabric) CommitWithTrailers(files []string, msg string, trailers []fabriclayout.Trailer, opts SyncOptions) (fabriclayout.CommitResult, error) {
	for _, trailer := range trailers {
		if err := fabriccore.ValidateTrailer(trailer); err != nil {
			return fabriclayout.CommitResult{}, err
		}
	}
	return f.commit(files, msg, nil, trailers, opts)
}

// UnstageRecords puts the records checkout's index entries of files back to HEAD's, leaving the working files.
// A failed commit can leave its files staged.
// files are relative to the checkout root and must be records paths.
func (f *Fabric) UnstageRecords(files []string) error {
	if err := f.records.UnstagePaths(files); err != nil {
		return fmt.Errorf("fabricengine: unstage the records paths: %w", err)
	}
	return nil
}

// commit commits files to the warp and weft sides with snapshotTags and trailers;
// trailers must already be valid.
func (f *Fabric) commit(files []string, msg string, snapshotTags []string, trailers []fabriclayout.Trailer, opts SyncOptions) (res fabriclayout.CommitResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	// Refuse before any classification or locking; foreign merge state pre-empts git's own partial-commit error.
	// *ErrMergeInProgress would misdirect the operator in the foreign case.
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

// commitRead represents one commit run on f: the facts of the commit, the loaded config and the push request.
type commitRead struct {
	f           *Fabric
	facts       fabriccore.CommitFacts
	config      Config
	pushRequest fabriclayout.PushSpawn
}

// runCommit runs the flow of a commit and returns what it read beside the snapshot it ended on.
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
func runWeftCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	sha, committed, err := env.fabric.commitWeftLocked(action.Paths, action.Message, action.AllowEmpty)
	return fabriccore.Produced{Commit: sha, Committed: committed}, err
}

// runCorrespondenceWrite records that the code commit SHA and RecordsSHA belong together.
// It writes the run's correspondence index.
func runCorrespondenceWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, env.fabric.RecordCorrespondence(action.SHA, action.RecordsSHA)
}

// runCorrespondenceCommit makes the empty records commit whose trailer names the code commit SHA.
// It also records the two in the run's correspondence index.
// Its verb must hold the records write lock.
// It commits nothing while files of an unfinished branch move are uncommitted.
func runCorrespondenceCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	message := fabriccore.AppendWarpSHATrailer("fabric: bind weft to merged warp", action.SHA)
	var sha string
	err := refuseHalfMoved(f.records, f.weftPath, nil)
	if err == nil {
		sha, err = f.records.CommitEmptyKeepingStaged(message)
	}
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf(`fabricengine: the code side is merged, but the weft commit that names it failed; fix the cause, then run "lym fabric merge --continue": %w`, err)
	}
	env.rec.Append(fabriclayout.KindCommitCreated, f.weftPath, sha)
	if err := f.RecordCorrespondence(action.SHA, sha); err != nil {
		return fabriccore.Produced{Commit: sha}, fmt.Errorf(`fabricengine: the code side is merged and a weft commit names it, but recording the two in the correspondence index failed; fix the cause, then run "lym fabric merge --continue": %w`, err)
	}
	return fabriccore.Produced{Commit: sha}, nil
}

// lock acquires the weft write lock for the under-lock phase and returns the function that releases it.
// For any other phase it acquires nothing, and the returned function does nothing.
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

// reader returns the reader of the commit's fields; each read keeps its error in the facts.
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

// readPaths reads the config and the push request,
// and records in the facts the files' warp, weft and never-committed paths.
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

// readSecrets records in the facts the paths the commit would add that match a secret-file pattern.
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

// readWarpHead records the warp HEAD in the facts;
// an unborn warp HEAD is no error.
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
