// boltpull.go holds the flow of the Bolt pull, which brings the board checkout up to date with its upstream.
// It also holds the verdict on the flow's end and the wording of the skips.

package fabriccore

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	// FieldBoltNamespace is the records store's namespace.
	FieldBoltNamespace Field = "bolt_namespace"
	// FieldBoltFetch is the fetch of the board checkout and its failure.
	FieldBoltFetch Field = "bolt_fetch"
	// FieldBoltEarly is the judgment, read holding no lock, of which runs the board's local commits change origin ended.
	FieldBoltEarly Field = "bolt_early"
	// FieldBoltUpstream is the board branch's upstream.
	FieldBoltUpstream Field = "bolt_upstream"
	// FieldBoltLeftover is the board checkout's files with an uncommitted change that a registered Bolt replayer claims.
	FieldBoltLeftover Field = "bolt_leftover"
	// FieldBoltSides is the board's head and the commits each side lacks.
	FieldBoltSides Field = "bolt_sides"
	// FieldBoltRealign is what the realign verdict reads of the board branch against its upstream.
	FieldBoltRealign Field = "bolt_realign"
	// FieldBoltEnded is the runs the local commits change, with their created stamps, read under the locks.
	FieldBoltEnded Field = "bolt_ended"
	// FieldBoltBranch is the board branch's name.
	FieldBoltBranch Field = "bolt_branch"
)

// BoltPullFacts is what a Bolt pull is handed and what its phases read and its actions report.
// Each error is the one the pull answers for that read or action.
type BoltPullFacts struct {
	// Path is the board checkout.
	Path string

	NamespaceRead bool
	NamespaceErr  error

	FetchRead bool
	FetchErr  error

	// EarlyRead reports the judgment, read holding no lock, of which runs the board's local commits change origin ended.
	// Its walk of the run ledger's history can be long, so it runs before the locks a board write waits on.
	EarlyRead bool
	Early     EndedVerdicts
	EarlyErr  error

	UpstreamRead bool
	HasUpstream  bool
	Upstream     string
	UpstreamErr  error

	LeftoverRead bool
	// Leftover are the board's own files that hold an uncommitted change, Bolt-root-relative slash paths:
	// a board write that ended between its write and its commit leaves them.
	Leftover    []string
	LeftoverErr error

	SidesRead bool
	Head      string
	// Ahead are the local commits the upstream lacks, and Behind the upstream's commits the head lacks.
	Ahead    []string
	Behind   []string
	SidesErr error

	RealignRead bool
	// Realign is what the realign verdict reads, once the head holds commits the upstream lacks and lacks some of its.
	Realign    RealignFacts
	RealignErr error

	EndedRead bool
	// Candidates maps each run the local commits change, as read under the locks, to its created stamp, empty for none.
	Candidates map[string]string
	EndedErr   error

	BranchRead bool
	Branch     string

	// LastAttempt reports that the pull is not started again.
	// A run of Candidates that Early did not judge at Upstream with its stamp is then read as not ended.
	LastAttempt bool
}

// EndedVerdicts is which runs origin ended, judged at one origin tip for the runs asked about.
type EndedVerdicts struct {
	// Tip is origin's Bolt tip the runs were judged at, empty when none was judged.
	Tip string
	// Asked maps each run judged to the created stamp it was judged with, empty for none.
	Asked map[string]string
	// Ended maps each run of Asked that origin ended to how it ended, EndedDone or EndedRemoved.
	Ended map[string]string
}

// BoltPullOutcome is how a Bolt pull ended.
// The zero value is a board that is up to date or has no upstream.
type BoltPullOutcome struct {
	// Skip names why the board was not brought up to date.
	Skip fabriclayout.BoltSkip
	// Cause is the failure behind a fetch_failed or dirty skip.
	Cause error
	// Conflicts are the paths a diverged skip's replay conflicted on.
	Conflicts []string
	// Err is the error the pull ends in.
	Err error
	// Stale reports that the board or its upstream moved between the judgment of the ended runs and the locks,
	// so the pull is to start again.
	Stale bool
}

// BoltLeftoverCommitMessage is the message of the commit a Bolt pull makes of the board's own uncommitted files.
const BoltLeftoverCommitMessage = "board: commit the files a board write left uncommitted"

// BoltPullRule answers the next step of a Bolt pull.
// The fetch is judged once the upstream is read under the locks.
// The board's own files a write left uncommitted are then committed under the locks,
// so they never keep the board from being brought up to date.
// A board only behind is fast-forwarded, and one with local commits has them replayed onto its upstream.
// A board whose upstream does not descend from the upstream tip it last held is realigned.
// The realign verdict says whether it moves or replays from that tip.
// The runs origin ended keep their commits under a local tag.
// They are judged ahead of the locks, so the walk of the ledger's history holds up no board write;
// a run that judgment missed ends the flow, for the pull to start again, unless this is its last attempt.
func BoltPullRule(snapshot Snapshot) Answer {
	facts := snapshot.BoltPull
	switch {
	case !facts.NamespaceRead:
		return askPull(PhasePreLock, FieldBoltNamespace)
	case facts.NamespaceErr != nil:
		return Answer{}
	case !facts.FetchRead:
		return askPull(PhaseOrigin, FieldBoltFetch)
	case facts.FetchErr == nil && !facts.EarlyRead:
		return askPull(PhasePreLock, FieldBoltEarly)
	case facts.EarlyErr != nil:
		return Answer{}
	case !facts.UpstreamRead:
		return askPull(PhaseUnderLock, FieldBoltUpstream)
	case facts.FetchErr != nil || facts.UpstreamErr != nil || !facts.HasUpstream:
		return Answer{}
	case !facts.LeftoverRead:
		return askPull(PhaseUnderLock, FieldBoltLeftover)
	case facts.LeftoverErr != nil:
		return Answer{}
	}

	if len(facts.Leftover) > 0 {
		committed, ran := ranKind(snapshot, ActionCommit)
		if !ran {
			return Answer{Actions: []Action{{
				Kind: ActionCommit, Store: StoreBolt, Path: facts.Path, Paths: facts.Leftover, Message: BoltLeftoverCommitMessage,
			}}}
		}
		if committed.Class != OutcomeDone {
			return Answer{}
		}
	}

	switch {
	case !facts.SidesRead:
		return askPull(PhaseUnderLock, FieldBoltSides)
	case facts.SidesErr != nil || len(facts.Behind) == 0:
		return Answer{}
	}

	if len(facts.Ahead) == 0 {
		if _, ran := ranKind(snapshot, ActionUpstreamFastForward); ran {
			return Answer{}
		}
		return Answer{Actions: []Action{{Kind: ActionUpstreamFastForward, Path: facts.Path, SHA: facts.Upstream}}}
	}

	switch {
	case !facts.RealignRead:
		return askPull(PhaseUnderLock, FieldBoltRealign)
	case facts.RealignErr != nil:
		return Answer{}
	case !facts.EndedRead:
		return askPull(PhaseUnderLock, FieldBoltEnded)
	case facts.EndedErr != nil || startsAgain(facts):
		return Answer{}
	}
	ended, _ := BoltEndedRuns(facts)

	replayed, ran := ranKind(snapshot, ActionRecordsReplay)
	if !ran {
		return Answer{Actions: []Action{{
			Kind: ActionRecordsReplay, Store: StoreBolt, Path: facts.Path, Ref: facts.Upstream, Ended: ended, Base: RealignBase(facts.Realign),
		}}}
	}
	stopped := replayed.Class == OutcomeReplayConflict || replayed.Class == OutcomeDestructiveRefusal
	if stopped && !facts.BranchRead {
		return askPull(PhaseUnderLock, FieldBoltBranch)
	}
	return Answer{}
}

// BoltPullVerdict reports how the Bolt pull the snapshot ended on ended.
func BoltPullVerdict(snapshot Snapshot) BoltPullOutcome {
	facts := snapshot.BoltPull
	if facts.NamespaceErr != nil {
		return BoltPullOutcome{Err: facts.NamespaceErr}
	}
	if facts.FetchErr != nil {
		// A board with no upstream has nothing the failed fetch kept from it.
		if !facts.UpstreamRead || (facts.UpstreamErr == nil && !facts.HasUpstream) {
			return BoltPullOutcome{}
		}
		return BoltPullOutcome{Skip: fabriclayout.BoltSkipFetchFailed, Cause: facts.FetchErr}
	}
	for _, err := range []error{facts.EarlyErr, facts.UpstreamErr, facts.LeftoverErr, facts.SidesErr, facts.RealignErr, facts.EndedErr} {
		if err != nil {
			return BoltPullOutcome{Err: err}
		}
	}
	if committed, ran := ranKind(snapshot, ActionCommit); ran && committed.Class != OutcomeDone {
		return BoltPullOutcome{Err: committed.Err}
	}
	if moved, ran := ranKind(snapshot, ActionUpstreamFastForward); ran && moved.Class != OutcomeDone {
		return BoltPullOutcome{Skip: fabriclayout.BoltSkipDirty, Cause: moved.Err}
	}

	replayed, ran := ranKind(snapshot, ActionRecordsReplay)
	switch {
	case !ran && startsAgain(facts):
		return BoltPullOutcome{Stale: true}
	case !ran || replayed.Class == OutcomeDone:
		return BoltPullOutcome{}
	case replayed.Class == OutcomeReplayDirty:
		return BoltPullOutcome{Skip: fabriclayout.BoltSkipDirty, Cause: replayed.Err}
	case replayed.Class == OutcomeReplayConflict || replayed.Class == OutcomeDestructiveRefusal:
		return BoltPullOutcome{Skip: fabriclayout.BoltSkipDiverged, Conflicts: replayed.Produced.Paths}
	default:
		return BoltPullOutcome{Err: replayed.Err}
	}
}

// BoltLocalCommits returns the board's own commits a Bolt pull's replay carries.
// They are those past the last-held tip when the realign verdict moves or replays the board.
// Otherwise they are those the upstream lacks.
func BoltLocalCommits(facts BoltPullFacts) []string {
	if RealignBase(facts.Realign) != "" {
		return facts.Realign.Local
	}
	return facts.Ahead
}

// endedRuns returns the runs origin ended among those the local commits change, nil for none.
// While the ended set is still being read, it returns the field to read next instead.
func endedRuns(snapshot Snapshot) (ended map[string]string, read Field) {
	if len(snapshot.EndedSet.Slugs) == 0 {
		return nil, ""
	}
	read, set, done := EndedSetNext(snapshot.EndedSet)
	if !done {
		return nil, read
	}
	if len(set) == 0 {
		return nil, ""
	}
	return set, ""
}

// BoltEndedRuns returns the runs of Candidates that origin ended, by facts' Early judgment, nil for none.
// unjudged are the runs of Candidates, sorted, that Early did not judge at Upstream with the stamp they carry now.
func BoltEndedRuns(facts BoltPullFacts) (ended map[string]string, unjudged []string) {
	for _, slug := range slices.Sorted(maps.Keys(facts.Candidates)) {
		stamp, asked := facts.Early.Asked[slug]
		if facts.Early.Tip != facts.Upstream || !asked || stamp != facts.Candidates[slug] {
			unjudged = append(unjudged, slug)
			continue
		}
		if how, held := facts.Early.Ended[slug]; held {
			if ended == nil {
				ended = map[string]string{}
			}
			ended[slug] = how
		}
	}
	return ended, unjudged
}

// startsAgain reports whether the Bolt pull of facts is to start again, before its replay:
// the board or its upstream moved since Early, so a run of Candidates is unjudged, and attempts remain.
func startsAgain(facts BoltPullFacts) bool {
	_, unjudged := BoltEndedRuns(facts)
	return facts.EndedRead && len(unjudged) > 0 && !facts.LastAttempt
}

// BoltFetchFailedDetail words the way forward for a board whose remote could not be fetched.
func BoltFetchFailedDetail(remote, path, cause string) string {
	return fmt.Sprintf("fetching %s for the board at %s failed (%s); re-run the command once the remote is reachable", remote, path, cause)
}

// BoltDirtyDetail words the way forward for a board an uncommitted change keeps from being brought up to date.
func BoltDirtyDetail(path, cause string) string {
	return fmt.Sprintf("an uncommitted change in the board at %s blocks bringing it up to date (%s); run `lym board sync` to commit it, then re-run the command", path, cause)
}
