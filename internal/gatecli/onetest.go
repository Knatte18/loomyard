// onetest.go holds the rule that a run agent's call of a tier3 that is not billed names exactly one test.
// It reads that name in the words each counter kind's test runner takes.

package gatecli

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// oneTest is how a counter kind's test runner is asked for one test by its full name.
// words and named are nil for a kind of no language.
type oneTest struct {
	// words returns the targets and the words after them that select one test, with placeholders for its name.
	// takesTargets says the tier's command takes a call's targets.
	words func(takesTargets bool) string
	// named reports whether a call's targets, and its args after `--`, name exactly one test in full.
	named func(takesTargets bool, targets, args []string) bool
	// readsBareWords says a word that opens with no dash counts as a test's name, an option's separate value included.
	readsBareWords bool
	// namesTest reports whether a target names a test inside a file; it is nil for a runner whose targets never do.
	namesTest func(target string) bool
}

// runAgentRefusal returns the refusal for a call that a run's agent may not make, or "" for any other call.
func runAgentRefusal(cfg gateslot.Config, request testRequest) string {
	if refusal := tmuxTierRefusal(cfg, request); refusal != "" {
		return refusal
	}
	return oneTestRefusal(cfg, request)
}

// oneTestRefusal returns the refusal for a run agent's call of a tier3 that is not billed and that names no single test.
// It returns "" for any other call: an orch's or the operator's, and every call on a hub whose tier3 is billed or absent.
func oneTestRefusal(cfg gateslot.Config, request testRequest) string {
	if !mustNameOneTest(cfg, request) {
		return ""
	}
	tier := cfg.Tiers[tierName(gateslot.BilledTier)]
	one := counterKindOf(tier).oneTest
	if one.named(gateslot.HoldsTargets(tier.Command), request.targets, request.args) {
		return ""
	}
	call := OneTestCall(cfg)
	if one.readsBareWords {
		call += ", writing any other option's value in the option's own word, such as `--run-ignored=all`"
	}
	return fmt.Sprintf("gate test: a run agent's call of %s names no single test in full, and a run agent runs one test there at a time; way forward: run the one test with %s, and when a wider run of the tier is needed, ask your parent for it", tierName(gateslot.BilledTier), call)
}

// mustNameOneTest reports whether request has to name one test.
// Such a call is a run agent's, and it runs a tier3 that is not billed.
// An orch's call never has to, and neither does an --upto range that passes over a manual tier3.
func mustNameOneTest(cfg gateslot.Config, request testRequest) bool {
	return OneTestCall(cfg) != "" && request.runAgent && !request.orch && startsTier(cfg, request, gateslot.BilledTier)
}

// overWholeTier returns request, a call run under ctx, with the whole scope set when two things hold.
// The call has to name one test, and it takes no target and no other scope form.
// The diff scope of such a call can select no test, and the named test would then not run.
// It reads the gate config only for a run agent's call that lists tier3, and a config that does not load changes nothing.
func overWholeTier(ctx context.Context, request testRequest) testRequest {
	if !request.runAgent || !runsTier(request, gateslot.BilledTier) || len(request.targets) > 0 || request.base != "" || len(request.cards) > 0 {
		return request
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return request
	}
	if _, _, _, cfg, refusal, _ := loadGate(cwd); refusal == "" && mustNameOneTest(cfg, request) {
		request.all = true
	}
	return request
}

// oneTestCallFor returns OneTestCall for the tier numbered number when that call runs its tests, and "" otherwise.
func oneTestCallFor(cfg gateslot.Config, number int) string {
	if number != gateslot.BilledTier {
		return ""
	}
	return OneTestCall(cfg)
}

// oneTestAtATime follows a call of oneTestCallFor on a line that names more tests than one.
const oneTestAtATime = ", which runs one test at a time"

// OneTestCall returns the call by which a run's agent runs one test of tier3, with placeholders for the test's name.
// It returns "" on a hub whose tier3 is billed or not declared, where no run's agent runs such a test on its own.
func OneTestCall(cfg gateslot.Config) string {
	tier, declared := cfg.Tiers[tierName(gateslot.BilledTier)]
	if !declared || cfg.BillsTier(gateslot.BilledTier) {
		return ""
	}
	words := counterKindOf(tier).oneTest.words(gateslot.HoldsTargets(tier.Command))
	// A call that names no target runs whole, so that the diff leaves the named test in its scope.
	if strings.HasPrefix(words, "-- ") {
		words = "--all " + words
	}
	return fmt.Sprintf("lym gate test --tier %d %s", gateslot.BilledTier, words)
}

// answeredInProcess reports whether request, a call run in dir, is one that this process has to answer:
// runAgentRefusal refuses it, or the gate config does not load.
// It reads that config only for a run agent's call that names tiers, or targets beside a gate key.
// It reports false for any other call.
func answeredInProcess(dir string, request testRequest) bool {
	namesTiers := len(request.tiers) > 0 || request.uptoGiven
	keyOverTargets := request.gate != "" && len(request.targets) > 0
	if !request.runAgent || (!namesTiers && !keyOverTargets) {
		return false
	}
	_, _, _, cfg, refusal, _ := loadGate(dir)
	return refusal != "" || runAgentRefusal(cfg, request) != ""
}

// anchoredLiteral matches a regular expression that is anchored at both ends and matches one text alone.
var anchoredLiteral = regexp.MustCompile(`^\^(?:[^\\.+*?()|\[\]{}^$]|\\[^\pL\pN])+\$$`)

// goOneTest names a Go test by its package and a `-run` pattern whose every level is an anchored literal.
var goOneTest = oneTest{
	words: func(takesTargets bool) string {
		return targetWord(takesTargets, "<the package that holds the test>") + "-- -run '^<TestName>$'"
	},
	named: func(takesTargets bool, targets, args []string) bool {
		// A leading word of args is one more package beside the target.
		if takesTargets && (len(targets) != 1 || isWildcardTarget(targets[0]) || len(leadingWords(args)) > 0) {
			return false
		}
		var patterns []string
		for i, arg := range args {
			if !isFilterFlag(arg) {
				continue
			}
			if testFlagName(arg) != "run" {
				return false
			}
			_, pattern, joined := strings.Cut(arg, "=")
			if !joined && i+1 < len(args) {
				pattern = args[i+1]
			}
			patterns = append(patterns, pattern)
		}
		return len(patterns) == 1 && !slices.ContainsFunc(strings.Split(patterns[0], "/"), func(level string) bool {
			return !anchoredLiteral.MatchString(level)
		})
	},
}

// vstestFullName matches a filter expression that is one equality on a fully qualified test name.
// An operator character inside the name is escaped with a backslash.
var vstestFullName = regexp.MustCompile(`^\s*(?i:FullyQualifiedName)\s*=\s*(?:[^\\|&()!=~]|\\.)+\.(?:[^\\|&()!=~]|\\.)+$`)

// vstestOneTest names a .NET test by its fully qualified name, which needs no target beside it.
var vstestOneTest = oneTest{
	words: func(takesTargets bool) string {
		return targetWord(takesTargets, "<its test project>") + "-- --filter 'FullyQualifiedName=<Namespace.Class.Method>'"
	},
	named: func(_ bool, _, args []string) bool {
		rest, filters := takeCallerFilters(args)
		return len(filters) == 1 && vstestFullName.MatchString(filters[0]) && !holdsCallerFilter(rest)
	},
}

// pytestNodeID matches the node id of one test function, a parameter set in brackets included.
// A class or function name may hold any letter Python allows.
var pytestNodeID = regexp.MustCompile(`^[^:]+\.py(?:::[^\s():\[\]]+)*::test[^\s():\[\]]*(?:\[.*\])?$`)

// pytestOneTest names a pytest test by its node id, which is a target.
// Its command takes targets, since a tier3 that is not billed loads with no other pytest command.
var pytestOneTest = oneTest{
	words: func(bool) string { return "'<test file>.py::<test_name>'" },
	named: func(_ bool, targets, args []string) bool {
		node, sole := soleTarget(true, targets, args)
		return sole && pytestNodeID.MatchString(node)
	},
	readsBareWords: true,
	namesTest:      func(target string) bool { return strings.Contains(target, "::") },
}

// vitestFileLine matches a target that names a vitest test by its file and line.
var vitestFileLine = regexp.MustCompile(`:\d+$`)

// vitestOneTest names a vitest test by its file and an anchored literal of its full name.
var vitestOneTest = oneTest{
	words: func(takesTargets bool) string {
		if takesTargets {
			return "<its test file> -- -t '^<full test name>$'"
		}
		return "-- <its test file> -t '^<full test name>$'"
	},
	named: func(takesTargets bool, targets, args []string) bool {
		rest, names := takeOption(args, "-t", "--testNamePattern")
		file, sole := soleTarget(takesTargets, targets, rest)
		// vitest matches a file word as part of a path, so a bare extension such as `.ts` matches every test file.
		isFileName := path.Ext(file) != "" && !strings.HasPrefix(path.Base(file), ".")
		return sole && isFileName && len(names) == 1 && anchoredLiteral.MatchString(names[0])
	},
	readsBareWords: true,
	namesTest:      vitestFileLine.MatchString,
}

// nextestFullName matches a filterset that is one test binary and one test of it, each by an exact name.
// A crate does not do for the binary, since each of its test binaries can hold a test of one path.
var nextestFullName = regexp.MustCompile(`^\s*binary_id\(=[^\s()]+\)\s*(?:&|and)\s*test\(=[^\s()]+\)\s*$`)

// nextestOneTest names a Rust test by the id of its test binary and its path in that binary.
var nextestOneTest = oneTest{
	words: func(bool) string { return "-- -E 'binary_id(=<binary>) & test(=<module::path::test>)'" },
	named: func(_ bool, _, args []string) bool {
		rest, filters := takeOption(args, "-E", "--filterset", "--filter-expr")
		// A filterset joined to its short option stays in rest, and would add its tests to the named one.
		return len(filters) == 1 && nextestFullName.MatchString(filters[0]) && !nextestHoldsFilterset(rest) && len(positionalWords(rest)) == 0
	},
	readsBareWords: true,
}

// anyCommandOneTest is for a command whose words lym cannot read, so any word a call adds may pick its tests.
// No tier of such a command has to name one test.
var anyCommandOneTest = oneTest{readsBareWords: true}

// picksTests reports whether request picks by hand which tests of tier run, or how often they run.
// It does so by its words after `--`, by a target that names a test, or by asking for copies.
// Any word after `--` counts for a test runner that also reads a test's name from a word with no dash.
func picksTests(tier gateslot.Tier, request testRequest) bool {
	one := counterKindOf(tier).oneTest
	if request.copies > 0 || one.namesTest != nil && slices.ContainsFunc(request.targets, one.namesTest) {
		return true
	}
	if one.readsBareWords {
		return len(request.args) > 0
	}
	return slices.ContainsFunc(request.args, isFilterFlag) || holdsCallerFilter(request.args)
}

// targetWord returns target and a space for a command that takes targets, and "" for one that takes none.
func targetWord(takesTargets bool, target string) string {
	if !takesTargets {
		return ""
	}
	return target + " "
}

// soleTarget returns the one file or test that a call names, and whether it names exactly one.
// A command that takes targets reads it from targets, with no positional word in args; any other reads it from args.
func soleTarget(takesTargets bool, targets, args []string) (string, bool) {
	named := positionalWords(args)
	if takesTargets {
		named = slices.Concat(targets, named)
	}
	if len(named) != 1 || (takesTargets && len(targets) != 1) {
		return "", false
	}
	return named[0], true
}

// positionalWords returns the words of args that open with no dash.
// The value of an option written as a word of its own counts as one.
func positionalWords(args []string) []string {
	return slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return strings.HasPrefix(arg, "-") })
}

// takeOption returns args without the option that any of names spells, and the value each use of it carried.
// It reads `<name> <value>` and `<name>=<value>`.
func takeOption(args []string, names ...string) (rest, values []string) {
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		switch {
		case !slices.Contains(names, name):
			rest = append(rest, args[i])
		case joined:
			values = append(values, value)
		case i+1 < len(args):
			i++
			values = append(values, args[i])
		}
	}
	return rest, values
}
