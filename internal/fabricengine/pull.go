// pull.go implements Fabric.Pull, the unified pull entry point.
// It fast-forwards the weft, then fetches and inspects warp.
// When warp's history was rewritten, it re-anchors weft's correspondence to the new upstream tip.
// It does so through the existing empty-commit machinery.
// The file also defines PullResult and *PartialPullError, the result and partial-failure contract.
// PartialPullError reports a call whose warp-side work did not complete.
// The weft arm may or may not have completed alongside it.
// *WeftStopError reports a weft that cannot be brought level with origin.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pushledger"
)

// PartialPullError reports a Fabric.Pull call whose warp-side work did not complete.
// WeftPulled reports whether the weft arm completed, which may be false when the weft never pulled at all.
// This type never reports a weft-side failure on its own.
// A weft stop is a *WeftStopError, joined with this error when both sides failed.
// So a PartialPullError is only ever constructed alongside a genuine warp-side failure.
// Stage names the warp-side step that failed, such as "fetch", "reset" or "reanchor".
// A caller or an operator reads it to see where the call stopped, without deriving it from Err's message.
type PartialPullError struct {
	WeftPulled bool
	Stage      string
	Err        error
}

// Error implements the error interface, naming the warp-side stage that failed.
// Depending on WeftPulled, it either confirms the weft pull succeeded alongside it.
// Otherwise it names the weft pull as a second failure.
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
// It refuses this double conflict, since reconciling it would decide what happens to the caller's unpushed work.
// Fabric.Pull makes no change to either repo when this is returned.
var ErrWarpDivergedUnpushed = errors.New("fabricengine: warp remote diverged and local warp has unpushed commits; aborting, no changes")

// ErrNoSurvivingAnchor is returned by Fabric.Pull when the new upstream tip reaches no recorded correspondence entry.
// The warp remote's history was rewritten so thoroughly that nothing survives.
// That leaves no safe baseline to re-anchor weft against.
// Fabric.Pull makes no change to either repo when this is returned.
var ErrNoSurvivingAnchor = errors.New("fabricengine: warp history rewritten and no recorded correspondence survives; aborting, no changes")

// ErrWarpDirty is returned by Fabric.Pull when warp would have to move (fast-forward or reconcile).
// It applies while the warp worktree carries uncommitted tracked changes.
// Every warp advance goes through ResetHard, which silently discards uncommitted tracked modifications.
// Pull therefore refuses before mutating warp.
// The weft arm has already run when this is returned, and it may have failed.
// A failed upstream probe or a failed weft `git pull --ff-only` is warned past and falls through to this check.
// Read PullResult.WeftPulled for which of the two happened.
// Warp itself is untouched either way.
var ErrWarpDirty = errors.New("fabricengine: warp worktree has uncommitted changes; commit or stash them, then re-run pull; aborting, no warp changes")

// ErrWarpRewound is returned by Fabric.Pull when origin rewound a task pair's branch past commits this checkout holds.
// It is wrapped with the dropped commits and the two ways to settle it.
// Pulling would reset the checkout away from commits origin dropped, so Pull changes nothing.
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
// An error that joins a stop to another failure is not a stop here, so a caller never drops the other failure.
// It lets a caller outside this package tell a weft stop from any other pull error.
func RecordsStopMessage(err error) (message string, ok bool) {
	stop, ok := err.(*WeftStopError)
	if !ok {
		return "", false
	}
	return stop.Error(), true
}

// weftHasUpstream reports whether the weft worktree's current branch has a configured upstream tracking ref.
// No upstream, or a detached HEAD, is for Pull's weft step the nothing-to-pull-from case, never an error.
func (f *Fabric) weftHasUpstream() (bool, error) {
	_, hasUpstream, err := upstreamSHAAt(f.weftPath)
	return hasUpstream, err
}

// weftAnchorStopBeforePull runs the checks a weft pull makes before it moves anything, for a weft with an upstream.
// It stops on a standing move record, then on an empty own anchor marker.
// It then fetches the weft branch and stops when taking origin's tip in would cross an anchor change.
// A fetch that fails is warned past: the pull itself fails the same way and is warned past in turn.
func (f *Fabric) weftAnchorStopBeforePull() (*AnchorStopError, error) {
	if stop, err := f.weftStandingStop(); err != nil || stop != nil {
		return stop, err
	}
	_, stop, err := f.weftFetchedStop(newSnapshotReader("", nil))
	return stop, err
}

// weftStandingStop returns the stop the weft worktree raises as it stands:
// a standing move record, and failing that an empty own anchor marker.
func (f *Fabric) weftStandingStop() (*AnchorStopError, error) {
	if stop, err := moveRecordStop(f.weftPath); err != nil || stop != nil {
		return stop, err
	}
	return emptyMarkerStop(f.weftPath), nil
}

// weftFetchedStop fetches the weft branch and returns origin's tip and the anchor stop that taking it in raises.
// It reads the weft branch's upstream through reader.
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
	stop, err = upstreamAnchorStop(f.weftPath, f.warpPath, upstream)
	return upstream, stop, err
}

// warpWorktreeDirty reports whether the warp worktree carries uncommitted tracked changes.
// That is the state ResetHard would silently destroy.
// Untracked files are excluded: reset --hard leaves them alone, so they are no reason to refuse a pull.
func (f *Fabric) warpWorktreeDirty() (bool, error) {
	dirty, _, err := worktreeDirty(scopeTracked, f.warpPath)
	if err != nil {
		return false, fmt.Errorf("fabricengine: git status in %s: %w", f.warpPath, err)
	}
	return dirty, nil
}

// weftSHAOrEmpty returns f's weft repo's current HEAD SHA.
// An unborn HEAD, one with no commits yet, maps to the empty SHA with a nil error.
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

// recordWarpAdvance records KindRepoAdvanced at f.warpPath when the caller's ResetHard call moved HEAD past before.
// The new warp HEAD is the entry's Detail.
// A reset to the SHA warp already carries advances nothing and must record nothing.
// ResetHard's own worktree_reset entry (destroy.go) still fires either way.
// That primitive ran regardless of whether it moved anything.
// This entry names the effect, that one names the primitive.
// If the after-sample errors, nothing is recorded and the error is not propagated.
// A failure to observe is not a failure to advance.
func (f *Fabric) recordWarpAdvance(rec *Mutations, before string) {
	after, err := f.code.CurrentSHA()
	if err != nil || after == before {
		return
	}
	rec.Append(fabriclayout.KindRepoAdvanced, f.warpPath, after)
}

// Pull is fabric's unified pull entry point.
// It brings the weft level with origin first, then fetches and inspects warp.
// It reconciles weft's correspondence when warp's history has been rewritten.
// The weft arm fast-forwards when it can.
// A weft both sides moved has its local commits replayed onto origin's, under the push lock and the weft write lock.
// The fetch holds neither, and the write lock is taken only once the push lock is held.
// Commits of a run that origin has ended are kept under a local tag instead.
// A replay that stops on a conflict, or an uncommitted change that blocks the move, never stalls the warp side.
// The warp fetch and reconcile run regardless.
// Pull then returns a *WeftStopError beside the warp result, naming the weft branch, the paths and the way forward.
// A weft whose own anchor marker is empty stops the pull before either side moves.
// So does a weft whose origin tip carries commits and another anchor marker.
// Pull then returns a *WeftStopError wrapping ErrAnchorChange, naming `lym fabric anchor` as the way forward.
// Warp is not touched in that case.
// A weft whose origin cannot be reached is warned past and leaves PullResult.WeftPulled false.
// A weft infrastructure failure, neither a stop nor an unreachable origin, returns at once.
// It does so before the warp arm runs.
// Such a failure covers an unreadable hub location, a failed weft write lock, or a replay that failed otherwise.
// It also covers a records store whose origin layout cannot be read, whose error names the config that restores it.
// Warp is not reset against the weft's correspondence, which such a failure leaves unknown.
// A warp-side failure reports the accumulated result rather than unwinding the weft pull.
// It is joined with a weft stop when both happened.
// The warp arm judges a local commit as unpushed only when no value of the remote-tracking ref's reflog reaches it.
// It refuses a task pair's branch that origin rewound, with ErrWarpRewound, before any reset.
// A prime branch ahead of origin only by landings whose push is still owed reads as level, and warp does not move.
// A warp fetch that cannot reach origin returns an error that gitexec.IsTransportFailure reports.
// A process lacking the run-records paths is refused before anything is read, whatever opts say.
func (f *Fabric) Pull(opts SyncOptions) (res fabriclayout.PullResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	_, res, err = f.runPull(rec, opts)
	return res, err
}

// runPull runs the pull flow, recording its effects on rec.
// It returns the snapshot the flow ended on beside the result, whose mutation record the caller fills.
func (f *Fabric) runPull(rec *Mutations, opts SyncOptions) (fabriccore.Snapshot, fabriclayout.PullResult, error) {
	run := &pullSteps{f: f, rec: rec, opts: opts, facts: fabriccore.PullFacts{SkipGit: opts.SkipGit, WeftPath: f.weftPath}}
	snapshot, err := runRule(fabriccore.PullRule, fabriccore.PullRule(fabriccore.Snapshot{}), run.reader(), nil, runnerMap(run.runners()), nil)
	run.releaseReplayLocks()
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
	result.SeamWarning = snapshot.Pull.SeamWarning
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

// pullWeftStop returns the weft stop of outcome, or nil when the weft was not stopped.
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

// pullWarpError returns the warp refusal or the partial failure of outcome, or nil when warp met neither.
func (f *Fabric) pullWarpError(facts fabriccore.PullFacts, outcome fabriccore.PullOutcome) error {
	switch outcome.WarpRefused {
	case fabriccore.PullRefusalDirty:
		return ErrWarpDirty
	case fabriccore.PullRefusalRewound:
		return fmt.Errorf("%w: %s", ErrWarpRewound, rewoundWayForward(f.warpPath, facts.WarpBranch, facts.WarpUpstream, facts.Dropped))
	case fabriccore.PullRefusalUnreached:
		return ErrWarpDivergedUnpushed
	case fabriccore.PullRefusalNoAnchor:
		return ErrNoSurvivingAnchor
	}
	if outcome.WarpStage != "" {
		return &PartialPullError{WeftPulled: outcome.WeftPulled, Stage: outcome.WarpStage, Err: outcome.WarpErr}
	}
	return nil
}

// pullSteps is one run of the pull flow.
type pullSteps struct {
	f     *Fabric
	rec   *Mutations
	opts  SyncOptions
	facts fabriccore.PullFacts

	// ended is what is read for the ended set of the local weft commits, in the Bolt checkout boardDir.
	ended    fabriccore.EndedSetFacts
	boardDir string
	ledger   RunLedger
	// location is the hub location the replay runs in.
	location *lymcwd.Location
	// earlier are the earlier values of warp's tracking ref, and entries the correspondence index's.
	earlier []string
	entries []corrEntry
	// replayRelease releases the replay's locks while they are held, and is nil otherwise.
	replayRelease func()
}

// reader returns the reader of the pull flow's fields, which copies the facts and the ended set into the snapshot.
// A failed read is kept in the facts with the error the pull answers for it, so it never ends the rule here.
// The ended-set steps are cursors, since each ask reads the next step of the walk.
func (s *pullSteps) reader() *snapshotReader {
	reader := newSnapshotReader(filepath.Dir(s.f.warpPath), nil)
	reader.field(fabriccore.FieldPullOpening, func(*fabriccore.Snapshot) error {
		// A pull hard-resets and re-anchors warp, which would discard an in-progress merge.
		// It checks the record only: the foreign-state disposition belongs to Commit alone.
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
	reader.field(fabriccore.FieldWeftSides, func(*fabriccore.Snapshot) error {
		s.readWeftSides(reader)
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
		// A records failure the pull goes past is logged before the code side reads or moves anything.
		if warned := fabriccore.PullVerdict(*snapshot).WeftWarned; warned != nil {
			logger.Warn("fabricengine: weft pull failed, continuing to warp", "weft", s.f.weftPath, "err", warned)
		}
		s.readWarpFetch(reader)
		return nil
	})
	reader.field(fabriccore.FieldWarpOwed, func(*fabriccore.Snapshot) error {
		s.facts.OwedRead = true
		location, err := s.f.hubLocation()
		if err == nil {
			s.facts.Owed, err = primeAheadByOwedTips(reader, location)
		}
		s.facts.OwedErr = err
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
	reader.field(fabriccore.FieldWarpIndex, func(*fabriccore.Snapshot) error {
		s.facts.IndexRead = true
		s.facts.IndexErr = s.readWarpIndex()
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

// readWarpDirty reports through reader whether the warp worktree carries uncommitted tracked changes.
// That is the state ResetHard would silently destroy.
func (s *pullSteps) readWarpDirty(reader *snapshotReader) (bool, error) {
	dirty, _, err := reader.dirty(scopeTracked, s.f.warpPath)
	if err != nil {
		return false, fmt.Errorf("fabricengine: git status in %s: %w", s.f.warpPath, err)
	}
	return dirty, nil
}

// readWeftUpstream reads the records store's namespace and whether the weft branch has an upstream.
// The namespace is read first:
// with no fetch refspec mapping origin's namespace, the upstream reads as missing and nothing would be pulled.
func (s *pullSteps) readWeftUpstream(reader *snapshotReader) {
	s.facts.UpstreamRead = true
	if _, err := originNamespaceAt(s.f.weftPath); err != nil {
		s.facts.NamespaceErr = err
		return
	}
	_, s.facts.HasUpstream, s.facts.ProbeErr = reader.upstream(s.f.weftPath)
	if s.facts.ProbeErr != nil {
		logger.Warn("fabricengine: weft pull: resolve upstream failed, continuing to warp", "weft", s.f.weftPath, "err", s.facts.ProbeErr)
	}
}

// keepAnchorStop keeps the anchor stop or the failure of the read that looked for one.
func (s *pullSteps) keepAnchorStop(stop *AnchorStopError, err error) {
	s.facts.StopsErr = err
	if err == nil && stop != nil {
		s.facts.Anchor = &fabriccore.PullAnchorStop{Reason: stop.Reason, WayForward: stop.WayForward}
	}
}

// readWeftSides reads the weft branch against its upstream after the fast-forward failed.
func (s *pullSteps) readWeftSides(reader *snapshotReader) {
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
		s.facts.SidesErr = fmt.Errorf("fabricengine: read the weft's state against its upstream in %s: %w", s.f.weftPath, errors.Join(err, s.facts.PullErr))
		return
	}
	s.facts.HasSides, s.facts.Upstream = hasUpstream, upstream
}

// readWeftBranch reads the weft branch's name.
func (s *pullSteps) readWeftBranch() {
	s.facts.BranchRead = true
	branch, err := s.f.records.CurrentBranch()
	if err != nil {
		s.facts.BranchErr = fmt.Errorf("fabricengine: read the weft branch in %s: %w", s.f.weftPath, err)
		return
	}
	s.facts.WeftBranch = branch
}

// readWeftDirty reads the weft's uncommitted tracked paths.
// After a replay refused over them it reads under that replay's locks and then releases them.
// A failure after such a refusal is joined with it.
func (s *pullSteps) readWeftDirty() {
	s.facts.DirtyRead = true
	paths, err := dirtyTrackedPaths(s.f.weftPath)
	s.releaseReplayLocks()
	if err != nil && s.facts.ReplayErr != nil {
		err = errors.Join(s.facts.ReplayErr, err)
	}
	s.facts.DirtyPaths, s.facts.DirtyErr = paths, err
}

// readWeftEnded reads the hub location and the runs the local weft commits touch, with origin's Bolt tip.
func (s *pullSteps) readWeftEnded(reader *snapshotReader) error {
	location, err := s.f.hubLocation()
	if err != nil {
		return err
	}
	s.location = location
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
	s.ended = fabriccore.EndedSetFacts{Slugs: candidates.slugs, Created: candidates.created, Tip: tip}
	return nil
}

// readWarpFetch fetches warp and then reads its upstream and head.
func (s *pullSteps) readWarpFetch(reader *snapshotReader) {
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

// warpUpstreamSHA resolves, through reader, the warp upstream tracking ref to a plain commit SHA.
// It must run after the fetch has refreshed the remote-tracking ref.
// A branch with no resolvable upstream is an error.
func (s *pullSteps) warpUpstreamSHA(reader *snapshotReader) (string, error) {
	sha, hasUpstream, err := reader.upstream(s.f.warpPath)
	if err != nil {
		return "", err
	}
	if !hasUpstream {
		return "", fmt.Errorf("fabricengine: no upstream tracking ref for the checked-out branch in %s", s.f.warpPath)
	}
	return sha, nil
}

// readWarpRewrite judges a warp upstream that is not a fast-forward by the reflog of the remote-tracking ref.
func (s *pullSteps) readWarpRewrite(reader *snapshotReader) error {
	warp := reader.repo(s.f.warpPath)
	trackingRef, err := warp.HeadUpstreamRef()
	if err != nil {
		return err
	}
	if s.earlier, err = trackingReflog(s.f.warpPath, trackingRef); err != nil {
		return err
	}
	kind, dropped, err := classifyRewrite(warp, s.facts.WarpHead, s.facts.WarpUpstream, s.earlier)
	if err != nil {
		return err
	}
	s.facts.Rewound, s.facts.Dropped = kind == fabriccore.RewriteRewound, dropped
	return nil
}

// firstUnreached returns the first local-only warp commit that no value of the tracking ref reaches, empty for none.
func (s *pullSteps) firstUnreached(reader *snapshotReader) (string, error) {
	warp := reader.repo(s.f.warpPath)
	localOnly, err := warp.CommitsNotIn(s.facts.WarpHead, s.facts.WarpUpstream)
	if err != nil {
		return "", err
	}
	return fabriccore.FirstUnreached(localOnly, s.earlier, warp.IsAncestor)
}

// readWarpIndex reads the entries of the correspondence index.
func (s *pullSteps) readWarpIndex() error {
	path, err := s.f.corrIndexPath()
	if err != nil {
		return err
	}
	ix, err := loadCorrIndex(path)
	if err != nil {
		return err
	}
	s.entries = ix.entries()
	s.facts.IndexEntries = len(s.entries)
	return nil
}

// readWarpAnchor walks the correspondence entries to the newest whose warp commit the upstream holds.
func (s *pullSteps) readWarpAnchor(reader *snapshotReader) {
	s.facts.AnchorRead = true
	warp := reader.repo(s.f.warpPath)
	entries := make([]fabriccore.CorrespondenceEntry, len(s.entries))
	for i, e := range s.entries {
		entries[i] = fabriccore.CorrespondenceEntry(e)
	}
	anchor, found, err := fabriccore.ReachableAnchor(entries, func(sha string) (bool, error) {
		return warp.IsAncestor(sha, s.facts.WarpUpstream)
	})
	s.facts.AnchorFound, s.facts.AnchorErr = found, err
	s.facts.AnchorWarpSHA, s.facts.AnchorRecordsSHA = anchor.WarpSHA, anchor.WeftSHA
}

// runners returns the runners of the flow's actions, each keeping in the facts what the verdict needs of it.
func (s *pullSteps) runners() map[fabriccore.ActionKind]actionRunner {
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionWeftPull:      s.pullWeft,
		fabriccore.ActionRecordsReplay: s.replay,
		fabriccore.ActionResetHard:     s.resetWarp,
		fabriccore.ActionIndexRebuild: func(fabriccore.Action) error {
			// The index is a rebuildable cache, never authoritative on its own.
			// Here it decides whether the pair can recover at all.
			// So it is rebuilt from the weft trailer history before the anchor walk:
			// a re-cloned hub starts with an empty per-pair index, while its adopted weft history carries every anchor.
			s.facts.IndexErr = s.f.RebuildIndex()
			return s.facts.IndexErr
		},
		fabriccore.ActionReanchorCommit: s.reanchor,
	}
}

// pullWeft fast-forwards the weft and records the advance when its head moved.
func (s *pullSteps) pullWeft(fabriccore.Action) error {
	// PullWeft also returns nil when the weft is already up to date,
	// so an unconditional entry would record a mutation on that no-op path.
	// The entry matters when the warp side then fails: nothing else records that the weft advanced.
	// An unborn weft HEAD reads as "", a legitimate before-sample.
	before, beforeErr := weftSHAOrEmpty(s.f)
	if err := s.f.PullWeft(s.opts); err != nil {
		s.facts.PullErr = err
		return err
	}
	if beforeErr == nil {
		if after, err := weftSHAOrEmpty(s.f); err == nil && after != before {
			s.rec.Append(fabriclayout.KindRepoAdvanced, s.f.weftPath, after)
		}
	}
	return nil
}

// replay replays the local weft commits onto the upstream under the replay's locks.
// It releases them when it returns, except after a refusal over uncommitted paths:
// the locks then stay held until those paths are read, so no writer changes them in between.
func (s *pullSteps) replay(action fabriccore.Action) error {
	release, err := s.f.lockWeftForReplay()
	if err != nil {
		s.facts.ReplayErr = err
		return err
	}
	s.replayRelease = release

	var ended EndedSet
	if len(s.ended.Slugs) > 0 {
		_, set, _ := fabriccore.EndedSetNext(s.ended)
		ended = set
	}
	outcome, err := replayWeft(s.rec, s.location, s.f.weftPath, action.Ref, ended)
	s.facts.ReplayErr, s.facts.ReplayPaths = err, outcome.Conflicts
	if err == nil {
		logWeftReplay(s.f.weftPath, outcome)
	}
	if !errors.Is(err, ErrReplayDirty) {
		s.releaseReplayLocks()
	}
	return err
}

// releaseReplayLocks releases the replay's locks when they are still held.
func (s *pullSteps) releaseReplayLocks() {
	if s.replayRelease != nil {
		s.replayRelease()
		s.replayRelease = nil
	}
}

// resetWarp resets warp to the action's commit, records the advance and tells the worktree what it took in.
func (s *pullSteps) resetWarp(action fabriccore.Action) error {
	if err := s.f.ResetHard(s.rec, action.SHA); err != nil {
		s.facts.ResetErr = err
		return err
	}
	s.f.recordWarpAdvance(s.rec, s.facts.WarpHead)
	s.facts.SeamWarning = s.f.fireTookIn(s.facts.WarpHead, action.SHA)
	return nil
}

// reanchor commits the empty weft snapshot that binds the correspondence to the new warp head.
func (s *pullSteps) reanchor(action fabriccore.Action) error {
	err := func() error {
		lockDir, err := s.f.ensureWeftLockDir()
		if err != nil {
			return err
		}
		l, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
		if err != nil {
			return fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
		}
		defer func() { _ = l.Release() }()

		message := fabriccore.AppendWarpSHATrailer("fabric: re-anchor weft after warp rebase", action.SHA)
		s.facts.ReanchorSHA, _, err = s.f.commitEmptySnapshot(message, action.SHA)
		return err
	}()
	s.facts.ReanchorCommitErr = err
	return err
}

// weftDirtyStop builds the weft stop for uncommitted tracked changes on paths, which `lym fabric commit` settles.
func (f *Fabric) weftDirtyStop(branch string, paths []string, cause error) *WeftStopError {
	return &WeftStopError{
		Branch: branch,
		Paths:  paths,
		WayForward: fmt.Sprintf("commit the uncommitted paths in %s (%s) with `lym fabric commit` in %s, then re-run `lym fabric pull`",
			f.weftPath, fabriccore.JoinOrNone(paths), lymVerbDir(f.warpPath)),
		Err: cause,
	}
}

// weftConflictStop builds the weft stop for a replay that conflicted on paths.
// ahead holds the weft's local commits; the way forward settles them, then names `lym fabric push`.
func (f *Fabric) weftConflictStop(branch string, paths, ahead []string, cause error) *WeftStopError {
	return &WeftStopError{
		Branch:     branch,
		Paths:      paths,
		WayForward: fabriccore.RecordsConflictWayForward(f.weftPath, branch, paths, ahead, fmt.Sprintf("`lym fabric push` in %s", lymVerbDir(f.warpPath))),
		Err:        cause,
	}
}

// hubLocation resolves the location of the warp worktree paired with f's weft, from the weft sibling's own name.
// It never reads f.warpPath, which a caller may hold outside the hub.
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
// so it cannot deadlock against a process that takes the two in either order,
// and no writer queues behind a push through it.
func acquirePushAndWriteLocks(pushLockPath, writeLockPath string) (pushLock, writeLock *lock.FileLock, err error) {
	waitPath, tryPath := pushLockPath, writeLockPath
	for {
		waited, err := acquireHookedLock(waitPath)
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
		// The next wait is on the lock found held, with this one released.
		_ = waited.Release()
		waitPath, tryPath = tryPath, waitPath
	}
}

// lockWeftForReplay takes the absorbing push lock and the weft write lock, and returns the release of both.
// It never waits on either while it holds the other, so no records commit queues behind a push.
// It passes the process's pause gate before it takes a lock and stays admitted until the release.
func (f *Fabric) lockWeftForReplay() (release func(), err error) {
	lockDir, err := f.ensureWeftLockDir()
	if err != nil {
		return nil, err
	}
	leaveGate := pauserecord.Admit(pushLockGateOp)
	pushLock, writeLock, err := acquirePushAndWriteLocks(filepath.Join(lockDir, weftPushLockFile), filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		leaveGate()
		return nil, err
	}
	releasePush := holdPushLock(pushLock, lockDir, time.Now())
	return func() {
		_ = writeLock.Release()
		_ = releasePush()
		leaveGate()
	}, nil
}

// weftEndedByOrigin reports which runs the local weft commits ahead touch that origin has ended.
// It reads the Bolt checkout's origin tip as last fetched.
// It returns an empty set for a hub with no Bolt checkout or one with no upstream, and reads no network.
// It returns ErrReplayerMissing when a local commit touches a run and no run ledger is registered.
func (f *Fabric) weftEndedByOrigin(l *lymcwd.Location, ahead []string) (EndedSet, error) {
	candidates, err := f.weftEndedCandidates(l, ahead, gitrepo.New)
	if err != nil || len(candidates.slugs) == 0 {
		return nil, err
	}
	return readEndedSet(candidates.boardDir, candidates.boltTip, candidates.slugs, candidates.created)
}

// endedCandidates are the runs whose end on origin is to be read, and where to read it.
type endedCandidates struct {
	boardDir, boltTip string
	slugs             []string
	// created maps a slug to the created stamp the local run ledger holds for it.
	created map[string]string
}

// weftEndedCandidates reads the runs the local weft commits ahead touch, with their local created stamps.
// It returns no slug for a hub with no Bolt checkout or one with no upstream, and reads no network.
// It opens the Bolt checkout through repoAt.
// It returns ErrReplayerMissing when a local commit touches a run and no run ledger is registered.
func (f *Fabric) weftEndedCandidates(l *lymcwd.Location, ahead []string, repoAt func(dir string) *gitrepo.Repo) (endedCandidates, error) {
	none := endedCandidates{}
	boardDir := filepath.Join(l.HubPath, fabriclayout.BoltDirName)
	if _, err := os.Stat(boardDir); err != nil {
		return none, nil
	}
	boardRepo := repoAt(boardDir)
	boltTip, err := boardRepo.UpstreamSHA()
	if errors.Is(err, gitrepo.ErrNoUpstream) {
		return none, nil
	}
	if err != nil {
		logger.Warn("fabricengine: origin's board tip could not be read, so no run origin ended is set aside", "board", boardDir, "error", err)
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
	return endedCandidates{boardDir: boardDir, boltTip: boltTip, slugs: slugs, created: created}, nil
}

// weftRunSlug returns the slug of the run whose record directory holds path, a records-repository-relative slash path.
func weftRunSlug(l *lymcwd.Location, path string) (string, bool) {
	root := pathpkg.Join(filepath.ToSlash(l.AnchorRel), filepath.ToSlash(installedRunRecordPaths.Load().RunsRootRel())) + "/"
	rest, found := strings.CutPrefix(path, strings.TrimPrefix(root, "./"))
	if !found {
		return "", false
	}
	slug, _, nested := strings.Cut(rest, "/")
	return slug, nested && slug != ""
}

// logWeftReplay logs what a weft replay dropped or set aside, naming each set-aside tag, so no caller repeats the text.
func logWeftReplay(weftPath string, outcome ReplayOutcome) {
	if len(outcome.Dropped) > 0 {
		logger.Info("fabricengine: dropped commits from the weft", "path", weftPath, "commits", strings.Join(outcome.Dropped, " "))
	}
	for _, aside := range outcome.SetAside {
		logger.Warn("fabricengine: a local weft commit was set aside under a tag", "path", weftPath, "commit", aside.Commit, "tag", aside.Tag)
	}
}

// withTransportCause returns fetchErr joined with the transport failure that asking origin for the warp branch meets.
// A fetch folds git's exit into its message, so its error holds no failure gitexec.IsTransportFailure reports.
// An origin that answers the question leaves fetchErr as it is.
// It reads the warp branch through reader.
func (f *Fabric) withTransportCause(reader *snapshotReader, fetchErr error) error {
	branch, err := reader.repo(f.warpPath).CurrentBranch()
	if err != nil {
		return fetchErr
	}
	if _, _, probeErr := originBranchHead(f.warpPath, branch); gitexec.IsTransportFailure(probeErr) {
		return errors.Join(fetchErr, probeErr)
	}
	return fetchErr
}

// primeAheadByOwedTips reports whether l is the hub's prime and its code branch is ahead only by owed landings.
// Every commit past the tracking ref must then be a landed tip whose push is still owed.
// A branch holding no commit past its tracking ref reports false.
// A diverged branch does too, since a pull that moves nothing would leave out origin's commits.
// It counts the branch's commits through reader.
func primeAheadByOwedTips(reader *snapshotReader, l *lymcwd.Location) (bool, error) {
	tips, err := pushledger.OwedTips(l.HubPath, pushledger.LandingKey)
	if err != nil || len(tips) == 0 {
		return false, err
	}
	counts, err := reader.repo(l.WorktreePath()).AheadBehind("HEAD", "@{u}")
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) {
		return false, nil
	}
	if err != nil || counts.Ahead == 0 || counts.Behind > 0 {
		return false, err
	}
	// Asking for the prime runs git in the anchored directory, which a branch that is only behind may not hold yet.
	prime, err := IsPrimeWorktree(l)
	if err != nil || !prime {
		return false, err
	}
	return AheadByOnly(l, tips)
}
