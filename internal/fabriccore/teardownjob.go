// teardownjob.go holds the job of a teardown's remote steps and the rules that word a step that failed.
// They name the failed steps, compose the notice of them and give what finishes a pending teardown.
// It also holds the rule that settles the pending record of a pair of which nothing remains.

package fabriccore

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// TeardownKind is the kind of a remote teardown job, a closed set.
type TeardownKind string

// The kinds of remote teardown job.
const (
	TeardownKindRemove  TeardownKind = "remove"
	TeardownKindCleanup TeardownKind = "cleanup"
	TeardownKindDiscard TeardownKind = "discard"
)

// TeardownJob is the remote half of one teardown command, run under the slug's teardown lock.
type TeardownJob struct {
	Kind TeardownKind `json:"kind"`
	Slug string       `json:"slug"`
	// Worktree is the warp worktree the command ran from, the location every step runs from.
	Worktree string `json:"worktree"`
	// WeftBranch is the pair's records branch as the command read it from the pair;
	// since the pair's worktrees are gone when the job runs.
	WeftBranch string `json:"weft_branch,omitempty"`
	// WeftTip is the local weft tip the command tagged before it deleted the branch.
	// It is empty when no local branch was left,
	// and origin's tip is then read instead.
	WeftTip string `json:"weft_tip,omitempty"`
	// OriginOnlyTip is the tip a sweep listed for a records branch that only origin holds, empty for any other job.
	// A branch origin moved off that tip is another process's, so the job neither archives nor deletes it.
	OriginOnlyTip string `json:"origin_only_tip,omitempty"`
	// RecordsHold is the records commit no push may carry, read before the removal; empty when none is held.
	// Neither the records branch nor an archive tag pushed to origin reaches it.
	RecordsHold string `json:"records_hold,omitempty"`
	// DeleteWeftOnOrigin asks for the weft branch's delete on origin, leased on the origin tip the archive read.
	DeleteWeftOnOrigin bool `json:"delete_weft_on_origin,omitempty"`
	// WarpBranch is the pair's task branch as the command read it from the pair;
	// since the pair's worktrees are gone when the job runs.
	WarpBranch string `json:"warp_branch,omitempty"`
	// ParentBranch is the pair's recorded parent, which gates the task branch's delete on origin.
	ParentBranch string `json:"parent_branch,omitempty"`
	// LandsByAncestry marks a pair whose work is its history,
	// so a parent holding an equal tree does not count as holding the work.
	LandsByAncestry    bool `json:"lands_by_ancestry,omitempty"`
	DeleteTaskOnOrigin bool `json:"delete_task_on_origin,omitempty"`
	// DiscardFollows marks a job after which the slug's task branch is discarded.
	// DeleteTaskOnOrigin then deletes only a tip ParentBranch contains, and the discard archives any other.
	DiscardFollows bool `json:"discard_follows,omitempty"`
	// TaskTip is the local task tip a discard tagged and deleted, empty when no local task branch existed.
	TaskTip string `json:"task_tip,omitempty"`
	// Rerun is the command whose re-run retries a discard or a removal, empty when its caller named none.
	Rerun string `json:"rerun,omitempty"`
	// Then is the job run next under the same lock, nil for none.
	// A removal of a pair a checkout left on another branch sets it to the job of the slug's own branches.
	Then *TeardownJob `json:"then,omitempty"`
	// DiscardTask asks for the archive and delete of the slug's task branch, locally and on origin, landed or not.
	// The discard runs under the same lock once the job and its follow-up ran with no failure that stopped them.
	DiscardTask bool `json:"discard_task,omitempty"`
	// ExemptPause is set when the command that wrote the job runs exempt from every pause;
	// the job's remote steps then pass under a pause, as the command's own did.
	ExemptPause bool `json:"exempt_pause,omitempty"`
}

// TeardownOutcome holds what the remote steps of a job reported.
// An empty error text means that step did not fail.
type TeardownOutcome struct {
	// ArchiveError is the failure that stopped the steps.
	ArchiveError string
	// RecordsRootError is the failure to find the records repository after the archive succeeded.
	RecordsRootError string
	// LocalTag is the archive tag at the records branch's tip, and OriginTag the one at a differing origin tip.
	LocalTag  string
	OriginTag string
	// KeptOnOrigin says the records branch lives only on origin and was not asked to be deleted.
	KeptOnOrigin string
	// WeftRemoteDeleted reports that the records branch was deleted on origin.
	WeftRemoteDeleted bool
	// WeftRemoteKeptReason is why origin's moved records branch was left in place.
	WeftRemoteKeptReason string
	// WeftRemoteError is the failure of the records branch's delete on origin.
	WeftRemoteError string
	// TaskDeleted reports that the task branch was deleted on origin.
	TaskDeleted bool
	// TaskKept is why the task branch on origin was left in place.
	TaskKept string
	// TaskFailed marks TaskKept as a failed lookup, fetch or delete, not a refusal or a moved tip.
	TaskFailed bool
	// TaskDiscardError is the failure of the task branch's discard the job's DiscardTask asked for.
	TaskDiscardError string
}

// TeardownStepFailure is one failed remote step of a teardown job and the way forward that settles it.
type TeardownStepFailure struct {
	Operation  string
	Reason     string
	WayForward string
}

// ArchiveTagPush is the hand push of one archive tag from a store to origin.
type ArchiveTagPush struct {
	// Dir is the store the push runs in.
	Dir string
	// Tag is the local tag's name.
	Tag string
	// Destination is the ref the tag has on origin.
	Destination string
	// Remote is the name of the origin remote.
	Remote string
}

// followedByHandPush returns wayForward followed by the hand push p as its fallback, or wayForward alone when p is nil.
// The push spells its destination out: a push with no destination bypasses a records store's push refspec,
// and a one-repository hub keeps the code store's archive tags under their own prefix.
func (p *ArchiveTagPush) followedByHandPush(wayForward string) string {
	if p == nil {
		return wayForward
	}
	return fmt.Sprintf("%s; when origin still lacks the archive tag %s after that, push it with %s",
		wayForward, p.Tag, fabriclayout.HandPush(p.Dir, fmt.Sprintf("%s refs/tags/%s:%s", p.Remote, p.Tag, p.Destination)))
}

// discardRerunWayForward returns the re-run that retries the remote steps of a discard job: the command the job names.
// A job that names none, as one an earlier binary wrote, gets that command described.
func discardRerunWayForward(job TeardownJob) string {
	if job.Rerun == "" {
		return "run the command that discarded the task branch again"
	}
	return fmt.Sprintf("run `%s` again", job.Rerun)
}

// UnknownKindWayForward returns the way forward for a remote teardown of slug whose job kind is not known:
// the re-run of each command that starts one.
func UnknownKindWayForward(slug string) string {
	return fmt.Sprintf("run `lym fabric remove %s --remote` again, `lym fabric cleanup --apply --remote` when a cleanup sweep started it, or the command that discarded the task branch when a discard started it", slug)
}

// rerunWayForward returns the re-run that retries the remote steps of job:
// the cleanup sweep for a cleanup job, the command a removal job names, else the removal of its slug.
// It serves a step that leaves its branch on origin, which is what lets the re-run find the pair.
func rerunWayForward(job TeardownJob) string {
	switch {
	case job.Kind == TeardownKindCleanup:
		return "run `lym fabric cleanup --apply --remote` again"
	case job.Rerun != "":
		return fmt.Sprintf("run `%s` again", job.Rerun)
	}
	return fmt.Sprintf("run `lym fabric remove %s --remote` again", job.Slug)
}

// FailedTeardownSteps returns every failed remote step of job's outcome, in the order the steps ran.
// A step that stopped the job leaves the later steps unrun, so their outcome fields are empty.
// push is the hand push of the tip job tagged locally, the fallback after the re-run of the failed archive.
// It is nil when job carries no such tip or its store cannot be named,
// and the way forward is then the re-run alone.
func FailedTeardownSteps(job TeardownJob, out TeardownOutcome, push *ArchiveTagPush) []TeardownStepFailure {
	var failures []TeardownStepFailure
	switch {
	case out.ArchiveError != "" && job.Kind == TeardownKindDiscard:
		failures = append(failures, TeardownStepFailure{"the archive and origin delete of its task branch", out.ArchiveError, push.followedByHandPush(discardRerunWayForward(job))})
	case out.RecordsRootError != "":
		failures = append(failures, TeardownStepFailure{"the lookup of its records repository", out.RecordsRootError, rerunWayForward(job)})
	case out.ArchiveError != "":
		failures = append(failures, TeardownStepFailure{"the archive of its records", out.ArchiveError, push.followedByHandPush(rerunWayForward(job))})
	}
	if out.WeftRemoteError != "" {
		failures = append(failures, TeardownStepFailure{"the delete of its records branch on origin", out.WeftRemoteError, rerunWayForward(job)})
	}
	if out.TaskFailed {
		failures = append(failures, TeardownStepFailure{"the delete of its task branch on origin", out.TaskKept, rerunWayForward(job)})
	}
	if out.TaskDiscardError != "" {
		failures = append(failures, TeardownStepFailure{"the discard of its task branch", out.TaskDiscardError, discardRerunWayForward(job)})
	}
	return failures
}

// TeardownNotice returns the one notice line of the failed remote steps of slug's teardown.
func TeardownNotice(slug string, failures []TeardownStepFailure) string {
	clauses := make([]string, len(failures))
	for i, failure := range failures {
		clauses[i] = fmt.Sprintf("at %s: %s; way forward: %s", failure.Operation, failure.Reason, failure.WayForward)
	}
	return fmt.Sprintf("the remote teardown of %s failed %s", slug, strings.Join(clauses, "; and "))
}

// TeardownWayForwards returns the ways forward of the failed steps, each once and in step order.
func TeardownWayForwards(failures []TeardownStepFailure) string {
	var steps []string
	for _, failure := range failures {
		if !slices.Contains(steps, failure.WayForward) {
			steps = append(steps, failure.WayForward)
		}
	}
	return strings.Join(steps, "; and ")
}

// PendingTeardownOf returns the pending record of job, handed over at handedAt.
// The record keeps the tips job and its follow-up tagged locally, and job's re-run.
func PendingTeardownOf(job TeardownJob, handedAt time.Time) fabriclayout.PendingTeardown {
	record := fabriclayout.PendingTeardown{
		Slug: job.Slug, Kind: string(job.Kind), HandedAt: handedAt.UTC(), Worktree: job.Worktree,
		WeftTip: job.WeftTip, TaskTip: job.TaskTip, Rerun: job.Rerun,
	}
	// One tag holds a tip both jobs name, so it is kept once.
	if job.Then != nil && job.Then.WeftTip != job.WeftTip {
		record.ThenWeftTip = job.Then.WeftTip
	}
	return record
}

// The fields the settle of a gone pair reads.
const (
	// FieldSettleRecord is whether the pair has a pending record, and where.
	FieldSettleRecord Field = "settle_record"
	// FieldSettle is what is left of the pair, locally and on origin.
	FieldSettle Field = "settle"
)

// SettleFacts is what is read for settling the pending teardown of one pair.
type SettleFacts struct {
	Slug string
	// TaskPath is where the pair's task worktree sits.
	TaskPath string
	// RecordPath is the pending record's file, and RecordPresent that it exists.
	RecordPath    string
	RecordPresent bool
	Pair          PairFacts
	// OnOrigin is the branch name origin holds the pair under, empty for none.
	OnOrigin string
}

// SettleGonePair returns the next answer of the rule that drops the pending record of a pair gone locally and on origin.
// A slug with no record takes no lock,
// and a pair with any part left keeps its record.
// The unfinished teardown of a gone pair may hold archive tags on this machine alone.
// The slug's owed tags are therefore pushed before the record is cleared, so a failed push keeps it.
func SettleGonePair(snapshot Snapshot) Answer {
	facts := snapshot.Settle
	switch {
	case !slices.Contains(snapshot.Phases, PhasePreLock):
		return Answer{Phase: PhasePreLock, Read: []Field{FieldSettleRecord}}
	case !facts.RecordPresent:
		return Answer{}
	case !slices.Contains(snapshot.Phases, PhaseUnderLock):
		return Answer{Phase: PhaseUnderLock, Read: []Field{FieldSettle}}
	case len(snapshot.Outcomes) > 0 || facts.Pair.Remains() || facts.OnOrigin != "":
		return Answer{}
	}
	// The job reads both stores, since the record does not say which tags its teardown pushed.
	job := TeardownJob{Kind: TeardownKindRemove, Slug: facts.Slug, DeleteTaskOnOrigin: true}
	return Answer{Actions: []Action{
		{Kind: ActionSeamCall, Seam: SeamOwedTagPushes, Job: &job},
		{Kind: ActionPendingClear, Path: facts.RecordPath},
	}}
}

// SettleResult returns the result of a settle and reports whether the record was dropped.
// A stray path is a path at the pair's task worktree location that is no worktree.
func SettleResult(snapshot Snapshot) (fabriclayout.RemoveResult, bool) {
	cleared := slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool {
		return outcome.Action.Kind == ActionPendingClear && outcome.Class == OutcomeDone
	})
	if !cleared {
		return fabriclayout.RemoveResult{}, false
	}
	facts := snapshot.Settle
	res := fabriclayout.RemoveResult{Slug: facts.Slug, Steps: []string{fabriclayout.RemoveStepPendingTeardown}}
	if facts.Pair.StrayPath {
		res.StrayPath = facts.TaskPath
	}
	return res, true
}

// PendingWayForward returns what finishes the remote teardown record names.
// It serves a record that holds no way forward of a failed step.
// A tip the record carries may be tagged on this machine alone.
// The hand pushes of those tips' archive tags, given as pushes, therefore follow the re-run as fallbacks, in order.
// A nil push adds nothing, and with none the re-run is named alone.
func PendingWayForward(record fabriclayout.PendingTeardown, pushes ...*ArchiveTagPush) string {
	job := TeardownJob{Kind: TeardownKind(record.Kind), Slug: record.Slug, Rerun: record.Rerun}
	var wayForward string
	switch job.Kind {
	case TeardownKindRemove, TeardownKindCleanup:
		wayForward = rerunWayForward(job)
	case TeardownKindDiscard:
		wayForward = discardRerunWayForward(job)
	default:
		return UnknownKindWayForward(record.Slug)
	}
	for _, push := range pushes {
		wayForward = push.followedByHandPush(wayForward)
	}
	return wayForward
}
