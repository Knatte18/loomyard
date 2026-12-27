// goalbudget.go holds the budget of a project's approved goal: its limits and what is used of them.
// It also answers which entries the approval covers, and refuses a run start once a limit is reached.

package boardengine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// GoalBudget is the limits a project's goal is worked under, each above zero.
type GoalBudget struct {
	// Hours counts from the approval of the goal.
	Hours int `json:"hours"`
	// Runs is the number of run starts, evaluations included.
	Runs int `json:"runs"`
	// Evaluations is the number of starts of tasks marked as evaluations.
	Evaluations int `json:"evaluations"`
}

// GoalRun is one start of a task's run under an approved goal.
type GoalRun struct {
	// Slug is the task's slug at the start.
	Slug string    `json:"slug"`
	At   time.Time `json:"at"`
	// Evaluation marks the start of an evaluation of the goal.
	Evaluation bool `json:"evaluation,omitempty"`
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
func GoalUseAt(project Task, now time.Time) GoalUse {
	use := GoalUse{Hours: int(max(now.Sub(project.GoalApproved), 0) / time.Hour)}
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
		limits = append(limits, ReachedLimit{stalledLimitName, stalledEvaluations, stalledEvaluations})
	}
	return limits
}

// Goals answers which approved goal each entry of one board reading stands under.
type Goals struct {
	bySlug map[string]Task
}

// NewGoals returns the goals of tasks, read as they stand.
func NewGoals(tasks []Task) Goals {
	return Goals{bySlug: tasksBySlug(tasks)}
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

// StartRefusal returns the refusal of a start of task's run at now, nil when no budget holds it back.
// The budget of every project above the task whose goal is approved applies, done or not,
// and the refusal is that of the nearest one that has reached a limit.
// A front task is never refused, since a running task may need it to land, and neither is a task whose run has started.
func (g Goals) StartRefusal(task Task, now time.Time) *BudgetReachedError {
	if task.Kind != KindTask || task.Front || IsRunStatus(task.Status) {
		return nil
	}
	for _, project := range g.approvedAbove(task.Slug) {
		if reached := UsedUpLimits(project, now); len(reached) > 0 {
			return &BudgetReachedError{Slug: task.Slug, Project: project.Slug, Reached: reached}
		}
	}
	return nil
}

// BudgetReachedError is the refusal of a run start under a goal whose budget has reached a limit.
type BudgetReachedError struct {
	// Slug is the task whose run was to start.
	Slug string
	// Project is the project whose budget it is.
	Project string
	Reached []ReachedLimit
}

// Error names the task, the project and each limit reached, and what to do next.
func (e *BudgetReachedError) Error() string {
	return fmt.Sprintf("the run of %q does not start, since the budget of project %q has reached its limit: %s; %s",
		e.Slug, e.Project, ReachedText(e.Reached), ReachedWayForward(e.Project, e.Reached))
}

// ReachedWayForward returns the way forward once the budget of the project slug has reached the limits reached.
func ReachedWayForward(slug string, reached []ReachedLimit) string {
	return "way forward: let the running tasks land and report to the operator, who alone lets the work go on: " + LiftLimitsStep(slug, reached)
}

// LiftLimitsStep returns the operator's step that lets the work under the project slug go on past the limits reached.
func LiftLimitsStep(slug string, reached []ReachedLimit) string {
	if slices.ContainsFunc(reached, func(limit ReachedLimit) bool { return limit.Name == stalledLimitName }) {
		return fmt.Sprintf("change the goal or its checks where they ask too much, then approve the goal afresh, which counts from zero: "+
			"`lym board approve-goal %s --withdraw` and %s, %s", slug, ApproveAtLevelStep(slug), operatorShell)
	}
	payload, _ := json.Marshal(map[string]string{"slug": slug})
	return fmt.Sprintf("raise the limit: `lym board upsert '%s,\"%s\":{\"hours\":<n>,\"runs\":<n>,\"evaluations\":<n>}}'` %s",
		strings.TrimSuffix(string(payload), "}"), budgetKey, operatorShell)
}

// ApproveAtLevelStep returns the command that approves the goal of the project slug at a chosen level.
// The text also says which level an approval that names none takes.
func ApproveAtLevelStep(slug string) string {
	payload, _ := json.Marshal(map[string]string{"slug": slug})
	return fmt.Sprintf("`lym board approve-goal '%s,\"level\":\"<level>\"}'`, naming the level again, since an approval that names none is full auto",
		strings.TrimSuffix(string(payload), "}"))
}

// countGoalRun records the start of task's run on each project above it whose goal is approved, done or not.
// It returns a *BudgetReachedError, with nothing recorded, when one of those budgets has reached a limit.
// It counts no front task, no entry whose run has started already and no entry under no approved goal.
func (s *Store) countGoalRun(task Task, now time.Time) error {
	if task.Kind != KindTask || task.Front || IsRunStatus(task.Status) {
		return nil
	}
	goals := NewGoals(s.tasks)
	if refusal := goals.StartRefusal(task, now); refusal != nil {
		return refusal
	}
	for _, project := range goals.approvedAbove(task.Slug) {
		index, _ := s.index(project.Slug)
		s.tasks[index].GoalRuns = append(s.tasks[index].GoalRuns, GoalRun{Slug: task.Slug, At: entryTime(now), Evaluation: task.Evaluation})
	}
	return nil
}

// joinGoalRuns returns the starts of both a and b, each once, oldest first.
func joinGoalRuns(a, b []GoalRun) []GoalRun {
	joined := slices.Clone(a)
	for _, run := range b {
		if !slices.ContainsFunc(a, func(held GoalRun) bool { return held.Slug == run.Slug && held.At.Equal(run.At) }) {
			joined = append(joined, run)
		}
	}
	slices.SortStableFunc(joined, func(x, y GoalRun) int { return cmp.Or(x.At.Compare(y.At), strings.Compare(x.Slug, y.Slug)) })
	return joined
}
