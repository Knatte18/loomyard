// teardownchild.go holds the rules of the remote steps a teardown's child runs for one job.
// They push the archive tags an earlier teardown left, tag the tips and delete the branches on origin.
// They also report what those steps did.

package fabriccore

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// ActionTagPush pushes an archive tag to origin: Store, Ref and SHA.
// SHA is the commit the same job tagged, empty for a tag an earlier teardown left on this machine alone.
const ActionTagPush ActionKind = "tag_push"

// FieldArchiveTags is origin's archive tags of the job's slug, in the first store that still needs them.
const FieldArchiveTags Field = "archive_tags"

// FieldTeardownOrigin is origin's side of a job's branch:
// the records store's archive tip, origin tip and whether origin holds the tip, and then the code store's task tip.
const FieldTeardownOrigin Field = "teardown_origin"

// FieldTeardownAncestry is whether origin's tip of the records branch is behind the archive tip.
const FieldTeardownAncestry Field = "teardown_ancestry"

// SeamDiscardOrigin names the seam call that runs the origin half of a task-branch discard.
const SeamDiscardOrigin = "discard_origin"

// TeardownFacts is what is read for running the remote steps of one teardown job.
type TeardownFacts struct {
	// Job is the handed job; its delete verdicts are obeyed as handed.
	Job TeardownJob
	// OriginRemote is the name of the origin remote.
	OriginRemote string
	// Records is the records store's side, unread for a discard.
	Records TeardownSide
	// Code is the code store's side, read for a discard and for a job that deletes the task branch on origin.
	Code TeardownSide
}

// TeardownSide is what is read of one store of a teardown job.
type TeardownSide struct {
	HasOrigin bool
	// OriginError says why the store has no origin remote.
	OriginError string
	// LocalTags are the names of the slug's archive tags in the store, sorted.
	LocalTags []string
	// OriginTags maps each of the slug's archive tags on origin to its commit, once OriginTagsRead.
	OriginTags     map[string]string
	OriginTagsRead bool
	// TipRead reports that the tips of the side were read.
	TipRead bool
	// Tip is the commit the records branch is archived at, empty when the branch is neither local nor on origin.
	Tip string
	// OriginTip is origin's tip of the branch, empty when origin has no branch.
	OriginTip string
	// OriginHoldsTip reports that origin's differing tip descends from Tip; it is read only of a removal.
	OriginHoldsTip bool
	// BehindRead reports that OriginBehind was read.
	BehindRead bool
	// OriginBehind reports that origin's differing tip is an ancestor of Tip.
	OriginBehind bool
	// TipInParent reports that the job's parent branch contains the code side's OriginTip.
	// It is read only of a job a discard follows.
	TipInParent bool
	// TipError is why the code side's task tip could not be looked up or fetched.
	TipError string
}

// TagsToList returns the first store of the job whose origin archive tags are needed and not read yet.
// A store needs them when it has an origin and holds an archive tag other than the one of the job's own tip.
func (f TeardownFacts) TagsToList() (Store, bool) {
	for _, store := range f.owedStores() {
		if len(f.owedTags(store)) > 0 && !f.side(store).OriginTagsRead {
			return store, true
		}
	}
	return "", false
}

// owedStores returns the stores whose earlier archive tags the job pushes, in the order it pushes them.
func (f TeardownFacts) owedStores() []Store {
	switch {
	case f.Job.Kind == TeardownKindDiscard:
		return []Store{StoreCode}
	case f.Job.DeleteTaskOnOrigin:
		return []Store{StoreRecords, StoreCode}
	}
	return []Store{StoreRecords}
}

// side returns what is read of store.
func (f TeardownFacts) side(store Store) TeardownSide {
	if store == StoreCode {
		return f.Code
	}
	return f.Records
}

// owedTags returns the local archive tags of store that origin may lack.
// The tag of the job's own tip is left to the job's archive step.
func (f TeardownFacts) owedTags(store Store) []string {
	side := f.side(store)
	if !side.HasOrigin {
		return nil
	}
	ownTip := ""
	switch {
	case f.Job.Kind == TeardownKindDiscard:
		ownTip = f.Job.TaskTip
	case store == StoreRecords:
		ownTip = f.Job.WeftTip
	}
	if ownTip == "" {
		return side.LocalTags
	}
	own := fabriclayout.ArchiveTagName(f.Job.Slug, ownTip)
	return slices.DeleteFunc(slices.Clone(side.LocalTags), func(tag string) bool { return tag == own })
}

// OwedTagPushes answers the next step in pushing the slug's archive tags an earlier teardown left on this machine alone.
// A teardown that ended before its tag push leaves such a tag,
// and a re-run must not delete a branch on origin whose tip that tag alone holds.
// A discard reads the code store; a removal and a cleanup read the records store,
// and the code store too when the job deletes the task branch on origin.
// Origin is read only for a store holding such a tag, and a failed read or push ends the job.
func OwedTagPushes(snapshot Snapshot) Answer {
	if !slices.Contains(snapshot.Phases, PhaseUnderLock) {
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldLocalRefs}}
	}
	if teardownStopped(snapshot) {
		return Answer{}
	}
	facts := snapshot.Teardown
	for _, store := range facts.owedStores() {
		tags := facts.owedTags(store)
		if len(tags) == 0 {
			continue
		}
		side := facts.side(store)
		if !side.OriginTagsRead {
			return Answer{Phase: PhaseOrigin, Read: []Field{FieldArchiveTags}}
		}
		var actions []Action
		for _, tag := range tags {
			if _, held := side.OriginTags[tag]; !held {
				actions = append(actions, Action{Kind: ActionTagPush, Store: store, Ref: tag})
			}
		}
		if pending := teardownPending(snapshot, actions); len(pending) > 0 {
			return Answer{Actions: pending}
		}
	}
	return Answer{}
}

// TeardownChild answers the next of a teardown job's remote steps.
// The owed archive tags go first, so a failed one ends the job before any delete on origin.
// A discard then runs its origin half as one seam call.
// A removal and a cleanup first archive the records branch's tips and delete that branch on origin when asked.
// They then delete the task branch on origin when asked.
// A store with no origin, or a records branch that is nowhere, skips the records steps alone.
func TeardownChild(snapshot Snapshot) Answer {
	if owed := OwedTagPushes(snapshot); owed.Phase != "" || len(owed.Actions) > 0 {
		return owed
	}
	if teardownStopped(snapshot) {
		return Answer{}
	}
	if job := snapshot.Teardown.Job; job.Kind == TeardownKindDiscard {
		call := []Action{{Kind: ActionSeamCall, Seam: SeamDiscardOrigin, Job: &job}}
		return Answer{Actions: teardownPending(snapshot, call)}
	}
	if records := teardownRecordsSteps(snapshot); records.Phase != "" || len(records.Actions) > 0 {
		return records
	}
	return teardownTaskDelete(snapshot)
}

// teardownRecordsSteps answers the next records step, and nothing once none is left.
func teardownRecordsSteps(snapshot Snapshot) Answer {
	job, side := snapshot.Teardown.Job, snapshot.Teardown.Records
	if !side.HasOrigin {
		return Answer{}
	}
	if !side.TipRead {
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldTeardownOrigin}}
	}
	if side.Tip == "" || snapshot.Teardown.originOnlyMoved() {
		return Answer{}
	}
	originLacksTip := side.OriginTip == "" || (side.OriginTip != side.Tip && !side.OriginHoldsTip)
	if job.Kind == TeardownKindRemove && originLacksTip {
		push := []Action{{Kind: ActionPush, Store: StoreRecords, Refspec: side.Tip + ":refs/heads/" + job.WeftBranch}}
		if pending := teardownPending(snapshot, push); len(pending) > 0 {
			return Answer{Actions: pending}
		}
	}

	originTip := recordsOriginTip(snapshot)
	diverges := originTip != "" && originTip != side.Tip
	if diverges && !side.BehindRead {
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldTeardownAncestry}}
	}
	tips := []string{side.Tip}
	if diverges && !side.OriginBehind {
		tips = append(tips, originTip)
	}
	var tagging []Action
	for _, tip := range tips {
		tag := fabriclayout.ArchiveTagName(job.Slug, tip)
		tagging = append(tagging,
			Action{Kind: ActionTag, Store: StoreRecords, Ref: tag, SHA: tip},
			Action{Kind: ActionTagPush, Store: StoreRecords, Ref: tag, SHA: tip})
	}
	if pending := teardownPending(snapshot, tagging); len(pending) > 0 {
		return Answer{Actions: pending}
	}

	if !job.DeleteWeftOnOrigin || originTip == "" {
		return Answer{}
	}
	return teardownDelete(snapshot, Action{
		Kind: ActionRefDelete, Store: StoreRecords, Origin: true, Ref: job.WeftBranch, Expect: originTip,
		Owner: OwnedManaged, Dirt: DirtyCheckedOut,
	})
}

// originOnlyMoved reports whether origin moved a records branch only it holds off the tip the job was made for.
func (f TeardownFacts) originOnlyMoved() bool {
	return f.Job.OriginOnlyTip != "" && f.Records.OriginTip != "" && f.Records.OriginTip != f.Job.OriginOnlyTip
}

// teardownTaskDelete answers the delete of the task branch on origin, and nothing once none is left.
// The branch of a pair that lands by ancestry is deleted only when its commits are on another ref.
// With a discard to follow, a tip the parent does not contain is left for the discard to archive.
func teardownTaskDelete(snapshot Snapshot) Answer {
	job, side := snapshot.Teardown.Job, snapshot.Teardown.Code
	if !job.DeleteTaskOnOrigin || !side.HasOrigin {
		return Answer{}
	}
	if !side.TipRead {
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldTeardownOrigin}}
	}
	if side.TipError != "" || side.OriginTip == "" || (job.DiscardFollows && !side.TipInParent) {
		return Answer{}
	}
	landedOn := job.ParentBranch
	if job.LandsByAncestry {
		landedOn = ""
	}
	return teardownDelete(snapshot, Action{
		Kind: ActionRefDelete, Store: StoreCode, Origin: true, Ref: job.WarpBranch, Expect: side.OriginTip,
		Owner: OwnedPairCode, Parent: job.ParentBranch, Dirt: DirtyUnlandedRemoteTip, LandedOn: landedOn,
	})
}

// teardownDelete answers the delete on origin, unless it already ran.
func teardownDelete(snapshot Snapshot, action Action) Answer {
	return Answer{Actions: teardownPending(snapshot, []Action{action})}
}

// recordsOriginTip returns origin's tip of the records branch after any push of the archive tip.
func recordsOriginTip(snapshot Snapshot) string {
	side := snapshot.Teardown.Records
	for _, outcome := range snapshot.Outcomes {
		if outcome.Action.Kind == ActionPush && outcome.Class == OutcomeDone {
			return side.Tip
		}
	}
	return side.OriginTip
}

// teardownPending returns the actions that have not run yet.
func teardownPending(snapshot Snapshot, actions []Action) []Action {
	var pending []Action
	for _, action := range actions {
		ran := slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
			done := outcome.Action
			return done.Kind == action.Kind && done.Store == action.Store && done.Ref == action.Ref &&
				done.SHA == action.SHA && done.Seam == action.Seam && done.Refspec == action.Refspec
		})
		if !ran {
			pending = append(pending, action)
		}
	}
	return pending
}

// TeardownFailure returns the failed step that ended the job, and whether one did.
// A failed branch push does not end it, since the archive tag still holds the tip it carried;
// nor does a delete on origin that reached its repository, since what it kept is reported instead.
func TeardownFailure(snapshot Snapshot) (Outcome, bool) {
	for _, outcome := range snapshot.Outcomes {
		action := outcome.Action
		if outcome.Class != OutcomeDone && action.Kind != ActionPush && !(action.Kind == ActionRefDelete && outcome.Produced.Reached) {
			return outcome, true
		}
	}
	return Outcome{}, false
}

// teardownStopped reports whether a read or a step failed that ends the job.
func teardownStopped(snapshot Snapshot) bool {
	_, failed := TeardownFailure(snapshot)
	return len(snapshot.ReadFailures) > 0 || failed
}

// describeTeardownDeletes fills out with what each delete on origin that reached its repository reported.
// A lost lease keeps the branch, as another process's live one.
// A refusal or other failure of the records delete is its error.
// A refusal of the task delete is its kept reason, and any other failure there is a kept reason that also fails.
func describeTeardownDeletes(out *TeardownOutcome, snapshot Snapshot) {
	remote := snapshot.Teardown.OriginRemote
	for _, outcome := range snapshot.Outcomes {
		action, produced := outcome.Action, outcome.Produced
		if action.Kind != ActionRefDelete || !produced.Reached {
			continue
		}
		done := outcome.Class == OutcomeDone
		if action.Store == StoreRecords {
			switch {
			case done:
				out.WeftRemoteDeleted = produced.Deleted
			case produced.LeaseLost:
				out.WeftRemoteKeptReason = fmt.Sprintf("kept: origin's weft branch %q moved during the removal, so it is another process's live branch", action.Ref)
			case produced.Refusal != "":
				out.WeftRemoteError = fmt.Sprintf("gate refused remote deletion of %q: %s", action.Ref, produced.Refusal)
			default:
				out.WeftRemoteError = fmt.Sprintf("delete remote branch %q on %q failed: %s", action.Ref, remote, outcome.Detail)
			}
			continue
		}
		switch {
		case done:
			out.TaskDeleted = produced.Deleted
		case produced.Refusal != "":
			out.TaskKept = produced.Refusal
		default:
			out.TaskKept = fmt.Sprintf("delete task branch %s on %s: %s", action.Ref, remote, outcome.Detail)
			out.TaskFailed = !produced.LeaseLost
		}
	}
}

// TeardownResult returns what the remote steps of a job did, from the snapshot the job ended on.
// A discard's tags and origin delete are not among them.
func TeardownResult(snapshot Snapshot) TeardownOutcome {
	facts := snapshot.Teardown
	job, records, code := facts.Job, facts.Records, facts.Code
	var out TeardownOutcome
	describeTeardownDeletes(&out, snapshot)
	if code.TipError != "" {
		out.TaskKept, out.TaskFailed = code.TipError, true
	}
	if len(snapshot.ReadFailures) > 0 {
		out.ArchiveError = snapshot.ReadFailures[0].Detail
	}
	for _, outcome := range snapshot.Outcomes {
		if outcome.Class == OutcomeDone || outcome.Action.Kind == ActionPush || outcome.Produced.Reached {
			continue
		}
		out.ArchiveError = outcome.Detail
		// A delete that did not reach its repository could not find the records repository.
		if outcome.Action.Kind == ActionRefDelete {
			out.RecordsRootError = outcome.Detail
		}
	}
	if job.Kind == TeardownKindDiscard || (out.ArchiveError != "" && out.RecordsRootError == "") {
		return out
	}

	if !records.HasOrigin {
		return out
	}
	if facts.originOnlyMoved() {
		out.WeftRemoteKeptReason = fmt.Sprintf("kept: origin's weft branch %q moved since the sweep listed it, so it is another process's live branch", job.WeftBranch)
	}
	for _, outcome := range snapshot.Outcomes {
		// A push with no SHA is of an earlier teardown's tag, which is not this job's to report.
		if outcome.Action.Kind != ActionTagPush || outcome.Action.SHA == "" || outcome.Class != OutcomeDone {
			continue
		}
		if outcome.Action.SHA == records.Tip {
			out.LocalTag = outcome.Action.Ref
		} else {
			out.OriginTag = outcome.Action.Ref
		}
	}
	if out.ArchiveError == "" && !job.DeleteWeftOnOrigin && job.WeftTip == "" && out.LocalTag != "" && recordsOriginTip(snapshot) != "" {
		out.KeptOnOrigin = fmt.Sprintf("the sibling branch %q exists only on %q and was kept; pass --remote to delete it", job.WeftBranch, facts.OriginRemote)
	}
	return out
}
