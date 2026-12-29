// parenttips.go holds the flows that fast-forward a pair to its upstream and read a code branch's tips.
// Each flow has a verdict on its end.

package fabriccore

import "github.com/Knatte18/loomyard/internal/fabriclayout"

const (
	// FieldFastForwardRecord is whether a merge record exists on the pair.
	FieldFastForwardRecord Field = "fast_forward_record"
	// FieldFastForwardOrigin is the code fetch and the reads of the code worktree that follow it.
	// Those are its dirtiness, its upstream, its head and whether the head is an ancestor of the upstream.
	FieldFastForwardOrigin Field = "fast_forward_origin"
	// FieldParentTips is the fetch when one is asked for, and then a branch's local tip and its upstream.
	FieldParentTips Field = "parent_tips"
	// FieldParentTipBehind is whether the local tip is an ancestor of the upstream.
	FieldParentTipBehind Field = "parent_tip_behind"
	// FieldParentTipAhead is whether the upstream is an ancestor of the local tip.
	FieldParentTipAhead Field = "parent_tip_ahead"
)

// FastForwardFacts is what a fast-forward is handed and what its phases read.
type FastForwardFacts struct {
	// SkipGit asks for a fast-forward that leaves the records side alone.
	SkipGit bool
	// WeftPath is the records worktree.
	WeftPath string

	RecordRead   bool
	RecordExists bool

	OriginRead bool
	// Dirty reports uncommitted tracked changes in the code worktree;
	// the fields below are read only without them.
	Dirty    bool
	Upstream string
	Head     string
	// FastForward reports that Head is an ancestor of Upstream.
	FastForward bool
}

// FastForwardRule answers the next step of a fast-forward of a pair.
// A merge record, a dirty code worktree and a head that is no ancestor of the upstream each end it with nothing listed.
// Otherwise the records side is pulled, its failure logged and gone past, and the code side then fast-forwarded.
func FastForwardRule(snapshot Snapshot) Answer {
	facts := snapshot.FastForward
	switch {
	case !facts.RecordRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldFastForwardRecord}}
	case facts.RecordExists:
		return Answer{}
	case !facts.OriginRead:
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldFastForwardOrigin}}
	case facts.Dirty || !facts.FastForward:
		return Answer{}
	}
	if _, ran := ranKind(snapshot, ActionCodeFastForward); ran {
		return Answer{}
	}
	var actions []Action
	if !facts.SkipGit {
		actions = append(actions, Action{Kind: ActionWeftPull, Path: facts.WeftPath, Guarded: true})
	}
	return Answer{Actions: append(actions, Action{Kind: ActionCodeFastForward, SHA: facts.Upstream, Expect: facts.Head})}
}

// FastForwardVerdict reports why the fast-forward the snapshot ended on left the pair unmoved, empty for no refusal.
func FastForwardVerdict(snapshot Snapshot) fabriclayout.FastForwardRefusal {
	facts := snapshot.FastForward
	switch {
	case facts.RecordExists:
		return fabriclayout.FastForwardMergeInProgress
	case facts.OriginRead && facts.Dirty:
		return fabriclayout.FastForwardDirty
	case facts.OriginRead && !facts.FastForward:
		return fabriclayout.FastForwardNotFastForward
	}
	return ""
}

// ParentTipFacts is what a read of a branch's tips is handed and what its phases read.
type ParentTipFacts struct {
	// Fetch asks for a fetch before the tips are read.
	Fetch bool

	TipsRead    bool
	Local       string
	Upstream    string
	HasUpstream bool

	BehindRead bool
	// Behind reports that Local is an ancestor of Upstream.
	Behind bool

	AheadRead bool
	// Ahead reports that Upstream is an ancestor of Local.
	Ahead bool
}

// ParentTipsRule answers the next step of a read of a branch's tips.
// Each ancestry answer is asked for only while the relation still depends on it.
func ParentTipsRule(snapshot Snapshot) Answer {
	facts := snapshot.ParentTips
	switch {
	case !facts.TipsRead:
		phase := PhasePreLock
		if facts.Fetch {
			phase = PhaseOrigin
		}
		return Answer{Phase: phase, Read: []Field{FieldParentTips}}
	case !facts.HasUpstream || facts.Local == facts.Upstream:
		return Answer{}
	case !facts.BehindRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldParentTipBehind}}
	case !facts.Behind && !facts.AheadRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldParentTipAhead}}
	}
	return Answer{}
}

// ParentTipsVerdict returns how the local tip the snapshot ended on stands to its upstream.
func ParentTipsVerdict(snapshot Snapshot) fabriclayout.ParentRelation {
	facts := snapshot.ParentTips
	switch {
	case !facts.HasUpstream:
		return fabriclayout.ParentNoUpstream
	case facts.Local == facts.Upstream:
		return fabriclayout.ParentEqual
	case facts.Behind:
		return fabriclayout.ParentBehind
	case facts.Ahead:
		return fabriclayout.ParentAhead
	}
	return fabriclayout.ParentDiverged
}
