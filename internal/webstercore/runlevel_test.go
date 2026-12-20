// runlevel_test.go tables how a run ends once Master is spawned.

package webstercore_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

func TestRunLevelRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	end := func(outcome string, stall bool) webstercore.MasterEnd {
		return webstercore.ClassifyMasterEnd(webstercore.MasterEndFacts{Outcome: outcome, APIErrorStall: stall})
	}
	settle := func(f webstercore.DoneFacts) webstercore.DoneOutcome {
		return webstercore.SettleDone(f)
	}
	offender := func(b webstercore.BatchDoneFacts) []string {
		b.Number, b.Slug = 1, "alpha"
		return webstercore.BatchDoneOffenders([]webstercore.BatchDoneFacts{b})
	}
	// namesRun reports whether a start failure's clause names the run verb.
	namesRun := func(requirementsUnmet bool) bool {
		return strings.Contains(webstercore.StartFailureWayForward(requirementsUnmet), "lym webster run")
	}

	tests := []struct {
		name string
		got  any
		want any
	}{
		{"DoneEnd", end("done", false), webstercore.MasterEndDone},
		{"DiedEnd", end("died", false), webstercore.MasterEndDied},
		{"TimeoutEnd", end("timeout", false), webstercore.MasterEndTimeout},
		{"UnrecognizedEnd", end("api-error", false), webstercore.MasterEndUnrecognized},
		{"StallOutranksDied", end("died", true), webstercore.MasterEndStall},
		{"TransientStartFailureNamesTheRerun", namesRun(false), true},
		{"UnmetRequirementsNameNoRerun", webstercore.StartFailureWayForward(true), ""},
		{
			"DoneStaysDone",
			settle(webstercore.DoneFacts{Outcome: "done", GateRan: true, GatePassed: true}),
			webstercore.DoneOutcome{Outcome: "done", SummaryDue: true},
		},
		{
			"GateDemotesDone",
			settle(webstercore.DoneFacts{Outcome: "done", GateRan: true, GateStuckReason: "red"}),
			webstercore.DoneOutcome{Outcome: "stuck", StuckReason: "red", GateDemoted: true, SummaryDue: true},
		},
		{
			"AuditDemotesDoneAheadOfTheGate",
			settle(webstercore.DoneFacts{Outcome: "done", AuditStuckReason: "finding", GateRan: true}),
			webstercore.DoneOutcome{Outcome: "stuck", StuckReason: "finding"},
		},
		{
			"StuckKeepsItsReasonAfterTheRebaselineWarning",
			settle(webstercore.DoneFacts{Outcome: "stuck", StuckReason: "own", GateRan: true, RebaselineWarning: "rebaselined"}),
			webstercore.DoneOutcome{Outcome: "stuck", StuckReason: "rebaselined: own", Warnings: []string{"rebaselined"}},
		},
		{
			"WarningOrder",
			settle(webstercore.DoneFacts{
				Outcome:           "done",
				RebaselineWarning: "rebaselined",
				EntryWarnings:     []string{"dropped"},
				RunWarnings:       []string{"audit"},
				FlakyWarnings:     []string{"flaky"},
				ShellWarnings:     []string{"shell"},
			}),
			webstercore.DoneOutcome{Outcome: "done", SummaryDue: true, Warnings: []string{"rebaselined", "dropped", "audit", "flaky", "shell"}},
		},
		{"UnrecordedBatch", offender(webstercore.BatchDoneFacts{}), []string{"01-alpha (never recorded)"}},
		{
			"WaitingBatch",
			offender(webstercore.BatchDoneFacts{Recorded: true, WaitsOnParent: true, Need: "a key"}),
			[]string{"01-alpha (waits on its parent: a key)"},
		},
		{"BegunBatch", offender(webstercore.BatchDoneFacts{Recorded: true}), []string{"01-alpha (begun, not recorded terminal)"}},
		{"StuckBatch", offender(webstercore.BatchDoneFacts{Recorded: true, Terminal: true, Status: "stuck"}), []string{"01-alpha (stuck)"}},
		{"DoneBatchIsNoOffender", offender(webstercore.BatchDoneFacts{Recorded: true, Terminal: true, Status: "done"}), []string(nil)},
		{"ForkShortfall", webstercore.ForkAuditShortfall(1, 2), true},
		{"NoForkShortfall", webstercore.ForkAuditShortfall(2, 2), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("got %#v; want %#v", tt.got, tt.want)
			}
		})
	}
}
