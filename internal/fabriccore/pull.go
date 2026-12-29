// pull.go holds the flow of a pull, which brings the records branch level with origin and then moves the code branch,
// and the verdict on the flow's end.

package fabriccore

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	// FieldPullOpening is whether a merge record stands.
	FieldPullOpening Field = "pull_opening"
	// FieldWeftUpstream is the records store's namespace and whether the records branch has an upstream.
	FieldWeftUpstream Field = "weft_upstream"
	// FieldWeftStops is the move record and the empty anchor marker of the records worktree.
	FieldWeftStops Field = "weft_stops"
	// FieldWeftFetch is the records fetch, and then origin's tip and the anchor stop it raises.
	FieldWeftFetch Field = "weft_fetch"
	// FieldWeftSides is the records branch's upstream, its head and the commits each side lacks.
	FieldWeftSides Field = "weft_sides"
	// FieldWeftBranch is the records branch's name.
	FieldWeftBranch Field = "weft_branch"
	// FieldWeftDirty is the tracked paths with uncommitted changes in the records worktree.
	FieldWeftDirty Field = "weft_dirty"
	// FieldWeftEnded is what deciding the ended set of the local records commits needs before its first ledger read.
	FieldWeftEnded Field = "weft_ended"
	// FieldWarpFetch is the code fetch, and then the code branch's upstream and head.
	FieldWarpFetch Field = "warp_fetch"
	// FieldWarpAhead is the earlier values of the tracking ref, and then the upstream and the head read again.
	// It also holds whether the code head holds that upstream.
	FieldWarpAhead Field = "warp_ahead"
	// FieldWarpDirty is whether the code worktree holds uncommitted tracked changes.
	FieldWarpDirty Field = "warp_dirty"
	// FieldWarpFastForward is whether the code head is an ancestor of its upstream.
	FieldWarpFastForward Field = "warp_fast_forward"
	// FieldWarpRewrite is how origin's head relates to the earlier values of the tracking ref.
	FieldWarpRewrite Field = "warp_rewrite"
	// FieldWarpPrime is whether the pair is the hub's prime.
	FieldWarpPrime Field = "warp_prime"
	// FieldWarpBranch is the code branch's name.
	FieldWarpBranch Field = "warp_branch"
	// FieldWarpUnreached is the first local code commit that no value of the tracking ref reaches.
	FieldWarpUnreached Field = "warp_unreached"
	// FieldWarpPairs is the pairs of code and records commits that the records trailers name.
	FieldWarpPairs Field = "warp_pairs"
	// FieldWarpAnchor is the newest correspondence entry whose code commit the upstream holds.
	FieldWarpAnchor Field = "warp_anchor"
)

const (
	// ActionWeftPull fast-forwards the records worktree of the verb's pair at Path from its upstream: Path and Guarded.
	ActionWeftPull ActionKind = "weft_pull"
	// ActionRecordsReplay replays the local commits of the records worktree or the board checkout at Path onto Ref:
	// Store, Path, Ref, Ended and, for a realign of the board, Base, the commit its local commits are counted from.
	// It produces the paths it stopped on, and PathsErr after a refusal over uncommitted paths it could not read.
	ActionRecordsReplay ActionKind = "records_replay"
	// ActionCodeFastForward fast-forwards the code checkout of the verb's pair from the head Expect to SHA:
	// SHA and Expect.
	// A checkout that has diverged from SHA is left alone and the action fails.
	// One that already holds SHA is left alone and the action is done.
	// It produces Warning.
	ActionCodeFastForward ActionKind = "code_fast_forward"
	// ActionResetHard resets the code checkout of the verb's pair from the head Expect to SHA:
	// SHA and Expect.
	// It runs under the branch's parent lock, and a checkout no longer at Expect is left alone and the action fails.
	// It produces Warning.
	ActionResetHard ActionKind = "reset_hard"
	// ActionReanchorCommit commits an empty records commit that names a code commit: SHA. It produces Commit.
	ActionReanchorCommit ActionKind = "reanchor_commit"
)

// PullAnchorStop is a stop of the records side on its anchor marker, with the commands that settle it.
type PullAnchorStop struct {
	Reason     string
	WayForward string
}

// PullFacts is what a pull is handed and what its phases read and its actions report.
// Each error is the one the pull answers for that read or action.
type PullFacts struct {
	// SkipGit asks for a pull that reads and moves nothing.
	SkipGit bool
	// WeftPath is the records worktree.
	WeftPath string

	OpeningRead bool
	MergeRecord bool
	OpeningErr  error

	UpstreamRead bool
	NamespaceErr error
	HasUpstream  bool
	// ProbeErr is a failed upstream probe, which leaves the records side unpulled.
	ProbeErr error

	StopsRead bool
	// Anchor is the anchor stop of the records side, from the standing worktree or from origin's tip.
	Anchor   *PullAnchorStop
	StopsErr error

	FetchRead bool
	// FetchedUpstream is origin's tip once the fetch succeeded.
	FetchedUpstream string

	SidesRead  bool
	HasSides   bool
	Upstream   string
	WeftHead   string
	Behind     []string
	Ahead      []string
	SidesErr   error
	BranchRead bool
	WeftBranch string
	BranchErr  error
	DirtyRead  bool
	DirtyPaths []string
	DirtyErr   error
	EndedRead  bool
	EndedErr   error

	WarpFetchRead bool
	// FetchErr is a failed code fetch, and ResolveErr a failed read of the upstream or the head.
	FetchErr     error
	ResolveErr   error
	WarpUpstream string
	WarpHead     string

	WarpAheadRead bool
	// WarpAhead reports that the code head holds every commit of its upstream.
	WarpAhead    bool
	WarpAheadErr error

	WarpDirtyRead bool
	WarpDirty     bool
	WarpDirtyErr  error

	FastForwardRead bool
	FastForward     bool
	FastForwardErr  error

	RewriteRead bool
	// Rewound reports that origin reset the branch back past commits this checkout holds, and Dropped are those.
	Rewound    bool
	Dropped    []string
	RewriteErr error

	PrimeRead bool
	Prime     bool
	PrimeErr  error

	WarpBranchRead bool
	WarpBranch     string
	WarpBranchErr  error

	UnreachedRead bool
	// Unreached is the first local commit that no value of the tracking ref reaches, empty for none.
	Unreached    string
	UnreachedErr error

	PairsRead bool
	// Pairs counts the pairs the records trailers name.
	Pairs    int
	PairsErr error

	AnchorRead       bool
	AnchorFound      bool
	AnchorWarpSHA    string
	AnchorRecordsSHA string
	AnchorErr        error
}

// PullStop is the kind of a stop that leaves the records side behind origin.
type PullStop string

const (
	// PullStopAnchor is an anchor marker the pull would cross, which leaves the code side alone too.
	PullStopAnchor PullStop = "anchor"
	// PullStopDirty is an uncommitted change that blocks the move.
	PullStopDirty PullStop = "dirty"
	// PullStopConflict is a local records commit that conflicts with origin's.
	PullStopConflict PullStop = "conflict"
)

// PullRefusal is why a pull would not move the code branch.
type PullRefusal string

const (
	// PullRefusalDirty is a code worktree with uncommitted tracked changes.
	PullRefusalDirty PullRefusal = "dirty"
	// PullRefusalRewound is a task branch origin rewound.
	PullRefusalRewound PullRefusal = "rewound"
	// PullRefusalUnreached is a local commit that a reset would lose.
	PullRefusalUnreached PullRefusal = "unreached"
	// PullRefusalNoAnchor is a rewrite that no correspondence entry survives.
	PullRefusalNoAnchor PullRefusal = "no_anchor"
)

// PullOutcome is what a pull did with each side and what stopped it.
// It embeds the result the pull reports, which the verdict fills but for the mutation record.
type PullOutcome struct {
	fabriclayout.PullResult
	MergeInProgress bool
	OpeningErr      error

	// WeftWarned is a failed fast-forward the pull goes past.
	WeftWarned error
	// WeftErr is a records failure that ends the pull before the code side.
	WeftErr   error
	WeftStop  PullStop
	StopPaths []string
	// StopCause is the failure behind a dirty or conflict stop.
	StopCause error

	WarpRefused PullRefusal
	// WarpStage names the code step that failed, and WarpErr is its failure.
	WarpStage string
	WarpErr   error
}

// ranKind returns the outcome of the first action of kind, and whether one ran.
func ranKind(snapshot Snapshot, kind ActionKind) (Outcome, bool) {
	return ranAmong(snapshot.Outcomes, kind)
}

// askPull asks phase to read field.
func askPull(phase Phase, field Field) Answer {
	return Answer{Phase: phase, Read: []Field{field}}
}

// PullRule answers the next step of a pull.
func PullRule(snapshot Snapshot) Answer {
	facts := snapshot.Pull
	if snapshot.Seams == nil {
		return askPull(PhasePreLock, FieldSeams)
	}
	if refusal := RefuseUnsupplied(snapshot, SeamRunRecordPaths); refusal != nil {
		return Answer{Refusal: refusal}
	}
	if facts.SkipGit {
		return Answer{}
	}
	if !facts.OpeningRead {
		return askPull(PhasePreLock, FieldPullOpening)
	}
	if facts.OpeningErr != nil || facts.MergeRecord {
		return Answer{}
	}
	if next, goOn := pullRecordsNext(snapshot); !goOn {
		return next
	}
	return pullCodeNext(snapshot)
}

// pullRecordsNext answers the next step of the records side.
// goOn reports that the records side is done and the code side runs; an empty answer without it ends the pull.
func pullRecordsNext(snapshot Snapshot) (next Answer, goOn bool) {
	facts := snapshot.Pull
	ask := func(phase Phase, field Field) (Answer, bool) { return askPull(phase, field), false }
	end := func() (Answer, bool) { return Answer{}, false }
	onward := func() (Answer, bool) { return Answer{}, true }

	switch {
	case !facts.UpstreamRead:
		return ask(PhasePreLock, FieldWeftUpstream)
	case facts.NamespaceErr != nil:
		return end()
	case facts.ProbeErr != nil || !facts.HasUpstream:
		return onward()
	case !facts.StopsRead:
		return ask(PhasePreLock, FieldWeftStops)
	case facts.StopsErr != nil:
		return end()
	case facts.Anchor == nil && !facts.FetchRead:
		return ask(PhaseOrigin, FieldWeftFetch)
	case facts.Anchor != nil && !facts.BranchRead:
		return ask(PhasePreLock, FieldWeftBranch)
	case facts.Anchor != nil:
		return end()
	}

	pulled, ran := ranKind(snapshot, ActionWeftPull)
	if !ran {
		return Answer{Actions: []Action{{Kind: ActionWeftPull, Path: facts.WeftPath}}}, false
	}
	if pulled.Class == OutcomeDone {
		return onward()
	}
	switch {
	case !facts.SidesRead:
		return ask(PhasePreLock, FieldWeftSides)
	case facts.SidesErr != nil:
		return end()
	case !facts.HasSides || len(facts.Behind) == 0:
		return onward()
	case !facts.BranchRead:
		return ask(PhasePreLock, FieldWeftBranch)
	case facts.BranchErr != nil:
		return end()
	case len(facts.Ahead) == 0 && !facts.DirtyRead:
		return ask(PhasePreLock, FieldWeftDirty)
	case len(facts.Ahead) == 0 && facts.DirtyErr != nil:
		return end()
	case len(facts.Ahead) == 0:
		return onward()
	case !facts.EndedRead:
		return ask(PhasePreLock, FieldWeftEnded)
	case facts.EndedErr != nil:
		return end()
	}
	ended, read := endedRuns(snapshot)
	if read != "" {
		return ask(PhasePreLock, read)
	}

	replayed, ran := ranKind(snapshot, ActionRecordsReplay)
	switch {
	case !ran:
		return Answer{Actions: []Action{{Kind: ActionRecordsReplay, Store: StoreRecords, Path: facts.WeftPath, Ref: facts.Upstream, Ended: ended}}}, false
	case replayed.Class == OutcomeDone || replayed.Class == OutcomeReplayConflict:
		return onward()
	case replayed.Class != OutcomeReplayDirty || replayed.Produced.PathsErr != nil:
		return end()
	default:
		return onward()
	}
}

// pullCodeNext answers the next step of the code side.
func pullCodeNext(snapshot Snapshot) Answer {
	facts := snapshot.Pull
	reset := Action{Kind: ActionResetHard, SHA: facts.WarpUpstream, Expect: facts.WarpHead}
	_, wasReset := ranKind(snapshot, ActionResetHard)

	switch {
	case !facts.WarpFetchRead:
		return askPull(PhaseOrigin, FieldWarpFetch)
	case facts.FetchErr != nil || facts.ResolveErr != nil || facts.WarpHead == facts.WarpUpstream:
		return Answer{}
	case !facts.WarpAheadRead:
		return askPull(PhasePreLock, FieldWarpAhead)
	case facts.WarpAheadErr != nil:
		return Answer{}
	case facts.WarpAhead && !facts.RewriteRead:
		return askPull(PhasePreLock, FieldWarpRewrite)
	case facts.WarpAhead && !facts.Rewound:
		return Answer{}
	case !facts.WarpDirtyRead:
		return askPull(PhasePreLock, FieldWarpDirty)
	case facts.WarpDirtyErr != nil || facts.WarpDirty:
		return Answer{}
	case !facts.FastForwardRead:
		return askPull(PhasePreLock, FieldWarpFastForward)
	case facts.FastForwardErr != nil:
		return Answer{}
	case facts.FastForward:
		if _, forwarded := ranKind(snapshot, ActionCodeFastForward); forwarded {
			return Answer{}
		}
		return Answer{Actions: []Action{{Kind: ActionCodeFastForward, SHA: facts.WarpUpstream, Expect: facts.WarpHead}}}
	case !facts.RewriteRead:
		return askPull(PhasePreLock, FieldWarpRewrite)
	case facts.RewriteErr != nil:
		return Answer{}
	case facts.Rewound && !facts.PrimeRead:
		return askPull(PhasePreLock, FieldWarpPrime)
	case facts.Rewound && facts.PrimeErr != nil:
		return Answer{}
	case facts.Rewound && !facts.Prime:
		if !facts.WarpBranchRead {
			return askPull(PhasePreLock, FieldWarpBranch)
		}
		return Answer{}
	case !facts.UnreachedRead:
		return askPull(PhasePreLock, FieldWarpUnreached)
	case facts.UnreachedErr != nil || facts.Unreached != "":
		return Answer{}
	}

	switch {
	case !facts.PairsRead:
		return askPull(PhasePreLock, FieldWarpPairs)
	case facts.PairsErr != nil || wasReset:
		return Answer{}
	case facts.Pairs == 0:
		return Answer{Actions: []Action{reset}}
	case !facts.AnchorRead:
		return askPull(PhasePreLock, FieldWarpAnchor)
	case facts.AnchorErr != nil || !facts.AnchorFound:
		return Answer{}
	default:
		return Answer{Actions: []Action{reset, {Kind: ActionReanchorCommit, SHA: facts.WarpUpstream}}}
	}
}

// PullVerdict reports what the pull the snapshot ended on did and what stopped it.
func PullVerdict(snapshot Snapshot) PullOutcome {
	facts := snapshot.Pull
	var outcome PullOutcome
	outcome.OpeningErr = facts.OpeningErr
	outcome.MergeInProgress = facts.MergeRecord
	pullRecordsVerdict(snapshot, &outcome)
	pullCodeVerdict(snapshot, &outcome)
	return outcome
}

// pullRecordsVerdict fills outcome with what became of the records side.
func pullRecordsVerdict(snapshot Snapshot, outcome *PullOutcome) {
	facts := snapshot.Pull
	for _, err := range []error{facts.NamespaceErr, facts.StopsErr, facts.SidesErr, facts.BranchErr, facts.DirtyErr, facts.EndedErr} {
		if err != nil {
			outcome.WeftErr = err
			return
		}
	}
	if !facts.UpstreamRead || facts.ProbeErr != nil {
		return
	}
	if !facts.HasUpstream {
		outcome.WeftPulled = true
		return
	}
	if facts.Anchor != nil {
		outcome.WeftStop = PullStopAnchor
		return
	}

	pulled, ran := ranKind(snapshot, ActionWeftPull)
	if !ran {
		return
	}
	if pulled.Class == OutcomeDone {
		outcome.WeftPulled = true
		return
	}
	if !facts.HasSides || len(facts.Behind) == 0 {
		outcome.WeftWarned = pulled.Err
		return
	}
	if len(facts.Ahead) == 0 {
		if len(facts.DirtyPaths) == 0 {
			outcome.WeftWarned = pulled.Err
			return
		}
		outcome.WeftStop, outcome.StopPaths, outcome.StopCause = PullStopDirty, facts.DirtyPaths, pulled.Err
		return
	}

	replayed, ran := ranKind(snapshot, ActionRecordsReplay)
	switch {
	case !ran:
	case replayed.Class == OutcomeDone:
		outcome.WeftPulled = true
	case replayed.Class == OutcomeReplayConflict:
		outcome.WeftStop, outcome.StopPaths, outcome.StopCause = PullStopConflict, replayed.Produced.Paths, replayed.Err
	case replayed.Class == OutcomeReplayDirty && replayed.Produced.PathsErr != nil:
		outcome.WeftErr = errors.Join(replayed.Err, replayed.Produced.PathsErr)
	case replayed.Class == OutcomeReplayDirty:
		outcome.WeftStop, outcome.StopPaths, outcome.StopCause = PullStopDirty, replayed.Produced.Paths, replayed.Err
	default:
		outcome.WeftErr = replayed.Err
	}
}

// pullCodeVerdict fills outcome with what became of the code side.
func pullCodeVerdict(snapshot Snapshot, outcome *PullOutcome) {
	facts := snapshot.Pull
	if !facts.WarpFetchRead {
		return
	}
	failed := func(stage string, err error) {
		if err != nil && outcome.WarpStage == "" {
			outcome.WarpStage, outcome.WarpErr = stage, err
		}
	}
	actionErr := func(kind ActionKind) error {
		ran, _ := ranKind(snapshot, kind)
		return ran.Err
	}
	outcome.WarpFetched = facts.FetchErr == nil
	failed("fetch", facts.FetchErr)
	failed("resolve", facts.ResolveErr)
	failed("classify", facts.WarpAheadErr)
	failed("dirty-check", facts.WarpDirtyErr)
	failed("classify", facts.FastForwardErr)
	failed("reflog", facts.RewriteErr)
	failed("reflog", facts.PrimeErr)
	failed("reflog", facts.WarpBranchErr)
	failed("reflog", facts.UnreachedErr)
	failed("read-pairs", facts.PairsErr)
	failed("anchor-walk", facts.AnchorErr)
	failed("fast-forward", actionErr(ActionCodeFastForward))
	failed("reset", actionErr(ActionResetHard))
	failed("reanchor", actionErr(ActionReanchorCommit))

	outcome.RewriteDetected = facts.FastForwardRead && facts.FastForwardErr == nil && !facts.FastForward
	switch {
	case facts.WarpDirty:
		outcome.WarpRefused = PullRefusalDirty
	case facts.Rewound && facts.PrimeRead && !facts.Prime && facts.WarpBranchRead && facts.WarpBranchErr == nil:
		outcome.WarpRefused = PullRefusalRewound
	case facts.Unreached != "":
		outcome.WarpRefused = PullRefusalUnreached
	case facts.AnchorRead && facts.AnchorErr == nil && !facts.AnchorFound:
		outcome.WarpRefused = PullRefusalNoAnchor
	}

	moved, ran := ranKind(snapshot, ActionCodeFastForward)
	if !ran {
		moved, ran = ranKind(snapshot, ActionResetHard)
	}
	if !ran || moved.Class != OutcomeDone {
		return
	}
	outcome.WarpAdvanced, outcome.NewWarpHEAD, outcome.SeamWarning = true, facts.WarpUpstream, moved.Produced.Warning
	if facts.AnchorFound {
		outcome.AnchorWarpSHA, outcome.AnchorWeftSHA = facts.AnchorWarpSHA, facts.AnchorRecordsSHA
	}
	if reanchor, ran := ranKind(snapshot, ActionReanchorCommit); ran && reanchor.Class == OutcomeDone {
		outcome.Reconciled, outcome.ReanchorWeftSHA = true, reanchor.Produced.Commit
	}
}
