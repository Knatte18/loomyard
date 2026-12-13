// outsidesteps.go finds the steps a task's body names that a run's session is refused.
// Those steps are cloning a hub, writing hub-wide config and creating tasks on another hub;
// the operator or the hub orch takes them before the run starts.
// A run may take the last two on a hub its own hub lists in creel.sandbox_hubs, bar a write of that hub's creel.yaml.

package boardengine

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// otherHubPattern matches a hub named as one other than the hub the task runs in, or named by a name of its own.
const otherHubPattern = `\b(another|other|new|sandbox|trial|second|fresh)\s+hubs?\b|\bthe\s+[\w-]+\s+hub\b|\bhubs?\s+(called|named)\b`

// bodyParagraphBreak splits a body into paragraphs at its blank lines.
var bodyParagraphBreak = regexp.MustCompile(`\n[ \t]*\n`)

// outsideRunSteps holds the steps a run's session is refused.
// A paragraph of a body names a step when it matches every pattern of one of the step's pattern groups.
var outsideRunSteps = []struct {
	name   string
	groups [][]*regexp.Regexp
}{
	{"cloning a hub", [][]*regexp.Regexp{
		{regexp.MustCompile(`(?i)\bclon(e|es|ed|ing)\b`), regexp.MustCompile(`(?i)\bhubs?\b`)},
		{regexp.MustCompile(`(?i)\blym\s+fabric\s+clone\b`)},
		// The hub must end the word, so "a hub-wide key" or "the hub's README" names no new hub.
		{regexp.MustCompile(`(?i)\b(set\s+up|create|make)\s+(a|the)\s+([\w-]+\s+)?hub([\s.,;:!?)]|$)`)},
	}},
	{"writing hub-wide config", [][]*regexp.Regexp{
		{
			regexp.MustCompile(`(?i)\bconfig(ure|ures|ured|uring|uration)?\b`),
			regexp.MustCompile(`(?i)\bhub-wide\b|\bhub's\b|` + otherHubPattern),
		},
		{regexp.MustCompile(`(?i)\blym\s+config\s+set\b`), regexp.MustCompile(`(?i)\bhubs?\b`)},
	}},
	// A run starts only from a task filed on its hub, so starting one on another hub names this step too.
	{"creating tasks on another hub", [][]*regexp.Regexp{
		{
			regexp.MustCompile(`(?i)\btasks?\b|\bstart(s|ed|ing)?\s+([\w-]+\s+)?runs?\b`),
			regexp.MustCompile(`(?i)` + otherHubPattern),
		},
	}},
}

// outsideRunStepsWarning returns the warning for a write that leaves task as it is, when task runs recipe.
// It is set when task is an open task whose body names a step a run's session is refused:
// cloning a hub, writing hub-wide config or creating tasks on another hub.
// It names each step found once and the operator or the hub orch as the one to take a refused step before the run starts.
// It also says that a run may write the config, bar creel.yaml, and create the tasks of a sandbox hub its own hub lists.
// It is empty for a note, a project, a done task and a body that names none of the steps.
// It is empty for a task whose run is a hardener run too, since such a run clones hubs inside its own worktree.
func outsideRunStepsWarning(task Task, recipe string) string {
	if task.Kind != KindTask || isDone(task) || recipe == shedrun.RecipeHardener {
		return ""
	}
	paragraphs := bodyParagraphBreak.Split(task.Body, -1)
	var found []string
	for _, step := range outsideRunSteps {
		names := slices.ContainsFunc(step.groups, func(group []*regexp.Regexp) bool {
			return slices.ContainsFunc(paragraphs, func(paragraph string) bool {
				return !slices.ContainsFunc(group, func(pattern *regexp.Regexp) bool { return !pattern.MatchString(paragraph) })
			})
		})
		if names {
			found = append(found, step.name)
		}
	}
	if len(found) == 0 {
		return ""
	}
	return fmt.Sprintf("the body of task %q names %s, which a run's session is refused, "+
		"except that it may write the hub-wide config, bar creel.yaml, and create tasks of a hub its own hub lists in %s; "+
		"if its run is meant to take a refused step, move it into the steps the operator or the hub orch takes before the run starts",
		task.Slug, strings.Join(found, ", "), creelconfig.KeyName(creelconfig.SandboxHubsKey))
}

// addedStepsWarnings returns the steps warnings of one write, one line per task in after order, joined by newlines.
// before holds the entries as loaded and after the entries as the write left them.
// recipeOf returns the recipe a task runs.
// A task of after warns when outsideRunStepsWarning is set for it and the task is new, its body changed,
// or it did not warn as loaded.
// A note made a task, a task the write reopens and a task moved off the hardener recipe did not warn as loaded.
// A task that warned as loaded and keeps its body stays silent:
// retitling or relabelling it does not repeat the warning.
func addedStepsWarnings(before, after []Task, recipeOf func(Task) string) string {
	loaded := make(map[string]Task, len(before))
	for _, task := range before {
		loaded[task.Slug] = task
	}
	var warnings []string
	for _, task := range after {
		warning := outsideRunStepsWarning(task, recipeOf(task))
		if warning == "" {
			continue
		}
		prior, existed := loaded[task.Slug]
		if existed && prior.Body == task.Body && outsideRunStepsWarning(prior, recipeOf(prior)) != "" {
			continue
		}
		warnings = append(warnings, warning)
	}
	return strings.Join(warnings, "\n")
}
