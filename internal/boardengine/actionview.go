// actionview.go shows the actions of the board: their section of README.md and what waits on each.

package boardengine

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/markdownquote"
)

// actionsHeading is the section that holds the actions, outside every project.
const actionsHeading = "Actions"

// WaitedOnBy returns the entries of tasks that wait on action, in the order of tasks:
// those not done that name it in depends_on, and the open tasks whose landing it holds.
func WaitedOnBy(tasks []Task, action Task) []Task {
	return slices.DeleteFunc(slices.Clone(tasks), func(t Task) bool { return !stillWaitsOn(t, action) })
}

// stillWaitsOn reports whether t still waits on action.
// It holds when t is not done and names action in depends_on, or is an open task whose landing it holds.
func stillWaitsOn(t, action Task) bool {
	return !isDone(t) && slices.Contains(t.DependsOn, action.Slug) || isOpenTask(t) && holdsLanding(action, t.Slug)
}

// heldMark returns the mark that follows the name of the entry slug.
// It is empty for an entry whose landing action does not hold.
func heldMark(action Task, slug string) string {
	if holdsLanding(action, slug) {
		return " (held)"
	}
	return ""
}

// waitedOnBy returns the slugs of the entries of b that wait on action, in render order.
func (b boardView) waitedOnBy(action Task) []string {
	var waiting []string
	for _, twl := range b.ordered {
		if stillWaitsOn(twl.Task, action) {
			waiting = append(waiting, twl.Slug)
		}
	}
	return waiting
}

// actionsSection renders, as one section of README.md, every action but those settled as done with no failure.
// It returns no line when there is none.
func (b boardView) actionsSection() []string {
	var rows []string
	for _, twl := range b.ordered {
		if twl.Kind != KindAction || isDone(twl.Task) && twl.ActionFailure == "" {
			continue
		}
		status := cellText(ActionStatusText(shownStatus(twl.Task)))
		if settled := actionSettledText(twl.Task); settled != "" {
			status += cellBreak + cellText(settled)
		}
		var waiting []string
		// Nothing waits on a done action, though an entry may still name it in depends_on.
		if !isDone(twl.Task) {
			waiting = b.waitedOnBy(twl.Task)
		}
		waitingNames := b.handlesOf(waiting)
		for i, slug := range waiting {
			waitingNames[i] += heldMark(twl.Task, slug)
		}
		rows = append(rows, tableRow([]string{
			cellText(twl.Handle), b.entryCell(twl.Task), slugColumnCell(twl.Task, b.out.DesignPrefix), markdownquote.CodeSpan(cellText(twl.Script)),
			b.afterCell(twl.Task), strings.Join(waitingNames, cellBreak), status,
		}))
	}
	if len(rows) == 0 {
		return nil
	}
	header := []string{columnHandle, "Action", columnSlug, "Script", columnAfter, "Waited on by", "Status"}
	lines := []string{
		countedHeading(readmeSectionLevel, actionsHeading, len(rows)), "",
		tableRow(header), tableRow(slices.Repeat([]string{"---"}, len(header))),
	}
	return append(append(lines, rows...), "")
}
