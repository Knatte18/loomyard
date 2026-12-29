// cutshort.go says whether a tier run goes on past a failed command, and words what a failed run left unrun:
// the rest of a package whose test binary ended early, and the commands after the failed one.

package gatecli

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// unrunTestLines returns the failure report's lines on the Go tests a failed run left unrun.
// cutShort are the packages whose test binary ended before its last test.
// left are the invocations of run with a command that may not have run.
// A vet run and a run whose tier counts no `go test -json` events give none.
// A run under -failfast gives the line that names no target, since any of its packages may have left tests unrun.
// The line naming the targets it did not start follows, when it can name them.
func unrunTestLines(run tierRun, request testRequest, cutShort []string, left []invocation) []string {
	kind, declared := run.tier.CounterKind()
	if run.vetStep || !declared || kind != langtable.CounterGoJSON {
		return nil
	}
	if stopsAtFirstFailedTest(run) {
		lines := []string{gateslot.ReportUnrunLine(nil)}
		if targets := callTargets(request.root, run.tier.Dir, left); len(targets) > 0 {
			lines = append(lines, gateslot.ReportUnrunLine(targets))
		}
		return lines
	}
	var lines []string
	for _, pkg := range cutShort {
		lines = append(lines, pkg+gateslot.ReportCutShortSuffix)
	}
	if len(left) > 0 {
		lines = append(lines, gateslot.ReportUnrunLine(callTargets(request.root, run.tier.Dir, left)))
	}
	return lines
}

// goesOnPastFailure reports whether run starts its later commands after one that failed.
// A run of explicit targets does, so that every named package runs, bar one told to stop at the first failed test.
func goesOnPastFailure(run tierRun) bool {
	return run.scopeForm == scopeTargets && !stopsAtFirstFailedTest(run)
}

// stopsAtFirstFailedTest reports whether the command or the args of run tell go test to start no test after a failed one.
func stopsAtFirstFailedTest(run tierRun) bool {
	words := append(strings.Fields(run.tier.Command), run.args...)
	return slices.ContainsFunc(words, func(word string) bool {
		flag, value, valued := strings.Cut(word, "=")
		return (flag == "-failfast" || flag == "--failfast") && (!valued || value == "true")
	})
}

// callTargets returns the targets of invocations as a call of the tier in tierDir takes them.
// A target of an invocation in tierDir stays as it is, and a path of one in another directory is spelled from root.
// It returns none when a target cannot be named so: an option, a word with a space, or no target at all.
func callTargets(root, tierDir string, invocations []invocation) []string {
	var named []string
	for _, call := range invocations {
		dir := resolveRunDir(root, call.dir)
		fromRoot, err := filepath.Rel(root, dir)
		if err != nil || len(call.targets) == 0 {
			return nil
		}
		for _, target := range call.targets {
			if optionWord.MatchString(target) || strings.ContainsAny(target, " \t") {
				return nil
			}
			if dir != resolveRunDir(root, tierDir) && isDirectoryTarget(target) && !filepath.IsAbs(target) {
				target = "./" + path.Join(filepath.ToSlash(fromRoot), target)
			}
			named = append(named, target)
		}
	}
	return named
}
