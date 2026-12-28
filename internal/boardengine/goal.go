// goal.go parses the goal and the checks a project's body states under its fixed headings.

package boardengine

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// The headings of a project's body that open its goal and its checks.
const (
	GoalHeading   = "## Goal"
	ChecksHeading = "## Checks"
)

// goalFormatWayForward ends the refusal of a body that states no goal in the fixed form.
const goalFormatWayForward = "way forward: write the goal and its checks in the form `lym board policy goal` gives"

// Goal is what a project is to reach, with the checks that tell whether it is reached.
type Goal struct {
	// Text is the markdown under the goal's heading.
	Text string `json:"goal"`
	// Checks holds at least one must, and no two of them share an id.
	Checks []Check `json:"checks"`
}

// Check is one check of a goal: a command with its expected result, or something to do in the program and see.
// Run and Expect are set together, or Do and See are.
type Check struct {
	ID string `json:"id"`
	// Must marks a check the goal is not reached without; the others are shoulds.
	Must   bool   `json:"must"`
	Run    string `json:"run,omitempty"`
	Expect string `json:"expect,omitempty"`
	Do     string `json:"do,omitempty"`
	See    string `json:"see,omitempty"`
}

// The line forms of a check: the item that opens it, a field of it, and a line that continues a field.
var (
	checkOpening      = regexp.MustCompile(`^- ([A-Za-z][A-Za-z0-9-]*) (must|should)$`)
	checkField        = regexp.MustCompile(`^\s+- (run|expect|do|see): (.+)$`)
	checkContinuation = regexp.MustCompile(`^\s+([^\s-].*)$`)
)

// ParseGoal reads the goal and the checks a project's body states.
func ParseGoal(body string) (Goal, error) {
	text, err := bodySection(body, GoalHeading)
	if err != nil {
		return Goal{}, err
	}
	lines, err := bodySection(body, ChecksHeading)
	if err != nil {
		return Goal{}, err
	}
	goal := Goal{Text: strings.TrimSpace(strings.Join(text, "\n"))}
	if goal.Text == "" {
		return Goal{}, fmt.Errorf("nothing stands under %q; %s", GoalHeading, goalFormatWayForward)
	}
	if goal.Checks, err = parseChecks(lines); err != nil {
		return Goal{}, err
	}
	if !slices.ContainsFunc(goal.Checks, func(check Check) bool { return check.Must }) {
		return Goal{}, fmt.Errorf("no check under %q is a must; %s", ChecksHeading, goalFormatWayForward)
	}
	return goal, nil
}

// Check returns the check id names, and reports whether the goal holds it.
func (g Goal) Check(id string) (Check, bool) {
	index := slices.IndexFunc(g.Checks, func(check Check) bool { return check.ID == id })
	if index < 0 {
		return Check{}, false
	}
	return g.Checks[index], true
}

// bodySection returns the lines of body from below heading to the next heading of its level or above.
// The heading must stand in body exactly once.
// A line inside a fenced code block is never read as a heading.
func bodySection(body, heading string) ([]string, error) {
	var section []string
	found, inside := false, false
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	fenced := codefence.Lines(lines)
	for i, line := range lines {
		line = strings.TrimRight(line, " \t\r")
		switch {
		case !fenced[i] && line == heading:
			if found {
				return nil, fmt.Errorf("the body holds the heading %q twice; %s", heading, goalFormatWayForward)
			}
			found, inside = true, true
		case !fenced[i] && (strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ")):
			inside = false
		case inside:
			section = append(section, line)
		}
	}
	if !found {
		return nil, fmt.Errorf("the body holds no heading %q; %s", heading, goalFormatWayForward)
	}
	return section, nil
}

// parseChecks reads the checks lines hold, in order.
func parseChecks(lines []string) ([]Check, error) {
	var checks []Check
	var field *string
	for _, line := range lines {
		if line == "" {
			continue
		}
		if opening := checkOpening.FindStringSubmatch(line); opening != nil {
			if slices.ContainsFunc(checks, func(check Check) bool { return check.ID == opening[1] }) {
				return nil, fmt.Errorf("two checks have the id %s; %s", opening[1], goalFormatWayForward)
			}
			checks, field = append(checks, Check{ID: opening[1], Must: opening[2] == "must"}), nil
			continue
		}
		if parts := checkField.FindStringSubmatch(line); parts != nil && len(checks) > 0 {
			field = checks[len(checks)-1].field(parts[1])
			if *field != "" {
				return nil, fmt.Errorf("check %s holds %q twice; %s", checks[len(checks)-1].ID, parts[1], goalFormatWayForward)
			}
			*field = parts[2]
			continue
		}
		if more := checkContinuation.FindStringSubmatch(line); more != nil && field != nil {
			*field += " " + more[1]
			continue
		}
		return nil, fmt.Errorf("the line %q under %q belongs to no check; %s", line, ChecksHeading, goalFormatWayForward)
	}
	for _, check := range checks {
		command := check.Run != "" && check.Expect != "" && check.Do == "" && check.See == ""
		step := check.Do != "" && check.See != "" && check.Run == "" && check.Expect == ""
		if !command && !step {
			return nil, fmt.Errorf("check %s holds neither \"run\" with \"expect\" alone nor \"do\" with \"see\" alone; %s", check.ID, goalFormatWayForward)
		}
	}
	return checks, nil
}

// field returns the field of c that name, a field's name in the body, stands for.
func (c *Check) field(name string) *string {
	switch name {
	case "run":
		return &c.Run
	case "expect":
		return &c.Expect
	case "do":
		return &c.Do
	case "see":
		return &c.See
	}
	panic(fmt.Sprintf("boardengine: unknown field %q of a check", name))
}
