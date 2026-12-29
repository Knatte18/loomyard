// goalbudget.go holds the budget of a project's approved goal: its limits and what is used of them.
// It also answers which entries the approval covers.
// It refuses a run start once a limit is reached, and while a step of the operator's holds the project.

package boardengine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// GoalBudget is the limits a project's goal is worked under, each above zero.
type GoalBudget struct {
	// Hours counts from the approval of the goal the time in which the work could go on.
	Hours int `json:"hours"`
	// Runs is the number of run starts, evaluations included.
	Runs int `json:"runs"`
	// Evaluations is the number of starts of tasks marked as evaluations.
	Evaluations int `json:"evaluations"`
	// EvaluationsWithoutProgress is the number of evaluations in a row without progress that stops the work.
	// Zero means defaultEvaluationsWithoutProgress.
	EvaluationsWithoutProgress int `json:"evaluations_without_progress,omitempty"`
}

// defaultEvaluationsWithoutProgress is the limit of a budget that sets none on the evaluations without progress.
const defaultEvaluationsWithoutProgress = 2

// stallLimit returns the number of evaluations in a row without progress that stops the work under project's goal.
func (t Task) stallLimit() int {
	if t.Budget == nil || t.Budget.EvaluationsWithoutProgress == 0 {
		return defaultEvaluationsWithoutProgress
	}
	return t.Budget.EvaluationsWithoutProgress
}

// GoalRun is one start of a task's run under an approved goal.
type GoalRun struct {
	// Slug is the task's slug at the start.
	Slug string    `json:"slug"`
	At   time.Time `json:"at"`
	// Evaluation marks the start of an evaluation of the goal.
	Evaluation bool `json:"evaluation,omitempty"`
	// Landed marks the start of a merge of the parent whose task is done.
	Landed bool `json:"landed,omitempty"`
}

// GoalUse is what is used of a budget since the approval, in whole hours.
type GoalUse struct {
	Hours       int `json:"hours"`
	Runs        int `json:"runs"`
	Evaluations int `json:"evaluations"`
}

// ReachedLimit is one limit of a budget that is used up, or that of the evaluations in a row without progress.
type ReachedLimit struct {
	// Name is the limit's key in the budget, or stalledLimitName.
	Name        string
	Used, Limit int
}

// ReachedText renders reached as text, such as `runs 30 of 30, evaluations 5 of 5`, empty for none.
func ReachedText(reached []ReachedLimit) string {
	parts := make([]string, len(reached))
	for i, limit := range reached {
		parts[i] = fmt.Sprintf("%s %d of %d", limit.Name, limit.Used, limit.Limit)
	}
	return strings.Join(parts, ", ")
}

// GoalStands reports whether the entry is a project whose goal is approved and that is not done.
func (t Task) GoalStands() bool {
	return t.Kind == KindProject && !t.GoalApproved.IsZero() && !isDone(t)
}

// GoalUseAt returns what project, whose goal is approved, has used of its budget at now.
// The hours of a done project are those it had used when it was done.
func GoalUseAt(project Task, now time.Time) GoalUse {
	use := GoalUse{Hours: int(workedTime(project, now) / time.Hour)}
	for _, run := range project.GoalRuns {
		// A merge of two machines' boards can bring back a start from before the approval.
		if run.At.Before(project.GoalApproved) {
			continue
		}
		use.Runs++
		if run.Evaluation {
			use.Evaluations++
		}
	}
	return use
}

// ReachedLimits returns the limits of its budget project has reached at now, none while its goal is not approved.
func ReachedLimits(project Task, now time.Time) []ReachedLimit {
	if !project.GoalStands() {
		return nil
	}
	return UsedUpLimits(project, now)
}

// UsedUpLimits returns the limits of its budget that project, whose goal is approved, has used up at now, done or not.
// The latest evaluations in a row without progress stop the work as a used-up limit does, so they are one too.
func UsedUpLimits(project Task, now time.Time) []ReachedLimit {
	budget := GoalBudget{}
	if project.Budget != nil {
		budget = *project.Budget
	}
	use := GoalUseAt(project, now)
	limits := []ReachedLimit{
		{"hours", use.Hours, budget.Hours}, {"runs", use.Runs, budget.Runs}, {"evaluations", use.Evaluations, budget.Evaluations},
	}
	limits = slices.DeleteFunc(limits, func(limit ReachedLimit) bool { return limit.Used < limit.Limit })
	if standing, err := StandingOf(project); err == nil && standing.Stalled {
		limits = append(limits, ReachedLimit{stalledLimitName, standing.WithoutProgress, project.stallLimit()})
	}
	return limits
}

// LimitsReachedAtEnd returns the limits project, whose goal is approved, is to be reported as having reached at now.
// For a project that is not done they are those used up at now.
// For a done one with a recorded end they leave out the run starts counted after it.
// Those starts still count against what its budget lets start.
func LimitsReachedAtEnd(project Task, now time.Time) []ReachedLimit {
	if end, ended := openStretch(project.GoalIdle); ended && isDone(project) {
		project.GoalRuns = slices.DeleteFunc(slices.Clone(project.GoalRuns), func(run GoalRun) bool { return run.At.After(end.From) })
	}
	return UsedUpLimits(project, now)
}

// Goals answers which approved goal each entry of one board reading stands under.
type Goals struct {
	bySlug map[string]Task
	// foreign is the record that judges each dependency on another hub's entry.
	// An empty one counts each pending.
	foreign ForeignRecord
}

// dependencies returns the judge of the dependencies among the entries.
func (g Goals) dependencies() Dependencies {
	return NewDependencies(slices.Collect(maps.Values(g.bySlug))).WithForeign(g.foreign)
}

// NewGoals returns the goals of tasks, read as they stand.
// Every dependency on another hub's entry counts as pending until `WithForeign` gives the record of those entries.
func NewGoals(tasks []Task) Goals {
	return Goals{bySlug: tasksBySlug(tasks)}
}

// WithForeign returns g judging each dependency on another hub's entry by record.
func (g Goals) WithForeign(record ForeignRecord) Goals {
	g.foreign = record
	return g
}

// goals returns the goals of the store's entries.
func (s *Store) goals() Goals {
	return NewGoals(s.tasks).WithForeign(s.foreign)
}

// Of returns the nearest project above the entry slug whose approved goal stands, and reports whether there is one.
func (g Goals) Of(slug string) (Task, bool) {
	for _, project := range g.approvedAbove(slug) {
		if project.GoalStands() {
			return project, true
		}
	}
	return Task{}, false
}

// approvedAbove returns the projects above the entry slug whose goal is approved, done or not, nearest first.
func (g Goals) approvedAbove(slug string) []Task {
	var approved []Task
	visited := map[string]bool{}
	for current := g.bySlug[slug]; current.Project != "" && !visited[current.Project]; {
		visited[current.Project] = true
		current = g.bySlug[current.Project]
		if !current.GoalApproved.IsZero() {
			approved = append(approved, current)
		}
	}
	return approved
}

// Approved reports whether the entry slug stands in a project whose approved goal stands.
func (g Goals) Approved(slug string) bool {
	_, held := g.Of(slug)
	return held
}

// StartRefusal returns the refusal of a start of task's run at now, nil when no goal above it holds it back.
// The budget of every project above the task whose goal is approved applies, done or not.
// So does each operator's step such a project waits for.
// The refusal is that of the nearest project that has reached a limit or waits for a step.
// A front task is never refused, since a running task may need it to land, and neither is a task whose run has started.
func (g Goals) StartRefusal(task Task, now time.Time) *GoalHoldError {
	if task.Kind != KindTask || task.Front || IsRunStatus(task.Status) {
		return nil
	}
	for _, project := range g.approvedAbove(task.Slug) {
		if reached := UsedUpLimits(project, now); len(reached) > 0 {
			return &GoalHoldError{Slug: task.Slug, Project: project.Slug, Reached: reached}
		}
		if steps := g.OperatorSteps(project, now); len(steps) > 0 {
			return &GoalHoldError{Slug: task.Slug, Project: project.Slug, Steps: steps}
		}
	}
	return nil
}

// GoalHoldError is the refusal of a run start under a goal whose work is held.
type GoalHoldError struct {
	// Slug is the task whose run was to start.
	Slug string
	// Project is the project that is held.
	Project string
	// Reached is the limits its budget has reached, and Steps the operator's steps it waits for.
	// One of the two is empty.
	Reached []ReachedLimit
	Steps   []OperatorStep
}

// Error names the task, the project and what holds it, and what to do next.
func (e *GoalHoldError) Error() string {
	if len(e.Steps) > 0 {
		return fmt.Sprintf("the run of %q does not start, since project %q is on hold for the operator, who alone takes %s; "+
			"way forward: once a step is taken, close its note with `lym board set-status '{\"slug\":\"%s\",\"status\":\"%s\"}'`, and the work goes on by itself",
			e.Slug, e.Project, strings.Join(StepSlugs(e.Steps), ", "), e.Steps[0].Slug, StatusDone)
	}
	return fmt.Sprintf("the run of %q does not start, since the budget of project %q has reached its limit: %s; %s",
		e.Slug, e.Project, ReachedText(e.Reached), ReachedWayForward(e.Project, e.Reached))
}

// ReachedWayForward returns the way forward once the budget of the project slug has reached the limits reached.
func ReachedWayForward(slug string, reached []ReachedLimit) string {
	return "way forward: let the running tasks land and report to the operator, who alone lets the work go on: " + LiftLimitsStep(slug, reached)
}

// LiftLimitsStep returns the operator's step that lets the work under the project slug go on past the limits reached.
func LiftLimitsStep(slug string, reached []ReachedLimit) string {
	payload, _ := json.Marshal(map[string]string{"slug": slug})
	raise := fmt.Sprintf("raise the limit: `lym board upsert '%s,\"%s\":{\"hours\":<n>,\"runs\":<n>,\"evaluations\":<n>,\"%s\":<n>}}'` %s",
		strings.TrimSuffix(string(payload), "}"), budgetKey, stalledLimitName, operatorShell)
	if slices.ContainsFunc(reached, func(limit ReachedLimit) bool { return limit.Name == stalledLimitName }) {
		return fmt.Sprintf("change the goal or its checks where they ask too much, then approve the goal afresh, which counts from zero: "+
			"`lym board approve-goal %s --withdraw` and %s, %s; or, where the work only needs more tries, %s",
			slug, ApproveAtLevelStep(slug), operatorShell, raise)
	}
	return raise
}

// ApproveAtLevelStep returns the command that approves the goal of the project slug at a chosen level.
// The text also says which level an approval that names none takes.
func ApproveAtLevelStep(slug string) string {
	payload, _ := json.Marshal(map[string]string{"slug": slug})
	return fmt.Sprintf("`lym board approve-goal '%s,\"level\":\"<level>\"}'`, naming the level again, since an approval that names none is full auto",
		strings.TrimSuffix(string(payload), "}"))
}

// countGoalRun records the start of task's run on each project above it whose goal is approved, done or not.
// It returns a *GoalHoldError, with nothing recorded, when one of those projects is held.
// It counts no front task, no entry whose run has started already and no entry under no approved goal.
func (s *Store) countGoalRun(task Task, now time.Time) error {
	if task.Kind != KindTask || task.Front || IsRunStatus(task.Status) {
		return nil
	}
	goals := s.goals()
	if refusal := goals.StartRefusal(task, now); refusal != nil {
		return refusal
	}
	for _, project := range goals.approvedAbove(task.Slug) {
		index, _ := s.index(project.Slug)
		if isDone(project) {
			// The start would otherwise move the end of a project with none recorded.
			recordMissingGoalEnd(&s.tasks[index])
		}
		s.tasks[index].GoalRuns = append(s.tasks[index].GoalRuns, GoalRun{Slug: task.Slug, At: entryTime(now), Evaluation: task.Evaluation})
	}
	return nil
}

// markMergeLanded marks the latest counted start of the entry slug as landed.
// It does so on each project of tasks above the entry whose goal is approved.
// An entry that is no merge of the parent changes nothing.
func markMergeLanded(tasks []Task, slug string) {
	if !fabriclayout.IsMergeTaskSlug(slug) {
		return
	}
	for _, above := range NewGoals(tasks).approvedAbove(slug) {
		index := slices.IndexFunc(tasks, func(task Task) bool { return task.Slug == above.Slug })
		runs := tasks[index].GoalRuns
		for i := len(runs) - 1; i >= 0; i-- {
			if runs[i].Slug == slug {
				runs[i].Landed = true
				break
			}
		}
	}
}

// joinGoalRuns returns the starts of both a and b, each once, oldest first.
// A start that either holds as landed is landed.
func joinGoalRuns(a, b []GoalRun) []GoalRun {
	joined := slices.Clone(a)
	for _, run := range b {
		index := slices.IndexFunc(joined, func(held GoalRun) bool { return held.Slug == run.Slug && held.At.Equal(run.At) })
		if index < 0 {
			joined = append(joined, run)
			continue
		}
		joined[index].Landed = joined[index].Landed || run.Landed
	}
	slices.SortStableFunc(joined, func(x, y GoalRun) int { return cmp.Or(x.At.Compare(y.At), strings.Compare(x.Slug, y.Slug)) })
	return joined
}
