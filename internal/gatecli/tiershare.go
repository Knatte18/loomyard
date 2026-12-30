// tiershare.go cuts a directory's narrowed share to what one tier may run of it:
// the test files its all_targets reach, in a command short enough to start.

package gatecli

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// narrowedTargetsBudget bounds the targets a narrowed share renders into one command off Windows, in bytes.
// Linux takes at most 128 KiB in one argument of a process, and the whole command is one argument of the shell.
const narrowedTargetsBudget = 64 << 10

// tierShareOf returns what tier, of the given number, runs of the share derived holds.
// A share of test files keeps those alone that a whole run of tier runs too, and one left with none selects no test.
// It names the changed files that select none of those it keeps.
// When their paths take too much of the command, the tier runs whole, and a line on request.stderr names the reason.
// Any other share keeps what it runs.
// It also names as unselected each changed file whose tests the tier's test filter all leaves out.
func tierShareOf(root string, number int, tier gateslot.Tier, request testRequest, derived derivedShare) tierScope {
	if derived.reaches == nil {
		return shareNamingFilteredChanges(tier, request, derived)
	}
	share := shareInsideAllTargets(root, tier, derived)
	share.unselected = changesWithoutTests(derived.changes, share.modules)
	return shareWithinCommandBudget(number, tier, request, share)
}

// shareNamingFilteredChanges returns the share of derived with the unselected files of a run of tier.
// Those include each changed file whose tests the run's test filter all leaves out.
func shareNamingFilteredChanges(tier gateslot.Tier, request testRequest, derived derivedShare) tierScope {
	share := derived.share
	if derived.unselectedUnder == nil || !strings.Contains(tier.Command, "{filter}") {
		return share
	}
	_, callerFilters := takeCallerFilters(request.args)
	share.unselected = derived.unselectedUnder(andFilters(testFilters(tier, callerFilters)))
	return share
}

// shareInsideAllTargets returns the share of derived with those test files alone that a whole run of tier runs too.
// A share left with none selects no test.
// The share stays as it is when all_targets is blank or holds an absolute path.
func shareInsideAllTargets(root string, tier gateslot.Tier, derived derivedShare) tierScope {
	share, allTargets := derived.share, strings.Fields(tier.AllTargets)
	if len(allTargets) == 0 || slices.ContainsFunc(allTargets, filepath.IsAbs) {
		return share
	}
	dir := resolveRunDir(root, tier.Dir)
	var modules []moduleTargets
	for _, module := range share.modules {
		module.targets = slices.DeleteFunc(slices.Clone(module.targets), func(file string) bool { return !derived.reaches(dir, tier, file) })
		if len(module.targets) > 0 {
			modules = append(modules, module)
		}
	}
	if len(modules) == 0 {
		return tierScope{noTests: true}
	}
	share.modules = modules
	return share
}

// shareWithinCommandBudget returns share, or a whole share when the targets of one of its modules pass the budget.
// A line on request.stderr then names the reason.
func shareWithinCommandBudget(number int, tier gateslot.Tier, request testRequest, share tierScope) tierScope {
	budget := narrowedTargetsBudget
	if runtime.GOOS == "windows" {
		budget = greenCommandBudget
	}
	placeholders := strings.Count(tier.Command, "{targets}") + strings.Count(tier.Command, gateslot.TestTargetsPlaceholder)
	for _, module := range share.modules {
		// Each target may get a pair of quotes.
		size := placeholders * (len(strings.Join(module.targets, " ")) + 2*len(module.targets))
		if size > budget {
			printLine(request.stderr, fmt.Sprintf("gate test: the change selects %d targets of %s, which take %d bytes of its command, over the budget of %d, so %s runs whole",
				len(module.targets), tierName(number), size, budget, tierName(number)))
			return tierScope{whole: true}
		}
	}
	return share
}
