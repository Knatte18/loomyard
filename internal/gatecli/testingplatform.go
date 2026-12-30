// testingplatform.go reads what `dotnet test` prints for projects that run on Microsoft.Testing.Platform.
// A project reaches it by the property TestingPlatformDotnetTestSupport, or by the test runner a global.json names.
// The two ways take different words and print different summaries.

package gatecli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// platformResult matches a test's result line under the runner a global.json names, such as `failed Breaks (24ms)`.
// Its first group is the result and its second the test's display name.
var platformResult = regexp.MustCompile(`^(passed|failed|skipped) (\S.*?) \((?:\d+(?:ms|s|m|h|d) ?)+\)\s*$`)

// platformSummaryOpen matches the line that opens that runner's summary, such as `Test run summary: Passed!`.
var platformSummaryOpen = regexp.MustCompile(`^\s*Test run summary:`)

// platformCount matches one count of that summary, such as `  succeeded: 1`.
var platformCount = regexp.MustCompile(`^\s*(total|failed|succeeded|skipped):\s*(\d+)\s*$`)

// platformDuration matches the line that closes that summary.
var platformDuration = regexp.MustCompile(`^\s*duration:`)

// platformOrigin matches the line of a test's block that names its assembly, such as `from /r/P.dll (net10.0|x64)`.
var platformOrigin = regexp.MustCompile(`^from .+\.(?:dll|exe) \(\S+\)$`)

// platformRunner matches the setting of a global.json that makes `dotnet test` run on the testing platform.
var platformRunner = regexp.MustCompile(`"runner"\s*:\s*"Microsoft\.Testing\.Platform"`)

// ignoresFilter reports whether line is the warning that a project of the run did not use the filter it was given.
func ignoresFilter(line string) bool {
	return strings.Contains(line, "warning MTP0001") && strings.Contains(line, "VSTestTestCaseFilter")
}

// ignoredFilterLine returns the line saying that the run of the tier numbered number did not use its test filter.
func ignoredFilterLine(number int) string {
	tier := tierName(number)
	return fmt.Sprintf("gate test: %s did not use its test filter: dotnet test warned MTP0001, since a project of the run "+
		"runs on Microsoft.Testing.Platform through its property TestingPlatformDotnetTestSupport, which ignores a --filter before \"--\", "+
		"so every test of that project ran; way forward: put {filter} after a \"--\" in the command of %s, "+
		"such as dotnet test {targets} {args} -- {filter} --ignore-exit-code 8, then re-run the same command", tier, tier)
}

// observePlatformSummary folds a line of a testing platform summary into the counts.
// It reports whether line is one.
// The caller must hold the line reader's lock.
func (c *vstestCounter) observePlatformSummary(line string) bool {
	if platformSummaryOpen.MatchString(line) {
		c.inPlatformTotals, c.inTotals = true, false
		return true
	}
	if !c.inPlatformTotals {
		return false
	}
	if platformDuration.MatchString(line) {
		c.inPlatformTotals = false
		return true
	}
	match := platformCount.FindStringSubmatch(line)
	if match == nil {
		return false
	}
	count, _ := strconv.Atoi(match[2])
	switch match[1] {
	case "total":
		c.counts.discovered += count
		c.summarized = true
	case "failed":
		c.counts.failed += count
	case "succeeded":
		c.counts.passed += count
	case "skipped":
		c.counts.skipped += count
	}
	return true
}

// usesTestingPlatform reports whether `dotnet test` uses the testing platform's runner in dir, an absolute directory.
// The nearest global.json from dir upwards decides.
func usesTestingPlatform(dir string) bool {
	for {
		if data, err := os.ReadFile(filepath.Join(dir, "global.json")); err == nil {
			return platformRunner.Match(data)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// platformResultsArgs returns the words that make a run on the testing platform write its TRX results files into dir.
func platformResultsArgs(dir string) []string {
	return []string{"--report-trx", "--results-directory", dir}
}
