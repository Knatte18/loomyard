// mergeflow.go holds the flows of a merge-in, of a merge and of the verbs that continue, abort or stage one.
// It also holds what each returns and the answers of the mid-merge probes.

package fabriccore

import (
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The parts of a snapshot that a merge reads.
const (
	// FieldMergeGeometry is the anchor and the wired names that map a conflicted path.
	FieldMergeGeometry Field = "merge_geometry"
	// FieldMergeRecord is the pair's merge record.
	FieldMergeRecord Field = "merge_record"
	// FieldMergeForeign is the git-level merge state on both sides.
	FieldMergeForeign Field = "merge_foreign"
	// FieldMergeDirty is the code checkout's tracked dirty paths.
	FieldMergeDirty Field = "merge_dirty"
	// FieldMergeGuards is the head's attachment, the pre-fetch sync state and the source commits.
	FieldMergeGuards Field = "merge_guards"
	// FieldMergeUpToDate is whether the code side already holds its source.
	FieldMergeUpToDate Field = "merge_up_to_date"
	// FieldMergeFetch fetches the code side's upstream, for the sync step to class against.
	FieldMergeFetch Field = "merge_fetch"
	// FieldMergeSync classes the code side against its upstream.
	FieldMergeSync Field = "merge_sync"
	// FieldMergeStarts is the code side's head before the merge, and the time it was read.
	FieldMergeStarts Field = "merge_starts"
	// FieldMergeConflicts is the conflicted paths.
	FieldMergeConflicts Field = "merge_conflicts"
	// FieldMergeConclude is the next answer the code side's conclude needs.
	FieldMergeConclude Field = "merge_conclude"
	// FieldMergeCodeHead is the code side's head after the conclude.
	FieldMergeCodeHead Field = "merge_code_head"
	// FieldMergeBothConflicts is the conflicted paths of both sides.
	FieldMergeBothConflicts Field = "merge_both_conflicts"
	// FieldMergeRemaining is the still-conflicted paths as one list, empty when it cannot be built.
	FieldMergeRemaining Field = "merge_remaining"
	// FieldMergeRecorded is the next answer the checks for a lost or dropped recorded merge need.
	FieldMergeRecorded Field = "merge_recorded"
	// FieldMergeLanded is the next answer of the code side that classing it for an abort needs.
	FieldMergeLanded Field = "merge_landed"
	// FieldMergeLaterCommits is the commits made on the code side since the merge started.
	FieldMergeLaterCommits Field = "merge_later_commits"
)

// The verbs of the merge lifecycle, as MergeFacts.Verb names them.
const (
	MergeVerbContinue      = "continue"
	MergeVerbAbort         = "abort"
	MergeVerbStageResolved = "stage-resolved"
	MergeVerbStageTracked  = "stage-tracked"
)

// ForeignProbes is the git-level merge state of a pair: a live MERGE_HEAD and the unmerged paths of each side.
type ForeignProbes struct {
	CodeMergeHead     bool
	CodeConflicted    []string
	RecordsMergeHead  bool
	RecordsConflicted []string
}

// Present reports whether either side carries merge state.
// The two kinds of probe do not imply each other:
// a resolved merge not yet concluded has only the MERGE_HEAD, and a conflicted squash has only the unmerged paths.
func (p ForeignProbes) Present() bool {
	return p.CodeMergeHead || len(p.CodeConflicted) > 0 || p.RecordsMergeHead || len(p.RecordsConflicted) > 0
}

// codeMidMerge reports whether the code side carries merge state.
func (p ForeignProbes) codeMidMerge() bool {
	return p.CodeMergeHead || len(p.CodeConflicted) > 0
}

// MergePairFacts is what one phase of a merge reads of the pair's own state.
type MergePairFacts struct {
	RecordRead bool
	// Record is nil when the pair holds no merge record.
	Record      *MergeRecord
	ForeignRead bool
	Foreign     ForeignProbes
	DirtyRead   bool
	// DirtyPaths are the code checkout's tracked dirty paths, relative to it.
	DirtyPaths []string
}

// MergeFacts is what is read for one merge verb or merge lifecycle verb.
type MergeFacts struct {
	// Paths are the conflicted paths a staging call names.
	Paths []string
	// Verb, Source, Squash and Message are what the caller asked.
	Verb    string
	Source  string
	Squash  bool
	Message string
	// ToldSHA is the commit the caller told the code side to merge, empty when the source picks it.
	ToldSHA string

	// AnchorRel and WiredNames map a conflicted path, and Separator is the one AnchorRel is spelled with.
	GeometryRead bool
	AnchorRel    string
	WiredNames   []string
	Separator    rune

	// CodeDir is the code checkout the sync step fast-forwards.
	CodeDir string

	// Early is read before the write lock, and Locked once it is held.
	Early  MergePairFacts
	Locked MergePairFacts

	GuardsRead bool
	Detached   bool
	// NotSynced says the code side had diverged from its upstream before anything was fetched.
	NotSynced bool
	// SourceFound says the source resolves on the code side, and ToldResolved that ToldSHA names a commit.
	SourceFound  bool
	ToldResolved bool
	CodeSource   string

	// UpToDate is nil until read.
	UpToDate *bool

	// Fetched says the code side's upstream has been fetched for the sync step.
	Fetched bool
	// SyncClass is empty until the sync step's read, and SyncUpstream the upstream it classed against.
	SyncClass    SyncClass
	SyncUpstream string

	StartsRead bool
	CodeStart  string
	StartedAt  time.Time

	ConflictsRead    bool
	CodeConflicts    []string
	RecordsConflicts []string

	// Remaining is the still-conflicted list of a continue.
	RemainingRead bool
	Remaining     []string

	// Recorded is what is read of the code side to judge whether it lost the recorded merge or git dropped it.
	Recorded ConcludeSideFacts
	// Conclude is what is read of the code side to judge a conclude commit the record never learned about.
	Conclude ConcludeSideFacts
	// LaterCommits are the commits of the code side that neither the merge's start nor its source holds, newest first.
	LaterCommitsRead bool
	LaterCommits     []string

	// CodeHead is the code side's head after the conclude, empty until read.
	CodeHead string
}

// MergeStop is why a merge is refused or undone, empty when it is neither.
type MergeStop string

// The stops of a merge.
const (
	// MergeStopForeign is git-level merge state that fabric did not start.
	MergeStopForeign MergeStop = "foreign"
	// MergeStopGuard is one or more failed preconditions.
	MergeStopGuard MergeStop = "guard"
	// MergeStopMergeInRequired is a merge that conflicted and was undone.
	MergeStopMergeInRequired MergeStop = "merge_in_required"
	// MergeStopNoMerge is a lifecycle verb that found no merge.
	MergeStopNoMerge MergeStop = "no_merge"
	// MergeStopNotConflicted is a staging call that names a path no side lists as conflicted.
	MergeStopNotConflicted MergeStop = "not_conflicted"
	// MergeStopLaterCommits is an abort under a live git merge that would drop commits made since the merge started.
	MergeStopLaterCommits MergeStop = "later_commits"
	// MergeStopDropped is a continue of a recorded merge that git no longer holds, with nothing to commit.
	MergeStopDropped MergeStop = "dropped"
)

// MergeOutcome is what a merge returns.
type MergeOutcome struct {
	Stop MergeStop
	// Reasons and DirtyPaths are set for a guard stop, the reasons sorted and deduplicated.
	Reasons    []string
	DirtyPaths []string
	// Conflicts are the paths a merge-in left unmerged, or the ones a refused continue still finds unmerged.
	Conflicts []string
	// Commits are the commits a later-commits stop keeps.
	Commits []string
	// Path is the path of a not-conflicted stop.
	Path            string
	AlreadyUpToDate bool
	Committed       bool
}

// MergeInRule returns the next answer of a merge into the current pair, whose conflicts stay for the caller to resolve.
// A code side that already holds the source ends the merge before the write lock.
func MergeInRule(snapshot Snapshot) Answer {
	if !snapshot.Merge.GeometryRead {
		return Answer{Phase: PhasePreLock, Read: []Field{FieldMergeGeometry}}
	}
	return mergeFlow(snapshot, false)
}

// MergeRule returns the next answer of a merge into a target pair, which expects no conflicts.
// The merge fetches the code side's upstream before the write lock.
// Under the lock it syncs the code side to that upstream, by fast-forward only, before it merges.
// A conflict is reset and refused.
func MergeRule(snapshot Snapshot) Answer {
	return mergeFlow(snapshot, true)
}

// mergeFlow returns the next answer of either merge verb.
// intoTarget adds the fetch and the sync step, moves the up-to-date probe under the lock and undoes a conflicted merge.
func mergeFlow(snapshot Snapshot, intoTarget bool) Answer {
	// A failed start still has its undo to run, and every other failed action ends the flow.
	if lastFailed(snapshot) && snapshot.Outcomes[len(snapshot.Outcomes)-1].Action.Kind != ActionMergeStart {
		return Answer{}
	}
	if _, refused := mergeRefusal(snapshot.Merge); refused {
		return Answer{}
	}

	facts := snapshot.Merge
	before := func(fields ...Field) Answer { return Answer{Phase: PhasePreLock, Read: fields} }
	locked := func(fields ...Field) Answer { return Answer{Phase: PhaseUnderLock, Read: fields} }
	ran := func(kind ActionKind) int {
		return countRun(snapshot, func(a Action) bool { return a.Kind == kind })
	}
	undo := Answer{Actions: []Action{{Kind: ActionMergeReset, SHA: facts.CodeStart}, {Kind: ActionMergeRecordDelete}}}

	switch {
	case !facts.Early.RecordRead:
		return before(FieldMergeRecord)
	case facts.Early.Record == nil && !facts.Early.ForeignRead:
		return before(FieldMergeForeign)
	case !facts.GuardsRead:
		return before(FieldMergeDirty, FieldMergeGuards)
	case !intoTarget && facts.UpToDate == nil:
		return before(FieldMergeUpToDate)
	case facts.UpToDate != nil && *facts.UpToDate:
		return Answer{}
	// The fetch is asked before the lock, so no write queues behind the network.
	case intoTarget && !facts.Fetched:
		return before(FieldMergeFetch)
	// Another fabric process or an operator's plain git may change the pair during the wait for the lock.
	// The record, the merge state and the dirt are therefore read again under it.
	// Merge state is asked before the dirt: a conflicted index is dirty too, and the foreign refusal names its remedy.
	// The starts are read here alone, so an abort never resets through a commit landed during the wait.
	case !facts.Locked.RecordRead:
		return locked(FieldMergeRecord)
	case !facts.Locked.ForeignRead:
		return locked(FieldMergeForeign)
	case !facts.Locked.DirtyRead:
		return locked(FieldMergeDirty)
	case intoTarget && facts.SyncClass == "":
		return locked(FieldMergeSync)
	case facts.SyncClass == SyncBehind && ran(ActionUpstreamFastForward) == 0:
		return Answer{Actions: []Action{{Kind: ActionUpstreamFastForward, Path: facts.CodeDir, SHA: facts.SyncUpstream}}}
	case !facts.StartsRead:
		return locked(FieldMergeStarts)
	case facts.UpToDate == nil:
		return locked(FieldMergeUpToDate)
	}

	record := mergeRecordOf(facts)
	if ran(ActionMergeStart) == 0 {
		return Answer{Actions: []Action{
			{Kind: ActionMergeRecordWrite, Record: &record},
			{Kind: ActionMergeStart, Record: &record},
		}}
	}
	startFailed := slices.ContainsFunc(snapshot.Outcomes, func(o Outcome) bool {
		return o.Action.Kind == ActionMergeStart && o.Class != OutcomeDone
	})
	if startFailed {
		if ran(ActionMergeReset) == 0 {
			return undo
		}
		return Answer{}
	}

	attempt := mergeAttempt(snapshot)
	record.WarpOutcome = attempt
	if ran(ActionMergeRecordWrite) == 1 {
		return Answer{Actions: []Action{{Kind: ActionMergeRecordWrite, Record: &record}}}
	}
	if attempt == MergeOutcomeConflicted {
		switch {
		case intoTarget && ran(ActionMergeReset) == 0:
			return undo
		case !intoTarget && !facts.ConflictsRead:
			return locked(FieldMergeConflicts)
		}
		return Answer{}
	}

	if awaitsConclude(attempt) && ran(ActionMergeRecordWrite) == 2 {
		return concludeAnswer(mergeConcluded(snapshot), facts.Conclude, record, facts.Message)
	}
	return finishAnswer(snapshot)
}

// mergeAttempt returns the outcome the code side's merge start ended in, empty before a start that succeeded.
func mergeAttempt(snapshot Snapshot) string {
	start, _ := ranKind(snapshot, ActionMergeStart)
	return start.Produced.Attempt
}

// mergeConcluded returns the commit the conclude made, empty before a conclude that succeeded.
func mergeConcluded(snapshot Snapshot) string {
	conclude, _ := ranKind(snapshot, ActionMergeConclude)
	return conclude.Produced.Commit
}

// concludeAnswer returns the next answer that lands the conclude commit of the code side and saves it in record.
// concluded is the commit a conclude of this flow made, empty when none did.
// A commit that git's parentage shows to be this merge's conclude is saved as it is, and no new one is made.
// A failed conclude rolls nothing back, so the record stays for a continue to finish.
// An empty message leaves git the one it prepared for the merge.
func concludeAnswer(concluded string, side ConcludeSideFacts, record MergeRecord, message string) Answer {
	sha := concluded
	if sha == "" {
		adopted, adopt, ask := JudgeConcludeAdoption(side)
		switch {
		case ask != MergeAskNone:
			return Answer{Phase: PhaseUnderLock, Read: []Field{FieldMergeConclude}}
		case !adopt:
			return Answer{
				Actions: []Action{{Kind: ActionMergeConclude, Message: message, Record: &record}},
				Reread:  []Field{FieldMergeConclude},
			}
		}
		sha = adopted
	}
	record.WarpCommitted = sha
	return Answer{Actions: []Action{{Kind: ActionMergeRecordWrite, Record: &record, Ref: sha}}}
}

// finishAnswer returns the next answer that binds the records to the merged code head and then removes the merge record.
func finishAnswer(snapshot Snapshot) Answer {
	facts := snapshot.Merge
	switch {
	case facts.CodeHead == "":
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldMergeCodeHead}}
	case countRun(snapshot, func(a Action) bool { return a.Kind == ActionCorrespondenceCommit }) == 0:
		return Answer{Actions: []Action{
			{Kind: ActionCorrespondenceCommit, SHA: facts.CodeHead},
			{Kind: ActionMergeRecordDelete},
		}}
	}
	return Answer{}
}

// MergeContinueRule returns the next answer of a continue, which concludes a merge whose conflicts are resolved.
// Under the write lock it refuses while a conflict stands.
// It also refuses when the attempt never reached both sides or the checkout lost the recorded merge.
// A merge that git dropped with nothing left to commit is refused too.
// Otherwise it concludes the code side, unless the record says that side needs no commit or already holds one.
func MergeContinueRule(snapshot Snapshot) Answer {
	if lastFailed(snapshot) {
		return Answer{}
	}
	facts := snapshot.Merge
	locked := func(field Field) Answer { return Answer{Phase: PhaseUnderLock, Read: []Field{field}} }

	pair := facts.Locked
	switch {
	case !pair.RecordRead:
		return locked(FieldMergeRecord)
	case pair.Record == nil && !pair.ForeignRead:
		return locked(FieldMergeForeign)
	case pair.Record == nil:
		return Answer{}
	case !facts.ConflictsRead:
		return locked(FieldMergeBothConflicts)
	case conflictStands(facts) && !facts.RemainingRead:
		return locked(FieldMergeRemaining)
	}
	record := *pair.Record
	if _, ask := JudgeRecordedMergeGone(record.CodeSide(facts.Recorded)); ask != MergeAskNone {
		return locked(FieldMergeRecorded)
	}
	if len(continueReasons(facts)) > 0 {
		return Answer{}
	}

	written := countRun(snapshot, func(a Action) bool { return a.Kind == ActionMergeRecordWrite })
	if awaitsConclude(record.WarpOutcome) && record.WarpCommitted == "" && written == 0 {
		dropped, ask := recordedMergeDropped(facts)
		switch {
		case ask != MergeAskNone:
			return locked(FieldMergeRecorded)
		case dropped:
			return Answer{}
		}
		message := facts.Message
		if message == "" {
			message = record.Message
		}
		return concludeAnswer(mergeConcluded(snapshot), record.CodeSide(facts.Conclude), record, message)
	}
	return finishAnswer(snapshot)
}

// recordedMergeDropped reports whether git dropped the recorded merge and left nothing to commit.
// A side that carries an unrecorded conclude commit has not dropped the merge.
// Until that is judged it reports false and asks for nothing.
func recordedMergeDropped(facts MergeFacts) (dropped bool, ask MergeAsk) {
	record := *facts.Locked.Record
	_, adopt, unjudged := JudgeConcludeAdoption(record.CodeSide(facts.Conclude))
	if adopt || unjudged != MergeAskNone {
		return false, MergeAskNone
	}
	return JudgeMergeDropped(record.CodeSide(facts.Recorded))
}

// conflictStands reports whether either side still lists a conflicted path.
func conflictStands(facts MergeFacts) bool {
	return len(facts.CodeConflicts) > 0 || len(facts.RecordsConflicts) > 0
}

// continueReasons returns every reason the facts of a recorded merge give to refuse its continue.
func continueReasons(facts MergeFacts) []string {
	record := *facts.Locked.Record
	var reasons []string
	if conflictStands(facts) {
		reasons = append(reasons, MergeReasonUnresolvedConflicts)
	}
	// A side the attempt never reached has nothing to conclude.
	// Concluding the other one would land half a merge.
	if MergeAttemptIncomplete(record) {
		reasons = append(reasons, MergeReasonAttemptIncomplete)
	}
	// A commit takes whatever merge is live, so one started by hand would be landed and recorded as this one.
	if gone, _ := JudgeRecordedMergeGone(record.CodeSide(facts.Recorded)); gone {
		reasons = append(reasons, MergeReasonRecordedMergeGone)
	}
	return reasons
}

// MergeAbortRule returns the next answer of an abort, which discards a merge,
// resetting the code side to its commit before the merge.
// Under the write lock it refuses when the record holds a conclude commit.
// It also refuses when the code side's head is that commit unrecorded, or for a squash may be.
// The reset would discard that commit along with the conflict resolutions it holds.
// A code side with other commits made since the merge started is never reset:
// the abort removes the merge record alone, or refuses while a git merge is live there.
func MergeAbortRule(snapshot Snapshot) Answer {
	if lastFailed(snapshot) {
		return Answer{}
	}
	facts := snapshot.Merge
	locked := func(field Field) Answer { return Answer{Phase: PhaseUnderLock, Read: []Field{field}} }

	pair := facts.Locked
	switch {
	case !pair.RecordRead:
		return locked(FieldMergeRecord)
	case pair.Record == nil && !pair.ForeignRead:
		return locked(FieldMergeForeign)
	case pair.Record == nil:
		return Answer{}
	}
	record := *pair.Record
	class, ask := JudgeMergeAbort(record.CodeSide(facts.Conclude))
	drop := Action{Kind: ActionMergeRecordDelete}
	switch {
	case ask != MergeAskNone:
		return locked(FieldMergeLanded)
	case class == MergeAbortLanded, countRun(snapshot, func(a Action) bool { return a.Kind == ActionMergeRecordDelete }) > 0:
		return Answer{}
	case class == MergeAbortReset:
		return Answer{Actions: []Action{{Kind: ActionMergeReset, SHA: record.WarpStart}, drop}}
	case !pair.ForeignRead:
		return locked(FieldMergeForeign)
	case !pair.Foreign.codeMidMerge():
		return Answer{Actions: []Action{drop}}
	case !facts.LaterCommitsRead:
		return locked(FieldMergeLaterCommits)
	}
	return Answer{}
}

// abortVerdict returns what an abort of the recorded merge returns.
func abortVerdict(facts MergeFacts) MergeOutcome {
	class, _ := JudgeMergeAbort(facts.Locked.Record.CodeSide(facts.Conclude))
	switch {
	case class == MergeAbortLanded:
		return MergeOutcome{Stop: MergeStopGuard, Reasons: []string{MergeReasonConcludeLanded}}
	case class == MergeAbortMoved && facts.Locked.Foreign.codeMidMerge():
		return MergeOutcome{Stop: MergeStopLaterCommits, Commits: facts.LaterCommits}
	}
	return MergeOutcome{}
}

// MergeStageResolvedRule returns the next answer of a staging call,
// which stages resolved conflict paths, each on the side that lists it.
// No paths ask for nothing.
// It takes no write lock.
// Foreign merge state ends it, so nothing is staged into a merge fabric has no record of.
// A stray path leaves neither side half staged.
func MergeStageResolvedRule(snapshot Snapshot) Answer {
	facts := snapshot.Merge
	if lastFailed(snapshot) || len(facts.Paths) == 0 {
		return Answer{}
	}
	before := func(field Field) Answer { return Answer{Phase: PhasePreLock, Read: []Field{field}} }

	pair := facts.Early
	switch {
	case !pair.RecordRead:
		return before(FieldMergeRecord)
	case pair.Record == nil && !pair.ForeignRead:
		return before(FieldMergeForeign)
	case pair.Record == nil && pair.Foreign.Present():
		return Answer{}
	case !facts.ConflictsRead:
		return before(FieldMergeBothConflicts)
	}
	code, records, _, stray := placeStagedPaths(facts)
	if stray || countRun(snapshot, func(a Action) bool { return a.Kind == ActionStageResolved }) > 0 {
		return Answer{}
	}
	var actions []Action
	if len(code) > 0 {
		actions = append(actions, Action{Kind: ActionStageResolved, Store: StoreCode, Paths: code})
	}
	if len(records) > 0 {
		actions = append(actions, Action{Kind: ActionStageResolved, Store: StoreRecords, Paths: records})
	}
	return Answer{Actions: actions}
}

// placeStagedPaths splits the paths a staging call names by the side that lists each as conflicted.
// found is set with the first path that neither side lists.
func placeStagedPaths(facts MergeFacts) (code, records []string, stray string, found bool) {
	for _, path := range facts.Paths {
		switch {
		case slices.Contains(facts.CodeConflicts, path):
			code = append(code, path)
		case slices.Contains(facts.RecordsConflicts, path):
			records = append(records, path)
		default:
			return nil, nil, path, true
		}
	}
	return code, records, "", false
}

// NotConflictedText says that path is not conflicted, and how a conflicted path is to be spelled.
// It names no side.
func NotConflictedText(path string) string {
	return path + " is not a conflicted path in this merge; pass paths exactly as the conflicts list reported them"
}

// MergeInProgressText says that a recorded merge is in progress, and how and where to end it.
// holder names the pair that holds the merge, empty when that is the pair the refused verb acts on.
func MergeInProgressText(holder string) string {
	if holder == "" {
		return `a merge is in progress; run "lym fabric merge --continue" or "lym fabric merge --abort" first`
	}
	return fmt.Sprintf(`a merge of this pair's branch is in progress in the pair %q; `+
		`run "lym fabric merge --continue" or "lym fabric merge --abort" in that pair's worktree first`, holder)
}

// MergeStageTrackedRule returns the next answer of a staging call,
// which stages every tracked change of the code checkout during a merge.
// With no record there is no merge to stage into.
func MergeStageTrackedRule(snapshot Snapshot) Answer {
	if lastFailed(snapshot) {
		return Answer{}
	}
	pair := snapshot.Merge.Early
	switch {
	case !pair.RecordRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldMergeRecord}}
	case pair.Record == nil && !pair.ForeignRead:
		return Answer{Phase: PhasePreLock, Read: []Field{FieldMergeForeign}}
	case pair.Record == nil, countRun(snapshot, func(a Action) bool { return a.Kind == ActionStageTracked }) > 0:
		return Answer{}
	}
	return Answer{Actions: []Action{{Kind: ActionStageTracked}}}
}

// JudgeMidMerge returns the unfinished merge of a pair from its record, its git merge state and its conflicted paths.
// unified is nil when no side lists a conflict.
// A record wins over foreign-looking state, since a parked merge leaves merge state of its own.
// ok is false for an unmappable path, which leaves the answer undetermined.
func JudgeMidMerge(record *MergeRecord, probes ForeignProbes, unified []string, unmappable bool) (state fabriclayout.MidMergeState, ok bool) {
	if unmappable {
		return fabriclayout.MidMergeState{}, false
	}
	state = fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeNone, Conflicts: []string{}}
	switch {
	case record != nil:
		state.Kind = fabriclayout.MidMergeParked
		state.Verb, state.Source = record.Verb, record.Source
		state.SourceSHA, state.StartSHA = record.WarpSource, record.WarpStart
	case probes.Present():
		state.Kind = fabriclayout.MidMergeForeign
	}
	if unified != nil {
		state.Conflicts = unified
	}
	return state, true
}

// RecordsMidMerge reports whether the records worktree is mid-merge at the git level:
// a live merge head or a conflicted index.
func RecordsMidMerge(mergeHead bool, conflicted []string) bool {
	return mergeHead || len(conflicted) > 0
}

// mergeRecordOf returns the record of the attempt, as it stands before the merge start.
// The records side is written as unmoved from the first write on,
// so a crash never leaves a record that a resume reads as never reaching it.
func mergeRecordOf(facts MergeFacts) MergeRecord {
	return MergeRecord{
		Verb:        facts.Verb,
		Source:      facts.Source,
		Squash:      facts.Squash,
		Message:     facts.Message,
		WarpStart:   facts.CodeStart,
		WarpSource:  facts.CodeSource,
		WeftOutcome: MergeOutcomeAlreadyUpToDate,
		StartedAt:   facts.StartedAt,
	}
}

// mergeRefusal returns the refusal that the facts read so far call for, and whether there is one.
// The guards read before the lock are reported together, so no reason discloses which was read first.
func mergeRefusal(facts MergeFacts) (MergeOutcome, bool) {
	foreign := MergeOutcome{Stop: MergeStopForeign}
	guard := func(dirty []string, reasons ...string) (MergeOutcome, bool) {
		return MergeOutcome{Stop: MergeStopGuard, Reasons: MergeGuardReasons(reasons), DirtyPaths: dirty}, true
	}

	// A recorded merge leaves merge state of its own, which the in-progress reason covers.
	if facts.Early.Record == nil && facts.Early.Foreign.Present() {
		return foreign, true
	}
	if facts.GuardsRead {
		sourceFound := facts.SourceFound
		if facts.ToldSHA != "" {
			sourceFound = facts.ToldResolved
		}
		var reasons []string
		for _, check := range []struct {
			failed bool
			reason string
		}{
			{facts.Early.Record != nil, MergeReasonAlreadyInProgress},
			{len(facts.Early.DirtyPaths) > 0, MergeReasonWorktreeDirty},
			{facts.Detached, MergeReasonDetachedHead},
			{facts.NotSynced, MergeReasonNotSynced},
			{!sourceFound, MergeReasonSourceNotFound},
		} {
			if check.failed {
				reasons = append(reasons, check.reason)
			}
		}
		if len(reasons) > 0 {
			return guard(facts.Early.DirtyPaths, reasons...)
		}
	}
	switch {
	case facts.Locked.Record != nil:
		return guard(nil, MergeReasonAlreadyInProgress)
	case facts.Locked.Foreign.Present():
		return foreign, true
	case len(facts.Locked.DirtyPaths) > 0:
		return guard(facts.Locked.DirtyPaths, MergeReasonWorktreeDirty)
	case facts.SyncClass == SyncDiverged:
		return guard(nil, MergeReasonNotSynced)
	}
	return MergeOutcome{}, false
}

// MergeVerdict returns what the verb of the snapshot returns, once its flow has ended with no failed action.
func MergeVerdict(snapshot Snapshot) MergeOutcome {
	facts := snapshot.Merge
	switch facts.Verb {
	case MergeVerbContinue, MergeVerbAbort, MergeVerbStageResolved, MergeVerbStageTracked:
		return lifecycleVerdict(snapshot)
	}
	if outcome, refused := mergeRefusal(facts); refused {
		return outcome
	}
	if facts.UpToDate != nil && *facts.UpToDate {
		return MergeOutcome{AlreadyUpToDate: true}
	}
	if mergeAttempt(snapshot) == MergeOutcomeConflicted {
		if facts.Verb == fabriclayout.MergeVerbMerge {
			return MergeOutcome{Stop: MergeStopMergeInRequired}
		}
		// Only the code side was read, and a code path is never unmappable.
		conflicts, _ := UnifyConflictPaths(facts.CodeConflicts, facts.RecordsConflicts, facts.AnchorRel, facts.WiredNames, facts.Separator)
		return MergeOutcome{Conflicts: conflicts}
	}
	return recordOutcome(snapshot, MergeRecord{})
}

// recordOutcome returns the outcome of a finished merge from the record written last,
// or from read when none was written.
func recordOutcome(snapshot Snapshot, read MergeRecord) MergeOutcome {
	record := read
	for _, outcome := range snapshot.Outcomes {
		if outcome.Action.Kind == ActionMergeRecordWrite {
			record = *outcome.Action.Record
		}
	}
	return MergeOutcome{AlreadyUpToDate: record.BothSidesAlreadyUpToDate(), Committed: record.LandedConcludeCommit()}
}

// lifecycleVerdict returns what a continue, an abort or a staging call returns.
func lifecycleVerdict(snapshot Snapshot) MergeOutcome {
	facts := snapshot.Merge
	pair := facts.Early
	if facts.Verb == MergeVerbContinue || facts.Verb == MergeVerbAbort {
		pair = facts.Locked
	}
	if pair.RecordRead && pair.Record == nil {
		if pair.Foreign.Present() {
			return MergeOutcome{Stop: MergeStopForeign}
		}
		// A resolved staging with no merge ends on its first stray path instead.
		if facts.Verb != MergeVerbStageResolved {
			return MergeOutcome{Stop: MergeStopNoMerge}
		}
	}
	switch facts.Verb {
	case MergeVerbContinue:
		if reasons := continueReasons(facts); len(reasons) > 0 {
			return MergeOutcome{Stop: MergeStopGuard, Reasons: MergeGuardReasons(reasons), Conflicts: facts.Remaining}
		}
		if dropped, _ := recordedMergeDropped(facts); dropped {
			return MergeOutcome{Stop: MergeStopDropped}
		}
		return recordOutcome(snapshot, *pair.Record)
	case MergeVerbAbort:
		return abortVerdict(facts)
	case MergeVerbStageResolved:
		if _, _, stray, found := placeStagedPaths(facts); found {
			return MergeOutcome{Stop: MergeStopNotConflicted, Path: stray}
		}
	}
	return MergeOutcome{}
}
