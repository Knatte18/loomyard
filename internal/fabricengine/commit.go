// commit.go holds PartialCommitError, Fabric.Commit and the reads and actions of its flow.
// Fabric.Commit splits a mixed file list into a warp-side plain-git commit;
// the weft side is a commit that carries trailers.
// Both sides commit under one combined write lock whenever anything is committed,
// and the async push is spawned after that lock is released.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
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

// spawnDetachedPushFn is a package-level test seam; tests swap it for a recorder.
var spawnDetachedPushFn = SpawnDetachedPush

// Commit classifies files into warp and weft paths against the repo-wide routing set, never a raw pathspec.
// It commits each side under one combined write lock, taken whenever a commit is about to land, warp-only included.
// The lock is released before the push is spawned.
//
// Commit hard-errors, before taking any lock, when the never-committed bucket is non-empty.
// The error names the first such path.
// A caller passing a path under a never-committed directory has a bug that must surface:
// dropping the path would hide it, and committing it would break the never-committed contract.
// Because the check precedes the lock, a rejected call mutates nothing and spawns no push.
//
// Commit also refuses, before any lock, a call that would add a secret file on either side.
// A secret file is a new path the side's file list reaches, untracked or staged as added.
// It matches a pattern lym ships or one fabric.secret_paths adds.
// The error names every such path with its pattern; a tracked file is never refused.
//
// The weft side is taken when there are weft files or snapshot tags, unless opts.SkipGit is set.
// Snapshot tags force a weft commit: an empty one carries the tags when there is nothing else to commit.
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
	if recordExists {
		return fabriclayout.CommitResult{}, &ErrMergeInProgress{}
	}
	foreignState, err := f.foreignMergeStatePresent()
	if err != nil {
		return fabriclayout.CommitResult{}, err
	}
	if foreignState {
		return fabriclayout.CommitResult{}, &ErrForeignMergeState{}
	}

	steps, snapshot, err := f.runCommit(files, msg, snapshotTags, trailers, opts)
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
	if outcome.WarpFailed {
		return fabriclayout.CommitResult{}, fmt.Errorf("fabricengine: warp commit: %w", steps.last)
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
		_ = spawnDetachedPushFn(steps.pushRequest)
	}

	if !outcome.WeftFailed {
		return result, nil
	}
	cause := steps.last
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

// commitSteps reads the facts of one commit and runs its actions.
type commitSteps struct {
	f     *Fabric
	facts fabriccore.CommitFacts
	// config and pushRequest are read with the paths, before any lock.
	config      Config
	pushRequest fabriclayout.PushSpawn
	// last is the error of the action run last.
	last error
}

// runCommit runs the flow of a commit and returns its steps beside the snapshot it ended on.
// The write lock it takes is released when it returns.
func (f *Fabric) runCommit(files []string, msg string, snapshotTags []string, trailers []fabriclayout.Trailer, opts SyncOptions) (*commitSteps, fabriccore.Snapshot, error) {
	steps := &commitSteps{f: f, facts: fabriccore.CommitFacts{
		Files: files, Message: msg, Tags: snapshotTags, Trailers: trailers, SkipGit: opts.SkipGit,
		Read: map[fabriccore.Field]bool{},
	}}
	start := fabriccore.CommitRule(fabriccore.Snapshot{Commit: steps.facts})
	snapshot, err := runRule(fabriccore.CommitRule, start, steps.read, steps.lock, keepingLastError(&steps.last, steps.runners()), nil)
	return steps, snapshot, err
}

// lock takes the weft write lock for the phase under lock.
func (s *commitSteps) lock(phase fabriccore.Phase) (func(), error) {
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

// read fills the snapshot of a commit, keeping each read's error in the facts.
func (s *commitSteps) read(phase fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	for _, field := range fields {
		switch field {
		case fabriccore.FieldCommitPaths:
			s.facts.PathsErr = s.readPaths()
		case fabriccore.FieldCommitSecrets:
			s.facts.SecretsErr = s.readSecrets()
		case fabriccore.FieldCommitWarpHead:
			s.readWarpHead()
		default:
			return fmt.Errorf("fabricengine: a commit read has no field %q", field)
		}
		s.facts.Read[field] = true
	}
	snapshot.Commit = s.facts
	return nil
}

// readPaths loads the config, builds the push request and classifies the files.
// The push request is built before any lock, so a failure here lands no commit and spawns no push.
func (s *commitSteps) readPaths() error {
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
func (s *commitSteps) readSecrets() error {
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

// readWarpHead reads the warp HEAD and whether it is unborn.
func (s *commitSteps) readWarpHead() {
	sha, unborn, err := s.f.warpHeadSHA()
	if err != nil {
		s.facts.WarpHeadErr = fmt.Errorf("fabricengine: warp CurrentSHA: %w", err)
		return
	}
	s.facts.WarpHead, s.facts.WarpUnborn = sha, unborn
}

// runners returns the runner of each action a commit lists.
func (s *commitSteps) runners() map[fabriccore.ActionKind]actionRunner {
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionCommit: func(action fabriccore.Action) error {
			sha, committed, err := s.f.code.StageAndCommit(action.Message, action.Paths)
			if err != nil {
				return err
			}
			s.facts.WarpSHA, s.facts.WarpCommitted = sha, committed
			return nil
		},
		fabriccore.ActionWeftCommit: func(action fabriccore.Action) error {
			sha, committed, err := s.f.commitWeftLocked(action.Paths, action.Message, action.AllowEmpty)
			if err != nil {
				return err
			}
			s.facts.WeftSHA, s.facts.WeftCommitted = sha, committed
			return nil
		},
		fabriccore.ActionCorrespondenceWrite: func(action fabriccore.Action) error {
			return s.f.RecordCorrespondence(action.SHA, action.RecordsSHA)
		},
	}
}
