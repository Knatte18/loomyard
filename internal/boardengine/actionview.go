// actionview.go shows the actions of the board: their section of README.md and what waits on each.

package boardengine

import (
	"slices"
	"strings"
)

// actionsHeading is the section that holds the actions, outside every project.
const actionsHeading = "Actions"

// WaitedOnBy returns the entries of tasks that are not done and name slug in depends_on, in the order of tasks.
func WaitedOnBy(tasks []Task, slug string) []Task {
	return slices.DeleteFunc(slices.Clone(tasks), func(t Task) bool { return !stillWaitsOn(t, slug) })
}

// stillWaitsOn reports whether t is not done and names slug in depends_on.
func stillWaitsOn(t Task, slug string) bool {
	return !isDone(t) && slices.Contains(t.DependsOn, slug)
}

// waitedOnBy returns the slugs of the entries of b that are not done and name slug in depends_on, in render order.
func (b boardView) waitedOnBy(slug string) []string {
	var waiting []string
	for _, twl := range b.ordered {
		if stillWaitsOn(twl.Task, slug) {
			waiting = append(waiting, twl.Slug)
		}
	}
	return waiting
}

// actionsSection renders the actions that are not done as one section of README.md, no line when there is none.
func (b boardView) actionsSection() []string {
	var rows []string
	for _, twl := range b.ordered {
		if twl.Kind != KindAction || isDone(twl.Task) {
			continue
		}
		// The Status column says what the entry cell's draft mark would.
		unmarked := twl.Task
		unmarked.Status = nil
		status := cellText(ActionStatusText(twl.Status))
		if settled := actionSettledText(twl.Task); settled != "" {
			status += cellBreak + cellText(settled)
		}
		rows = append(rows, tableRow([]string{
			cellText(twl.Handle), b.entryCell(unmarked), slugColumnCell(twl.Task, b.out.DesignPrefix), codeSpan(cellText(twl.Script)),
			b.afterCell(twl.Task), strings.Join(b.handlesOf(b.waitedOnBy(twl.Slug)), cellBreak), status,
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
