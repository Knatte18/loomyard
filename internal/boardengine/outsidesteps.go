// outsidesteps.go finds the steps a task's body names that a run's session is refused:
// cloning a hub, writing hub-wide config, creating tasks on another hub, adding or removing a worktree on another hub,
// and `lym gate test` calls the hub gate refuses.
// The operator or the hub orch takes all but the gate calls before the run starts.
// A run may write config and create tasks on a sandbox hub that its own hub lists, bar a write of that hub's creel.yaml.
// It may add or remove no worktree there.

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

// gateTestCall matches a `lym gate test` call in a body.
// It captures the rest of the call's line, up to the end of a code span.
var gateTestCall = regexp.MustCompile("\\blym\\s+gate\\s+test\\b([^`\\n]*)")

// gateValueFlags holds the flags of `lym gate test` that take the next word as their value.
var gateValueFlags = []string{"-C", "--dir", "--tags", "--gate", "--tier", "--upto", "--card", "--base", "--tier0-base", "--copies", "--host"}

// gateCallWord matches one word of a call, keeping a quoted span in it whole, spaces included.
var gateCallWord = regexp.MustCompile(`(?:'[^']*'|"[^"]*"|\S)+`)

// lineContinuation matches the backslash that carries a command onto the next line, with that line's indent.
var lineContinuation = regexp.MustCompile(`\\\r?\n[ \t]*`)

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
	{"adding or removing a worktree on another hub (a sandbox hub included)", [][]*regexp.Regexp{
		{
			regexp.MustCompile(`(?i)\b(add(s|ed|ing)?|creat(e|es|ed|ing)|mak(e|es|ing)|made|needs?|needed|remov(e|es|ed|ing)|delet(e|es|ed|ing)|set(s|ting)?\s+up|(spin(s|ning)?|spun)\s+up|(tear(s|ing)?|tore|torn)\s+down|clean(s|ed|ing)?\s+up|(throwaway|temporary|scratch)\s+worktrees?)\b`),
			regexp.MustCompile(`(?i)\bworktrees?\b`),
			regexp.MustCompile(`(?i)` + otherHubPattern),
		},
		{regexp.MustCompile(`(?i)\blym\s+fabric\s+(add|remove)\b`), regexp.MustCompile(`(?i)` + otherHubPattern)},
	}},
}

// outsideRunStepsWarning returns the warning for a write that leaves task as it is, when task runs recipe.
// It is set when task is an open task whose body names a step a run's session is refused:
// cloning a hub, writing hub-wide config, creating tasks on another hub or adding or removing a worktree there.
// It names each step found once and the operator or the hub orch as the one to take a refused step before the run starts.
// It also says that a run may write the config, bar creel.yaml, and create the tasks of a sandbox hub its own hub lists.
// It is empty for a note, a project, a done task, a body that names none of the steps
// and a hardener run, since it clones hubs in its own worktree.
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

// refusedGateCallsWarning returns the warning for a write that leaves task as it is.
// It is set when task's body asks its run for a `lym gate test` call that `refused` rejects.
// refused reports whether the hub's gate refuses a run's agents this call of words, the words that follow `test`;
// nil refuses no call.
// The warning names each refused call and two ways forward.
// One is to name the package or the one test whose run counts as the proof.
// The other is to move the call into the steps the operator or the hub orch takes.
// It is empty for a note, a project, a done task and a body that asks no refused call.
func refusedGateCallsWarning(task Task, refused func(words []string) bool) string {
	if refused == nil || task.Kind != KindTask || isDone(task) {
		return ""
	}
	body := lineContinuation.ReplaceAllString(task.Body, " ")
	var calls []string
	for _, match := range gateTestCall.FindAllStringSubmatchIndex(body, -1) {
		lineStart := strings.LastIndex(body[:match[0]], "\n") + 1
		openFence := ""
		for _, line := range strings.Split(body[:lineStart], "\n") {
			openFence = openFenceAfter(openFence, line)
		}
		// Backticks open and close a code span, so an odd number before the call on its line leaves it inside one.
		inCode := openFence != "" || strings.Count(body[lineStart:match[0]], "`")%2 == 1
		words := gateCallWords(body[match[2]:match[3]], inCode)
		if refused(words) {
			calls = append(calls, "`lym gate test "+strings.Join(words, " ")+"`")
		}
	}
	if len(calls) == 0 {
		return ""
	}
	return fmt.Sprintf("the body of task %q asks its run for %s, which the hub's gate refuses a run's agents; "+
		"name the package or the one test whose run counts as the proof, or move the call into the steps the operator or the hub orch takes",
		task.Slug, strings.Join(calls, ", "))
}

// gateCallWords returns the words of a `lym gate test` call from rest, the text after `test`.
// A word opening with `#` starts a comment and ends the call.
// inCode reports that the call stands in a code span or a fenced block.
// Outside code the call also ends before the first word that reads as prose:
// one that is no flag, no path and not the value of the flag before it.
// From a `--` word on, the word after any word that opens with a dash counts as its value.
// A bare word holding a slash is a path only while the call names no `...` pattern.
// Punctuation closing a word there ends the call after that word.
func gateCallWords(rest string, inCode bool) []string {
	var words []string
	for _, word := range gateCallWord.FindAllString(rest, -1) {
		if strings.HasPrefix(word, "#") {
			break
		}
		if inCode {
			words = append(words, word)
			continue
		}
		trimmed := trimSentencePunctuation(word)
		previous := ""
		if len(words) > 0 {
			previous = words[len(words)-1]
		}
		isRunnerFlagValue := slices.Contains(words, "--") && strings.HasPrefix(previous, "-")
		isFlagValue := slices.Contains(gateValueFlags, previous) || isRunnerFlagValue
		namesPattern := slices.ContainsFunc(words, func(earlier string) bool { return strings.Contains(earlier, "...") })
		isPath := strings.HasPrefix(trimmed, ".") || strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "/") && !namesPattern
		if !isFlagValue && !isPath && !strings.HasPrefix(trimmed, "-") {
			break
		}
		words = append(words, trimmed)
		if trimmed != word {
			break
		}
	}
	return words
}

// trimSentencePunctuation returns word without the punctuation that closes a clause or a sentence after it.
func trimSentencePunctuation(word string) string {
	trimmed := strings.TrimRight(word, ",;:")
	// A package pattern ends in three dots, so a fourth dot ends the sentence.
	if trimmed == "." || strings.HasSuffix(trimmed, "...") && !strings.HasSuffix(trimmed, "....") {
		return trimmed
	}
	return strings.TrimSuffix(trimmed, ".")
}

// stepsWarning returns the warning lines of task by kind, "" for a kind with none.
// The first names the steps its body names that a run's session is refused.
// The second names the gate calls it asks that the hub's gate refuses a run's agents.
func (b *Board) stepsWarning(task Task) []string {
	return []string{outsideRunStepsWarning(task, b.RecipeOf(task)), refusedGateCallsWarning(task, b.gateCallRefused)}
}

// addedStepsWarnings returns the steps warnings of one write, task by task in after order, joined by newlines.
// before holds the entries as loaded and after the entries as the write left them;
// warningsOf gives a task's warning lines, one per kind in a fixed order, "" for a kind with none.
// A line of a task of after is reported when it is set and the task is new, its body changed,
// or the task did not warn of that kind as loaded.
// A note made a task, a task the write reopens and a task moved off the hardener recipe can newly warn.
// A task that keeps its body does not repeat a kind it warned of as loaded:
// retitling or relabelling it is silent.
func addedStepsWarnings(before, after []Task, warningsOf func(Task) []string) string {
	loaded := make(map[string]Task, len(before))
	for _, task := range before {
		loaded[task.Slug] = task
	}
	var warnings []string
	for _, task := range after {
		var priorLines []string
		if prior, existed := loaded[task.Slug]; existed && prior.Body == task.Body {
			priorLines = warningsOf(prior)
		}
		for kind, line := range warningsOf(task) {
			if line == "" || priorLines != nil && priorLines[kind] != "" {
				continue
			}
			warnings = append(warnings, line)
		}
	}
	return strings.Join(warnings, "\n")
}
