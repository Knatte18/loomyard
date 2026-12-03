// hubpull.go holds the flow of the hub pull, which pulls the board, the prime pair and each local beam pair.
// It also holds the verdict on each side.

package fabriccore

import (
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	// FieldHubBeams is the local beam pairs of the hub, in worktree list order.
	FieldHubBeams Field = "hub_beams"
	// FieldHubBeamUpstream is the upstream probe of the first beam whose upstream is not yet read.
	FieldHubBeamUpstream Field = "hub_beam_upstream"
)

const (
	// ActionBoardPull pulls the board checkout at Path: Path. It produces Pulled.
	ActionBoardPull ActionKind = "board_pull"
	// ActionPairPull pulls the pair whose code worktree is Path, under its code branch's parent lock: Path.
	// It produces Pulled.
	ActionPairPull ActionKind = "pair_pull"
)

// The details of a side that no pull error words.
const (
	hubSkipGitDetail    = "git is skipped, so nothing was pulled"
	hubNoUpstreamDetail = "the code branch has no upstream to pull from"
	hubWeftBehindDetail = "the records side's origin could not be reached; re-run the pull once it is reachable"
	hubDetailSeparator  = "; "
)

// HubBeam is one local beam pair: its code worktree, or the error that kept it from being read.
type HubBeam struct {
	Name string
	Path string
	Err  error
}

// HubBeamUpstream is the answer of a beam's upstream probe.
type HubBeamUpstream struct {
	HasUpstream bool
	Err         error
}

// HubSidePull is what the pull of one side returned.
type HubSidePull struct {
	// Skip and SkipDetail are a board pull's skip.
	Skip       fabriclayout.BoltSkip
	SkipDetail string
	Err        error
	// WeftPulled reports that a pair's records side was pulled.
	WeftPulled bool
	// Grew reports that the pull recorded a mutation.
	Grew bool
	// Warning is a pair pull's failed worktree event.
	Warning string
}

// HubPullFacts is what a hub pull is handed and what its phases read and its actions report.
type HubPullFacts struct {
	// SkipGit asks for a pull that moves nothing.
	SkipGit   bool
	BoardPath string
	PrimeName string
	PrimePath string

	BeamsRead bool
	Beams     []HubBeam
	BeamsErr  error
	// Upstreams maps a beam's path to its upstream probe.
	Upstreams map[string]HubBeamUpstream
}

// ranAt reports whether an action of kind ran on path.
func ranAt(snapshot Snapshot, kind ActionKind, path string) bool {
	return slices.ContainsFunc(snapshot.Outcomes, func(o Outcome) bool { return o.Action.Kind == kind && o.Action.Path == path })
}

// pulledAt returns what the pull of kind at path returned, the zero value when none ran.
func pulledAt(snapshot Snapshot, kind ActionKind, path string) HubSidePull {
	for _, outcome := range snapshot.Outcomes {
		if outcome.Action.Kind == kind && outcome.Action.Path == path && outcome.Produced.Pulled != nil {
			return *outcome.Produced.Pulled
		}
	}
	return HubSidePull{}
}

// HubPullRule answers the next step of a hub pull.
// Each side is an action list of its own, so a side that stops never keeps the next one from running.
// A beam with no upstream is not pulled, and under SkipGit only the board's pull is listed.
func HubPullRule(snapshot Snapshot) Answer {
	facts := snapshot.HubPull
	if !ranAt(snapshot, ActionBoardPull, facts.BoardPath) {
		return Answer{Actions: []Action{{Kind: ActionBoardPull, Path: facts.BoardPath}}}
	}
	if !facts.SkipGit && !ranAt(snapshot, ActionPairPull, facts.PrimePath) {
		return Answer{Actions: []Action{{Kind: ActionPairPull, Path: facts.PrimePath}}}
	}
	if !facts.BeamsRead {
		return askPull(PhasePreLock, FieldHubBeams)
	}
	if facts.BeamsErr != nil || facts.SkipGit {
		return Answer{}
	}
	for _, beam := range facts.Beams {
		if beam.Err != nil {
			continue
		}
		upstream, read := facts.Upstreams[beam.Path]
		if !read {
			return askPull(PhasePreLock, FieldHubBeamUpstream)
		}
		if upstream.Err == nil && upstream.HasUpstream && !ranAt(snapshot, ActionPairPull, beam.Path) {
			return Answer{Actions: []Action{{Kind: ActionPairPull, Path: beam.Path}}}
		}
	}
	return Answer{}
}

// HubPullVerdict returns the sides of the hub pull the snapshot ended on, in the order they were pulled.
func HubPullVerdict(snapshot Snapshot) []fabriclayout.HubPullSide {
	facts := snapshot.HubPull
	board := fabriclayout.HubPullSide{Kind: fabriclayout.HubPullBoard, Worktree: filepath.Base(facts.BoardPath)}
	pulled := pulledAt(snapshot, ActionBoardPull, facts.BoardPath)
	switch {
	case pulled.Err != nil:
		board.Outcome, board.Detail = fabriclayout.HubPullStopped, pulled.Err.Error()
	case pulled.Skip != "":
		board.Outcome, board.Detail = fabriclayout.HubPullStopped, pulled.SkipDetail
	default:
		board.Outcome = hubMovedOrCurrent(pulled)
	}

	prime := fabriclayout.HubPullSide{Kind: fabriclayout.HubPullPrime, Worktree: facts.PrimeName}
	sides := []fabriclayout.HubPullSide{board, hubPairSide(prime, snapshot, facts.PrimePath)}
	for _, beam := range facts.Beams {
		side := fabriclayout.HubPullSide{Kind: fabriclayout.HubPullBeam, Worktree: beam.Name}
		upstream := facts.Upstreams[beam.Path]
		switch {
		case beam.Err != nil:
			side.Outcome, side.Detail = fabriclayout.HubPullStopped, beam.Err.Error()
		case facts.SkipGit:
			side = hubPairSide(side, snapshot, beam.Path)
		case upstream.Err != nil:
			side.Outcome, side.Detail = fabriclayout.HubPullStopped, upstream.Err.Error()
		case !upstream.HasUpstream:
			side.Outcome, side.Detail = fabriclayout.HubPullUpToDate, hubNoUpstreamDetail
		default:
			side = hubPairSide(side, snapshot, beam.Path)
		}
		sides = append(sides, side)
	}
	return sides
}

// hubPairSide fills side with what the pull of the pair at path did.
func hubPairSide(side fabriclayout.HubPullSide, snapshot Snapshot, path string) fabriclayout.HubPullSide {
	if snapshot.HubPull.SkipGit {
		side.Outcome, side.Detail = fabriclayout.HubPullUpToDate, hubSkipGitDetail
		return side
	}
	pulled := pulledAt(snapshot, ActionPairPull, path)
	switch {
	case pulled.Err != nil:
		side.Outcome, side.Detail = fabriclayout.HubPullStopped, pulled.Err.Error()
	case !pulled.WeftPulled:
		side.Outcome, side.Detail = fabriclayout.HubPullStopped, hubWeftBehindDetail
	default:
		side.Outcome = hubMovedOrCurrent(pulled)
	}
	// A failed worktree event is a warning on the pair's line, whatever else the line says.
	if pulled.Warning != "" {
		if side.Detail != "" {
			side.Detail += hubDetailSeparator
		}
		side.Detail += pulled.Warning
	}
	return side
}

// hubMovedOrCurrent reports a pulled side as moved when its pull recorded something, and as up to date otherwise.
func hubMovedOrCurrent(pulled HubSidePull) fabriclayout.HubPullOutcome {
	if pulled.Grew {
		return fabriclayout.HubPullMoved
	}
	return fabriclayout.HubPullUpToDate
}
