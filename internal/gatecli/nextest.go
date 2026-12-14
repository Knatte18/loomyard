// nextest.go holds the nextest counter kind's code: cargo-nextest's exit codes,
// and the tool config file and words that make it write its JUnit XML file where the gate reads it.
// cargo-nextest takes no command-line option for that file's path, only a profile's `junit.path`.

package gatecli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/farmwire"
)

// nextestRunner is cargo-nextest, which ends with exit code 4 when no test was selected to run.
var nextestRunner = junitRunner{
	name: "cargo-nextest", noTestsExit: 4,
	exitMeanings: map[int]string{94: "an invalid filterset", 96: "a setup error", 101: "a build failure", 104: "a failure to list the tests"},
}

// nextestProfile is the profile the gate's tool config file declares with the JUnit file as its path.
// Like every nextest profile, it inherits the settings the repository's own default profile sets.
const nextestProfile = "lym-gate"

// nextestToolName names the gate as the tool whose config file cargo-nextest reads.
const nextestToolName = "lym"

// nextestToolConfigName is the base name of the tool config file the gate writes beside the JUnit file.
const nextestToolConfigName = "nextest-tool.toml"

// nextestCounterKind returns the nextest counter kind's code:
// the JUnit counter, with a tool config file written before each invocation.
// On the farm the farm writes that file, from the text the run's request carries.
func nextestCounterKind() counterKind {
	kind := junitCounterKind(nextestRunner, nextestResultsWords, nextestOwnedResultsWord, nil)
	kind.prepareResults = writeNextestToolConfig
	kind.farmResults = nextestFarmResults
	return kind
}

// nextestToolConfigPath returns the path of the tool config file that names file as the JUnit file.
func nextestToolConfigPath(file string) string {
	return filepath.Join(filepath.Dir(file), nextestToolConfigName)
}

// nextestResultsWords returns the words that make cargo-nextest write its JUnit XML file at file:
// the tool config file writeNextestToolConfig writes for file, and the profile it declares.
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
// The path goes into a TOML literal string, which holds no quote and no control character.
func nextestToolConfig(file string) string {
	return "[profile." + nextestProfile + ".junit]\npath = '" + file + "'\n"
}

// writeNextestToolConfig writes the tool config file that declares the gate's profile with file as its JUnit path.
// cargo-nextest joins that path onto its store directory, and an absolute path replaces the directory.
// A relative path, or one holding a quote or a control character, is an error.
func writeNextestToolConfig(file string) error {
	if !filepath.IsAbs(file) || strings.ContainsFunc(file, func(r rune) bool { return r == '\'' || unicode.IsControl(r) }) {
		return fmt.Errorf("the JUnit file %q is no absolute path a TOML literal string can hold", file)
	}
	return os.WriteFile(nextestToolConfigPath(file), []byte(nextestToolConfig(file)), 0o600)
}

// nextestFarmResults returns the results words of a farm run and the tool config file the farm writes for them.
// The words name the file by the variable the farm sets to its path.
// The file's JUnit path is the placeholder the farm replaces with its own JUnit file's path.
func nextestFarmResults() ([]string, farmwire.ResultsConfig) {
	words := nextestConfigWords(`"$` + farmwire.ResultsConfigEnv + `"`)
	return words, farmwire.ResultsConfig{Name: nextestToolConfigName, Text: nextestToolConfig(farmwire.JUnitFilePlaceholder)}
}

// nextestOwnedResultsWord returns the first word of args that picks a profile or a tool config file.
// Such a word is the option alone or with `=<value>`, or `-P` with its profile joined.
// Either takes the run off the profile that names the gate's JUnit file, and cargo-nextest refuses a second profile.
func nextestOwnedResultsWord(args []string) string {
	for _, arg := range args {
		if name, _, _ := splitOptionWord(arg); name == "--profile" || name == "--tool-config-file" || strings.HasPrefix(arg, "-P") {
			return arg
		}
	}
	return ""
}
