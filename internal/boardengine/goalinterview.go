// goalinterview.go writes a goal the operator approved in an interview to its project.
// It reads the budget and the level a decision record states.
// It puts the record's goal and checks into the project's body.

package boardengine

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// The headings of a decision record that open what the operator approves beside the goal the record states.
const (
	// BudgetHeading opens the budget the goal is worked under.
	BudgetHeading = "## Budget"
	// LevelHeading opens the level the project is worked at.
	LevelHeading = "## Level"
)

// levelLinePrefix opens the one line that names the level of a decision record.
const levelLinePrefix = "- level: "

// budgetLine is the line form of one limit of a budget.
var budgetLine = regexp.MustCompile(`^- (hours|runs|evaluations|` + stalledLimitName + `): ([1-9][0-9]{0,8})$`)

// ParseGoalBudget reads the budget a decision record states under its budget heading.
// The limit on evaluations without progress is the one the record may leave out.
func ParseGoalBudget(record string) (GoalBudget, error) {
	lines, err := bodySection(record, BudgetHeading)
	if err != nil {
		return GoalBudget{}, err
	}
	limits := map[string]int{}
	for _, line := range lines {
		if line == "" {
			continue
		}
		parts := budgetLine.FindStringSubmatch(line)
		if parts == nil {
			return GoalBudget{}, fmt.Errorf("the line %q under %q is no limit above zero; %s", line, BudgetHeading, goalFormatWayForward)
		}
		if limits[parts[1]] != 0 {
			return GoalBudget{}, fmt.Errorf("%q holds the limit %s twice; %s", BudgetHeading, parts[1], goalFormatWayForward)
		}
		// The line form holds at most nine digits, which every int takes.
		limits[parts[1]], _ = strconv.Atoi(parts[2])
	}
	for _, name := range []string{"hours", "runs", "evaluations"} {
		if limits[name] == 0 {
			return GoalBudget{}, fmt.Errorf("%q holds no limit %s; %s", BudgetHeading, name, goalFormatWayForward)
		}
	}
	return GoalBudget{Hours: limits["hours"], Runs: limits["runs"], Evaluations: limits["evaluations"],
		EvaluationsWithoutProgress: limits[stalledLimitName]}, nil
}

// ParseGoalLevel reads the level a decision record states under its level heading.
func ParseGoalLevel(record string) (stopclass.BeamLevel, error) {
	lines, err := bodySection(record, LevelHeading)
	if err != nil {
		return "", err
	}
	stated := slices.DeleteFunc(lines, func(line string) bool { return line == "" })
	if len(stated) != 1 || !strings.HasPrefix(stated[0], levelLinePrefix) {
		return "", fmt.Errorf("%q holds no single line %q with the level after it; %s", LevelHeading, levelLinePrefix, goalFormatWayForward)
	}
	level, err := stopclass.ParseBeamLevel(strings.TrimPrefix(stated[0], levelLinePrefix))
	if err != nil {
		return "", fmt.Errorf("the line %q under %q: %w", stated[0], LevelHeading, err)
	}
	return level, nil
}

// ApproveInterviewedGoal writes the goal, the checks and the budget that record states to the project selector names.
// It records the operator's approval of them at the record's level in the same write, whatever session b writes for.
// The caller must have made sure that the operator approved record as it stands.
// The rest of the project's body stays as it is.
// A project that holds the same goal, budget and level with an approval already is left unchanged.
// It returns the project and the warning of a render that failed after the save.
func (b *Board) ApproveInterviewedGoal(selector any, record string) (Task, string, error) {
	goal, err := ParseGoal(record)
	if err != nil {
		return Task{}, "", err
	}
	budget, err := ParseGoalBudget(record)
	if err != nil {
		return Task{}, "", err
	}
	level, err := ParseGoalLevel(record)
	if err != nil {
		return Task{}, "", err
	}
	own := *b
	own.strandName, own.intakeListing, own.triageListing = "", nil, nil
	return own.changeProject(selector, func(project *Task) error {
		if !project.GoalApproved.IsZero() {
			if project.HoldsGoal(goal, budget, level) {
				return nil
			}
			return fmt.Errorf("project %q has another approved goal, since %s; way forward: the operator withdraws that approval with `lym board approve-goal --withdraw %s` %s",
				project.Slug, project.GoalApproved.Format(time.RFC3339), project.Slug, operatorShell)
		}
		if isDone(*project) {
			return fmt.Errorf("project %q is done, so its goal takes no approval; way forward: reopen the project first", project.Slug)
		}
		body, err := withGoalOf(project.Body, record, goal)
		if err != nil {
			return fmt.Errorf("the goal cannot be written to the body of project %q: %w", project.Slug, err)
		}
		project.Body, project.Budget = body, &budget
		project.GoalApproved, project.GoalLevel = entryTime(b.now()), level
		project.GoalRuns, project.GoalAccepted, project.GoalIdle, project.GoalPolish = nil, nil, nil, nil
		return nil
	})
}

// HoldsGoal reports whether the body states goal, with its checks, the budget is budget and level was approved.
// A body that states no goal holds none.
func (t Task) HoldsGoal(goal Goal, budget GoalBudget, level stopclass.BeamLevel) bool {
	standing, err := ParseGoal(t.Body)
	return err == nil && reflect.DeepEqual(standing, goal) && t.Budget != nil && *t.Budget == budget && t.ApprovedLevel() == level
}

// withGoalOf returns body with the goal and checks sections of record, which states goal, in place of its own.
func withGoalOf(body, record string, goal Goal) (string, error) {
	for _, heading := range []string{GoalHeading, ChecksHeading} {
		section, err := bodySection(record, heading)
		if err != nil {
			return "", err
		}
		body = setBodySection(body, heading, section)
	}
	written, err := ParseGoal(body)
	if err != nil {
		return "", err
	}
	if !reflect.DeepEqual(written, goal) {
		return "", fmt.Errorf("the body reads back as another goal; %s", goalFormatWayForward)
	}
	return body, nil
}

// setBodySection returns body with the lines section under heading, in place of what stood there.
// A body without the heading gets it at its end.
func setBodySection(body, heading string, section []string) string {
	written := heading + "\n\n" + strings.Trim(strings.Join(section, "\n"), "\n") + "\n"
	start, end := sectionSpan(body, heading)
	if start < 0 {
		return strings.TrimLeft(strings.TrimRight(body, "\n")+"\n\n"+written, "\n")
	}
	if end < len(body) {
		written += "\n"
	}
	return body[:start] + written + body[end:]
}

// sectionSpan returns where the first section under heading starts and ends in body, its heading line included.
// The section ends at the next heading of its level or above.
// Start is below zero when body does not hold the heading.
// A line inside a fenced code block is never read as a heading.
func sectionSpan(body, heading string) (start, end int) {
	start, offset := -1, 0
	lines := strings.SplitAfter(body, "\n")
	fenced := codefence.Lines(lines)
	for i, line := range lines {
		text := strings.TrimRight(line, " \t\r\n")
		if start >= 0 && !fenced[i] && (strings.HasPrefix(text, "# ") || strings.HasPrefix(text, "## ")) {
			return start, offset
		}
		if start < 0 && !fenced[i] && text == heading {
			start = offset
		}
		offset += len(line)
	}
	return start, len(body)
}
