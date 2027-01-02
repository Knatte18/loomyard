// prebuiltlym.go tells whether a tier run needs a prebuilt `lym` binary for the tests it runs.

package gatecli

import (
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
)

// needsPrebuiltLym reports whether run's tier asks for a prebuilt `lym` and a test the run executes may use it.
// The invocations' run directories resolve against request.root.
// A command that takes no targets, or a run under a scope kind that reads no Go test files, counts as using it.
// A tier that asks for one but whose targets' tests cannot use it logs that it builds none.
func needsPrebuiltLym(run tierRun, request testRequest) bool {
	if !run.tier.PrebuiltLym {
		return false
	}
	if !gateslot.HoldsTargets(run.tier.Command) || !run.readsGoTests(request) || invocationsUseLymBinary(request.root, run.invocations) {
		return true
	}
	logger.Info("gate test: no targeted package's tests use the lym binary, so the tier builds none", "tier", tierName(run.number))
	return false
}

// invocationsUseLymBinary reports whether a test the invocations run may use the prebuilt `lym`.
// An invocation with no target counts as using it, since its tests may be in any package.
// So does one with a target that holds `...` or is no relative or absolute directory.
// A directory target resolves against its invocation's run directory under root.
// It counts when the tests in that directory use the binary.
func invocationsUseLymBinary(root string, invocations []invocation) bool {
	for _, invocation := range invocations {
		if len(invocation.targets) == 0 {
			return true
		}
		dir := resolveRunDir(root, invocation.dir)
		for _, target := range invocation.targets {
			if strings.Contains(target, "...") || !isDirectoryTarget(target) {
				return true
			}
			if impactset.TestsUseLymBinary(resolveRunDir(dir, target)) {
				return true
			}
		}
	}
	return false
}

// isDirectoryTarget reports whether target names a directory as `go` reads a package argument:
// `.` or `..`, a path opening with one of them and a slash, or an absolute path.
func isDirectoryTarget(target string) bool {
	return target == "." || target == ".." || strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || filepath.IsAbs(target)
}
