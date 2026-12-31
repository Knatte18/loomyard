// goalround.go decides when an approved goal is evaluated next, and files the task that does it.

package boardengine

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// verifySkillPath is where a goal project's own repository says how its program is built, started, steered and stopped.
const verifySkillPath = ".claude/skills/verify/SKILL.md"

// evaluationSlugInfix stands between the project's slug and the time in the slug of an evaluation.
const evaluationSlugInfix = "-eval-"

// evaluationSlugTime is the layout of the time that ends the slug of an evaluation, in UTC.
const evaluationSlugTime = "0601021504"

// GoalWorkGoes reports whether work towards the goal of project goes on at now:
// its approval stands, the goal is not reached and no limit of its budget is.
func GoalWorkGoes(project Task, now time.Time) bool {
	if !project.GoalStands() || len(UsedUpLimits(project, now)) > 0 {
		return false
	}
	standing, err := StandingOf(project)
	return err == nil && !standing.Reached
}

// GoalRound is how far the evaluations of an approved goal have come.
type GoalRound struct {
	// Due reports that the goal is to be evaluated now.
	Due bool
	// Latest is the slug of the task that made the latest evaluation, empty before the first.
	Latest string
	// Result says where the goal stands after that evaluation, empty before the first.
	Result string
	// AnsweredAt is when that evaluation gave the answers Result is settled from, zero before the first.
	AnsweredAt time.Time
	// Reached reports that the goal is reached.
	Reached bool
	// ParentDue reports that only the parent branch keeps the goal from being reached:
	// every check is met, nothing is new since, and it is not known whether the parent has moved.
	ParentDue bool
}

// RoundOf returns how far the evaluations of the goal of project have come at now.
// The next one is due only while work towards the goal goes on and something is new since the latest evaluation.
// A parked project is due none, and neither is one on hold for the operator.
// Nothing under the project may wait to be done.
func (g Goals) RoundOf(project Task, now time.Time) GoalRound {
	_, parkedBy := Parks{bySlug: g.bySlug}.Of(project.Slug)
	round := GoalRound{Due: parkedBy == "" && GoalWorkGoes(project, now) && len(g.OperatorSteps(project, now)) == 0 &&
		g.newSinceEvaluation(project) && !g.workWaits(project)}
	if latest, evaluated := project.LatestEvaluation(); evaluated {
		if standing, err := StandingOf(project); err == nil {
			round.Latest, round.AnsweredAt, round.Result, round.Reached = latest.Slug, latest.At, standing.String(), standing.Reached
			round.ParentDue = project.GoalStands() && standing.Met && !standing.Reached && !g.newSinceEvaluation(project) && !g.workWaits(project)
		}
	}
	return round
}

// newSinceEvaluation reports whether the latest evaluation of project's goal is overtaken:
// a run that is no evaluation started since that evaluation was filed, the goal states a check it did not answer,
// or a step the goal waited for then, or one filed since, is done.
// A polish round begun since overtakes it as well.
// Before the first evaluation, a task done under the project counts too, since it may have run before the approval.
// A done interview or other task that makes a Sketch builds nothing, so it does not count.
func (g Goals) newSinceEvaluation(project Task) bool {
	latest, evaluated := project.LatestEvaluation()
	since := project.GoalApproved
	if evaluated {
		since = latest.filedAt()
	}
	if project.polishWaits(project.evaluationsSinceApproval()) {
		return true
	}
	if slices.ContainsFunc(project.GoalRuns, func(run GoalRun) bool { return !run.Evaluation && !run.At.Before(since) }) {
		return true
	}
	if !evaluated {
		for slug, entry := range g.bySlug {
			if entry.Kind == KindTask && entry.Recipe != shedrun.RecipeMotif && isDone(entry) && g.under(slug, project.Slug) {
				return true
			}
		}
		return false
	}
	for slug, entry := range g.bySlug {
		if holdsGoal(entry) && isDone(entry) && (slices.Contains(latest.Steps, slug) || !entry.Created.Before(since)) && g.under(slug, project.Slug) {
			return true
		}
	}
	goal, err := ParseGoal(project.Body)
	return err == nil && slices.ContainsFunc(goal.Checks, func(check Check) bool {
		_, answered := latest.answerTo(check)
		return !answered
	})
}

// workWaits reports whether an entry under project is still to be done before its goal is evaluated:
// a task or a Sketch that is not done, or an open note marked as needed for the goal.
// An entry with a run status, that of a halted run too, always holds the evaluation back.
// A note marked as one that can wait does not hold it back, and neither does an abandoned entry.
// An entry that is parked, or waits on an open step only the operator can take, holds it back only while it runs.
func (g Goals) workWaits(project Task) bool {
	parks := Parks{bySlug: g.bySlug}
	var edges map[string][]string
	for slug, entry := range g.bySlug {
		work := entry.Kind == KindTask || IsSketch(entry.Kind, entry.Labels) || entry.GoalNeed == GoalNeedNeeded
		givenUp := statusText(entry.Status) == StatusAbandoned
		if !work || givenUp || entry.GoalNeed == GoalNeedCanWait || isDone(entry) || !g.under(slug, project.Slug) {
			continue
		}
		if IsRunStatus(entry.Status) {
			return true
		}
		if _, parkedBy := parks.Of(slug); parkedBy != "" {
			continue
		}
		if edges == nil {
			edges = g.dependencies().WaitEdges()
		}
		if !g.waitsForOperator(edges, slug) {
			return true
		}
	}
	return false
}

// under reports whether the entry slug stands under project, whose goal is approved, at any depth.
func (g Goals) under(slug, project string) bool {
	return slices.ContainsFunc(g.approvedAbove(slug), func(above Task) bool { return above.Slug == project })
}

// waitsForOperator reports whether the entry slug waits over edges on an open step only the operator can take.
func (g Goals) waitsForOperator(edges map[string][]string, slug string) bool {
	for _, step := range g.bySlug {
		if isUserStep(step) && !isDone(step) && Reaches(edges, slug, step.Slug) {
			return true
		}
	}
	return false
}

// FileEvaluation files and releases the task that evaluates the goal of the project slug, when one is due at now.
// It returns the task's slug, or "" when none is due.
func (b *Board) FileEvaluation(slug string, now time.Time) (string, error) {
	filed := ""
	why := "no work waits under the approved goal of " + slug
	_, _, err := b.WithWhy(why).boardCriticalSection(func(store *Store) (any, error) {
		index, found := store.index(slug)
		if !found {
			return noWrite{}, nil
		}
		project := store.tasks[index]
		if !store.goals().RoundOf(project, now).Due {
			return noWrite{}, nil
		}
		task := evaluationSlug(slug, now)
		if _, taken := store.GetTask(task); taken {
			return noWrite{}, nil
		}
		standing, err := StandingOf(project)
		if err != nil {
			return nil, err
		}
		labels := []string{LabelResearch}
		if !b.vocab.IsType(LabelResearch) {
			labels = slices.DeleteFunc(slices.Clone(project.Labels), func(label string) bool { return !b.vocab.IsType(label) })
			if len(labels) == 0 {
				return nil, fmt.Errorf("the board's types hold no %q, and project %q carries no type label for its evaluation to take; "+
					"way forward: add %q to %s in board.yaml, or give the project a type label", LabelResearch, slug, LabelResearch, typesName())
			}
		}
		fields := map[string]any{
			"slug": task, "kind": KindTask, "project": slug, "labels": labels,
			"title": "Evaluate the goal of " + slug, "brief": "Try the result against each check of the goal, and file marked notes",
			"body": evaluationBody(project, standing, now), "recipe": shedrun.RecipeDarn, "profile": runprofile.EvaluationProfile, evaluationKey: true,
		}
		if _, err := store.UpsertTask(fields); err != nil {
			return nil, err
		}
		filed = task
		return releasedFiling{released: []string{task}}, nil
	}, nil)
	if err != nil {
		return "", err
	}
	return filed, nil
}

// evaluationSlug returns the slug of the evaluation of the project slug filed at now, within the slug length limit.
func evaluationSlug(slug string, now time.Time) string {
	suffix := evaluationSlugInfix + now.UTC().Format(evaluationSlugTime)
	slug = BranchSlug(slug)
	return strings.TrimRight(slug[:min(len(slug), MaxSlugLength-len(suffix))], "-") + suffix
}

// evaluationBody returns the body of the task, filed at now, that evaluates the goal of project.
// The goal stands as standing says.
func evaluationBody(project Task, standing GoalStanding, now time.Time) string {
	evaluations, mustsOnly := project.evaluationsSinceApproval(), false
	if goal, err := ParseGoal(project.Body); err == nil {
		_, mustsOnly = project.keptShoulds(goal, evaluations, now)
	}
	var body strings.Builder
	fmt.Fprintf(&body, "Evaluate the approved goal of the project `%s`.\n"+
		"Read `lym board policy evaluation` first and follow it: it is the whole instruction, and this body names only what this round tests.\n"+
		"`lym board goal %s` prints the goal and its checks.\n\n"+
		"How the program is built, started, steered, read and stopped stands in `%s`.\n\n"+
		"## The checks, in the order to try them\n\n", project.Slug, project.Slug, verifySkillPath)
	for _, check := range standing.Checks {
		strength := "should"
		if check.Must {
			strength = "must"
		} else if mustsOnly {
			continue
		}
		fmt.Fprintf(&body, "- %s, a %s: ", check.Check, strength)
		switch {
		case check.Answer == "":
			body.WriteString("not answered yet\n")
		case check.Regressed:
			body.WriteString("failed last time, and passed before that\n")
		default:
			body.WriteString(check.Answer + " last time\n")
		}
	}
	if mustsOnly {
		body.WriteString("\n## The parent branch was brought in\n\n" +
			"Every check was met before that. Try the musts above alone, and make no search.\n")
		return body.String()
	}
	if len(evaluations) == 0 {
		body.WriteString("\n## This is the first evaluation\n\nMake the broad search the instruction describes.\n")
		return body.String()
	}
	body.WriteString("\n## This is a later evaluation\n\nMake no broad search. Test the checks, and these findings of the first evaluation:\n\n")
	if len(evaluations[0].Findings) == 0 {
		body.WriteString("(none)\n")
	}
	for _, finding := range evaluations[0].Findings {
		fmt.Fprintf(&body, "- `%s` (%s): %s\n", finding.Slug, finding.Need, finding.Title)
	}
	return body.String()
}
