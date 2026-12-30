// rawruns.go declares and checks a row's facts about how the language's test runners are started by hand,
// and the target a gate call that replaces such a run may name.

package langtable

import (
	"fmt"
	"regexp"
	"slices"
)

// RawRuns are the facts that recognize a test run typed by hand in a shell, whatever starts it.
// They also hold an example of the gate call to type instead.
// The zero value names no launcher, no option and no example.
type RawRuns struct {
	// Launchers are the commands that run the program named after them, such as uv run.
	Launchers []string `yaml:"launchers"`
	// ValueOptions are the options of the launchers and test runners whose value is the next word.
	ValueOptions []string `yaml:"value_options"`
	// HarmlessOptions are the options that keep a test runner's command from running the tests a gate runs, such as --help.
	HarmlessOptions []string `yaml:"harmless_options"`
	// ExampleTarget is a target as a gate call of the language names one, such as crates/x.
	ExampleTarget string `yaml:"example_target"`
}

// ExampleTargets returns the example target of each of rows that has one, each once, in the order of rows.
func ExampleTargets(rows []Row) []string {
	var examples []string
	for _, row := range rows {
		if example := row.RawRuns.ExampleTarget; example != "" && !slices.Contains(examples, example) {
			examples = append(examples, example)
		}
	}
	return examples
}

// exampleTargetPattern is the shape of an example target: a slash path that needs no quoting in a shell or a text.
var exampleTargetPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// launcherPattern is the shape of every launcher a row names: plain words separated by single spaces.
// It holds no character with a meaning in a regular expression but the dot.
var launcherPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+( [A-Za-z0-9._-]+)*$`)

// optionPattern is the shape of every command-line option a row names: a dash, then letters, digits and dashes.
// It holds no character with a meaning in a regular expression.
var optionPattern = regexp.MustCompile(`^-[A-Za-z0-9-]+$`)

// check returns an error naming the example target, or the first launcher or option, of the wrong shape.
func (r RawRuns) check() error {
	if r.ExampleTarget != "" && !exampleTargetPattern.MatchString(r.ExampleTarget) {
		return fmt.Errorf("its raw_runs example_target %q; want a path of letters, digits, '.', '_', '-' and '/'", r.ExampleTarget)
	}
	for _, launcher := range r.Launchers {
		if !launcherPattern.MatchString(launcher) {
			return fmt.Errorf("its raw_runs launcher %q; want words of letters, digits, '.', '_' and '-' separated by single spaces", launcher)
		}
	}
	for _, options := range [][]string{r.ValueOptions, r.HarmlessOptions} {
		for _, option := range options {
			if !optionPattern.MatchString(option) {
				return fmt.Errorf("its raw_runs option %q; want a dash followed by letters, digits and dashes", option)
			}
		}
	}
	return nil
}
