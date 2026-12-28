// aftercell.go names the dependencies an entry still waits on, as the After cell of a row shows them.

package boardengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/markdownquote"
)

// unmetDependencies returns t's dependencies that are not met, in depends_on order.
// A project dependency is judged by its landing members too, and another hub's entry by the record of those entries.
// A dependency on this board's own hub that the board holds no entry for counts as unmet.
func (b boardView) unmetDependencies(t Task) []string {
	var unmet []string
	for _, dep := range t.DependsOn {
		_, _, foreign := ParseForeignRef(dep)
		if _, found := b.bySlug[dep]; (found || foreign) && b.dependencies.met(dep) {
			continue
		}
		unmet = append(unmet, dep)
	}
	return unmet
}

// waitName returns how the board names the dependency dep:
// an entry of this board by its handle, and by its slug when it has none,
// and another hub's entry by the shortname and handle the record gives it, such as `ten:T3`.
// It reports whether the name is a handle of this board.
func (b boardView) waitName(dep string) (string, bool) {
	if entry, found := b.bySlug[dep]; found && entry.Handle != "" {
		return entry.Handle, true
	}
	return b.dependencies.shown(dep), false
}

// handlesOf returns the names of the dependencies deps as a cell shows them, in their order.
// A handle of this board shows as text, and any other name as a code span.
func (b boardView) handlesOf(deps []string) []string {
	var handles []string
	for _, dep := range deps {
		if name, handle := b.waitName(dep); handle {
			handles = append(handles, cellText(name))
		} else {
			handles = append(handles, markdownquote.CodeSpan(name))
		}
	}
	return handles
}

// afterCell returns the After cell of t: the names of its dependencies that are not met, one per line.
func (b boardView) afterCell(t Task) string {
	return strings.Join(b.handlesOf(b.unmetDependencies(t)), cellBreak)
}
