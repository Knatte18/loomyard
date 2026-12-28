// farmthreads_test.go pins the prime dobby's watch of the farms' threads.
// It pins which counts are told, that each change is told once, and whether Slack or the orch is told.

package dobbyengine

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAChangedFarmThreadCountIsToldOnceAndAnUnchangedOneNever(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	start := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	const orchStep = "; way forward: tell the operator so in your pane, with both numbers, and do nothing else about it"
	fall := "[farm threads] the farm septim now lets gate runs use 8 threads; the runs before had 32"
	rise := "[farm threads] the farm septim now lets gate runs use 32 threads; the runs before had 8"
	farm := func(name string, minute, threads int) gateslot.RunRecord {
		run := gateslot.RunRecord{Host: name, Start: start.Add(time.Duration(minute) * time.Minute)}
		run.FarmCPUs.Allowed = threads
		return run
	}
	septim := func(minute, threads int) gateslot.RunRecord { return farm("septim", minute, threads) }
	runLogDir := t.TempDir()

	var slack, orch []string
	var sendErr error
	away, reach := false, SlackReach{ButtonOn: true, Operator: true}
	deps := Deps{
		FarmThreads: FarmThreadDeps{RunLogDir: runLogDir},
		WaitReminders: WaitReminderDeps{
			Away: func() (bool, error) { return away, nil },
			Post: func(_ context.Context, line string) error { slack = append(slack, line); return sendErr },
		},
		KnockOff: KnockOffDeps{Reach: func() (SlackReach, error) { return reach, nil }},
		Notice:   func(_ context.Context, line string) error { orch = append(orch, line); return sendErr },
	}
	geom := Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)}

	for i, step := range []struct {
		name     string
		runs     []gateslot.RunRecord
		away     bool
		buttonOn bool
		sendErr  error
		slack    []string
		orch     []string
	}{
		{name: "first counts", runs: []gateslot.RunRecord{septim(0, 32), farm("neve", 0, 16)}, buttonOn: true},
		{name: "unchanged, and a later run that names no count", runs: []gateslot.RunRecord{septim(1, 32), farm("neve", 1, 16), {Host: "septim", Start: start.Add(90 * time.Second)}}, buttonOn: true},
		{name: "a fall whose send fails", runs: []gateslot.RunRecord{septim(2, 8)}, buttonOn: true, sendErr: errors.New("creel down"), orch: []string{fall + orchStep}},
		{name: "the fall again", runs: []gateslot.RunRecord{septim(2, 8)}, buttonOn: true, orch: []string{fall + orchStep}},
		{name: "the told fall, and an older run recorded late", runs: []gateslot.RunRecord{septim(3, 8), septim(2, 8), septim(1, 32)}, buttonOn: true},
		{name: "a rise while away", runs: []gateslot.RunRecord{septim(4, 32)}, away: true, buttonOn: true, slack: []string{rise}},
		{name: "a fall while away with the button off", runs: []gateslot.RunRecord{septim(5, 8)}, away: true, orch: []string{fall + orchStep}},
	} {
		away, reach.ButtonOn, sendErr = step.away, step.buttonOn, step.sendErr
		slack, orch = nil, nil
		at := start.Add(time.Duration(i) * time.Minute)
		for tier, run := range step.runs {
			// A record's file name holds its second and tier, so the records of one step differ by tier.
			run.Tier = tier
			if _, err := gateslot.WriteRunRecord(runLogDir, run, nil, at); err != nil {
				t.Fatalf("%s: WriteRunRecord() = %v; want nil", step.name, err)
			}
		}
		// Each step runs on a new daemon, so what it knows of the steps before comes from the state record.
		d := &daemon{geom: geom, deps: deps}
		if err := d.watchFarmThreads(context.Background(), at); err != nil {
			t.Errorf("%s: watchFarmThreads() = %v; want nil", step.name, err)
		}
		if !slices.Equal(slack, step.slack) || !slices.Equal(orch, step.orch) {
			t.Errorf("%s: Slack got %q and the orch %q; want %q and %q", step.name, slack, orch, step.slack, step.orch)
		}
	}
}
