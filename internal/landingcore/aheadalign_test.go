// aheadalign_test.go checks the ahead-align run and turn choices over made-up facts.

package landingcore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNextAheadAlignStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.AheadAlignFacts
	wrong := []string{"no entry covers\nF1", "bad title"}
	tests := []struct {
		name    string
		facts   facts
		want    landingcore.AheadAlignStep
		failure []string
	}{
		{"no seats", facts{}, landingcore.AheadAlignFailNoSeats, nil},
		{"the record is read", facts{SeatsWired: true}, landingcore.AheadAlignReadRecord, nil},
		{"undecodable record halts", facts{Last: landingcore.AheadAlignReadRecord, Undecodable: true}, landingcore.AheadAlignHalt, nil},
		{"spent record starts fresh", facts{Last: landingcore.AheadAlignReadRecord, Spent: 3, Turns: 3}, landingcore.AheadAlignStartFresh, nil},
		{"turns left run", facts{Last: landingcore.AheadAlignReadRecord, Spent: 2, Turns: 3}, landingcore.AheadAlignRun, nil},
		{"check error outranks the rest", facts{Last: landingcore.AheadAlignRun, GateFailed: true, StartFailed: true, RunFailed: true}, landingcore.AheadAlignFailGate, nil},
		{"no start restores the record", facts{Last: landingcore.AheadAlignRun, StartFailed: true, RunFailed: true}, landingcore.AheadAlignRestoreRecord, nil},
		{"failed run", facts{Last: landingcore.AheadAlignRun, RunFailed: true, Passed: true}, landingcore.AheadAlignFailRun, nil},
		{"a pass removes the record", facts{Last: landingcore.AheadAlignRun, Passed: true}, landingcore.AheadAlignRemoveRecord, nil},
		{"unchecked session is a failure", facts{Last: landingcore.AheadAlignRun, Row: "row", SessionRef: "s1", ReportPath: "r.yaml"}, landingcore.AheadAlignReportFailure, []string{"of row ", "ended before its report was checked", "session: s1", "report: r.yaml"}},
		{"failure joins the problems on one line", facts{Last: landingcore.AheadAlignRun, Problems: wrong}, landingcore.AheadAlignReportFailure, []string{"no entry covers F1; bad title"}},
		{"a passed session is not read again", facts{Last: landingcore.AheadAlignCheckTurn, Passed: true}, landingcore.AheadAlignPassTurn, nil},
		{"the report is read", facts{Last: landingcore.AheadAlignCheckTurn}, landingcore.AheadAlignReadReport, nil},
		{"no problem passes", facts{Last: landingcore.AheadAlignReadReport, Spent: 3, Turns: 3}, landingcore.AheadAlignPassTurn, nil},
		{"the turn cap is terminal", facts{Last: landingcore.AheadAlignReadReport, Problems: wrong, Spent: 3, Turns: 3}, landingcore.AheadAlignEndTerminal, nil},
		{"a turn left is charged", facts{Last: landingcore.AheadAlignReadReport, Problems: wrong, Spent: 2, Turns: 3}, landingcore.AheadAlignChargeTurn, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.NextAheadAlignStep(tt.facts); got != tt.want {
				t.Errorf("NextAheadAlignStep = %d; want %d", got, tt.want)
			}
			if tt.failure == nil {
				return
			}
			got := landingcore.AheadAlignFailure(tt.facts)
			for _, name := range tt.failure {
				if !strings.Contains(got, name) {
					t.Errorf("AheadAlignFailure = %q; want it to name %q", got, name)
				}
			}
		})
	}
}
