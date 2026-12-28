// goalview.go gives what the operator sees of a goal project: its mark, goal and checks, and the budget used.
// It also renders that as the lines of a board file.

package boardengine

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// goalMarkLabel opens the mark of a goal project.
const goalMarkLabel = "GOAL: "

// goalLabel stands over the goal's text in a board file.
const goalLabel = "**Goal**"

// GoalView is what a goal project shows the operator of its goal, in plain words.
// With a Fault set, only Mark and Fault hold text.
type GoalView struct {
	// Mark tells the project from others and says where its goal stands.
	Mark string `json:"mark"`
	// Text is the markdown of the goal.
	Text string `json:"text"`
	// Fault says what is wrong with a goal form that cannot be read, empty for one that reads.
	Fault string `json:"fault"`
	// Progress is one line with the number of must checks and should checks that have passed.
	Progress string `json:"progress"`
	// Checks holds one line per check with its latest answer, those that failed after passing first.
	Checks []string `json:"checks"`
	// Used is one line with what is used of each limit of the budget.
	Used string `json:"used"`
}

// goalViewOf returns what project shows of its goal at now, nil for an entry that is no goal project.
// A project is one when its body holds the goal's heading or its goal is approved.
func goalViewOf(project Task, parks Parks, goals Goals, now time.Time) *GoalView {
	if project.Kind != KindProject {
		return nil
	}
	if start, _ := sectionSpan(project.Body, GoalHeading); start < 0 && project.GoalApproved.IsZero() {
		return nil
	}
	goal, err := ParseGoal(project.Body)
	var standing GoalStanding
	if err == nil {
		standing, err = StandingOf(project)
	}
	if err != nil {
		return &GoalView{Mark: goalMarkLabel + "its form cannot be read", Fault: err.Error(), Checks: []string{}}
	}
	view := &GoalView{
		Mark: goalMarkLabel + goalStateText(project, standing, parks, goals, now), Text: goal.Text,
		Progress: goalProgressText(project, standing), Used: goalUsedText(project, now),
	}
	for _, answered := range standing.Checks {
		check, _ := goal.Check(answered.Check)
		view.Checks = append(view.Checks, goalCheckText(check, answered))
	}
	return view
}

// goalStateText says where the goal of project stands at now, and by what the work towards it is stopped if it is.
// A limit of an approved goal above the project stops it too, and so does a step of the operator's that one waits for.
// A stopped goal also says when tasks already started under the project can still land.
func goalStateText(project Task, standing GoalStanding, parks Parks, goals Goals, now time.Time) string {
	switch {
	case project.GoalApproved.IsZero():
		return "not approved yet"
	case standing.Reached:
		return "reached"
	case isDone(project):
		return "stopped, since the project is done"
	}
	var stops []string
	for _, limit := range UsedUpLimits(project, now) {
		if limit.Name == stalledLimitName {
			stops = append(stops, fmt.Sprintf("%d evaluations in a row without progress", limit.Used))
		} else {
			stops = append(stops, fmt.Sprintf("the limit on %s, %d of %d", limit.Name, limit.Used, limit.Limit))
		}
	}
	if steps := goals.OperatorSteps(project, now); len(steps) > 0 {
		stops = append(stops, "a step only the operator can take, "+strings.Join(StepSlugs(steps), ", "))
	}
	for _, above := range goals.approvedAbove(project.Slug) {
		if len(UsedUpLimits(above, now)) > 0 {
			stops = append(stops, "the budget of "+above.Slug)
		} else if len(goals.OperatorSteps(above, now)) > 0 {
			stops = append(stops, "the hold of "+above.Slug)
		}
	}
	switch _, parkedBy := parks.Of(project.Slug); parkedBy {
	case "":
	case project.Slug:
		stops = append(stops, "its park")
	default:
		stops = append(stops, "the park of "+parkedBy)
	}
	switch {
	case len(stops) > 0:
	case standing.Polishing:
		return "every check met, and the known bugs and enhancements still to be settled"
	case standing.Met:
		return "every check met, and the parent branch still to be brought in"
	default:
		return "working towards it"
	}
	text := "stopped by " + strings.Join(stops, " and ")
	if goals.hasStartedTask(project.Slug) {
		text += ", and the tasks already started can still land"
	}
	return text
}

// hasStartedTask reports whether a task under the project slug, whose goal is approved, has a run status.
func (g Goals) hasStartedTask(project string) bool {
	for slug, entry := range g.bySlug {
		if entry.Kind == KindTask && IsRunStatus(entry.Status) && g.under(slug, project) {
			return true
		}
	}
	return false
}

// goalProgressText returns the line that counts the checks of project's goal that have passed.
func goalProgressText(project Task, standing GoalStanding) string {
	var musts, mustsPassed, shoulds, shouldsPassed, accepted int
	for _, check := range standing.Checks {
		passed := 0
		if check.Answer == AnswerPassed {
			passed = 1
		}
		if check.Must {
			musts++
			mustsPassed += passed
			continue
		}
		shoulds++
		shouldsPassed += passed
		if check.Accepted && passed == 0 {
			accepted++
		}
	}
	if _, evaluated := project.LatestEvaluation(); !evaluated {
		return fmt.Sprintf("No check has been tried yet: 0 of %d must checks and 0 of %d should checks have passed.", musts, shoulds)
	}
	text := fmt.Sprintf("%d of %d must checks and %d of %d should checks have passed", mustsPassed, musts, shouldsPassed, shoulds)
	if accepted > 0 {
		text += fmt.Sprintf(", with %d not passed but accepted as good enough", accepted)
	}
	return text + "."
}

// goalCheckText returns the line of check, which stands as answered says.
func goalCheckText(check Check, answered CheckStanding) string {
	strength, answer := "should", answered.Answer
	if check.Must {
		strength = "must"
	}
	if answer == "" {
		answer = "not answered yet"
	}
	if answered.Regressed {
		answer += ", and passed before"
	}
	if answered.Accepted && answered.Answer != AnswerPassed {
		answer += ", accepted as good enough"
	}
	return fmt.Sprintf("%s, a %s: %s · %s%s", check.ID, strength, answer, check.Run, check.Do)
}

// goalUsedText returns the line that says what project has used of its budget at now, nothing before the approval.
func goalUsedText(project Task, now time.Time) string {
	if project.Budget == nil {
		return "No budget is set."
	}
	use, budget := GoalUse{}, *project.Budget
	if !project.GoalApproved.IsZero() {
		use = GoalUseAt(project, now)
	}
	return fmt.Sprintf("Used of the budget: %d of %d hours, %d of %d runs and %d of %d evaluations.",
		use.Hours, budget.Hours, use.Runs, budget.Runs, use.Evaluations, budget.Evaluations)
}

// headingEnd returns the end of the project's heading in a board file, empty for a project with no goal.
func (g *GoalView) headingEnd() string {
	if g == nil {
		return ""
	}
	return " · " + g.Mark
}

// sectionLines returns the lines that stand under the project's heading of the given level, none for no goal.
// They hold the goal and the count of the checks passed.
func (g *GoalView) sectionLines(level int) []string {
	switch {
	case g == nil:
		return nil
	case g.Fault != "":
		return []string{goalLabel + ": " + cellText(g.Fault), ""}
	}
	lines := append([]string{goalLabel, ""}, closedFence(shiftedBodyLines(g.Text, level+1))...)
	return append(lines, "", g.Progress, "")
}

// pageLines returns the lines that stand under the heading of the project's own file, none for no goal.
// They hold the section's lines, each check and what is used of the budget.
func (g *GoalView) pageLines() []string {
	lines := g.sectionLines(1)
	if g == nil || g.Fault != "" {
		return lines
	}
	for _, check := range g.Checks {
		lines = append(lines, "- "+check)
	}
	return append(lines, "", g.Used, "")
}

// besides returns body without the goal's section when the view shows the goal's text, and body as it is otherwise.
func (g *GoalView) besides(body string) string {
	if g == nil || g.Fault != "" {
		return body
	}
	start, end := sectionSpan(body, GoalHeading)
	return body[:start] + body[end:]
}

// closedFence returns lines with a fenced code block that is left open closed at the end.
func closedFence(lines []string) []string {
	blocks := codefence.Blocks(lines)
	if len(blocks) == 0 || blocks[len(blocks)-1].Close < len(lines) {
		return lines
	}
	return append(lines, blocks[len(blocks)-1].Fence)
}
