// reachedbudget.go tells the orch and the operator which limit a project's budget has reached.
// The orch gets a notice, and the operator a user note that is closed once the limit holds no more.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// BudgetTold is who was told that a project's budget has reached its limits.
// It is kept so a restarted dobby tells no one twice.
type BudgetTold struct {
	// Limits names the reached limits with their values, such as `hours 24, runs 30`.
	Limits string `json:"limits"`
	// Orch and Operator report who was told.
	Orch     bool `json:"orch,omitempty"`
	Operator bool `json:"operator,omitempty"`
	// Note is the slug of the operator's user note, empty before one is filed.
	Note string `json:"note,omitempty"`
}

// tellReachedBudgets tells the orch and the operator of each budget that has reached a limit.
// It covers the projects whose member tasks this dobby starts, but for one whose goal is reached.
// Each is told once, and again when other limits are reached.
// Once a project's budget holds nothing back, or its goal is reached, its note is closed and the project forgotten.
// What fails is tried again on the next tick, and logged once per episode.
func (d *daemon) tellReachedBudgets(ctx context.Context, now time.Time, tasks []TaskView) {
	const readKey = "budget|state"
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.waitFailures.Fail(readKey, "dobbyengine: the state record is unreadable, so no reached budget is told", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.waitFailures.Recover(readKey, "dobbyengine: the state record reads again for the reached budgets", "worktree", d.geom.WorktreeName)

	reached := map[string]bool{}
	for _, project := range tasks {
		if project.Kind != boardengine.KindProject || len(project.BudgetReached) == 0 || project.GoalBeam != d.geom.Slug || project.Round.Reached {
			continue
		}
		reached[project.Slug] = true
		d.settleBudget(project.Slug, d.tellReachedBudget(ctx, now, project, current.BudgetTold[project.Slug]))
	}
	for _, slug := range slices.Sorted(maps.Keys(current.BudgetTold)) {
		if reached[slug] {
			continue
		}
		err := d.closeBudgetNote(ctx, current.BudgetTold[slug])
		if err == nil {
			err = d.keepBudgetTold(slug, nil)
		}
		d.settleBudget(slug, err)
	}
}

// tellReachedBudget tells what told, the memory of project, still lacks of the limits project has reached.
func (d *daemon) tellReachedBudget(ctx context.Context, now time.Time, project TaskView, told BudgetTold) error {
	if limits := limitNames(project.BudgetReached); told.Limits != limits {
		if err := d.closeBudgetNote(ctx, told); err != nil {
			return err
		}
		told = BudgetTold{Limits: limits, Operator: d.deps.WaitReminders.FileNote == nil}
	}
	if told.Orch && told.Operator {
		return nil
	}
	autoOff, restart := d.autoOffText(project.Slug)
	what := fmt.Sprintf("the budget of project %s has reached its limit: %s; its running tasks land, and no new one starts%s",
		project.Slug, boardengine.ReachedText(project.BudgetReached), autoOff)
	var orchErr, operatorErr error
	if !told.Orch {
		line := fmt.Sprintf("%s; %s", what, boardengine.ReachedWayForward(project.Slug, project.BudgetReached))
		if restart != "" {
			line += "; " + restart
		}
		if project.GoalStands {
			line += "; once the running tasks have landed, write the final report `lym board policy goal` describes, unless it is filed already"
		}
		orchErr = d.deps.Notice(ctx, line)
		told.Orch = orchErr == nil
	}
	if !told.Operator {
		if told.Note == "" {
			told.Note = OperatorStepNote(project.Slug, fmt.Sprintf("budget-%d", now.Unix()))
			// The slug is recorded before the note is filed, so a crash between the two leaves a note that is closed.
			if err := d.keepBudgetTold(project.Slug, &told); err != nil {
				return errors.Join(orchErr, err)
			}
		}
		operatorErr = d.deps.WaitReminders.FileNote(ctx, budgetNote(project, told.Note, what, restart))
		told.Operator = operatorErr == nil
	}
	return errors.Join(orchErr, operatorErr, d.keepBudgetTold(project.Slug, &told))
}

// budgetNote renders the user note slug that tells the operator what project's budget has reached.
// restart says how auto comes on again once the work may go on, empty when it never went off.
func budgetNote(project TaskView, slug, what, restart string) UserNote {
	if restart != "" {
		restart = strings.ToUpper(restart[:1]) + restart[1:] + ".\n"
	}
	return UserNote{
		Slug:  slug,
		Title: fmt.Sprintf("Budget reached for %s: %s", project.Slug, limitNames(project.BudgetReached)),
		Body: fmt.Sprintf("%s.\n\n"+
			"To let the work go on, %s.\n%s"+
			"`lym board policy goal` gives the rules, and `lym board goal %s` what is used and where each check stands.\n\n"+
			"lym closes this note once the budget holds nothing back.\n",
			strings.ToUpper(what[:1])+what[1:], boardengine.LiftLimitsStep(project.Slug, project.BudgetReached), restart, project.Slug),
		Why: what,
	}
}

// limitNames names each limit of reached with its value, whatever is used of it.
func limitNames(reached []boardengine.ReachedLimit) string {
	names := make([]string, len(reached))
	for i, limit := range reached {
		names[i] = fmt.Sprintf("%s %d", limit.Name, limit.Limit)
	}
	return strings.Join(names, ", ")
}

// closeBudgetNote closes the user note told names, if any.
func (d *daemon) closeBudgetNote(ctx context.Context, told BudgetTold) error {
	if told.Note == "" || d.deps.WaitReminders.CloseNote == nil {
		return nil
	}
	return d.deps.WaitReminders.CloseNote(ctx, told.Note)
}

// keepBudgetTold records told as the memory of the project slug; a nil told forgets it.
func (d *daemon) keepBudgetTold(slug string, told *BudgetTold) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		if told == nil {
			delete(s.BudgetTold, slug)
			return nil
		}
		if s.BudgetTold == nil {
			s.BudgetTold = map[string]BudgetTold{}
		}
		s.BudgetTold[slug] = *told
		return nil
	})
}

// settleBudget opens the failure episode of the project slug's budget on an error, and ends it on nil.
func (d *daemon) settleBudget(slug string, err error) {
	key := slug + "|budget"
	if err != nil {
		d.waitFailures.Fail(key, "dobbyengine: a reached budget was not told to everyone; the next tick tries again", "project", slug, "error", err)
		return
	}
	d.waitFailures.Recover(key, "dobbyengine: the project's reached budget is settled again", "project", slug)
}
