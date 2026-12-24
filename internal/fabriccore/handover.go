// handover.go holds the rules of handing a run over to another machine:
// the owed code tip's push, the owner archives, the parent's reset, the notice and the mark, in that order.

package fabriccore

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The parts of a snapshot that a hand-over reads.
const (
	// FieldOwedTip is the code tip the run's last transition names and where origin stands to it.
	FieldOwedTip Field = "owed_tip"
	// FieldOwedTipAncestry is how origin's tip and the owed tip descend from each other, one answer per read.
	FieldOwedTipAncestry Field = "owed_tip_ancestry"
	// FieldOwedTipNamed is the tip the last transition names once the owed tip was pushed.
	FieldOwedTipNamed Field = "owed_tip_named"
	// FieldParentAhead is what the parent branch holds beyond its upstream.
	FieldParentAhead Field = "parent_ahead"
)

// OwedTipFacts is what is read of the code tip the run's last transition names.
// A read stops at the first answer that leaves nothing to push.
type OwedTipFacts struct {
	Read bool
	// HasUpstream reports that the records branch has an upstream.
	HasUpstream bool
	// Tip is the named tip, empty when the upstream names none.
	Tip        string
	CodeBranch string
	// OriginTip is origin's tip of the code branch, empty when origin lacks the branch.
	OriginTip string
	// Held reports that this repository holds Tip and that pushing it publishes no secret file.
	Held bool
	// HoldsRead reports that OriginHolds, whether origin's tip contains Tip, was read.
	HoldsRead   bool
	OriginHolds bool
	// LagsRead reports that OriginLags, whether Tip contains origin's tip, was read.
	LagsRead   bool
	OriginLags bool
	// NamedRead reports that the records branch was read again after the push.
	NamedRead        bool
	NamedHasUpstream bool
	Named            string
}

// ParentAheadFacts is what is read of the parent branch.
// A read stops at the first answer that leaves the branch alone.
type ParentAheadFacts struct {
	Read   bool
	Branch string
	// Tip is the branch's local tip, empty when it has none.
	Tip         string
	HasUpstream bool
	Upstream    string
	// Ahead are the commits the branch holds beyond its upstream, and Own those the pair's tip holds beyond it.
	Ahead []string
	Own   []string
	// OtherLandings are the commits beyond the upstream whose landing trailer names another run.
	OtherLandings []string
	// ParentsRead reports that Parents, the parent count of the one foreign commit, was read.
	ParentsRead bool
	Parents     int
	// Withheld reports that a push of Tip would publish a secret file.
	Withheld bool
}

// Foreign returns the commits beyond the upstream that the pair's tip does not hold.
func (f ParentAheadFacts) Foreign() []string {
	var foreign []string
	for _, commit := range f.Ahead {
		if !slices.Contains(f.Own, commit) {
			foreign = append(foreign, commit)
		}
	}
	return foreign
}

// HandOverFacts is what is read for handing one run over.
type HandOverFacts struct {
	Slug string
	// Machine and At are the takeover entry's.
	Machine string
	At      string
	// DroppedIntents names the intents that never reached origin.
	DroppedIntents []string
	// PairDir, PairRecordsDir, ParentDir and PrimeRecordsDir are empty when the request names no such checkout.
	PairDir         string
	PairRecordsDir  string
	ParentDir       string
	PrimeRecordsDir string
	Owed            OwedTipFacts
	Parent          ParentAheadFacts
	// Review reports that the pair stands over another author's branch, so no tag of its tips is pushed.
	Review bool
}

// handOverWayForward is the way forward of a hand-over the owed tip's push stopped.
const handOverWayForward = "way forward: the next rejected push of the run hands it over again"

// HandOverRule returns the next step of the flow of a hand-over, under the run's teardown lock.
// A pair first gets its owed code tip pushed and then its local tips archived, which a review pair's never are.
// A parent the run's own merge alone puts ahead is tagged and reset.
// The prime's records tip is archived, the notice is posted and the mark is written last.
// A failed action ends the flow, so no mark is written.
func HandOverRule(snapshot Snapshot) Answer {
	facts := snapshot.HandOver
	if len(snapshot.Phases) == 0 {
		return Answer{Phase: PhaseUnderLock}
	}
	if lastFailed(snapshot) {
		return Answer{}
	}
	ran := func(kind ActionKind, path string) bool {
		return countRun(snapshot, func(a Action) bool { return a.Kind == kind && a.Path == path }) > 0
	}
	if facts.PairDir != "" {
		if answer := handOverOwedTip(snapshot); answer.Phase != "" || len(answer.Actions) > 0 {
			return answer
		}
		if !facts.Review && !ran(ActionOwnerArchive, facts.PairDir) {
			archive := func(dir, side string) Action {
				return Action{Kind: ActionOwnerArchive, Path: dir, Ref: facts.Slug, Message: side, CommitUncommitted: true}
			}
			return Answer{Actions: []Action{archive(facts.PairDir, "code"), archive(facts.PairRecordsDir, "records")}}
		}
		if facts.ParentDir != "" && !ran(ActionParentReset, facts.ParentDir) {
			if answer := handOverParent(facts); answer.Phase != "" || len(answer.Actions) > 0 {
				return answer
			}
		}
	}
	if facts.PrimeRecordsDir != "" && !ran(ActionOwnerArchive, facts.PrimeRecordsDir) {
		return Answer{Actions: []Action{{Kind: ActionOwnerArchive, Path: facts.PrimeRecordsDir, Ref: facts.Slug, Message: "records"}}}
	}
	if !ran(ActionNoticePost, "") {
		return Answer{Actions: []Action{
			{Kind: ActionNoticePost, Message: handOverNoticeLine(facts, handOverTags(snapshot), withheldTags(snapshot)), Ref: "hand-over/" + facts.Slug, Slug: facts.Slug},
			{Kind: ActionHandOverMarkWrite, Slug: facts.Slug, Ref: facts.Machine, Message: facts.At},
		}}
	}
	return Answer{}
}

// handOverOwedTip returns the next step of the owed code tip, or an empty answer once the step is over.
// A tip the run gave up between the push and the re-read is moved off origin again.
func handOverOwedTip(snapshot Snapshot) Answer {
	facts := snapshot.HandOver
	owed := facts.Owed
	if !owed.Read {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldOwedTip}}
	}
	if !owed.HasUpstream || owed.Tip == "" || owed.OriginTip == owed.Tip || !owed.Held {
		return Answer{}
	}
	// move returns the action that moves origin's code branch to sha under a lease on expect.
	move := func(sha, expect string) Action {
		return Action{Kind: ActionRefMove, Store: StoreCode, Origin: true, Ref: owed.CodeBranch, SHA: sha, Expect: expect}
	}
	absent := owed.OriginTip == ""
	pushed := countRun(snapshot, func(a Action) bool {
		return a.Kind == ActionRefCreate || (a.Kind == ActionRefMove && a.SHA == owed.Tip)
	}) > 0
	if !pushed {
		if absent {
			return Answer{Actions: []Action{{Kind: ActionRefCreate, Store: StoreCode, Origin: true, Ref: owed.CodeBranch, SHA: owed.Tip}}}
		}
		ancestry := Answer{Phase: PhaseOrigin, Read: []Field{FieldOwedTipAncestry}}
		switch {
		case !owed.HoldsRead:
			return ancestry
		case owed.OriginHolds:
			return Answer{}
		case !owed.LagsRead:
			return ancestry
		case !owed.OriginLags:
			return Answer{}
		}
		return Answer{Actions: []Action{move(owed.Tip, owed.OriginTip)}}
	}
	if !owed.NamedRead {
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldOwedTipNamed}}
	}
	if !owed.NamedHasUpstream || owed.Named == owed.Tip {
		return Answer{}
	}
	if absent {
		if countRun(snapshot, func(a Action) bool { return a.Kind == ActionRefDelete }) > 0 {
			return Answer{}
		}
		tag := fabriclayout.OwnerArchiveTagName(facts.Slug, owed.Tip)
		return Answer{Actions: []Action{
			{Kind: ActionOwnerTag, Path: facts.PairDir, Ref: tag, SHA: owed.Tip, Message: "code"},
			{
				Kind: ActionRefDelete, Store: StoreCode, Origin: true, Ref: owed.CodeBranch, Expect: owed.Tip,
				Owner: OwnedPairCode, Dirt: DirtyArchived, Tag: tag,
			},
		}}
	}
	if countRun(snapshot, func(a Action) bool { return a.Kind == ActionRefMove && a.SHA == owed.OriginTip }) > 0 {
		return Answer{}
	}
	return Answer{Actions: []Action{move(owed.OriginTip, owed.Tip)}}
}

// handOverParent returns the next step of the parent branch, or an empty answer when it is left alone.
// The run's own merge alone puts the branch ahead in two cases.
// Either no commit beyond the upstream is foreign to the pair, or the one foreign commit is the branch's tip and a merge.
// A branch holding another run's landing beyond the upstream is left alone.
// That holds even when the pair's tip contains the landing, as it does after the pair merged its parent in.
// A branch whose tip would publish a secret file is left alone too, since its reset needs the tag on origin.
func handOverParent(facts HandOverFacts) Answer {
	parent := facts.Parent
	read := Answer{Phase: PhaseUnderLock, Read: []Field{FieldParentAhead}}
	if !parent.Read {
		return read
	}
	if parent.Tip == "" || !parent.HasUpstream || parent.Upstream == parent.Tip || len(parent.Ahead) == 0 || len(parent.OtherLandings) > 0 || parent.Withheld {
		return Answer{}
	}
	switch foreign := parent.Foreign(); len(foreign) {
	case 0:
	case 1:
		if !parent.ParentsRead {
			return read
		}
		if foreign[0] != parent.Tip || parent.Parents < 2 {
			return Answer{}
		}
	default:
		return Answer{}
	}
	tag := fabriclayout.OwnerArchiveTagName(facts.Slug, parent.Tip)
	return Answer{Actions: []Action{
		{Kind: ActionOwnerTag, Path: facts.ParentDir, Ref: tag, SHA: parent.Tip, Message: "parent"},
		{Kind: ActionParentReset, Path: facts.ParentDir, SHA: parent.Upstream, Ref: tag},
	}}
}

// handOverTags returns the owner archive tags the hand-over has pushed, in the order it pushed them.
// A parent's tag counts only once the reset it archives for has happened.
func handOverTags(snapshot Snapshot) []string {
	var tags []string
	for _, outcome := range snapshot.Outcomes {
		if outcome.Class != OutcomeDone {
			continue
		}
		switch outcome.Action.Kind {
		case ActionOwnerArchive:
			if outcome.Produced.Tag != "" {
				tags = append(tags, outcome.Produced.Tag)
			}
		case ActionParentReset:
			tags = append(tags, outcome.Action.Ref)
		}
	}
	return tags
}

// withheldTags returns the owner archive tags the hand-over kept on this machine over a secret file.
func withheldTags(snapshot Snapshot) []string {
	var tags []string
	for _, outcome := range snapshot.Outcomes {
		if outcome.Class == OutcomeDone && outcome.Produced.WithheldTag != "" {
			tags = append(tags, outcome.Produced.WithheldTag)
		}
	}
	return tags
}

// handOverNoticeLine words the one notice a hand-over posts, naming the tags it pushed and the ones it withheld.
func handOverNoticeLine(facts HandOverFacts, tags, withheld []string) string {
	tips := "are archived"
	if facts.Review {
		tips = "stay on this machine"
	}
	line := fmt.Sprintf("the run %s was handed over to machine %s: its processes ended here and its local tips %s", facts.Slug, facts.Machine, tips)
	if len(tags) > 0 {
		line += " under " + strings.Join(tags, ", ")
	}
	if len(withheld) > 0 {
		line += "; " + strings.Join(withheld, ", ") + " stays on this machine alone, since pushing it would publish a secret file"
	}
	if len(facts.DroppedIntents) > 0 {
		line += fmt.Sprintf("; its %s never reached origin, so repeat each on machine %s", strings.Join(facts.DroppedIntents, " and "), facts.Machine)
	}
	return line
}

// HandOverOutcome is what a hand-over returns.
type HandOverOutcome struct {
	// Tags are the owner archive tags it pushed.
	Tags []string
	// TipPushed reports that the owed code tip was pushed and stands on origin.
	TipPushed bool
	// Stop words the failure of the failed action, empty when none failed or its own error stands.
	Stop string
	// WayForward follows the failed action's error, when it is set.
	WayForward string
	// ArchiveFailed reports that the failure is an archive's, so the error wraps the archive failure.
	ArchiveFailed bool
	// LostLeaseOnly reports that Stop words a lost lease alone: any other error of the action stands as it is.
	LostLeaseOnly bool
}

// HandOverVerdict returns what the hand-over of the snapshot returns.
func HandOverVerdict(snapshot Snapshot) HandOverOutcome {
	facts := snapshot.HandOver
	owed := facts.Owed
	outcome := HandOverOutcome{Tags: handOverTags(snapshot), TipPushed: owed.NamedRead && owed.NamedHasUpstream && owed.Named == owed.Tip}
	if !lastFailed(snapshot) {
		return outcome
	}
	archive := func(subject string) {
		outcome.ArchiveFailed, outcome.Stop = true, subject+" "+facts.Slug
	}
	deleteStop := fmt.Sprintf("delete origin's code branch %s the given-up tip %s created", owed.CodeBranch, owed.Tip)
	switch action := snapshot.Outcomes[len(snapshot.Outcomes)-1].Action; action.Kind {
	case ActionOwnerArchive:
		if action.Path == facts.PrimeRecordsDir {
			archive("prime records of")
		} else {
			archive("pair")
		}
	case ActionOwnerTag:
		if action.Message == "parent" {
			archive("parent of")
		} else {
			outcome.Stop = deleteStop
		}
	case ActionParentReset:
		archive("parent of")
	case ActionRefDelete:
		outcome.Stop = deleteStop
	case ActionRefCreate:
		outcome.Stop = fmt.Sprintf("create origin's code branch %s at the owed tip %s", owed.CodeBranch, owed.Tip)
		outcome.WayForward = handOverWayForward
	case ActionRefMove:
		if action.SHA == owed.Tip {
			outcome.Stop = fmt.Sprintf("origin's code branch %s moved during the hand-over, so the owed tip %s was not pushed", owed.CodeBranch, owed.Tip)
			outcome.WayForward, outcome.LostLeaseOnly = handOverWayForward, true
		} else {
			outcome.Stop = fmt.Sprintf("move origin's code branch %s back off the given-up tip %s", owed.CodeBranch, owed.Tip)
		}
	}
	return outcome
}
