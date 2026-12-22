// rulingrow.go decides whether the row a run stands at takes a ruling, and whether the run's agents hear of it.

package loomcore

import "fmt"

// decisionWayRuleAtDescribe is the way forward of a ruling made at a row that can change nothing.
const decisionWayRuleAtDescribe = `way forward: file a change to the work as a board note for a new task, in the task's project, with "lym board upsert" and kind note; record a call that asks for no change, such as accepting a gap, by re-running "lym loom decision rule" with --no-change; nothing was written`

// RulingRow is what the row a run stands at makes of a ruling.
// Refusal is empty for a ruling the row takes, and Notify is false whenever Refusal is set.
type RulingRow struct {
	// Refusal is the refusal text, way forward included.
	Refusal string
	// Notify reports whether the run's live agents get a notice of the ruling.
	Notify bool
}

// JudgeRulingRow returns what currentRow makes of a ruling, where describeRow is the row that writes the description.
// noChange is the caller's word that the ruling asks for no change to the work.
// At describeRow only such a ruling is taken, and no agent is notified of it.
// Every other row takes any ruling and notifies.
func JudgeRulingRow(currentRow, describeRow string, noChange bool) RulingRow {
	if currentRow != describeRow {
		return RulingRow{Notify: true}
	}
	if noChange {
		return RulingRow{}
	}
	return RulingRow{Refusal: fmt.Sprintf("the run stands at %s, where no agent can change the work any more; %s", currentRow, decisionWayRuleAtDescribe)}
}
