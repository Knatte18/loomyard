// rulingrow_test.go covers which rows take a ruling and which notify the run's agents of it.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestJudgeRulingRow pins that the Describe row takes only a ruling that asks for no change, and notifies nobody.
// A row on either side of it takes every ruling and notifies.
func TestJudgeRulingRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const refusal = `the run stands at Describe, where no agent can change the work any more; way forward: file a change to the work as a board note for a new task, in the task's project, with "lym board upsert" and kind note; record a call that asks for no change, such as accepting a gap, by re-running "lym loom decision rule" with --no-change; nothing was written`
	tests := []struct {
		row      string
		noChange bool
		want     loomcore.RulingRow
	}{
		{"Describe", false, loomcore.RulingRow{Refusal: refusal}},
		{"Describe", true, loomcore.RulingRow{}},
		{"Code-Bouncer", false, loomcore.RulingRow{Notify: true}},
		{"PR-Review", false, loomcore.RulingRow{Notify: true}},
		{"PR-Review", true, loomcore.RulingRow{Notify: true}},
	}
	for _, tt := range tests {
		if got := loomcore.JudgeRulingRow(tt.row, "Describe", tt.noChange); got != tt.want {
			t.Errorf("JudgeRulingRow(%q, Describe, %v) = %+v; want %+v", tt.row, tt.noChange, got, tt.want)
		}
	}
}
