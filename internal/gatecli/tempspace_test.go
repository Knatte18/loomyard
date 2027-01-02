// tempspace_test.go covers which failed runs a shortage of temporary space keeps from judging the code.

package gatecli

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestARunThatFailsShortOfTempSpaceJudgesNoCodeAndNamesTheSpace(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	ample := tempSpace{freeMB: 9000, sizeMB: 16384}
	short := tempSpace{freeMB: 900, sizeMB: 16384}
	named := []gateslot.Unjudged{{Cause: gateslot.CauseTempSpace, Named: "900 MB free of 16384 MB at /tmp, under 4096 MB"}}
	lacked := gateslot.Unjudged{Cause: gateslot.CauseMissingToolchain, Named: "cc not found"}
	failed := gateslot.RunRecord{Tier: 1, ExitCode: 1}
	tests := []struct {
		name string
		// before and after are the space when the run starts and when it has ended.
		before, after tempSpace
		record        gateslot.RunRecord
		budgetOnly    bool
		// failedHere says a run on another machine passed there and failed in the part that ran on this one.
		failedHere bool
		// failedBuild, when set, is the outcome of a build that failed in place of the run.
		failedBuild *buildOutcome
		want        []gateslot.Unjudged
	}{
		{name: "ShortAtTheEnd", before: ample, after: tempSpace{freeMB: 4000, sizeMB: 15615}, record: failed,
			want: []gateslot.Unjudged{{Cause: gateslot.CauseTempSpace, Named: "4000 MB free of 15615 MB at /tmp, under 4096 MB"}}},
		{name: "ShortAtTheStartAndFreedByTheEnd", before: short, after: ample, record: failed, want: named},
		{name: "Ample", before: ample, after: ample, record: failed},
		{name: "ASmallFilesystemWithAThirdFree", before: tempSpace{freeMB: 700, sizeMB: 2000}, after: tempSpace{freeMB: 700, sizeMB: 2000}, record: failed},
		{name: "AFailedBuild", before: ample, after: short, failedBuild: &buildOutcome{exit: 1}, want: named},
		{name: "AFailedBuildThatLackedAProgram", before: ample, after: short,
			failedBuild: &buildOutcome{exit: 127, unjudged: []gateslot.Unjudged{lacked}}, want: append([]gateslot.Unjudged{lacked}, named...)},
		{name: "APassingRun", before: short, after: short, record: gateslot.RunRecord{Tier: 1}},
		{name: "ARunOnAnotherMachine", before: short, after: short, record: gateslot.RunRecord{Tier: 1, ExitCode: 1, Host: "septim"}},
		{name: "ThePartOnThisMachineOfARunOnAnother", before: ample, after: short, record: gateslot.RunRecord{Tier: 1, ExitCode: 1, Host: "septim"}, failedHere: true, want: named},
		{name: "BudgetFindingsAlone", before: short, after: short, record: failed, budgetOnly: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reading := tt.before
			watch := watchTempSpace("/tmp", time.Hour, func(string) (tempSpace, error) { return reading, nil })
			defer watch.stop()
			reading = tt.after
			exe := &execution{ctx: context.Background(), out: io.Discard, request: testRequest{root: t.TempDir(), stderr: io.Discard}, runLogDir: t.TempDir(), tempSpace: watch}

			result := tierResult{record: tt.record, budgetOnly: tt.budgetOnly, failedHere: tt.failedHere}
			if tt.failedBuild != nil {
				exe.builds = map[gateslot.BuildID]buildOutcome{exe.cfg.BuildOf(gateslot.Tier{}).ID(): *tt.failedBuild}
				result = tierResult{buildFailed: true}
			}

			end := exe.report(tierRun{number: 1}, result, slotWait{})

			if !slices.Equal(end.unjudged, tt.want) {
				t.Errorf("report() judged no code for %+v; want %+v", end.unjudged, tt.want)
			}
		})
	}
}
