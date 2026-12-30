// rawruns.go declares and checks a row's facts about how the language's test runners are started by hand.

package langtable

import (
	"fmt"
	"regexp"
)

// RawRuns are the facts that recognize a test run typed by hand in a shell, whatever starts it.
// The zero value names no launcher and no option.
type RawRuns struct {
	// Launchers are the commands that run the program named after them, such as uv run.
	Launchers []string `yaml:"launchers"`
	// ValueOptions are the options of the launchers and test runners whose value is the next word.
	ValueOptions []string `yaml:"value_options"`
	// HarmlessOptions are the options that keep a test runner's command from running the tests a gate runs, such as --help.
	HarmlessOptions []string `yaml:"harmless_options"`
}

// launcherPattern is the shape of every launcher a row names: plain words separated by single spaces.
// It holds no character with a meaning in a regular expression but the dot.
var launcherPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+( [A-Za-z0-9._-]+)*$`)

// optionPattern is the shape of every command-line option a row names: a dash, then letters, digits and dashes.
// It holds no character with a meaning in a regular expression.
var optionPattern = regexp.MustCompile(`^-[A-Za-z0-9-]+$`)

// check returns an error naming the first launcher or option of the wrong shape.
func (r RawRuns) check() error {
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
