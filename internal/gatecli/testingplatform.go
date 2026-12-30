// testingplatform.go reads what `dotnet test` prints for projects that run on Microsoft.Testing.Platform.
// A project reaches it by the property TestingPlatformDotnetTestSupport, or by the test runner a global.json names.
// The two ways take different words and print different summaries.

package gatecli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

// propertySummary matches the summary of one test assembly in a run through the project's property.
// VSTest's summary of the same words holds one more space before the hyphen.
var propertySummary = regexp.MustCompile(`^\s*(?:Passed|Failed|Skipped)! - Failed:`)

// propertyEnd matches the line on the end of one test assembly in such a run.
// Its first group is the result and its second the assembly's path.
var propertyEnd = regexp.MustCompile(`\bTests (succeeded|failed): '([^']+)'`)

// propertyRuns are the runs of test assemblies that one invocation made through the project's property.
type propertyRuns struct {
	// unclaimed is the number of summaries whose assembly has not ended.
	unclaimed int
	// endedEarly are the names of the assemblies that passed without a summary.
	// While assemblies run side by side, one that ended beside such an assembly may stand in its place.
	endedEarly []string
}

// observe folds a line of the invocation's output into the runs.
func (p *propertyRuns) observe(line string) {
	if propertySummary.MatchString(line) {
		p.unclaimed++
		return
	}
	match := propertyEnd.FindStringSubmatch(line)
	switch {
	case match == nil:
	case p.unclaimed > 0:
		p.unclaimed--
	case match[1] == "succeeded":
		p.endedEarly = append(p.endedEarly, filepath.Base(match[2]))
	}
}

// endedEarlyLine returns the line on a run of the tier numbered number whose test assemblies passed without a summary.
// It returns "" when assemblies is empty.
func endedEarlyLine(number int, assemblies []string) string {
	if len(assemblies) == 0 {
		return ""
	}
	return fmt.Sprintf("gate test: %s did not run every test of %s: its test process ended with exit code 0 before it printed a summary of its tests, "+
		"as when a test or the code it runs calls Environment.Exit(0); way forward: find the call that ends the process and remove it, then re-run the same command",
		tierName(number), strings.Join(assemblies, ", "))
}

// propertySupport matches the project property that makes `dotnet test` run a project on the testing platform.
var propertySupport = regexp.MustCompile(`(?i)<TestingPlatformDotnetTestSupport[^>]*>\s*true\s*<`)

// unfilteredFramework matches a reference to a test framework that takes no `--filter` on the testing platform.
var unfilteredFramework = regexp.MustCompile(`(?i)<(?:Global)?PackageReference\s[^>]*\bInclude\s*=\s*["'](?:xunit\.v3(?:\.(?:core|mtp)[^"']*)?|TUnit(?:\.Engine)?)["']`)

// termsTakenBy returns the class filter terms that a run of targets in dir can use: terms, or none.
// None are when a target is a project on the testing platform whose framework refuses the option `--filter`.
// dir is absolute, and root is the worktree.
func termsTakenBy(targets []string, dir, root string, terms []string) []string {
	if len(terms) == 0 {
		return nil
	}
	byRunner := usesTestingPlatform(dir)
	for _, target := range targets {
		texts, _ := buildFileTexts(resolveRunDir(dir, filepath.FromSlash(target)), root)
		if slices.ContainsFunc(texts, unfilteredFramework.MatchString) && (byRunner || slices.ContainsFunc(texts, propertySupport.MatchString)) {
			return nil
		}
	}
	return terms
}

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
