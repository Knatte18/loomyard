// notestnotice.go words the line on a passing invocation that reported no test, so its pass is not read as cover.

package gatecli

import (
	"fmt"
	"strings"
)

// judgeEmptyPass returns the line of a passing invocation that reported no test, or "" when nothing is to be said.
// An invocation some of whose test assemblies reported none counts too.
// fails means the pass does not stand:
// a project the invocation tests was never built, or a test process ended before its tests did.
// dir is the invocation's absolute run directory, root the worktree and discovered the invocation's reported test count.
// read is what the invocation's counter read of its output.
// isAbsent reports whether the machine the invocation ran on lacks the file at a path of the worktree.
func judgeEmptyPass(run tierRun, inv invocation, dir, root string, discovered int, read counterResult, isAbsent func(path string) bool) (line string, fails bool) {
	if line := endedEarlyLine(run.number, read.endedEarly); line != "" {
		return line, true
	}
	noSummary := discovered == 0 && read.noSummary
	if line := unrestoredProjectLine(run, inv, dir, root, discovered, isAbsent); line != "" {
		return line, true
	}
	return emptyPassNotice(run, inv, dir, discovered, noSummary), false
}

// emptyPassNotice returns the line that names a passing invocation that reported no test, or "" for any other.
// dir is the invocation's absolute run directory and discovered its reported test count.
// noSummary says that the invocation printed no test summary its counter can read.
func emptyPassNotice(run tierRun, inv invocation, dir string, discovered int, noSummary bool) string {
	if line := emptyShareNotice(run, inv, discovered); line != "" {
		return line
	}
	return noTestNotice(run, inv, dir, discovered, noSummary)
}

// noSummaryClause is what the line on an invocation with no test says when its output held no summary to read.
const noSummaryClause = "its output held no test summary the gate can read"

// emptyShareNotice returns the line of a passing narrowed invocation that reported no test, or "" for any other.
// It covers a runner whose narrowed run passes without a test.
// The scope picks the files by name, and the runner's own config or options may leave their tests out.
func emptyShareNotice(run tierRun, inv invocation, discovered int) string {
	empty := counterKindOf(run.tier).emptyShare
	if !inv.share || discovered > 0 || len(inv.targets) == 0 || empty.cause == "" {
		return ""
	}
	return fmt.Sprintf("gate test: %s ran no test of %s: the run passed and reported no test, %s, so the gate's pass covers none of their tests; way forward: %s",
		tierName(run.number), strings.Join(inv.targets, " "), empty.cause, empty.wayForward)
}

// noTestNotice returns the line of a passing invocation of a kind that names one with no test, or "" for any other.
// discovered and dir are the invocation's reported test count and its run directory.
// A test project exits 0 this way when it sets IsTestProject false unless an MSBuild property is passed.
// It does so too when a run without a build finds no test assembly of it.
// The line names the project, the class filter the scope gave it, both causes and how to run its tests by hand.
// The line reads only the invocation's total, so it cannot tell the cause and names no MSBuild property.
// It sees no skip inside an invocation that ran some test.
// The hand run is offered only while the hub's `gate.refuse_raw` does not list `dotnet test`.
// A run whose args carry a test filter gets a line about the filter instead.
// With noSummary the line says that no summary could be read, and never blames the filter.
func noTestNotice(run tierRun, inv invocation, dir string, discovered int, noSummary bool) string {
	if !run.tier.NamesEmptyInvocation() || discovered > 0 {
		return ""
	}
	project := dir
	if len(inv.targets) > 0 {
		project = strings.Join(inv.targets, " ")
	}
	classes := ""
	if len(inv.terms) > 0 {
		classes = " under the class filter " + strings.Join(inv.terms, "|")
	}
	reported := "reported no test"
	switch {
	case noSummary:
		reported += ", and " + noSummaryClause
	case holdsCallerFilter(run.args):
		return filteredNoTestNotice(run, project, classes)
	}
	return fmt.Sprintf("gate test: %s ran no test of %s%s: dotnet test exited 0 and %s, as it does for a project the build step does not build and for one that sets IsTestProject false unless an MSBuild property is passed, so the gate's pass covers none of its tests; the gate reads only the invocation's total, so it cannot tell which, names no property and sees no skip inside an invocation that ran some test; way forward: check that the solution the build step builds lists the project and builds it; when its project file has an IsTestProject condition, those tests must run and the hub's %s does not list dotnet test, run them by hand with dotnet test <project> -p:<property>=true, the property that condition names, and check that the run's summary line reports them; otherwise report the skipped tests to your parent", tierName(run.number), project, classes, reported, keyName(refuseRawKey))
}

// filteredNoTestNotice returns the line of a passing `vstest` invocation of project that reported no test.
// It covers the case where the call's own words carried a test filter.
// classes is the clause naming the scope's class filter, empty when it set none.
// The filter most likely names a test of a tier the call does not run,
// so the line names the declared tiers of run.otherTiers and the call that runs the test through its own tier.
func filteredNoTestNotice(run tierRun, project, classes string) string {
	tier := tierName(run.number)
	others := "the hub declares no tier besides those this call runs"
	wayForward := "check that the filter selects a test of the project, then re-run the same command"
	if len(run.otherTiers) > 0 {
		others = fmt.Sprintf("the hub also declares %s, which this call does not run, and the test may belong to one of them", tierNames(run.otherTiers))
		wayForward = "run the test through the tier that holds it, with lym gate test --tier <N> <its package or test project> -- <args> and the same words after \"--\""
	}
	return fmt.Sprintf("gate test: %s ran no test of %s%s: dotnet test exited 0 and no test of %s matched the filter among the words after \"--\"; %s; way forward: %s",
		tier, project, classes, project, others, wayForward)
}
