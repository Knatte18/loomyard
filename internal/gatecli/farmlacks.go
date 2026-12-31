// farmlacks.go reads from the output of a failed farm attempt which dependencies the farm lacked.

package gatecli

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// farmLacksShown caps the lacked dependencies a line of the call names.
const farmLacksShown = 3

// unreadModule matches the error of a go command whose module proxy on the file system lacks a module version's file.
// The farm's module cache is such a proxy.
var unreadModule = regexp.MustCompile(`(\S+@\S+): reading file://\S+: no such file or directory`)

// uncachedTarball matches the error of an offline npm whose cache lacks the package tarball at the URL it names.
var uncachedTarball = regexp.MustCompile(`request to (\S+) failed: cache mode is 'only-if-cached'`)

// missingCrate matches the errors of a cargo that finds no crate, or no version of it that fits.
var missingCrate = regexp.MustCompile("(?:no matching package named|failed to select a version for the requirement|failed to load source for dependency) `([^`]+)`")

// uncachedPackage matches the errors of an offline uv that finds no wheel of a package, or none of a pinned version.
// The first group holds the package's name and the second the requirement, and a match sets one of them.
// uv wraps its errors at the terminal's width, so the words may stand on two lines.
var uncachedPackage = regexp.MustCompile(`(?:Because|and)[\s│]+(\S+)[\s│]+was[\s│]+not[\s│]+found[\s│]+in[\s│]+the[\s│]+cache` +
	`|there[\s│]+is[\s│]+no[\s│]+version[\s│]+of[\s│]+(\S*[^\s,.])`)

// restoreErrorProject matches the project file that closes an error line of a restore.
var restoreErrorProject = regexp.MustCompile(`\s*\[[^\[\]]*\]$`)

// farmLacks returns what the farm lacked of the dependencies of result, a farm attempt.
// The attempt must have failed with no failing test and no build failure of the code itself.
// A build failure is the code's own when its lines name no lacked dependency.
// A Go module version reads as `<path>@<version>`, and a NuGet package as the restore error that states it.
// An npm package reads as its tarball's URL, and a crate or a Python package as its name or requirement.
// It returns none for any other result.
// Such an error of a run with a failing test, a timeout or a stop does not explain that run's failure.
// Neither does one of a run with a verdict that kept an edited file.
func farmLacks(result tierResult) []string {
	record := result.record
	if result.refusal != "" || result.buildFailed || record.ExitCode == 0 || record.TimedOut ||
		record.Failed > 0 || len(record.Failures) > 0 || result.processCapped || result.memoryStopped || result.editedLine != "" && result.noVerdict == "" ||
		slices.ContainsFunc(result.failures, failedBesideLack) {
		return nil
	}
	return lackedDependencies(string(result.log))
}

// failedBesideLack reports whether a lacked dependency leaves failure unexplained:
// it is a failed build that printed lines, and none of them names a lacked dependency.
// A failure with no line says nothing, since its error may be printed under another package.
func failedBesideLack(failure runFailure) bool {
	return failure.build && len(failure.lines) > 0 && len(lackedDependencies(strings.Join(failure.lines, "\n"))) == 0
}

// lackedDependencies returns the dependencies that output names as lacked, each once.
// Those of one tool are in the order first named.
func lackedDependencies(output string) []string {
	var lacks []string
	note := func(lacked string) {
		if !slices.Contains(lacks, lacked) {
			lacks = append(lacks, lacked)
		}
	}
	for _, match := range uncachedPackage.FindAllStringSubmatch(output, -1) {
		note(cmp.Or(match[1], match[2]))
	}
	for line := range strings.Lines(output) {
		for _, lacking := range []*regexp.Regexp{unreadModule, uncachedTarball, missingCrate} {
			if match := lacking.FindStringSubmatch(line); match != nil {
				note(match[1])
			}
		}
		if stated, _, _, found := restoreErrorOn(line); found {
			note(restoreErrorProject.ReplaceAllString(strings.TrimSpace(stated), ""))
		}
	}
	return lacks
}

// lackedByBoth returns those of again that first names too.
func lackedByBoth(first, again []string) []string {
	var both []string
	for _, lacked := range again {
		if slices.Contains(first, lacked) {
			both = append(both, lacked)
		}
	}
	return both
}

// describeFarmLacks returns lacks, which must not be empty, as one phrase that names the first few.
func describeFarmLacks(lacks []string) string {
	shown := strings.Join(lacks[:min(len(lacks), farmLacksShown)], ", ")
	if more := len(lacks) - farmLacksShown; more > 0 {
		shown += fmt.Sprintf(" and %d more", more)
	}
	return shown
}

// markFarmLacks records in result, a farm attempt of the run labelled label, what the farm lacked for it.
// Such a result judged no code, and a line among its causes says so.
// It leaves any other result as it is.
// So it does an attempt that already judged no code, unless its command failed unstopped and sent no whole results file.
// treeDir is the absolute directory on the farm that held the run's files.
// A lack that names it names `.` in its place, so that the lacks of two attempts compare.
func markFarmLacks(result *tierResult, label, treeDir string) {
	if result.noVerdict != "" && !result.resultsMissing {
		return
	}
	lacks := farmLacks(*result)
	if len(lacks) == 0 {
		return
	}
	for i, lacked := range lacks {
		lacks[i] = strings.ReplaceAll(lacked, treeDir, ".")
	}
	result.record.FarmLacks = lacks
	result.record.Outcome = gateslot.OutcomeNoVerdict
	result.causes = append(result.causes, fmt.Sprintf("gate test: %s failed on the farm, which lacks dependencies of the run: %s", label, describeFarmLacks(lacks)))
}
