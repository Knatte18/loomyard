// writergate.go holds the drift gate of a writer that leaves an intended change unfixed for the run's parent.
// It tells the writer of each unexpected value once until a check passes.
// It ends on the values the writer left as they were.

package driftengine

import (
	"context"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The ways forward of a writer's drift gate: for the writer while it still has a value to fix, and for the parent after.
const (
	writerCellWayForward = "way forward: fix the code so the value returns to its baseline, and check the fix with lym drift check before you end your turn; " +
		"when the change is intended, leave it: a value that still stands unchanged at the next check is left to the parent's lym drift amend"
	handedOverWayForward = "way forward: the parent runs lym drift amend <slug> --entries <file> to expect an intended change; " +
		"to have the writer restore a value, the parent records which one with lym loom decision add, " +
		"or, once the task's scope is closed, with lym loom decision rule; lym drift check lists every value"
)

// WriterDriftGate is the drift gate of one writer session at a time.
// It remembers the unexpected cells the session was last re-prompted with.
// It is not safe for concurrent use.
type WriterDriftGate struct {
	deps Deps
	told map[Cell]bool
}

// NewWriterDriftGate returns a gate over d whose writer has been told nothing yet.
func NewWriterDriftGate(d Deps) *WriterDriftGate {
	return &WriterDriftGate{deps: d}
}

// Forget readies the gate for a new writer session, which has been told nothing.
func (g *WriterDriftGate) Forget() {
	g.told = nil
}

// Check runs the drift check and judges its report for the writer.
// An unexpected cell that a re-prompt already named and that still stands with the same values is the parent's to settle.
// When no other unexpected cell is left, the failure is `Terminal` and its findings name `lym drift amend`.
// Otherwise the findings ask the writer to fix the other cells alone.
// A passing check clears what the writer was told.
func (g *WriterDriftGate) Check() (shuttleengine.GateResult, error) {
	report, result, err := judgeDrift(context.Background(), g.deps)
	if err == nil && result.Passed {
		g.told = nil
	}
	if err != nil || result.Passed || result.Terminal || report.CaptureFault != "" {
		return result, err
	}

	var fresh, left []ClassifiedCell
	for _, cell := range report.Unexpected() {
		if g.told[cell.Cell] {
			left = append(left, cell)
		} else {
			fresh = append(fresh, cell)
		}
	}
	if len(fresh) == 0 {
		return shuttleengine.GateResult{Findings: report.handedOverFindings(left), Terminal: true}, nil
	}
	return shuttleengine.GateResult{
		Findings:   report.writerFindings(fresh, left),
		Reprompted: &toldCells{gate: g, cells: report.Unexpected()},
	}, nil
}

// toldCells records the cells of one failing check as told once its re-prompt reached the writer.
type toldCells struct {
	gate  *WriterDriftGate
	cells []ClassifiedCell
}

// RecordReprompt implements shuttleengine.RepromptRecorder.
func (t *toldCells) RecordReprompt() {
	t.gate.told = make(map[Cell]bool, len(t.cells))
	for _, cell := range t.cells {
		t.gate.told[cell.Cell] = true
	}
}

// writerFindings renders the findings of a failure the writer is asked to act on.
// It asks for a fix of the fresh cells, and names the left ones as no longer the writer's.
func (r CheckReport) writerFindings(fresh, left []ClassifiedCell) string {
	lines := r.faultLines()
	for _, cell := range fresh {
		lines = append(lines, "unexpected cell: "+describeCell(cell))
	}
	lines = append(lines, writerCellWayForward)
	if len(left) > 0 {
		lines = append(lines, "do not fix these, which you left as they were and which go to the parent: "+cappedFindings(describeCells(left)))
	}
	return strings.Join(lines, "\n")
}

// handedOverFindings renders the findings of a gate that ends on the cells the writer left.
// It names the unchangeable cells beside them, since the same amendment settles both.
func (r CheckReport) handedOverFindings(left []ClassifiedCell) string {
	text := "the drift gate ended without asking the writer again: every unexpected value left was named to the writer before and still stands: " +
		cappedFindings(describeCells(left))
	if metadata := r.unchangeable(); len(metadata) > 0 {
		text += "; no code change can move these, which the same file marks under metadata: {files: [<case>], keys: [<key>]}: " +
			cappedFindings(describeCells(metadata))
	}
	return strings.Join(append(r.faultLines(), fmt.Sprintf("%s; %s", text, handedOverWayForward)), "\n")
}

// describeCells names each cell as describeCell does.
func describeCells(cells []ClassifiedCell) []string {
	described := make([]string, len(cells))
	for i, cell := range cells {
		described[i] = describeCell(cell)
	}
	return described
}
