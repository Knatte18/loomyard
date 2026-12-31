// pull.go implements Fabric.Pull, the unified pull entry point, and the errors that report a partial or stopped pull.

package fabricengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
)

// PartialPullError reports a Fabric.Pull call whose warp-side work did not complete.
// WeftPulled reports whether the weft arm completed.
// It never reports a weft-side failure on its own:
// a weft stop is a *WeftStopError, joined with it when both sides failed.
// Stage names the warp-side step that failed, such as "fetch", "fast-forward", "reset" or "reanchor".
type PartialPullError struct {
	WeftPulled bool
	Stage      string
	Err        error
}

// Error implements the error interface, naming the warp-side stage that failed and whether the weft pull completed.
func (e *PartialPullError) Error() string {
	if e.WeftPulled {
		return fmt.Sprintf("fabricengine: weft pull succeeded, warp %s failed: %v", e.Stage, e.Err)
	}
	return fmt.Sprintf("fabricengine: weft pull did not complete, warp %s also failed: %v", e.Stage, e.Err)
}

// Unwrap returns the wrapped error, so errors.Is/errors.As reach it.
func (e *PartialPullError) Unwrap() error {
	return e.Err
}

// ErrWarpDivergedUnpushed is returned by Fabric.Pull when the warp remote's history has been rewritten:
// local warp also carries unpushed commits of its own.
// Reconciling that would decide what happens to the caller's unpushed work, so Fabric.Pull changes neither repo.
// It is wrapped with the steps that settle it.
var ErrWarpDivergedUnpushed = errors.New("fabricengine: warp remote diverged and local warp has unpushed commits; aborting, no changes")

// ErrNoSurvivingAnchor is returned by Fabric.Pull when the new upstream tip reaches no recorded correspondence entry.
// That leaves no safe baseline to re-anchor weft against.
// Fabric.Pull changes neither repo.
var ErrNoSurvivingAnchor = errors.New("fabricengine: warp history rewritten and no recorded correspondence survives; aborting, no changes")

// ErrWarpDirty is returned by Fabric.Pull when warp would have to move while its worktree holds uncommitted changes.
// Those are tracked changes, which a hard reset would silently discard.
// The weft arm has already run, and may have failed past a warning; read PullResult.WeftPulled for which.
// Warp itself is untouched.
var ErrWarpDirty = errors.New("fabricengine: warp worktree has uncommitted changes; commit or stash them, then re-run pull; aborting, no warp changes")

// ErrWarpRewound is returned by Fabric.Pull when origin rewound a task pair's branch past commits this checkout holds.
// It is wrapped with the dropped commits and the two ways to settle it, and Pull changes nothing.
var ErrWarpRewound error = errors.New("fabricengine: origin rewound this task branch past commits this checkout holds; aborting, no changes")

// WeftStopError is returned by Fabric.Pull when the weft could not be brought level with a moved origin:
// its local commits conflict with origin's, or an uncommitted change blocks the move.
// The warp side has run regardless, so the PullResult returned beside it describes warp.
// Err is ErrReplayConflict or ErrReplayDirty, or the failure of the blocked fast-forward.
type WeftStopError struct {
	// Branch is the weft branch that stopped.
	Branch string
	// Paths are the conflicting paths, or the uncommitted paths that block the move.
	Paths []string
	// WayForward names the commands that settle the stop.
	WayForward string
	// Err is what stopped the weft.
	Err error
}

// Error implements the error interface, naming the weft branch, the cause and the way forward.
func (e *WeftStopError) Error() string {
	return fmt.Sprintf("fabricengine: weft branch %s was not brought level with origin: %v; %s", e.Branch, e.Err, e.WayForward)
}

// Unwrap returns the wrapped error, so errors.Is reaches ErrReplayConflict and ErrReplayDirty.
func (e *WeftStopError) Unwrap() error {
	return e.Err
}

// RecordsStopMessage reports whether err is exactly a *WeftStopError, and returns its message when it is.
// An error that joins a stop to another failure is not a stop here, so the other failure is never dropped.
func RecordsStopMessage(err error) (message string, ok bool) {
	stop, ok := err.(*WeftStopError)
	if !ok {
		return "", false
	}
	return stop.Error(), true
}

// weftHasUpstream reports whether the weft's current branch has an upstream;
// none, or a detached HEAD, is no error.
func (f *Fabric) weftHasUpstream() (bool, error) {
	_, hasUpstream, err := upstreamSHAAt(f.records, f.weftPath)
	return hasUpstream, err
}

// weftAnchorStopBeforePull returns the anchor stop a weft pull raises before it moves anything, nil when it raises none,
// for a weft with an upstream.
// A fetch that fails is warned past.
func (f *Fabric) weftAnchorStopBeforePull() (*AnchorStopError, error) {
	if stop, err := f.weftStandingStop(); err != nil || stop != nil {
		return stop, err
	}
	_, stop, err := f.weftFetchedStop(newSnapshotReader())
	return stop, err
}

// weftStandingStop returns the anchor stop the weft worktree itself carries, nil when it carries none.
func (f *Fabric) weftStandingStop() (*AnchorStopError, error) {
	if stop, err := moveRecordStop(f.weftPath); err != nil || stop != nil {
		return stop, err
	}
	return emptyMarkerStop(f.records, f.weftPath), nil
}

// weftFetchedStop fetches the weft branch and returns origin's tip and the anchor stop that taking it in raises.
// A failed fetch is warned past, with neither returned.
func (f *Fabric) weftFetchedStop(reader *snapshotReader) (upstream string, stop *AnchorStopError, err error) {
	if err := f.records.Fetch(); err != nil {
		logger.Warn("fabricengine: weft anchor comparison skipped, the fetch failed", "weft", f.weftPath, "err", err)
		return "", nil, nil
	}
	upstream, hasUpstream, err := reader.upstream(f.weftPath)
	if err != nil || !hasUpstream {
		return "", nil, err
	}
	stop, err = upstreamAnchorStop(f.records, f.weftPath, f.warpPath, upstream)
	return upstream, stop, err
}

// weftSHAOrEmpty returns the weft's HEAD SHA, empty with a nil error for an unborn HEAD.
func weftSHAOrEmpty(f *Fabric) (string, error) {
	sha, err := f.records.CurrentSHA()
	if err == nil {
		return sha, nil
	}
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return "", nil
	}
	return "", err
}

// recordWarpAdvance records KindRepoAdvanced in rec, with the new warp HEAD as Detail,
// when HEAD is no longer at before.
func (f *Fabric) recordWarpAdvance(rec *Mutations, before string) {
	after, err := f.code.CurrentSHA()
	if err != nil || after == before {
		return
	}
	rec.Append(fabriclayout.KindRepoAdvanced, f.warpPath, after)
}

// codeMoveHook is a test seam, nil in production.
// It is called with a code checkout's path right before a rule moves that checkout to its upstream.
// An atomic pointer lets parallel tests read it without a race.
var codeMoveHook atomic.Pointer[func(worktree string)]

// signalCodeMove reports worktree to the test hook, when one is set.
func signalCodeMove(worktree string) {
	if hook := codeMoveHook.Load(); hook != nil {
		(*hook)(worktree)
	}
}

// Pull runs fabric's unified pull.
// It brings the weft level with origin first, then fetches and inspects warp.
// It reconciles weft's correspondence when warp's history has been rewritten.
// A weft both sides moved has its local commits replayed onto origin's;
// commits of a run that origin has ended are kept under a local tag instead.
// A weft stop never stalls the warp side: Pull returns a *WeftStopError beside the warp result.
// A weft anchor change stops the pull before either side moves, with a *WeftStopError wrapping ErrAnchorChange.
// A weft whose origin cannot be reached is warned past and leaves PullResult.WeftPulled false.
// A warp-side failure reports the accumulated result rather than unwinding the weft pull.
// Its error is joined with a weft stop when both happened.
// A local commit is unpushed only when no value of the remote-tracking ref's reflog reaches it.
// A code branch that holds all of origin's and commits of its own reads as level, unless origin rewound it.
// A code branch that is only behind origin is fast-forwarded, and is reset only past a rewritten origin.
// The reset does not wait for the branch's parent lock while another run holds or is queued for it:
// the pull then fails.
// A code commit made before the move of the code side begins is kept,
// and the move then fails unless it is a fast-forward and the branch already holds origin's tip.
// A warp fetch that cannot reach origin returns an error that gitexec.IsTransportFailure reports.
// Its remote calls, and a replay, go through the pause gate opts.Context carries, else the process's.
// The end of that gate's context ends a wait there.
// The end of opts.Context also ends a remote git call that runs under it.
func (f *Fabric) Pull(opts SyncOptions) (res fabriclayout.PullResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	_, res, err = f.carrying(opts.Context).runPull(rec, opts)
	return res, err
}

// carrying returns a Fabric whose code and records handles send their remote calls through the gate ctx carries.
// A nil ctx returns f itself.
func (f *Fabric) carrying(ctx context.Context) *Fabric {
	if ctx == nil {
		return f
	}
	carried := *f
	carried.code = openCheckout(ctx, f.warpPath)
	carried.records = openCheckout(ctx, f.weftPath)
	return &carried
}

// runPull runs the pull flow and returns the snapshot it ended on beside the result.
// The result's mutation record is left unfilled.
func (f *Fabric) runPull(rec *Mutations, opts SyncOptions) (fabriccore.Snapshot, fabriclayout.PullResult, error) {
	read := &pullRead{f: f, facts: fabriccore.PullFacts{SkipGit: opts.SkipGit, WeftPath: f.weftPath}}
	reader := read.reader()
	reader.network = opts.Context
	env := newRunEnv(nil, nil, rec, reader)
	env.fabric, env.sync = f, opts
	snapshot, err := runRule(fabriccore.PullRule, fabriccore.PullRule(fabriccore.Snapshot{}), reader, nil, env, nil)
	if err != nil {
		return snapshot, fabriclayout.PullResult{}, err
	}
	outcome := fabriccore.PullVerdict(snapshot)
	switch {
	case outcome.OpeningErr != nil:
		return snapshot, fabriclayout.PullResult{}, outcome.OpeningErr
	case outcome.MergeInProgress:
		return snapshot, fabriclayout.PullResult{}, &ErrMergeInProgress{}
	}
	result := outcome.PullResult
	if outcome.WeftErr != nil {
		return snapshot, result, outcome.WeftErr
	}

	stop := f.pullWeftStop(snapshot.Pull, outcome)
	warpErr := f.pullWarpError(snapshot.Pull, outcome)
	switch {
	case stop != nil && warpErr != nil:
		return snapshot, result, errors.Join(stop, warpErr)
	case stop != nil:
		return snapshot, result, stop
	default:
		return snapshot, result, warpErr
	}
}

// pullWeftStop returns the weft stop that outcome names, nil when it names none.
func (f *Fabric) pullWeftStop(facts fabriccore.PullFacts, outcome fabriccore.PullOutcome) *WeftStopError {
	switch outcome.WeftStop {
	case fabriccore.PullStopAnchor:
		return (&AnchorStopError{Reason: facts.Anchor.Reason, WayForward: facts.Anchor.WayForward}).weftStop(facts.WeftBranch)
	case fabriccore.PullStopDirty:
		return f.weftDirtyStop(facts.WeftBranch, outcome.StopPaths, outcome.StopCause)
	case fabriccore.PullStopConflict:
		return f.weftConflictStop(facts.WeftBranch, outcome.StopPaths, facts.Ahead, outcome.StopCause)
	}
	return nil
}

// pullWarpError returns the warp-side error that outcome names, nil when it names none.
func (f *Fabric) pullWarpError(facts fabriccore.PullFacts, outcome fabriccore.PullOutcome) error {
	switch outcome.WarpRefused {
	case fabriccore.PullRefusalDirty:
		return ErrWarpDirty
	case fabriccore.PullRefusalRewound:
		return fmt.Errorf("%w: %s", ErrWarpRewound, rewoundWayForward(f.warpPath, facts.WarpBranch, facts.WarpUpstream, facts.Dropped))
	case fabriccore.PullRefusalUnreached:
		return f.divergedUnpushedError(facts)
	case fabriccore.PullRefusalNoAnchor:
		return ErrNoSurvivingAnchor
	}
	if outcome.WarpStage != "" {
		return &PartialPullError{WeftPulled: outcome.WeftPulled, Stage: outcome.WarpStage, Err: outcome.WarpErr}
	}
	return nil
}

// divergedUnpushedError returns ErrWarpDivergedUnpushed wrapped with the way forward for the state facts holds.
// A branch that origin only rewound has nothing of origin's to merge, so it gets the two ways to settle a rewind.
// A failed read of the way forward is joined to the error.
func (f *Fabric) divergedUnpushedError(facts fabriccore.PullFacts) error {
	branch, err := f.code.CurrentBranch()
	if err != nil {
		return errors.Join(ErrWarpDivergedUnpushed, err)
	}
	if facts.Rewound {
		return fmt.Errorf("%w; way forward: %s", ErrWarpDivergedUnpushed, rewoundWayForward(f.warpPath, branch, facts.WarpUpstream, facts.Dropped))
	}
	wayForward, err := f.CodeDivergedWayForward(branch)
	if err != nil {
		return errors.Join(ErrWarpDivergedUnpushed, err)
	}
	return fmt.Errorf("%w; way forward: %s", ErrWarpDivergedUnpushed, wayForward)
}

// pullRead holds what one pull has read of the pair.
type pullRead struct {
	f *Fabric
	// facts are copied into the snapshot after every read.
	facts fabriccore.PullFacts

	// ended is what is read for the ended set of the local weft commits, in the Bolt checkout boardDir.
	ended    fabriccore.EndedSetFacts
	boardDir string
	ledger   RunLedger
	// earlier are the earlier values of warp's tracking ref, and entries the pairs the weft trailers name.
	earlier []string
	entries []fabriccore.CorrespondenceEntry
}

// reader returns the reader of the pull flow's fields.
// A failed read is kept in the facts with the error the pull answers for it, so it never ends the rule here.
func (s *pullRead) reader() *snapshotReader {
	reader := newSnapshotReader()
	reader.field(fabriccore.FieldPullOpening, func(*fabriccore.Snapshot) error {
		// A pull may hard-reset and re-anchor warp, which would discard an in-progress merge.
		s.facts.OpeningRead = true
		s.facts.MergeRecord, s.facts.OpeningErr = s.f.mergeRecordExists()
		return nil
	})
	reader.field(fabriccore.FieldWeftUpstream, func(*fabriccore.Snapshot) error {
		s.readWeftUpstream(reader)
		return nil
	})
	reader.field(fabriccore.FieldWeftStops, func(*fabriccore.Snapshot) error {
		s.facts.StopsRead = true
		stop, err := s.f.weftStandingStop()
		s.keepAnchorStop(stop, err)
		return nil
	})
	reader.field(fabriccore.FieldWeftFetch, func(*fabriccore.Snapshot) error {
		s.facts.FetchRead = true
		upstream, stop, err := s.f.weftFetchedStop(reader)
		s.facts.FetchedUpstream = upstream
		s.keepAnchorStop(stop, err)
		return nil
	})
	reader.field(fabriccore.FieldWeftSides, func(snapshot *fabriccore.Snapshot) error {
		s.readWeftSides(reader, *snapshot)
		return nil
	})
	reader.field(fabriccore.FieldWeftBranch, func(*fabriccore.Snapshot) error {
		s.readWeftBranch()
		return nil
	})
	reader.field(fabriccore.FieldWeftDirty, func(*fabriccore.Snapshot) error {
		s.readWeftDirty()
		return nil
	})
	reader.field(fabriccore.FieldWeftEnded, func(*fabriccore.Snapshot) error {
		s.facts.EndedRead = true
		s.facts.EndedErr = s.readWeftEnded(reader)
		return nil
	})
	for _, field := range []fabriccore.Field{fabriccore.FieldEndedTip, fabriccore.FieldEndedHistory} {
		reader.cursorField(field, func(*fabriccore.Snapshot) error {
			s.facts.EndedErr = readEndedStep(reader.repo(s.boardDir), s.ledger, field, &s.ended)
			return nil
		})
	}
	reader.field(fabriccore.FieldWarpFetch, func(snapshot *fabriccore.Snapshot) error {
		if warned := fabriccore.PullVerdict(*snapshot).WeftWarned; warned != nil {
			logger.Warn("fabricengine: weft pull failed, continuing to warp", "weft", s.f.weftPath, "err", warned)
		}
		s.readWarpFetch(reader)
		return nil
	})
	reader.field(fabriccore.FieldWarpAhead, func(*fabriccore.Snapshot) error {
		s.facts.WarpAheadRead = true
		s.facts.WarpAheadErr = s.readWarpAhead(reader)
		return nil
	})
	reader.field(fabriccore.FieldWarpDirty, func(*fabriccore.Snapshot) error {
		s.facts.WarpDirtyRead = true
		s.facts.WarpDirty, s.facts.WarpDirtyErr = s.readWarpDirty(reader)
		return nil
	})
	reader.field(fabriccore.FieldWarpFastForward, func(*fabriccore.Snapshot) error {
		s.facts.FastForwardRead = true
		s.facts.FastForward, s.facts.FastForwardErr = reader.repo(s.f.warpPath).IsAncestor(s.facts.WarpHead, s.facts.WarpUpstream)
		return nil
	})
	reader.field(fabriccore.FieldWarpRewrite, func(*fabriccore.Snapshot) error {
		s.facts.RewriteRead = true
		s.facts.RewriteErr = s.readWarpRewrite(reader)
		return nil
	})
	reader.field(fabriccore.FieldWarpPrime, func(*fabriccore.Snapshot) error {
		s.facts.PrimeRead = true
		location, err := s.f.hubLocation()
		if err == nil {
			s.facts.Prime, err = IsPrimeWorktree(location)
		}
		s.facts.PrimeErr = err
		return nil
	})
	reader.field(fabriccore.FieldWarpBranch, func(*fabriccore.Snapshot) error {
		s.facts.WarpBranchRead = true
		s.facts.WarpBranch, s.facts.WarpBranchErr = reader.repo(s.f.warpPath).CurrentBranch()
		return nil
	})
	reader.field(fabriccore.FieldWarpUnreached, func(*fabriccore.Snapshot) error {
		s.facts.UnreachedRead = true
		s.facts.Unreached, s.facts.UnreachedErr = s.firstUnreached(reader)
		return nil
	})
	reader.field(fabriccore.FieldWarpPairs, func(*fabriccore.Snapshot) error {
		s.facts.PairsRead = true
		s.facts.PairsErr = s.readWarpPairs()
		return nil
	})
	reader.field(fabriccore.FieldWarpAnchor, func(*fabriccore.Snapshot) error {
		s.readWarpAnchor(reader)
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) {
		snapshot.Pull = s.facts
		snapshot.EndedSet = s.ended
	})
	return reader
}

// readWarpDirty reports whether warp's worktree holds uncommitted tracked changes.
func (s *pullRead) readWarpDirty(reader *snapshotReader) (bool, error) {
	dirty, _, err := reader.dirty(scopeTracked, s.f.warpPath)
	if err != nil {
		return false, fmt.Errorf("fabricengine: git status in %s: %w", s.f.warpPath, err)
	}
	return dirty, nil
}

// readWeftUpstream reads the records store's namespace and whether the weft branch has an upstream.
// The namespace is read first:
// with no fetch refspec mapping it, the upstream reads as missing and nothing would be pulled.
func (s *pullRead) readWeftUpstream(reader *snapshotReader) {
	s.facts.UpstreamRead = true
	if _, err := originNamespaceAt(s.f.records, s.f.weftPath); err != nil {
		s.facts.NamespaceErr = err
		return
	}
	_, s.facts.HasUpstream, s.facts.ProbeErr = reader.upstream(s.f.weftPath)
	if s.facts.ProbeErr != nil {
		logger.Warn("fabricengine: weft pull: resolve upstream failed, continuing to warp", "weft", s.f.weftPath, "err", s.facts.ProbeErr)
	}
}

// keepAnchorStop records in the facts the result of an anchor-stop read: err, and stop when err is nil.
func (s *pullRead) keepAnchorStop(stop *AnchorStopError, err error) {
	s.facts.StopsErr = err
	if err == nil && stop != nil {
		s.facts.Anchor = &fabriccore.PullAnchorStop{Reason: stop.Reason, WayForward: stop.WayForward}
	}
}

// readWeftSides reads the weft branch against its upstream after the snapshot's fast-forward failed.
func (s *pullRead) readWeftSides(reader *snapshotReader, snapshot fabriccore.Snapshot) {
	s.facts.SidesRead = true
	upstream, hasUpstream, err := reader.upstream(s.f.weftPath)
	if err == nil && hasUpstream {
		s.facts.WeftHead, err = s.f.records.CurrentSHA()
	}
	if err == nil && hasUpstream {
		s.facts.Behind, err = s.f.records.CommitsNotIn(upstream, s.facts.WeftHead)
	}
	if err == nil && hasUpstream {
		s.facts.Ahead, err = s.f.records.CommitsNotIn(s.facts.WeftHead, upstream)
	}
	if err != nil {
		var pullErr error
		for _, outcome := range snapshot.Outcomes {
			if outcome.Action.Kind == fabriccore.ActionWeftPull {
				pullErr = outcome.Err
			}
		}
		s.facts.SidesErr = fmt.Errorf("fabricengine: read the weft's state against its upstream in %s: %w", s.f.weftPath, errors.Join(err, pullErr))
		return
	}
	s.facts.HasSides, s.facts.Upstream = hasUpstream, upstream
}

// readWeftBranch reads the branch the weft is on.
func (s *pullRead) readWeftBranch() {
	s.facts.BranchRead = true
	branch, err := s.f.records.CurrentBranch()
	if err != nil {
		s.facts.BranchErr = fmt.Errorf("fabricengine: read the weft branch in %s: %w", s.f.weftPath, err)
		return
	}
	s.facts.WeftBranch = branch
}

// readWeftDirty reads the weft's uncommitted tracked paths.
func (s *pullRead) readWeftDirty() {
	s.facts.DirtyRead = true
	s.facts.DirtyPaths, s.facts.DirtyErr = dirtyTrackedPaths(s.f.records, s.f.weftPath)
}

// readWeftEnded reads what decides which runs of the local weft commits origin has ended.
func (s *pullRead) readWeftEnded(reader *snapshotReader) error {
	location, err := s.f.hubLocation()
	if err != nil {
		return err
	}
	candidates, err := s.f.weftEndedCandidates(location, s.facts.Ahead, reader.repo)
	if err != nil || len(candidates.slugs) == 0 {
		return err
	}
	s.boardDir = candidates.boardDir
	if s.ledger, _, err = runLedger(); err != nil {
		return err
	}
	tip, err := reader.repo(s.boardDir).ResolveSHA(candidates.boltTip)
	if err != nil {
		return fmt.Errorf("read the ended set: %w", err)
	}
	s.ended = fabriccore.EndedSetFacts{Slugs: candidates.slugs, Created: candidates.created, Tip: tip, Floor: candidates.floor}
	return nil
}

// readWarpFetch fetches warp and reads its upstream and HEAD commits.
func (s *pullRead) readWarpFetch(reader *snapshotReader) {
	s.facts.WarpFetchRead = true
	warp := reader.repo(s.f.warpPath)
	if err := warp.Fetch(); err != nil {
		s.facts.FetchErr = s.f.withTransportCause(reader, err)
		return
	}
	s.facts.WarpUpstream, s.facts.ResolveErr = s.warpUpstreamSHA(reader)
	if s.facts.ResolveErr == nil {
		s.facts.WarpHead, s.facts.ResolveErr = warp.CurrentSHA()
	}
}

// warpUpstreamSHA resolves the warp upstream tracking ref to a commit SHA, and must run after the fetch refreshed it.
func (s *pullRead) warpUpstreamSHA(reader *snapshotReader) (string, error) {
	sha, hasUpstream, err := reader.upstream(s.f.warpPath)
	if err != nil {
		return "", err
	}
	if !hasUpstream {
		return "", fmt.Errorf("fabricengine: no upstream tracking ref for the checked-out branch in %s", s.f.warpPath)
	}
	return sha, nil
}

// readWarpAhead reads the earlier values of warp's tracking ref, and then its upstream and HEAD commits again.
// It also reads whether that HEAD holds that upstream commit.
func (s *pullRead) readWarpAhead(reader *snapshotReader) error {
	warp := reader.repo(s.f.warpPath)
	trackingRef, err := warp.HeadUpstreamRef()
	if err != nil {
		return err
	}
	if err := s.readTrackingValues(reader, trackingRef); err != nil {
		return err
	}
	// A commit made and pushed since the fetch is in the upstream just read, so the head is read after it.
	if s.facts.WarpHead, err = warp.CurrentSHA(); err != nil {
		return err
	}
	s.facts.WarpAhead, err = warp.IsAncestor(s.facts.WarpUpstream, s.facts.WarpHead)
	return err
}

// readTrackingValues reads the earlier values of warp's tracking ref and then its upstream commit again.
// Both are read under the remote-refs lock, so no push moves the ref between them.
func (s *pullRead) readTrackingValues(reader *snapshotReader, trackingRef string) (err error) {
	release, err := reader.repo(s.f.warpPath).HoldRemoteRefs()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()

	if s.earlier, err = trackingReflog(s.f.code, s.f.warpPath, trackingRef); err != nil {
		return err
	}
	// Another process may have pushed the branch after the fetch.
	// An upstream older than the reflog's newest value would make that push read as a rewind by origin.
	s.facts.WarpUpstream, err = s.warpUpstreamSHA(reader)
	return err
}

// readWarpRewrite reads whether origin rewound the branch and the commits it dropped.
// The warp HEAD and upstream commits and the earlier values of the tracking ref must already be read.
func (s *pullRead) readWarpRewrite(reader *snapshotReader) error {
	kind, dropped, err := classifyRewrite(reader.repo(s.f.warpPath), s.facts.WarpHead, s.facts.WarpUpstream, s.earlier)
	if err != nil {
		return err
	}
	s.facts.Rewound, s.facts.Dropped = kind == fabriccore.RewriteRewound, dropped
	return nil
}

// firstUnreached returns the first local-only warp commit that no earlier value of the tracking ref reaches,
// empty when every one is reached.
// The warp HEAD and upstream commits and the earlier values must already be read.
func (s *pullRead) firstUnreached(reader *snapshotReader) (string, error) {
	warp := reader.repo(s.f.warpPath)
	localOnly, err := warp.CommitsNotIn(s.facts.WarpHead, s.facts.WarpUpstream)
	if err != nil {
		return "", err
	}
	return fabriccore.FirstUnreached(localOnly, s.earlier, warp.IsAncestor)
}

// readWarpPairs reads the pairs of commits the weft trailers name.
// It reads none while files of an unfinished branch move are uncommitted in the records checkout.
func (s *pullRead) readWarpPairs() error {
	// The code reset follows this read, and a re-anchor refused after it is never retried.
	// The next pull would find the code side level with origin.
	release, err := s.f.lockRecordsWrite()
	if err != nil {
		return err
	}
	err = refuseHalfMoved(s.f.records, s.f.weftPath, nil)
	release()
	if err != nil {
		return err
	}
	s.entries, err = s.f.correspondenceEntries()
	s.facts.Pairs = len(s.entries)
	return err
}

// readWarpAnchor reads the newest correspondence entry whose warp commit warp's upstream tip reaches.
// The upstream commit and the pairs must already be read.
func (s *pullRead) readWarpAnchor(reader *snapshotReader) {
	s.facts.AnchorRead = true
	warp := reader.repo(s.f.warpPath)
	anchor, found, err := fabriccore.ReachableAnchor(s.entries, func(sha string) (bool, error) {
		return warp.IsAncestor(sha, s.facts.WarpUpstream)
	})
	s.facts.AnchorFound, s.facts.AnchorErr = found, err
	s.facts.AnchorWarpSHA, s.facts.AnchorRecordsSHA = anchor.WarpSHA, anchor.WeftSHA
}

// runCodeFastForward fast-forwards the code checkout of the run's pair to the action's SHA, from the head Expect.
// It records the advance when the head moved.
// It produces the warning of a failed worktree event, which never fails the move.
func runCodeFastForward(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	signalCodeMove(f.warpPath)
	if err := f.code.MergeFFOnly(action.SHA); err != nil {
		return fabriccore.Produced{}, err
	}
	f.recordWarpAdvance(env.rec, action.Expect)
	return fabriccore.Produced{Warning: f.fireTookIn(action.Expect, action.SHA)}, nil
}

// runReanchorCommit makes the empty records commit that binds the correspondence to the action's SHA.
// It commits under the records write lock.
// It commits nothing while files of an unfinished branch move are uncommitted.
func runReanchorCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	release, err := f.lockRecordsWrite()
	if err != nil {
		return fabriccore.Produced{}, err
	}
	defer release()

	if err := refuseHalfMoved(f.records, f.weftPath, nil); err != nil {
		return fabriccore.Produced{}, err
	}
	message := fabriccore.AppendWarpSHATrailer("fabric: re-anchor weft after warp rebase", action.SHA)
	sha, err := f.records.CommitEmpty(message)
	return fabriccore.Produced{Commit: sha}, err
}

// lockRecordsWrite takes the records write lock and returns the function that releases it.
func (f *Fabric) lockRecordsWrite() (release func(), err error) {
	lockDir, err := f.ensureWeftLockDir()
	if err != nil {
		return nil, err
	}
	l, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return nil, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	return func() { _ = l.Release() }, nil
}

// weftDirtyStop returns the stop for a weft whose uncommitted paths block the move.
func (f *Fabric) weftDirtyStop(branch string, paths []string, cause error) *WeftStopError {
	return &WeftStopError{
		Branch: branch,
		Paths:  paths,
		WayForward: fmt.Sprintf("commit the uncommitted paths in %s (%s) with `lym fabric commit` in %s, then re-run `lym fabric pull`",
			f.weftPath, fabriccore.JoinOrNone(paths), lymVerbDir(f.warpPath)),
		Err: cause,
	}
}

// weftConflictStop returns the stop for a weft whose local commits conflict with origin's.
func (f *Fabric) weftConflictStop(branch string, paths, ahead []string, cause error) *WeftStopError {
	return &WeftStopError{
		Branch:     branch,
		Paths:      paths,
		WayForward: fabriccore.RecordsConflictWayForward(f.weftPath, branch, paths, ahead, fmt.Sprintf("`lym fabric push` in %s", lymVerbDir(f.warpPath))),
		Err:        cause,
	}
}

// hubLocation resolves the location of the warp worktree paired with f's weft, from the weft sibling's own name.
// It never resolves from f.warpPath, which a caller may hold outside the hub.
func (f *Fabric) hubLocation() (*lymcwd.Location, error) {
	name := filepath.Base(f.weftPath)
	slug, ok := fabriclayout.WeftWarpSlug(name)
	if !ok {
		return nil, fmt.Errorf("fabricengine: %s is no weft sibling worktree", f.weftPath)
	}
	return lymcwd.ResolveWorktree(filepath.Join(filepath.Dir(f.weftPath), slug))
}

// acquirePushAndWriteLocks takes a checkout's push lock and write lock and returns both held.
// It never waits on either lock while it holds the other,
// so it cannot deadlock against a process that takes the two in either order, and no writer queues behind a push.
// The end of ctx ends a wait with ctx's error.
func acquirePushAndWriteLocks(ctx context.Context, pushLockPath, writeLockPath string) (pushLock, writeLock *lock.FileLock, err error) {
	waitPath, tryPath := pushLockPath, writeLockPath
	for {
		waited, err := acquireHookedLock(ctx, waitPath)
		if err != nil {
			return nil, nil, fmt.Errorf("fabricengine: acquire %s: %w", waitPath, err)
		}
		tried, acquired, err := lock.TryAcquireWriteLock(tryPath)
		if err != nil {
			_ = waited.Release()
			return nil, nil, fmt.Errorf("fabricengine: acquire %s: %w", tryPath, err)
		}
		if acquired {
			if waitPath == pushLockPath {
				return waited, tried, nil
			}
			return tried, waited, nil
		}
		_ = waited.Release()
		waitPath, tryPath = tryPath, waitPath
	}
}

// lockWeftForReplay takes the absorbing push lock and the weft write lock, and returns the release of both.
// It passes the pause gate ctx carries, else the process's, before it takes a lock and stays admitted until the release.
func (f *Fabric) lockWeftForReplay(ctx context.Context) (release func(), err error) {
	lockDir, err := f.ensureWeftLockDir()
	if err != nil {
		return nil, err
	}
	leaveGate, err := pauserecord.AdmitContext(ctx, pushLockGateOp)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: replay the weft at %s: %w", f.weftPath, err)
	}
	pushLock, writeLock, err := acquirePushAndWriteLocks(ctx, filepath.Join(lockDir, weftPushLockFile), filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		leaveGate()
		return nil, err
	}
	return func() {
		_ = writeLock.Release()
		_ = pushLock.Release()
		leaveGate()
	}, nil
}

// weftEndedByOrigin reports which runs the local weft commits ahead touch that origin has ended.
// It judges from the Bolt tip as last fetched.
// It returns an empty set for a hub with no Bolt checkout or no upstream, and reads no network.
// It returns ErrReplayerMissing when a local commit touches a run and no run ledger is registered.
func (f *Fabric) weftEndedByOrigin(reader *snapshotReader, l *lymcwd.Location, ahead []string) (EndedSet, error) {
	candidates, err := f.weftEndedCandidates(l, ahead, reader.repo)
	if err != nil || len(candidates.slugs) == 0 {
		return nil, err
	}
	return readEndedSet(candidates.board, candidates.boltTip, candidates.slugs, candidates.created, candidates.floor)
}

// endedCandidates holds the runs that local weft commits touch, with what decides which of them origin has ended.
type endedCandidates struct {
	boardDir, boltTip string
	// board is the handle on the Bolt checkout at boardDir.
	board *gitrepo.Repo
	slugs []string
	// created maps a slug to the created stamp the local run ledger holds for it.
	created map[string]string
	// floor bounds the walk of the ledger's history, empty when nothing does.
	floor string
}

// weftEndedCandidates returns the runs the local weft commits ahead touch.
// With them it returns their local created stamps and the floor of the ledger history that decides them.
// It returns no slug for a hub with no Bolt checkout or no upstream, and reads no network.
// A failed read of origin's board tip must not be passed over when a local commit touches a run:
// going on without it would send that commit even when origin ended the run.
// It returns ErrReplayerMissing when a local commit touches a run and no run ledger is registered.
func (f *Fabric) weftEndedCandidates(l *lymcwd.Location, ahead []string, repoAt func(dir string) *gitrepo.Repo) (endedCandidates, error) {
	none := endedCandidates{}
	boardDir := filepath.Join(l.HubPath, fabriclayout.BoltDirName)
	if _, err := os.Stat(boardDir); err != nil {
		return none, nil
	}

	var slugs []string
	for _, sha := range ahead {
		detail, err := f.records.CommitDetail(sha)
		if err != nil {
			return none, err
		}
		for _, path := range detail.Paths {
			if slug, found := weftRunSlug(l, path); found && !slices.Contains(slugs, slug) {
				slugs = append(slugs, slug)
			}
		}
	}
	if len(slugs) == 0 {
		return none, nil
	}
	boardRepo := repoAt(boardDir)
	boltTip, err := boardRepo.UpstreamSHA()
	if errors.Is(err, gitrepo.ErrNoUpstream) {
		return none, nil
	}
	if err != nil {
		return none, fmt.Errorf("read origin's board tip in %s, which names the runs origin ended: %w", boardDir, err)
	}

	ledger, _, err := runLedger()
	if err != nil {
		return none, err
	}
	head, err := boardRepo.CurrentSHA()
	if err != nil {
		return none, err
	}
	created := map[string]string{}
	if err := addLedgerCreatedStamps(boardRepo, ledger, head, created, true, func(slug string) bool { return slices.Contains(slugs, slug) }); err != nil {
		return none, err
	}
	// One git read, since a board whose origin history was squashed holds its whole old history as its own commits.
	firstParents, err := boardRepo.FirstParentsNotIn(head, boltTip)
	if err != nil {
		return none, err
	}
	// A head whose every commit origin holds is itself where the board's own commits start.
	start := ""
	if len(firstParents) == 0 {
		start = head
	}
	floor := fabriccore.EndedWalkFloor(firstParents, start)
	return endedCandidates{boardDir: boardDir, board: boardRepo, boltTip: boltTip, slugs: slugs, created: created, floor: floor}, nil
}

// weftRunSlug returns the slug of the run whose records directory holds path, a slash-separated path in the weft.
// It reports false for a path under no run's directory.
func weftRunSlug(l *lymcwd.Location, path string) (string, bool) {
	root := pathpkg.Join(filepath.ToSlash(l.AnchorRel), filepath.ToSlash(installedRunRecordPaths.Load().RunsRootRel())) + "/"
	rest, found := strings.CutPrefix(path, strings.TrimPrefix(root, "./"))
	if !found {
		return "", false
	}
	slug, _, nested := strings.Cut(rest, "/")
	return slug, nested && slug != ""
}

// logWeftReplay logs the commits a weft replay dropped or set aside.
func logWeftReplay(weftPath string, outcome ReplayOutcome) {
	if len(outcome.Dropped) > 0 {
		logger.Info("fabricengine: dropped commits from the weft", "path", weftPath, "commits", strings.Join(outcome.Dropped, " "))
	}
	for _, aside := range outcome.SetAside {
		logger.Warn("fabricengine: a local weft commit was set aside under a tag", "path", weftPath, "commit", aside.Commit, "tag", aside.Tag)
	}
}

// withTransportCause returns fetchErr joined with the transport failure that asking origin for the warp branch meets.
// A fetch's own error holds no failure gitexec.IsTransportFailure reports.
func (f *Fabric) withTransportCause(reader *snapshotReader, fetchErr error) error {
	warp := reader.repo(f.warpPath)
	branch, err := warp.CurrentBranch()
	if err != nil {
		return fetchErr
	}
	if _, _, probeErr := originBranchHeadOf(warp, f.warpPath, branch); gitexec.IsTransportFailure(probeErr) {
		return errors.Join(fetchErr, probeErr)
	}
	return fetchErr
}

// runResetHard resets the code checkout of the run's pair to the action's SHA through the gate, from the head Expect.
// It runs under the parent lock of the checked-out branch, and a hold of that lock by this process counts as its own.
// A checkout no longer at Expect is left alone.
// It records the advance when the head moved.
// It produces the warning of a failed worktree event, which never fails the reset.
func runResetHard(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	signalCodeMove(f.warpPath)
	process := proc.SelfRecord()
	heldHere := func(owner parentlock.Owner) bool {
		return owner.PID == process.PID && owner.StartTime == process.StartTime
	}
	err := underParentLock(f.code, filepath.Dir(f.weftPath), f.warpPath, heldHere, func() error {
		head, err := f.code.CurrentSHA()
		if err != nil {
			return fmt.Errorf("read the head of %s again before its reset: %w", f.warpPath, err)
		}
		if head != action.Expect {
			return fmt.Errorf("the branch at %s moved from %s to %s since it was judged, so it was left alone; run the pull again",
				f.warpPath, action.Expect, head)
		}
		return f.ResetHard(env.rec, action.SHA)
	})
	if err != nil {
		return fabriccore.Produced{}, err
	}
	f.recordWarpAdvance(env.rec, action.Expect)
	return fabriccore.Produced{Warning: f.fireTookIn(action.Expect, action.SHA)}, nil
}
