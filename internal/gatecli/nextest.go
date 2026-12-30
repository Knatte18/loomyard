// nextest.go holds the nextest counter kind's code: cargo-nextest's exit codes,
// and the tool config file and words that make it write its JUnit XML file where the gate reads it.
// cargo-nextest takes no command-line option for that file's path, only a profile's `junit.path`.

package gatecli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/Knatte18/lymnet/farmwire"
)

// nextestRunner is cargo-nextest, which ends with exit code 4 when no test was selected to run.
var nextestRunner = junitRunner{
	name: "cargo-nextest", noTestsExit: 4,
	shapingWords: []string{
		"--no-capture", "--nocapture", "--no-fail-fast", "--retries=", "--test-threads=",
		"--status-level=", "--final-status-level=", "--failure-output=", "--success-output=",
	},
	exitMeanings: map[int]string{
		94: "an invalid filterset", 96: "a setup error", 101: "a build failure", 104: "a failure to list the tests", 105: "a failed setup script",
	},
}

// nextestSetupSuitePrefix opens the name of the suite cargo-nextest writes for a setup script, before the script's name.
const nextestSetupSuitePrefix = "@setup-script:"

// nextestProfile is the profile the gate's tool config file declares with the JUnit file as its path.
// Like every nextest profile, it inherits the settings the repository's own default profile sets.
const nextestProfile = "lym-gate"

// nextestToolName names the gate as the tool whose config file cargo-nextest reads.
const nextestToolName = "lym"

// nextestToolConfigName is the base name of the tool config file, written beside the JUnit file.
const nextestToolConfigName = "nextest-tool.toml"

// nextestCounterKind returns the nextest counter kind's code:
// the JUnit counter, with a tool config file written before each invocation.
// On a farm run, the farm writes that file, from the text the run's request carries.
func nextestCounterKind() counterKind {
	kind := junitCounterKind(nextestRunner, nextestResultsWords, nextestOwnedResultsWord, nil, emptyShare{}, nextestOneTest)
	kind.prepareResults = writeNextestToolConfig
	kind.farmResults = nextestFarmResults
	kind.holdsFilterset = nextestHoldsFilterset
	kind.repeatsRunning = nextestRepeatsRunning
	kind.repeatedTest = nextestSlowTest
	kind.peakName = pathBelow
	return kind
}

var (
	// nextestSlowLine matches the line cargo-nextest prints again for each period a test goes on running.
	// Its group is the test's name, after the time and any progress count.
	nextestSlowLine = regexp.MustCompile(`^\s*(?:TRY\s+\d+\s+)?SLOW\s\s*(?:\[[^\]]*\]\s*)?(?:\([^)]*\)\s*)?(.*?)\s*$`)
	// styleSequence matches a terminal color or style sequence.
	styleSequence = regexp.MustCompile(`\x1b\[[0-9;]*m`)
)

// nextestRepeatsRunning reports whether line is a slow-test line of cargo-nextest, colored or not.
func nextestRepeatsRunning(line []byte) bool {
	return nextestSlowLine.Match(styleSequence.ReplaceAll(line, nil))
}

// nextestSlowTest returns the name of the test a slow-test line of cargo-nextest names, colored or not.
// It returns "" for any other line.
func nextestSlowTest(line []byte) string {
	match := nextestSlowLine.FindSubmatch(styleSequence.ReplaceAll(line, nil))
	if match == nil {
		return ""
	}
	return string(match[1])
}

// repeatedTests holds the names of the tests that the lines repeating a running test named since the last other line.
// Its kind says which lines those are. It is safe for concurrent use.
type repeatedTests struct {
	kind  counterKind
	mu    sync.Mutex
	names []string
}

// judge reports whether line only says again that a test still runs, and takes up the test it names.
// Any other line drops the names held. The kind must have such lines.
func (r *repeatedTests) judge(line []byte) bool {
	repeats := r.kind.repeatsRunning(line)
	r.mu.Lock()
	defer r.mu.Unlock()
	if !repeats {
		r.names = nil
		return false
	}
	if name := r.kind.repeatedTest(line); name != "" && !slices.Contains(r.names, name) {
		r.names = append(r.names, name)
	}
	return true
}

// latest returns the names held, in the order they were first named.
func (r *repeatedTests) latest() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.names)
}

// nextestHoldsFilterset reports whether words hold an option that selects tests by a filterset, in any of its spellings.
func nextestHoldsFilterset(words []string) bool {
	return slices.ContainsFunc(words, func(word string) bool {
		name, _, _ := strings.Cut(word, "=")
		return strings.HasPrefix(word, "-E") || name == "--filterset" || name == "--filter-expr"
	})
}

// nextestToolConfigPath returns the path of the tool config file that names file as the JUnit file.
func nextestToolConfigPath(file string) string {
	return filepath.Join(filepath.Dir(file), nextestToolConfigName)
}

// nextestResultsWords returns the words that make cargo-nextest write its JUnit XML file at file:
// the tool config file beside file, and the profile it declares.
func nextestResultsWords(file string) []string {
	return nextestConfigWords(nextestToolConfigPath(file))
}

// nextestConfigWords returns the words that make cargo-nextest read the tool config file at config.
// The run then takes the profile that file declares.
// config may be shell text the farm's shell expands, as one part of a word.
func nextestConfigWords(config string) []string {
	return []string{"--tool-config-file=" + nextestToolName + ":" + config, "--profile=" + nextestProfile}
}

// nextestToolConfig returns the tool config file that declares the gate's profile with file as its JUnit path.
// file must hold no quote and no control character, since a TOML literal string cannot hold them.
func nextestToolConfig(file string) string {
	return "[profile." + nextestProfile + ".junit]\npath = '" + file + "'\n"
}

// writeNextestToolConfig writes the tool config file that declares the gate's profile with file as its JUnit path.
// file must be an absolute path, since cargo-nextest joins a relative one onto its store directory.
// file must hold no quote and no control character, since a TOML literal string cannot hold them.
func writeNextestToolConfig(file string) error {
	if !filepath.IsAbs(file) || strings.ContainsFunc(file, func(r rune) bool { return r == '\'' || unicode.IsControl(r) }) {
		return fmt.Errorf("the JUnit file %q is no absolute path a TOML literal string can hold", file)
	}
	return os.WriteFile(nextestToolConfigPath(file), []byte(nextestToolConfig(file)), 0o600)
}

// nextestFarmResults returns the results words of a farm run and the tool config file for them.
// The words name the file by the variable the farm sets to its path.
// The file's JUnit path is the placeholder the farm replaces with its own JUnit file's path.
func nextestFarmResults() ([]string, farmwire.ResultsConfig) {
	words := nextestConfigWords(`"$` + farmwire.ResultsConfigEnv + `"`)
	return words, farmwire.ResultsConfig{Name: nextestToolConfigName, Text: nextestToolConfig(farmwire.JUnitFilePlaceholder)}
}

// nextestOwnedResultsWord returns the first word of args that picks a profile or a tool config file.
// Such a word is the option alone or with `=<value>`, or `-P` with its profile joined.
// Either takes the run off the profile that names the gate's JUnit file,
// and cargo-nextest refuses a second profile.
func nextestOwnedResultsWord(args []string) string {
	for _, arg := range args {
		if name, _, _ := splitOptionWord(arg); name == "--profile" || name == "--tool-config-file" || strings.HasPrefix(arg, "-P") {
			return arg
		}
	}
	return ""
}
