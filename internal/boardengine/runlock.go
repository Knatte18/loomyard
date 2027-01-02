// runlock.go holds the run-status form and the lock that keeps a run-held board entry's scope fixed.

package boardengine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// runStatusSeparator joins the FSM state, the producer and the shown detail in a run status.
const runStatusSeparator = " · "

// RunStatus composes the status of a board entry held by a run: the run's FSM state and the producer it stands at.
// The state half is display only; every decision reads the producer half.
func RunStatus(state, producer string) string {
	return state + runStatusSeparator + producer
}

// RunStatusShowing composes a run status that shows detail after the producer: `<state> · <producer> · <detail>`.
// The detail is display only, and an empty detail composes the status RunStatus does.
func RunStatusShowing(state, producer, detail string) string {
	if detail == "" {
		return RunStatus(state, producer)
	}
	return RunStatus(state, producer) + runStatusSeparator + detail
}

// IsRunStatus reports whether status is a run status: non-nil, with non-empty state and producer fields around ` · `.
// Any other status, including nil, empty, `done` and a hand-set word, is not a run status.
func IsRunStatus(status *string) bool {
	_, ok := RunStatusProducer(status)
	return ok
}

// RunStatusState returns the state field of a run status.
// It returns false for any other status.
func RunStatusState(status *string) (string, bool) {
	if _, ok := RunStatusProducer(status); !ok {
		return "", false
	}
	state, _, _ := strings.Cut(*status, runStatusSeparator)
	return state, true
}

// RunStatusProducer returns the producer field of a run status.
// The detail a status may show after the producer is not part of it.
// It returns false for any other status.
func RunStatusProducer(status *string) (string, bool) {
	if status == nil {
		return "", false
	}
	state, rest, found := strings.Cut(*status, runStatusSeparator)
	producer, _, _ := strings.Cut(rest, runStatusSeparator)
	if !found || state == "" || producer == "" {
		return "", false
	}
	return producer, true
}

// holdFreeProducers are the producer rows at which a beam project's run holds nothing of its entry.
// A halt at any of them holds nothing either.
var holdFreeProducers = []string{"Worktree-Create", "Preflight", "Record-Write", "Beam-Up", "Beam-Await"}

// recordFreeProducers are the producer rows at which a beam project's run has not yet begun its project record.
var recordFreeProducers = []string{"Worktree-Create", "Preflight"}

// RunHolds reports whether the run recorded in `task`'s status holds the entry.
// A holding run keeps the entry's members from joining, forking from or running inside it.
// Its scope fields take no edit.
// It is true for every entry with a run status, except a beam project whose producer is one of `holdFreeProducers`.
func RunHolds(task Task) bool {
	producer, ok := RunStatusProducer(task.Status)
	if !ok {
		return false
	}
	return !(task.Kind == KindProject && task.Beam && slices.Contains(holdFreeProducers, producer))
}

// ProjectRecordHeld reports whether task is a beam project whose run has begun its project record.
// Its scope then changes only through that record,
// and its body takes a correction of its wording from the operator or an orch alone.
// It is true for a beam project whose run status has a producer outside `recordFreeProducers`, whatever the state.
// A run sent back to Preflight with a goto lifts it,
// and a body edit made then never reaches the record, since Record-Write keeps the record it finds.
// Only the task's own fields decide the result.
func ProjectRecordHeld(task Task) bool {
	producer, ok := RunStatusProducer(task.Status)
	return ok && task.Kind == KindProject && task.Beam && !slices.Contains(recordFreeProducers, producer)
}

// ErrRunLocked matches, through errors.Is, a write refused because a run has the entry:
// one that would change the scope of an entry the run holds, or set the entry to draft.
var ErrRunLocked = errors.New("board entry is held by a run")

// RunLockedError is the refusal of a write that changes a run-held entry's scope.
type RunLockedError struct {
	Slug   string
	Status string
}

// Error names the entry and its status, and what to do next.
func (e *RunLockedError) Error() string {
	return fmt.Sprintf("entry %q is held by a run (status %q) and takes no scope edits: "+
		"record the new finding as a note of its own with `lym board upsert` and \"kind\":\"note\"; "+
		"to unlock, run `lym batten status %s` from the hub's prime worktree, "+
		"and to abandon the run end it with `lym batten cancel %s` from the prime, "+
		"which ends its processes, keeps its record with the cancel's finish (`--remove` deletes it with the pair) and clears this status",
		e.Slug, e.Status, e.Slug, e.Slug)
}

// Is matches ErrRunLocked.
func (e *RunLockedError) Is(target error) bool {
	return target == ErrRunLocked
}

// BeamRunLockedError is the refusal of a write that removes a beam project whose run holds nothing of it, or changes its project, kind, recipe or beam.
type BeamRunLockedError struct {
	Slug   string
	Status string
}

// Error names the entry and its status, and what to do next.
func (e *BeamRunLockedError) Error() string {
	return fmt.Sprintf("beam project %q has a run (status %q) and cannot be removed, or have its project, kind, recipe or beam changed, while it stands: "+
		"end the run first with `lym batten cancel %s` from the hub's prime worktree",
		e.Slug, e.Status, e.Slug)
}

// Is matches ErrRunLocked.
func (e *BeamRunLockedError) Is(target error) bool {
	return target == ErrRunLocked
}

// ProjectRecordLockedError is the refusal of a write that changes the body of a beam project whose run holds its project record.
type ProjectRecordLockedError struct {
	Slug   string
	Status string
}

// Error names the entry and its status, and what to do next.
func (e *ProjectRecordLockedError) Error() string {
	return fmt.Sprintf("beam project %q has a project record (status %q), so this edit of its body is refused: "+
		"record a scope change with `lym loom decision add %s` from the orch that drives the beam, "+
		"which appends it to the project record and tells the live agents of every member run under the beam; "+
		"a correction of the body's wording that leaves its scope as it is goes through the operator or an orch, who make it with `lym board upsert`",
		e.Slug, e.Status, e.Slug)
}

// Is matches ErrRunLocked.
func (e *ProjectRecordLockedError) Is(target error) bool {
	return target == ErrRunLocked
}

// RunDraftError is the refusal of a write that sets an entry that has a run to draft.
// Status is empty for an entry whose status was cleared.
type RunDraftError struct {
	Slug   string
	Status string
}

// Error names the entry, its status, the pause that holds the run once its pair exists,
// and the batten cancel that ends it at any row.
// For an entry with no run status it also names the draft to set again after that cancel.
// For a done entry it names instead the batten run that finishes the run.
func (e *RunDraftError) Error() string {
	if IsDoneStatus(&e.Status) {
		return fmt.Sprintf("entry %q is done and its run has not ended, so it is not set to draft: "+
			"let the run finish, resuming it with `lym batten run %s` from the hub's prime worktree if it stopped, "+
			"then set it to draft again", e.Slug, e.Slug)
	}
	shown := fmt.Sprintf("status %q", e.Status)
	if e.Status == "" {
		shown = "no board status"
	}
	// The cancel writes a draft only over a run status.
	cancelLeaves := "which leaves the entry a draft"
	if !IsRunStatus(&e.Status) {
		cancelLeaves = "which leaves the entry's status as it is, so set the entry to draft again once the cancel is done"
	}
	return fmt.Sprintf("entry %q has a run (%s), which a draft status would not stop, so it is not set to draft: "+
		"to hold the run, pause it with `lym tender pause %s --hold \"<reason>\"`, which needs the run's pair, "+
		"so a run still at Worktree-Create takes it only once the pair is made; "+
		"to end the run at any row, run `lym batten cancel %s` from the hub's prime worktree, %s",
		e.Slug, shown, e.Slug, e.Slug, cancelLeaves)
}

// Is matches ErrRunLocked.
func (e *RunDraftError) Is(target error) bool {
	return target == ErrRunLocked
}

// checkRunDrafts refuses, with a RunDraftError, the first entry that the write turns into a draft while it has a run.
// It has one when its loaded status is a run status or runUnfinished reports one for its slug;
// a nil runUnfinished reports none.
func checkRunDrafts(loaded, after []Task, runUnfinished func(slug string) bool) error {
	undrafted := make(map[string]Task)
	for _, task := range loaded {
		if !isDraft(task) {
			undrafted[task.Slug] = task
		}
	}
	for _, task := range after {
		before, found := undrafted[task.Slug]
		if !found || !isDraft(task) {
			continue
		}
		if IsRunStatus(before.Status) || (runUnfinished != nil && runUnfinished(task.Slug)) {
			status := ""
			if before.Status != nil {
				status = *before.Status
			}
			return &RunDraftError{Slug: task.Slug, Status: status}
		}
	}
	return nil
}

// checkRunLocks judges each run-status entry of loaded by its net change to after.
// An entry a run holds is refused when it is absent from after, or when any field but Status differs;
// Unknown is never compared, since this binary cannot change a kept key.
// A held entry whose net change turns it into a Sketch, as the vocabulary's type labels judge it, passes.
// It passes only when its status is cleared and it makes no other scope change.
// That change ends its Discussion-only run; a title, body or other scope change alongside it is refused.
// A net change that turns a held entry into a dossier passes on the same terms, with its body free to change.
// A beam project whose run holds nothing is refused only when it is absent from after.
// It is refused with a BeamRunLockedError also when its project, kind, recipe or beam differs.
// Its body change is refused with a ProjectRecordLockedError once ProjectRecordHeld accepts it;
// that refusal is skipped when correctsBody is set.
// correctsBody is set for a writer that may correct such a body's wording: the operator or an orch.
// A dependency on a done entry that the same write removes does not count as a change, so prune passes.
// A running or done action takes no change of its script, its dependencies or its holds, and a running one no removal.
// A change of its wait on a slug, or its hold of one, that ownWait accepts does not count; a nil ownWait accepts none.
// It returns the first refusal in loaded order.
func checkRunLocks(loaded, after []Task, vocab Vocabulary, correctsBody bool, ownWait func(slug string) bool) error {
	if err := checkActionLocks(loaded, after, ownWait); err != nil {
		return err
	}
	afterBySlug := make(map[string]Task, len(after))
	for _, task := range after {
		afterBySlug[task.Slug] = task
	}
	removedDone := removedDoneSlugs(loaded, after)

	for _, before := range loaded {
		if !IsRunStatus(before.Status) {
			continue
		}
		now, kept := afterBySlug[before.Slug]
		if RunHolds(before) {
			if kept && (endsAsSketch(before, now, vocab, removedDone) || endsAsDossier(before, now, vocab, removedDone)) {
				continue
			}
			if !kept || scopeChanged(before, now, removedDone) {
				return &RunLockedError{Slug: before.Slug, Status: *before.Status}
			}
			continue
		}
		if !kept || before.Project != now.Project || before.Kind != now.Kind || before.Recipe != now.Recipe || before.Beam != now.Beam {
			return &BeamRunLockedError{Slug: before.Slug, Status: *before.Status}
		}
		if !correctsBody && ProjectRecordHeld(before) && before.Body != now.Body {
			return &ProjectRecordLockedError{Slug: before.Slug, Status: *before.Status}
		}
	}
	return nil
}

// removedDoneSlugs is the set of done entries of loaded that after no longer holds.
func removedDoneSlugs(loaded, after []Task) map[string]bool {
	kept := make(map[string]bool, len(after))
	for _, task := range after {
		kept[task.Slug] = true
	}
	removedDone := make(map[string]bool)
	for _, task := range loaded {
		if !kept[task.Slug] && isDone(task) {
			removedDone[task.Slug] = true
		}
	}
	return removedDone
}

// scopeChanged reports whether any field but Status, Created, Revised and Released differs between before and now.
// A release stamp places a task in its queue and is no scope, so a queue move revises nothing.
// Slices compare element-wise with nil equal to empty;
// before's DependsOn, Holds and Order are first stripped of the slugs in removedDone.
// Project, Order and Beam are compared, so a held entry takes no membership or beam change.
// Front and OnLand are compared as Kind is: they never change after the filing,
// and a run-held entry takes no change to them.
// RunSettings, Profile, Account, Lane, OwnerMachine, Discussed and Touches are never compared.
// Nor are RecordBodySHA256, AheadOf, Parked, MotifReason, OperatorRelease and the facts of an action's last run.
// Nor are OperatorReleaseCommit, ActionRunnerDeaths and LeanQuotes.
// Nor are Evaluation, Budget, EndPullRequest, GoalNeed and the facts of an approved goal.
// Nor are Followup, FollowupWritten, FollowupStub, FollowupOff, Dossiers and FormerHandles.
// A change to any of these fields is no scope change, so a run-held entry takes it.
// Unknown is never compared either, since this binary cannot change a kept key.
func scopeChanged(before, now Task, removedDone map[string]bool) bool {
	kept := func(slugs []string) []string {
		return slices.DeleteFunc(slices.Clone(slugs), func(slug string) bool { return removedDone[slug] })
	}
	return before.Title != now.Title ||
		before.Kind != now.Kind ||
		before.Recipe != now.Recipe ||
		before.Priority != now.Priority ||
		before.Isolated != now.Isolated ||
		before.Brief != now.Brief ||
		before.Body != now.Body ||
		before.ShortName != now.ShortName ||
		before.Project != now.Project ||
		before.Beam != now.Beam ||
		before.Front != now.Front ||
		before.OnLand != now.OnLand ||
		before.OriginBranch != now.OriginBranch ||
		before.ReviewPullRequest != now.ReviewPullRequest ||
		before.Script != now.Script ||
		!slices.Equal(kept(before.Holds), now.Holds) ||
		!slices.Equal(kept(before.Order), now.Order) ||
		!slices.Equal(before.Labels, now.Labels) ||
		!slices.Equal(before.Issues, now.Issues) ||
		!slices.Equal(kept(before.DependsOn), now.DependsOn)
}

// cloneSettings returns a deep copy of a run settings map, nil for nil.
func cloneSettings(settings map[string]any) map[string]any {
	if settings == nil {
		return nil
	}
	cloned := make(map[string]any, len(settings))
	for key, value := range settings {
		cloned[key] = cloneSettingsValue(value)
	}
	return cloned
}

// cloneSettingsValue returns a deep copy of the maps and lists a decoded JSON value holds.
func cloneSettingsValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneSettings(typed)
	case []any:
		cloned := make([]any, len(typed))
		for i, element := range typed {
			cloned[i] = cloneSettingsValue(element)
		}
		return cloned
	default:
		return value
	}
}

// cloneTasks copies tasks with their slice, map and status fields duplicated,
// so a later mutation of the store cannot alias the copy.
func cloneTasks(tasks []Task) []Task {
	cloned := make([]Task, len(tasks))
	for i, task := range tasks {
		task.FormerHandles = slices.Clone(task.FormerHandles)
		task.Labels = slices.Clone(task.Labels)
		task.Issues = slices.Clone(task.Issues)
		task.DependsOn = slices.Clone(task.DependsOn)
		task.Touches = slices.Clone(task.Touches)
		task.LeanQuotes = slices.Clone(task.LeanQuotes)
		task.Dossiers = slices.Clone(task.Dossiers)
		task.Order = slices.Clone(task.Order)
		task.AheadOf = slices.Clone(task.AheadOf)
		task.Holds = slices.Clone(task.Holds)
		task.Budget = cloneBudget(task.Budget)
		task.GoalRuns = slices.Clone(task.GoalRuns)
		task.GoalAccepted = slices.Clone(task.GoalAccepted)
		task.GoalEvaluations = slices.Clone(task.GoalEvaluations)
		task.GoalIdle = slices.Clone(task.GoalIdle)
		task.GoalPolish = clonePolish(task.GoalPolish)
		task.RunSettings = cloneSettings(task.RunSettings)
		task.Unknown = maps.Clone(task.Unknown)
		if task.Status != nil {
			status := *task.Status
			task.Status = &status
		}
		cloned[i] = task
	}
	return cloned
}
