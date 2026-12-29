// goalapproval.go holds the operator's approval of a project's goal and the checks accepted as good enough under it.
// It also refuses every other session's change to an approved goal, its checks, its budget and how its work ends.

package boardengine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

// The board.json keys of the fields a goal is worked under.
const (
	budgetKey          = "budget"
	endPullRequestKey  = "end_pull_request"
	evaluationKey      = "evaluation"
	goalApprovedKey    = "goal_approved"
	goalLevelKey       = "goal_level"
	goalRunsKey        = "goal_runs"
	goalAcceptedKey    = "goal_accepted"
	goalEvaluationsKey = "goal_evaluations"
	goalIdleKey        = "goal_idle"
	goalParentInKey    = "goal_parent_in"
	goalPolishKey      = "goal_polish"
	goalNeedKey        = "goal_need"
)

// operatorShell ends a way forward that names a command only the operator may run.
const operatorShell = "in a shell outside any lym session"

// AcceptedCheck is a should of an approved goal that was accepted as good enough.
type AcceptedCheck struct {
	// Check is the check's id.
	Check string `json:"check"`
	// Reason says how far the check is met and why that is good enough.
	Reason string `json:"reason"`
	// AgreedBy names the independent agent that agreed.
	AgreedBy string    `json:"agreed_by"`
	At       time.Time `json:"at"`
}

// normalizeGoalFields puts the goal fields of t into their stored form, or refuses those that do not fit its kind.
// Only a project carries a budget, whose limits are above zero, or an end pull request, and only a task is an evaluation.
// An entry that is no project holds no approval, starts, evaluations, idle stretches, accepted checks or polish round.
// A project with no approval holds no level.
// An entry that is no note holds no goal mark.
func normalizeGoalFields(t *Task) error {
	if t.Kind != KindNote {
		t.GoalNeed = ""
	}
	if err := checkGoalNeed(*t); err != nil {
		return err
	}
	if t.Evaluation && t.Kind != KindTask {
		return fmt.Errorf("%s %q has %s, and only a task evaluates a goal: drop the %s field", t.Kind, t.Slug, evaluationKey, evaluationKey)
	}
	if t.Kind != KindProject {
		if t.Budget != nil {
			return fmt.Errorf("%s %q has %s, and only a project carries a budget: drop the %s field, or set it on the entry's project",
				t.Kind, t.Slug, budgetKey, budgetKey)
		}
		if t.EndPullRequest {
			return fmt.Errorf("%s %q has %s, and only a project's own landing reads it: drop the %s field, or set it on the entry's project",
				t.Kind, t.Slug, endPullRequestKey, endPullRequestKey)
		}
		t.GoalApproved, t.GoalLevel, t.GoalRuns, t.GoalAccepted, t.GoalEvaluations, t.GoalIdle = time.Time{}, "", nil, nil, nil, nil
		t.GoalParentIn, t.GoalPolish = "", nil
		return nil
	}
	if t.Budget != nil && min(t.Budget.Hours, t.Budget.Runs, t.Budget.Evaluations) <= 0 {
		return fmt.Errorf("project %q has a %s with a limit missing or not above zero: give \"hours\", \"runs\" and \"evaluations\" each a whole number above zero, or set %s to null to clear it",
			t.Slug, budgetKey, budgetKey)
	}
	if t.Budget != nil && t.Budget.EvaluationsWithoutProgress < 0 {
		return fmt.Errorf("project %q has a %s with %q below zero: give it a whole number above zero, or leave it out for %d",
			t.Slug, budgetKey, stalledLimitName, defaultEvaluationsWithoutProgress)
	}
	t.GoalApproved = entryTime(t.GoalApproved)
	if t.GoalApproved.IsZero() {
		t.GoalLevel = ""
	}
	return nil
}

// ApprovedLevel returns the level the operator chose with the standing approval of the project's goal.
// It is empty while none stands, and auto for an approval that holds no level.
func (t Task) ApprovedLevel() stopclass.BeamLevel {
	if t.GoalLevel == "" && !t.GoalApproved.IsZero() {
		return stopclass.BeamAuto
	}
	return t.GoalLevel
}

// cloneBudget returns a copy of budget, nil for nil.
func cloneBudget(budget *GoalBudget) *GoalBudget {
	if budget == nil {
		return nil
	}
	cloned := *budget
	return &cloned
}

// ApproveGoal records the operator's approval of the goal, the checks and the budget of the project selector names.
// level is the level the operator has the project worked at.
// The hours, the run starts and the evaluations count from it, and no check is answered or accepted yet.
// Only the operator's session, one with no strand name, may call it.
// It returns the project and the warning of a render that failed after the save.
func (b *Board) ApproveGoal(selector any, level stopclass.BeamLevel) (Task, string, error) {
	return b.writeGoal(selector, "approve", func(project *Task) error {
		if !project.GoalApproved.IsZero() {
			return fmt.Errorf("the goal of project %q is approved already, since %s; way forward: change its body or its budget with `lym board upsert`, "+
				"which keeps the approval, or withdraw the approval first to count the budget afresh",
				project.Slug, project.GoalApproved.Format(time.RFC3339))
		}
		if isDone(*project) {
			return fmt.Errorf("project %q is done, so its goal takes no approval; way forward: reopen the project first", project.Slug)
		}
		if _, err := ParseGoal(project.Body); err != nil {
			return fmt.Errorf("the goal of project %q cannot be approved: %w", project.Slug, err)
		}
		if project.Budget == nil {
			return fmt.Errorf("the goal of project %q cannot be approved without a budget; "+
				"way forward: set %s to {\"hours\":<n>,\"runs\":<n>,\"evaluations\":<n>} with `lym board upsert`", project.Slug, budgetKey)
		}
		project.GoalApproved, project.GoalLevel = entryTime(b.now()), level
		project.GoalRuns, project.GoalAccepted, project.GoalEvaluations, project.GoalIdle = nil, nil, nil, nil
		project.GoalPolish = nil
		return nil
	})
}

// WithdrawGoal takes back the operator's approval of the goal of the project selector names.
// Only the operator's session, one with no strand name, may call it.
// It returns the project and the warning of a render that failed after the save.
func (b *Board) WithdrawGoal(selector any) (Task, string, error) {
	return b.writeGoal(selector, "withdraw the approval of", func(project *Task) error {
		if project.GoalApproved.IsZero() {
			return fmt.Errorf("the goal of project %q is not approved, so there is no approval to withdraw", project.Slug)
		}
		project.GoalApproved, project.GoalLevel = time.Time{}, ""
		return nil
	})
}

// writeGoal runs change over the project selector names as the operator's own write.
// verb says in the refusal of any other session what the write does to the goal.
func (b *Board) writeGoal(selector any, verb string, change func(project *Task) error) (Task, string, error) {
	if b.strandName != "" {
		return Task{}, "", fmt.Errorf("the session %s cannot %s a project's goal, since only the operator does; "+
			"way forward: ask the operator to run `lym board approve-goal` %s", b.strandName, verb, operatorShell)
	}
	return b.changeProject(selector, change)
}

// AcceptCheck records that the should check of the project selector names is good enough as it stands.
// reason says how far it is met, and agreedBy names the independent agent that agreed.
// Only the operator or an orch may call it, on a project whose approved goal stands.
// A check accepted before takes the new acceptance.
// It returns the project and the warning of a render that failed after the save.
func (b *Board) AcceptCheck(selector any, check, reason, agreedBy string) (Task, string, error) {
	if !isOperatorOrOrchSession(b.strandName) {
		return Task{}, "", fmt.Errorf("the session %s cannot accept a check as good enough, since only the operator or an orch does; "+
			"way forward: report the check as failed, with how far it is met", b.strandName)
	}
	reason, agreedBy = strings.TrimSpace(reason), strings.TrimSpace(agreedBy)
	if reason == "" {
		return Task{}, "", fmt.Errorf("the acceptance of check %s gives no reason; way forward: say how far the check is met and why that is good enough", check)
	}
	if agreedBy == b.strandName || isOperatorOrOrchSession(agreedBy) {
		return Task{}, "", fmt.Errorf("the acceptance of check %s names %q as the agent that agreed, which is no independent agent; "+
			"way forward: have an agent other than the orch judge the check, and name that agent", check, agreedBy)
	}
	return b.changeProject(selector, func(project *Task) error {
		if !project.GoalStands() {
			return fmt.Errorf("project %q has no approved goal, so none of its checks is accepted; way forward: the operator approves it with `lym board approve-goal` %s",
				project.Slug, operatorShell)
		}
		goal, err := ParseGoal(project.Body)
		if err != nil {
			return err
		}
		named, held := goal.Check(check)
		if !held {
			return fmt.Errorf("the goal of project %q has no check %q; way forward: name an id `lym board goal %s` lists", project.Slug, check, project.Slug)
		}
		if named.Must {
			return fmt.Errorf("check %s of project %q is a must, and only a should is accepted as good enough; "+
				"way forward: meet the check, or ask the operator to change it", check, project.Slug)
		}
		project.GoalAccepted = append(
			slices.DeleteFunc(project.GoalAccepted, func(accepted AcceptedCheck) bool { return accepted.Check == check }),
			AcceptedCheck{Check: check, Reason: reason, AgreedBy: agreedBy, At: entryTime(b.now())})
		return nil
	})
}

// changeProject runs change over the project selector names in one write that may set its goal facts.
// It returns the project and the warning of a render that failed after the save.
func (b *Board) changeProject(selector any, change func(project *Task) error) (Task, string, error) {
	own := *b
	own.goalWrite = true
	result, renderWarning, err := own.boardCriticalSection(func(store *Store) (any, error) {
		index, found := store.index(selector)
		if !found {
			return nil, fmt.Errorf("%w: %v", ErrTaskNotFound, selector)
		}
		project := &store.tasks[index]
		if project.Kind != KindProject {
			return nil, fmt.Errorf("entry %q is a %s, and only a project has a goal; way forward: name the project", project.Slug, project.Kind)
		}
		if err := change(project); err != nil {
			return nil, err
		}
		return *project, nil
	}, nil)
	if err != nil {
		return Task{}, "", err
	}
	return result.(Task), renderWarning, nil
}

// keepGoalFacts gives each project of after the approval and what was recorded under it, as loaded holds them:
// the starts, the evaluations, the idle stretches, the accepted checks and the polish round.
// The level chosen with the approval stays with it.
// A project the write marks done at now is idle from then on, and one it reopens is idle no longer.
// A merge of the parent that the write marks done counts as landed.
// An accepted check the write changed or took out of the goal is accepted no longer.
func keepGoalFacts(loaded, after []Task, now time.Time) {
	before := tasksBySlug(loaded)
	for i := range after {
		prior, existed := before[after[i].Slug]
		if !existed || after[i].Kind != KindProject || prior.Kind != KindProject {
			continue
		}
		after[i].GoalApproved, after[i].GoalLevel = prior.GoalApproved, prior.GoalLevel
		after[i].GoalRuns = slices.Clone(prior.GoalRuns)
		after[i].GoalEvaluations = slices.Clone(prior.GoalEvaluations)
		after[i].GoalIdle, after[i].GoalParentIn = slices.Clone(prior.GoalIdle), prior.GoalParentIn
		settleGoalEnd(&after[i], isDone(prior), now)
		after[i].GoalAccepted = slices.Clone(prior.GoalAccepted)
		after[i].GoalPolish = clonePolish(prior.GoalPolish)
		if prior.Body == after[i].Body {
			continue
		}
		after[i].GoalAccepted = dropStaleAcceptances(after[i].GoalAccepted, after[i].Body, func(AcceptedCheck) string { return prior.Body })
	}
	for _, task := range after {
		if prior, existed := before[task.Slug]; existed && isDone(task) && !isDone(prior) {
			markMergeLanded(after, task.Slug)
		}
	}
}

// dropStaleAcceptances returns a copy of accepted without the stale acceptances.
// A stale one names a check that the goal of body no longer holds as the body it was made against states it.
// madeAgainst returns that body for an acceptance.
// An acceptance is kept when either body states no goal.
func dropStaleAcceptances(accepted []AcceptedCheck, body string, madeAgainst func(AcceptedCheck) string) []AcceptedCheck {
	return slices.DeleteFunc(slices.Clone(accepted), func(one AcceptedCheck) bool {
		was, wasErr := ParseGoal(madeAgainst(one))
		now, nowErr := ParseGoal(body)
		if wasErr != nil || nowErr != nil {
			return false
		}
		old, _ := was.Check(one.Check)
		current, held := now.Check(one.Check)
		return !held || current != old
	})
}

// checkReplayedApproval refuses an approval that stands over other facts than those it was given over:
// the goal, the budget, the level and whether the end goes through a pull request.
// incoming is the merge onto origin of the change from before to commit.
// An approval that neither origin nor commit changed against before passes.
func checkReplayedApproval(before, origin, commit, incoming Task) error {
	if incoming.GoalApproved.IsZero() {
		return nil
	}
	var approving Task
	switch {
	case incoming.GoalApproved.Equal(origin.GoalApproved) && !origin.GoalApproved.Equal(before.GoalApproved):
		approving = origin
	case !commit.GoalApproved.Equal(before.GoalApproved):
		approving = commit
	default:
		return nil
	}
	if reflect.DeepEqual(approving.Budget, incoming.Budget) && approving.EndPullRequest == incoming.EndPullRequest &&
		approving.ApprovedLevel() == incoming.ApprovedLevel() {
		approved, approvedErr := ParseGoal(approving.Body)
		merged, mergedErr := ParseGoal(incoming.Body)
		if approvedErr == nil && mergedErr == nil && reflect.DeepEqual(approved, merged) {
			return nil
		}
	}
	return fmt.Errorf("the goal, the budget, the level or the %s of project %q is not the one its approval was given over; "+
		"way forward: the operator reads it with `lym board goal %s` and approves it with %s, %s, withdrawing a standing approval first",
		endPullRequestKey, incoming.Slug, incoming.Slug, ApproveAtLevelStep(incoming.Slug), operatorShell)
}

// checkGoalChanges refuses every session but the operator's a change to an approved goal, its checks or its budget.
// So it does a change to whether the end goes through a pull request.
// The operator's session has no strand name.
// The rest of the project's body takes every session's edit.
// It refuses the operator too a write that leaves the project with no goal in the fixed form, or with no budget.
// The approval of a done project guards its goal as well, since the project may be reopened.
func checkGoalChanges(strandName string, loaded, after []Task) error {
	afterBySlug := tasksBySlug(after)
	for _, before := range loaded {
		if before.GoalApproved.IsZero() {
			continue
		}
		now, kept := afterBySlug[before.Slug]
		if !kept || now.Kind != KindProject {
			if strandName == "" || isDone(before) {
				continue
			}
			return goalChangeRefusal(strandName, before.Slug)
		}
		sameFields := reflect.DeepEqual(before.Budget, now.Budget) && before.EndPullRequest == now.EndPullRequest
		if before.Body == now.Body && sameFields {
			continue
		}
		goal, err := ParseGoal(now.Body)
		if err != nil {
			return fmt.Errorf("project %q has an approved goal, which its body must go on stating: %w", before.Slug, err)
		}
		if now.Budget == nil {
			return fmt.Errorf("project %q has an approved goal, which keeps a budget; way forward: leave %s as it stands, or give it new limits", before.Slug, budgetKey)
		}
		if strandName == "" {
			continue
		}
		approved, err := ParseGoal(before.Body)
		if err != nil || !sameFields || !reflect.DeepEqual(approved, goal) {
			return goalChangeRefusal(strandName, before.Slug)
		}
	}
	return nil
}

// goalChangeRefusal is the refusal of the session strandName's change to the approved goal of the project slug.
func goalChangeRefusal(strandName, slug string) error {
	return fmt.Errorf("the session %s cannot change the approved goal of project %q, its checks, its budget or how its work ends, or remove the project, since only the operator does; "+
		"way forward: leave what stands under %q and %q and the fields %s and %s as they are, and ask the operator to make the change %s",
		strandName, slug, GoalHeading, ChecksHeading, budgetKey, endPullRequestKey, operatorShell)
}
