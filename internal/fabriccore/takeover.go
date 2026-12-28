// takeover.go holds the rules of the takeover entry.
// They say which runs' entries a records push reads and what each entry means for it.
// They also hold the flow that takes a run over to this machine and the landing of its entry on one records branch.

package fabriccore

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The parts of a snapshot that a takeover and the landing of its entry read.
const (
	// FieldTakeoverFetch fetches the directories of a takeover.
	FieldTakeoverFetch Field = "takeover_fetch"
	// FieldTakeoverBranch is the records branch an entry lands on: its namespace, tip and status record.
	FieldTakeoverBranch Field = "takeover_branch"
	// FieldTakeoverPush is what the last push of the entry ended in.
	FieldTakeoverPush Field = "takeover_push"
	// FieldTakeoverRetry is what a rejected push reads before the entry is written again.
	FieldTakeoverRetry Field = "takeover_retry"
)

// TakeoverSide is one checkout whose local tip a takeover archives.
type TakeoverSide struct {
	// Slug names the side's pair.
	Slug string
	// Name is the side, code or records.
	Name string
	Dir  string
}

// TakeOverRunFacts is what is read for taking one run over to this machine.
type TakeOverRunFacts struct {
	// Slug is the run moved, and ParentSlug the parent pair's slug.
	Slug       string
	ParentSlug string
	// Machine, Subject and At are what the takeover entry records.
	Machine string
	Subject string
	At      time.Time
	// Dirs are the pair's code and records worktrees and then the parent's, in the order they are fetched.
	Dirs []string
	// Fetched reports that every directory of Dirs was fetched.
	Fetched bool
	// Sides are the checkouts whose local tips are archived, in order.
	Sides []TakeoverSide
}

// TakeoverLandFacts is what is read for landing the takeover entry on one records branch.
type TakeoverLandFacts struct {
	// Slug is the run and Entry the entry written.
	Slug  string
	Entry fabriclayout.TakeoverEntry
	// Weft is the records worktree.
	Weft string
	// Base is the local tip the entry is committed onto.
	Base string
	// HasRecord reports that the branch holds the run's status record.
	// StatusRel is its path in the worktree, and StatusLock the lock its write takes.
	HasRecord  bool
	StatusRel  string
	StatusLock string
	// BranchReads counts the reads of the branch.
	BranchReads int
	// Attempts counts the pushes so far, and Rejected reports that origin rejected the last one.
	Attempts int
	Rejected bool
	// RetryReads counts the reads made to retry a rejected push.
	RetryReads int
	// RetryError is why the last such read cannot be retried from, empty when it can.
	RetryError string
	// Upstream is origin's tip, Ahead this machine's other commits and Touched the paths that differ.
	Upstream string
	Ahead    []string
	Touched  []string
}

// TakeoverLockRefusal words the refusal to start the takeover of run, with nothing fetched yet,
// for a teardown lock of pair that another holder kept.
func TakeoverLockRefusal(pair, run string) string {
	return fmt.Sprintf("a push or removal of the pair %q still holds its teardown lock, so the takeover of run %q is not started", pair, run)
}

// TakeOverRule returns the next step of the flow that takes a run over to this machine.
// It fetches under the teardown locks and archives the sides,
// and a failed archive stops before the next side is touched.
// It then moves the local branches and lands the entry on the pair's branch and on the parent's.
// Last it follows origin's tips and drops the hand-over mark.
func TakeOverRule(snapshot Snapshot) Answer {
	if !slices.Contains(snapshot.Phases, PhasePreLock) {
		return Answer{Phase: PhasePreLock, Read: []Field{FieldSeams}}
	}
	if refusal := RefuseUnsupplied(snapshot, SeamRunRecordPaths, SeamRunLocks); refusal != nil {
		return Answer{Refusal: refusal}
	}
	facts := snapshot.TakeOver
	if !facts.Fetched {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldTakeoverFetch}}
	}
	if lastFailed(snapshot) {
		return Answer{}
	}
	switch done := len(snapshot.Outcomes); {
	case done < len(facts.Sides):
		side := facts.Sides[done]
		return Answer{Actions: []Action{{Kind: ActionOwnerArchive, Path: side.Dir, Ref: side.Slug, Message: side.Name}}}
	case done == len(facts.Sides):
		pairCode, pairRecords, parentRecords := facts.Dirs[0], facts.Dirs[1], facts.Dirs[3]
		entry := &fabriclayout.TakeoverEntry{Machine: facts.Machine, Subject: facts.Subject, At: facts.At.UTC().Format(time.RFC3339)}
		return Answer{Actions: []Action{
			{Kind: ActionDropLocal, Ref: facts.Slug},
			{Kind: ActionTakeoverLand, Path: pairRecords, Slug: facts.Slug, Ref: facts.Slug, Entry: entry},
			{Kind: ActionTakeoverLand, Path: parentRecords, Slug: facts.ParentSlug, Ref: facts.Slug, Entry: entry},
			{Kind: ActionUpstreamFastForward, Path: pairCode, Unrecorded: true},
			{Kind: ActionUpstreamFastForward, Path: pairRecords, Unrecorded: true},
			{Kind: ActionUpstreamFastForward, Path: parentRecords, Unrecorded: true},
			{Kind: ActionHandOverMarkDrop, Ref: facts.Slug},
		}}
	}
	return Answer{}
}

// TakeoverLandRule returns the next step of the flow that lands the takeover entry on one records branch.
// It commits the entry and pushes it.
// A rejected push is retried after each delay of the snapshot's Backoff:
// the entry commit is dropped, the other local commits are replayed onto origin's tip and the entry is written again.
// Every other failed push, and a rejection past the last delay, drops the entry commit and gives up.
func TakeoverLandRule(snapshot Snapshot) Answer {
	facts := snapshot.Land
	if len(snapshot.Phases) == 0 {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldTakeoverBranch}}
	}
	commitAndPush := func() Answer {
		if !facts.HasRecord {
			return Answer{}
		}
		return Answer{
			Actions: []Action{
				{Kind: ActionTakeoverEntryCommit, Path: facts.Weft, Paths: []string{facts.StatusRel}, Lock: facts.StatusLock, Entry: &facts.Entry,
					Message: fmt.Sprintf("takeover of %s by %s", facts.Slug, facts.Entry.Machine)},
				{Kind: ActionTakeoverPush, Path: facts.Weft},
			},
			Reread: []Field{FieldTakeoverPush},
		}
	}
	if len(snapshot.Outcomes) == 0 {
		return commitAndPush()
	}
	last := snapshot.Outcomes[len(snapshot.Outcomes)-1]
	if last.Class != OutcomeDone && last.Action.Kind != ActionTakeoverPush {
		return Answer{}
	}
	drop := Answer{Actions: []Action{{Kind: ActionTakeoverEntryDrop, Path: facts.Weft, SHA: facts.Base}}}
	ran := func(kind ActionKind) int {
		return countRun(snapshot, func(a Action) bool { return a.Kind == kind })
	}
	switch last.Action.Kind {
	case ActionTakeoverPush:
		if last.Class == OutcomeDone {
			return Answer{}
		}
		if facts.Rejected && facts.Attempts <= len(snapshot.Backoff) {
			return Answer{Actions: []Action{{Kind: ActionWait, Delay: snapshot.Backoff[facts.Attempts-1]}}}
		}
		return drop
	case ActionWait:
		if facts.RetryReads < ran(ActionWait) {
			return Answer{Phase: PhaseOrigin, Read: []Field{FieldTakeoverRetry}}
		}
		if facts.RetryError != "" {
			return drop
		}
		return Answer{Actions: []Action{{
			Kind: ActionTakeoverReplay, Path: facts.Weft, SHA: facts.Base, Ref: facts.Upstream, Commits: facts.Ahead, Paths: facts.Touched,
		}}}
	case ActionTakeoverReplay:
		if facts.BranchReads <= ran(ActionTakeoverReplay) {
			return Answer{Phase: PhaseOrigin, Read: []Field{FieldTakeoverBranch}}
		}
		return commitAndPush()
	}
	return Answer{}
}

// TakeoverLandStop words why a landing gave up, empty when it landed or a failed action's own error stands.
type TakeoverLandStop string

// TakeoverLandVerdict returns why the landing of the snapshot gave up.
// A stop after a dropped entry commit is the retry read's failure when there is one, and else words the failed push.
func TakeoverLandVerdict(snapshot Snapshot) TakeoverLandStop {
	facts := snapshot.Land
	if facts.BranchReads > 0 && !facts.HasRecord {
		return TakeoverLandStop(fmt.Sprintf("the records branch at %s holds no status record of run %q, so no takeover entry is written there", facts.Weft, facts.Slug))
	}
	if n := len(snapshot.Outcomes); n == 0 || snapshot.Outcomes[n-1].Action.Kind != ActionTakeoverEntryDrop {
		return ""
	}
	if facts.RetryError != "" {
		return TakeoverLandStop(facts.RetryError)
	}
	stop := fmt.Sprintf("push the takeover entry of run %q from %s", facts.Slug, facts.Weft)
	if facts.Rejected {
		stop += fmt.Sprintf(": origin kept moving through %d attempts", facts.Attempts)
	}
	return TakeoverLandStop(stop)
}

// TakeoverFacts is what has been read to judge whether another machine took one run over.
type TakeoverFacts struct {
	// Slug is the run judged.
	Slug string
	// Here is the names that read as this machine.
	Here fabriclayout.MachineNames
	// EntryRead reports that the run's takeover entry was read, and EntryFound that there is one.
	EntryRead  bool
	EntryFound bool
	Entry      fabriclayout.TakeoverEntry
	// MarkRead reports that this machine's hand-over mark of the run was read, and MarkFound that there is one.
	MarkRead  bool
	MarkFound bool
	Mark      fabriclayout.HandOverMark
}

// TakeoverVerdict is the answer on the facts of a takeover read so far.
type TakeoverVerdict string

// The read verdicts ask for one more read, and the others settle the judgement.
const (
	// TakeoverNone says no other machine took the run over.
	TakeoverNone TakeoverVerdict = "none"
	// TakeoverReadEntry asks for the run's takeover entry.
	TakeoverReadEntry TakeoverVerdict = "read_entry"
	// TakeoverReadMark asks for this machine's hand-over mark of the run.
	TakeoverReadMark TakeoverVerdict = "read_mark"
	// TakeoverHandedOver says another machine took the run over and this machine already handed it over.
	TakeoverHandedOver TakeoverVerdict = "handed_over"
	// TakeoverPending says another machine took the run over and this machine has yet to hand it over.
	TakeoverPending TakeoverVerdict = "pending"
)

// JudgeTakeover returns the verdict on facts.
// It asks for a read only when the earlier facts leave the answer open.
// An entry naming a machine the names hold, a former name included, is no takeover.
func JudgeTakeover(facts TakeoverFacts) TakeoverVerdict {
	switch {
	case !facts.EntryRead:
		return TakeoverReadEntry
	case !facts.EntryFound || facts.Here.Holds(facts.Entry.Machine):
		return TakeoverNone
	case !facts.MarkRead:
		return TakeoverReadMark
	case facts.MarkFound && facts.Mark.Machine == facts.Entry.Machine:
		return TakeoverHandedOver
	}
	return TakeoverPending
}

// HandOverMarkStale reports whether entry took the run of mark back to the machine here after mark was written.
// An entry naming here from before the mark leaves it standing, since the run was handed over again since.
// So does an entry whose time does not parse.
func HandOverMarkStale(mark fabriclayout.HandOverMark, entry fabriclayout.TakeoverEntry, here fabriclayout.MachineNames) bool {
	if !here.Holds(entry.Machine) {
		return false
	}
	takenBack, err := time.Parse(time.RFC3339, entry.At)
	if err != nil {
		return false
	}
	// The entry's time holds whole seconds.
	return !takenBack.Before(mark.Written.Truncate(time.Second))
}

// TakeoverSlugs returns the runs whose takeover entries a push of the prime's records branch reads.
// trailers holds the run each commit origin lacks names, oldest first and empty for a commit that names none.
// The result is the non-empty values in that order, each once.
// A runSlug that is not empty and not already among them comes last.
func TakeoverSlugs(trailers []string, runSlug string) []string {
	var slugs []string
	for _, slug := range append(slices.Clip(trailers), runSlug) {
		if slug != "" && !slices.Contains(slugs, slug) {
			slugs = append(slugs, slug)
		}
	}
	return slugs
}
