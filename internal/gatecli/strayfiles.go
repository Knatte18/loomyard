// strayfiles.go lists the untracked files a tier run is checked against for the files it leaves in the worktree.
// It also warns of a run that goes unchecked.

package gatecli

import (
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/logger"
)

// untrackedBeforeRun returns the listing a tier run is checked against, taken before its first attempt.
// A run with no invocation runs no command, so it takes no listing and reports false.
// The third value is the warning of a failed listing, empty otherwise.
func untrackedBeforeRun(run tierRun, request testRequest) (map[string]bool, bool, string) {
	if len(run.invocations) == 0 {
		return nil, false, ""
	}
	return listUntrackedOrWarn(gaterun.UntrackedFiles, request, tierName(run.number))
}

// listUntrackedOrWarn returns the untracked, non-ignored files under the request's root, as list lists them.
// When list fails it reports false.
// It then prints to stderr and logs the warning that the tier's run is not checked, and returns the warning.
// The warning is empty when list succeeds.
func listUntrackedOrWarn(list func(root string) (map[string]bool, error), request testRequest, tier string) (map[string]bool, bool, string) {
	files, err := list(request.root)
	if err != nil {
		return nil, false, warnUnchecked(request, tier, err)
	}
	return files, true, ""
}

// withUncheckedWarning returns result with the warning line that its run is not checked at the head of its log.
// An empty warning leaves result as it is.
func withUncheckedWarning(result tierResult, warning string) tierResult {
	if warning != "" {
		result.log = append([]byte(warning+"\n"), result.log...)
	}
	return result
}

// warnUnchecked prints to stderr and logs the warning that the tier's run is not checked for the files it leaves.
// It returns the warning.
// cause is why the untracked files of the request's root could not be listed.
func warnUnchecked(request testRequest, tier string, cause error) string {
	line := gaterun.UncheckedLine(tier, request.root, cause)
	logger.Warn(line)
	printLine(request.stderr, line)
	return line
}
