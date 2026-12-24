// taskbranchdiscard.go holds the rules of discarding a task branch, in a local half and a half on origin.
// It also holds the job that carries the first half to the second and what each half returns.

package fabriccore

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The parts of a snapshot that a discard reads.
const (
	// FieldDiscardBranch is the pair's task branch and its local tip.
	FieldDiscardBranch Field = "discard_branch"
	// FieldDiscardOriginBranch is the first of the pair's branch names origin holds.
	FieldDiscardOriginBranch Field = "discard_origin_branch"
	// FieldDiscardOrigin is whether the store has an origin and origin's tip of the branch, which is then fetched.
	FieldDiscardOrigin Field = "discard_origin"
	// FieldDiscardAncestry is whether one of the local and origin tips holds the other, one answer per read.
	FieldDiscardAncestry Field = "discard_ancestry"
)

// DiscardFacts is what is read for discarding one task branch.
type DiscardFacts struct {
	Slug string
	// Rerun is the command that runs the discard again, empty when the caller named none.
	Rerun string
	// Worktree is the checkout every step runs from.
	Worktree string
	// Branch is the pair's task branch.
	Branch string
	// LocalTip is the task branch's local tip, empty when there is no local branch.
	LocalTip string
	// OriginBranch is the first of the pair's branch names origin holds, empty for none, once OriginBranchRead.
	OriginBranch     string
	OriginBranchRead bool
	HasOrigin        bool
	// OriginTip is origin's tip of the branch, empty when origin lacks it.
	OriginTip string
	// LocalInOriginRead and OriginInLocalRead report that the containment answer beside each was read.
	LocalInOriginRead bool
	LocalInOrigin     bool
	OriginInLocalRead bool
	OriginInLocal     bool
	// LocalTipWithheld reports that a push of LocalTip would publish a secret file.
	LocalTipWithheld bool
}

// DiscardRule returns the next step of the flow of a discard's local half, under the slug's teardown lock.
// It reads the task branch and its local tip, tags the tip and deletes the local branch under that tag.
// With no local tip it asks which of the pair's names origin holds, and lists nothing.
// A failed tag ends the list before the delete.
func DiscardRule(snapshot Snapshot) Answer {
	facts := snapshot.Discard
	switch {
	case !slices.Contains(snapshot.Phases, PhaseUnderLock):
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldDiscardBranch}}
	case facts.LocalTip == "" && !facts.OriginBranchRead:
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldDiscardOriginBranch}}
	case facts.LocalTip == "" || len(snapshot.Outcomes) > 0:
		return Answer{}
	}
	tag := fabriclayout.ArchiveTagName(facts.Slug, facts.LocalTip)
	return Answer{Actions: []Action{
		{Kind: ActionTag, Store: StoreCode, Ref: tag, SHA: facts.LocalTip},
		{Kind: ActionRefDelete, Store: StoreCode, Ref: facts.Branch, Owner: OwnedPairCode, Dirt: DirtyArchived, Tag: tag},
	}}
}

// DiscardOriginRule returns the next step of the flow of a discard's half on origin.
// It tags and pushes the tips the discard must keep: the containing tip alone when one holds the other.
// A withheld local tip is left out, so origin gets no tag of it.
// It then deletes the branch on origin, leased on the tip read.
// Every tag push comes before that delete, and a failed one ends the list with no delete.
func DiscardOriginRule(snapshot Snapshot) Answer {
	facts := snapshot.Discard
	if !slices.Contains(snapshot.Phases, PhaseOrigin) {
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldDiscardOrigin}}
	}
	localTip := facts.LocalTip
	if facts.LocalTipWithheld {
		localTip = ""
	}
	if len(snapshot.Outcomes) > 0 || (localTip == "" && facts.OriginTip == "") {
		return Answer{}
	}

	ancestry := Answer{Phase: PhaseOrigin, Read: []Field{FieldDiscardAncestry}}
	var tips []string
	switch {
	case facts.OriginTip == "":
		tips = []string{localTip}
	case localTip == "":
		tips = []string{facts.OriginTip}
	case !facts.LocalInOriginRead:
		return ancestry
	case facts.LocalInOrigin:
		tips = []string{facts.OriginTip}
	case !facts.OriginInLocalRead:
		return ancestry
	case facts.OriginInLocal:
		tips = []string{facts.LocalTip}
	default:
		tips = []string{facts.LocalTip, facts.OriginTip}
	}

	var actions []Action
	var tag string
	for _, tip := range tips {
		tag = fabriclayout.ArchiveTagName(facts.Slug, tip)
		actions = append(actions,
			Action{Kind: ActionTag, Store: StoreCode, Ref: tag, SHA: tip},
			Action{Kind: ActionTagPush, Store: StoreCode, Ref: tag, SHA: tip})
	}
	if facts.OriginTip != "" {
		// The tag last pushed covers origin's tip: it is that tip's own, or the containing local tip's.
		actions = append(actions, Action{
			Kind: ActionRefDelete, Store: StoreCode, Origin: true, Ref: facts.Branch, Expect: facts.OriginTip,
			Owner: OwnedPairCode, Dirt: DirtyArchived, Tag: tag,
		})
	}
	return Answer{Actions: actions}
}

// DiscardJob returns the job of the discard's half on origin, for the branch origin names when no local one did.
func DiscardJob(snapshot Snapshot) TeardownJob {
	facts := snapshot.Discard
	branch := facts.Branch
	if facts.OriginBranch != "" {
		branch = facts.OriginBranch
	}
	return TeardownJob{
		Kind: TeardownKindDiscard, Slug: facts.Slug, Worktree: facts.Worktree,
		WarpBranch: branch, TaskTip: facts.LocalTip, Rerun: facts.Rerun,
	}
}

// DiscardOutcome is what one half of a discard did.
type DiscardOutcome struct {
	// ArchiveTags are the tags made, each once and in the order made.
	ArchiveTags   []string
	LocalDeleted  bool
	OriginDeleted bool
	// ArchiveFailed reports that a tag or its push failed.
	ArchiveFailed bool
}

// DiscardVerdict returns what the half of the snapshot did.
func DiscardVerdict(snapshot Snapshot) DiscardOutcome {
	var out DiscardOutcome
	for _, outcome := range snapshot.Outcomes {
		action := outcome.Action
		if outcome.Class != OutcomeDone {
			out.ArchiveFailed = action.Kind == ActionTag || action.Kind == ActionTagPush
			continue
		}
		switch action.Kind {
		case ActionTag:
			if !slices.Contains(out.ArchiveTags, action.Ref) {
				out.ArchiveTags = append(out.ArchiveTags, action.Ref)
			}
		case ActionRefDelete:
			if action.Origin {
				out.OriginDeleted = true
			} else {
				out.LocalDeleted = true
			}
		}
	}
	return out
}
