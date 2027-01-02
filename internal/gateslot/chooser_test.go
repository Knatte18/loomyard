// chooser_test.go covers the choice of the machine a tier run waits on and the weighing a run record keeps.
// It covers the expected run time from the records, each machine's simulated queue, the tie and the move margin.
// It covers a farm-first run, which free farm slots place, and on a full farm its finish here against its wait there.

package gateslot

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

func TestChooseMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		caller = "neve"
		farm   = "septim"
		farm2  = "osl46"
		self   = 4242
		tree   = "/hub/wt"
	)
	now := time.Unix(1_700_000_000, 0)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	// runs returns count records of runs to a verdict of tier0 under key on host, each of wall seconds, started an hour ago.
	runs := func(host, key string, count int, wall float64) []RunRecord {
		var records []RunRecord
		for range count {
			records = append(records, RunRecord{
				Tier: 0, GateKey: key, Host: host, Command: "go test", Outcome: "passed", WallSec: wall, Start: ago(time.Hour),
			})
		}
		return records
	}
	// local holds a record's host as the caller's records name it: none.
	const local = ""
	// weighed returns the record of a run of tier0 under key finalize on host, started at start before now, of wall seconds.
	// Its weighing expected a local run time of expected seconds, scaled by an overrun of overrun.
	weighed := func(host string, start time.Duration, expected, overrun, wall float64) RunRecord {
		return RunRecord{
			Tier: 0, GateKey: "finalize", Host: host, Command: "go test", Outcome: "passed", WallSec: wall, Start: ago(start),
			Placement: &PlacementRecord{Machine: "local", Choice: &ChoiceRecord{LocalRunSec: expected, LocalOverrun: overrun}},
		}
	}
	// busyLocal is this machine's one slot, held by a run of the tier and gate key that started 50 seconds ago.
	busyLocal := LocalQueue{Slots: 1, Holders: []Holder{{Slot: 1, Tier: "tier0", GateKey: "card", Started: ago(50 * time.Second)}}}
	idleFarm := func(slots int) *farmwire.QueueReport { return &farmwire.QueueReport{Slots: slots} }
	const second = time.Second

	tests := []struct {
		name    string
		records []RunRecord
		// retained are the records the machine keeps from before records.
		retained []RunRecord
		priority Priority
		local    LocalQueue
		// farm is the farm's report; nil makes the farm no candidate.
		farm *farmwire.QueueReport
		// second is the report of a second peer listed after the farm, nil for none;
		// wantSecond says the pick is it.
		second      *farmwire.QueueReport
		wantSecond  bool
		localBarred bool
		waiting     Machine
		pinned      Machine
		// farmFirst marks a run whose host is farm-first, and wantFarmFirst a pick its free farm slots decided.
		farmFirst, wantFarmFirst bool
		// wantWaitDecided marks a pick that weighed the finish here against the wait on the farm.
		wantWaitDecided bool
		want            Machine
		// The expected finishes, then each machine's expected run time and wait, which the finishes are the sums of.
		wantLocal, wantFarm                    time.Duration
		wantLocalRT, wantLocalWait, wantFarmRT time.Duration
		wantFarmWait                           time.Duration
		// wantOverrun is the factor this machine's run times are scaled by, 0 for none.
		wantOverrun float64
	}{
		{
			name:    "FreeSlowMachineBeatsBusyFastOne",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 2},
			farm: &farmwire.QueueReport{Slots: 2, Holders: []farmwire.QueueHolder{
				{Since: now, Slots: 2, ExpectedSeconds: 120},
			}},
			want: MachineLocal, wantLocal: 100 * second, wantFarm: 160 * second,
			wantLocalRT: 100 * second, wantFarmRT: 40 * second, wantFarmWait: 120 * second,
		},
		{
			name:    "BusyFastMachineThatFreesFirstWins",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 2},
			farm: &farmwire.QueueReport{Slots: 2, Holders: []farmwire.QueueHolder{
				{Since: ago(90 * time.Second), Slots: 2, ExpectedSeconds: 120},
			}},
			want: MachineFarm, wantLocal: 100 * second, wantFarm: 70 * second,
			wantLocalRT: 100 * second, wantFarmRT: 40 * second, wantFarmWait: 30 * second,
		},
		{
			name: "MedianOfTheTierAndGateKey",
			records: slices.Concat(
				runs(local, "card", 1, 10), runs(local, "card", 1, 20), runs(local, "card", 1, 90),
				runs(local, "finalize", 3, 500), runs(farm, "card", 3, 50),
			),
			local: LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineLocal, wantLocal: 20 * second, wantFarm: 50 * second, wantLocalRT: 20 * second, wantFarmRT: 50 * second,
		},
		{
			name: "FewerThanThreeOfTheKeyTakeEveryKeyOfTheTier",
			records: slices.Concat(
				runs(local, "card", 1, 10), runs(local, "card", 1, 20), runs(local, "finalize", 1, 90), runs(local, "finalize", 1, 100),
				runs(farm, "batch", 3, 50),
			),
			local: LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineFarm, wantLocal: 55 * second, wantFarm: 50 * second, wantLocalRT: 55 * second, wantFarmRT: 50 * second,
		},
		{
			name:    "NoRunOnTheFarmTakesThisMachinesFigure",
			records: runs(local, "card", 3, 30),
			local: LocalQueue{Slots: 1, Holders: []Holder{
				{Slot: 1, Tier: "tier0", GateKey: "card", Started: ago(10 * time.Second)},
			}},
			farm: idleFarm(1),
			want: MachineFarm, wantLocal: 50 * second, wantFarm: 30 * second,
			wantLocalRT: 30 * second, wantLocalWait: 20 * second, wantFarmRT: 30 * second,
		},
		{
			// The recent runs took 2, 3 and 4 times their unscaled expected run time;
			// the second's weighing had scaled it by 2.
			name: "RecentLocalOverrunsScaleThisMachinesRunTimes",
			records: slices.Concat(
				runs(local, "card", 3, 100), runs(farm, "card", 3, 200),
				[]RunRecord{weighed(local, 30*time.Minute, 100, 0, 200), weighed(local, 20*time.Minute, 200, 2, 300)},
				[]RunRecord{weighed(local, 10*time.Minute, 100, 0, 400)},
			),
			local: busyLocal, farm: idleFarm(1),
			want: MachineFarm, wantLocal: 550 * second, wantFarm: 200 * second,
			wantLocalRT: 300 * second, wantLocalWait: 250 * second, wantFarmRT: 200 * second, wantOverrun: 3,
		},
		{
			name: "OverrunsOfAnotherHostOrOverAnHourOldOrUnderTheEstimateScaleNothing",
			records: slices.Concat(
				runs(local, "card", 3, 100), runs(farm, "card", 3, 200),
				[]RunRecord{weighed(local, 2*time.Hour, 100, 0, 400), weighed(farm, 10*time.Minute, 100, 0, 400)},
				[]RunRecord{weighed(local, 5*time.Minute, 100, 0, 50)},
			),
			local: busyLocal, farm: idleFarm(1),
			want: MachineLocal, wantLocal: 150 * second, wantFarm: 200 * second,
			wantLocalRT: 100 * second, wantLocalWait: 50 * second, wantFarmRT: 200 * second,
		},
		{
			name:  "NoRunAnywhereTakesTheTwoAsEqual",
			local: LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineFarm,
		},
		{
			name:    "OnlyTheLatestTwentyRunsCount",
			records: slices.Concat(runs(local, "card", 21, 1000), runs(local, "card", 20, 10), runs(farm, "card", 3, 20)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineLocal, wantLocal: 10 * second, wantFarm: 20 * second, wantLocalRT: 10 * second, wantFarmRT: 20 * second,
		},
		{
			// The farm's own runs of the key are from a slower setup two days back;
			// its recent runs are under other keys.
			name: "RunsStartedOverADayAgoCountAsNone",
			records: slices.Concat(
				runs(local, "card", 3, 350),
				withRecord(runs(farm, "card", 3, 458), func(r *RunRecord) { r.Start = ago(48 * time.Hour) }),
				runs(farm, "batch", 3, 7),
			),
			local: LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineFarm, wantLocal: 350 * second, wantFarm: 350 * second, wantLocalRT: 350 * second, wantFarmRT: 350 * second,
		},
		{
			name: "TheOtherHostsRunsOfTheKeyComeBeforeAHostsOtherKeys",
			records: slices.Concat(
				withRecord(runs(local, "card", 3, 350), func(r *RunRecord) { r.Start = ago(48 * time.Hour) }),
				runs(local, "batch", 3, 7), runs(farm, "card", 3, 100),
			),
			local: LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineFarm, wantLocal: 100 * second, wantFarm: 100 * second, wantLocalRT: 100 * second, wantFarmRT: 100 * second,
		},
		{
			name: "RunsWithNoVerdictCountAsNone",
			records: slices.Concat(
				runs(local, "card", 3, 40), runs(farm, "card", 3, 50),
				withRecord(runs(farm, "card", 3, 1), func(r *RunRecord) { r.Outcome = OutcomeNoVerdict }),
				withRecord(runs(farm, "card", 3, 1), func(r *RunRecord) { r.Carried = true }),
				withRecord(runs(farm, "card", 3, 1), func(r *RunRecord) { r.Abandoned = true }),
				withRecord(runs(farm, "card", 3, 1), func(r *RunRecord) { r.Build = true }),
				withRecord(runs(farm, "card", 3, 1), func(r *RunRecord) { r.Command = "" }),
			),
			local: LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineLocal, wantLocal: 40 * second, wantFarm: 50 * second, wantLocalRT: 40 * second, wantFarmRT: 50 * second,
		},
		{
			name:     "TicketsOfTheRunsPriorityOrAboveWaitAhead",
			records:  slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			priority: PriorityImplementer,
			local: LocalQueue{
				Slots:   1,
				Holders: []Holder{{Slot: 1, Tier: "tier0", GateKey: "card", Started: now}},
				Waiters: []Waiter{
					{Priority: PriorityLockHolder, Tier: "tier0", GateKey: "card", Slots: 1, PID: 1},
					{Priority: PriorityImplementer, Tier: "tier0", GateKey: "card", Slots: 1, PID: 2},
					{Priority: PriorityOther, Tier: "tier0", GateKey: "card", Slots: 1, PID: 3},
					{Priority: PriorityImplementer, Tier: "tier0", GateKey: "card", Slots: 1, PID: self},
				},
			},
			farm: idleFarm(1),
			want: MachineFarm, wantLocal: 160 * second, wantFarm: 50 * second,
			wantLocalRT: 40 * second, wantLocalWait: 120 * second, wantFarmRT: 50 * second,
		},
		{
			name:    "OtherPriorityCallWaitsBehindOtherPriorityWaiters",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local: LocalQueue{Slots: 1, Waiters: []Waiter{
				{Tier: "tier0", GateKey: "card", Slots: 1, PID: 1},
				{Tier: "tier0", GateKey: "card", Slots: 1, PID: 2},
			}},
			farm: idleFarm(1),
			want: MachineFarm, wantLocal: 120 * second, wantFarm: 50 * second,
			wantLocalRT: 40 * second, wantLocalWait: 80 * second, wantFarmRT: 50 * second,
		},
		{
			name:     "HolderWhoseTierRanNowhereInADayTakesItsRunTimeFromTheRetainedRuns",
			records:  slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			retained: withRecord(runs(local, "card", 1, 100), func(r *RunRecord) { r.Tier, r.Start = 1, ago(48*time.Hour) }),
			local:    LocalQueue{Slots: 1, Holders: []Holder{{Slot: 1, Tier: "tier1", GateKey: "card", Started: ago(30 * time.Second)}}},
			farm:     idleFarm(1),
			want:     MachineFarm, wantLocal: 110 * second, wantFarm: 50 * second,
			wantLocalRT: 40 * second, wantLocalWait: 70 * second, wantFarmRT: 50 * second,
		},
		{
			name:    "HolderOfASlotAboveALoweredCountBlocksNone",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 1, Holders: []Holder{{Slot: 2, Tier: "tier0", GateKey: "card", Started: now}}},
			farm:    idleFarm(1),
			want:    MachineLocal, wantLocal: 40 * second, wantFarm: 50 * second, wantLocalRT: 40 * second, wantFarmRT: 50 * second,
		},
		{
			// The holder starts in the future so that reading it as a tier run would show: a start of now gives 0 either way.
			name:    "HolderThatIsNoTierRunFreesNow",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 1, Holders: []Holder{{Slot: 1, Started: now.Add(time.Minute)}}},
			farm:    idleFarm(1),
			want:    MachineLocal, wantLocal: 40 * second, wantFarm: 50 * second, wantLocalRT: 40 * second, wantFarmRT: 50 * second,
		},
		{
			name:    "WaiterOfEverySlotRunsBeforeASingleSlotRun",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 2, Waiters: []Waiter{{Tier: "tier0", GateKey: "card", Slots: 0, PID: 1}}},
			farm:    idleFarm(1),
			want:    MachineFarm, wantLocal: 80 * second, wantFarm: 50 * second,
			wantLocalRT: 40 * second, wantLocalWait: 40 * second, wantFarmRT: 50 * second,
		},
		{
			name:     "FarmRequestsOfTheRunsPriorityOrAboveWaitAhead",
			records:  slices.Concat(runs(local, "card", 3, 60), runs(farm, "card", 3, 50)),
			priority: PriorityImplementer,
			local:    LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{
				Slots:   1,
				Holders: []farmwire.QueueHolder{{Since: ago(10 * time.Second), Slots: 1, ExpectedSeconds: 30}},
				Queued: []farmwire.QueueHolder{
					{Worktree: "/hub/other", Tier: "tier0", Priority: int(PriorityImplementer), Slots: 1, ExpectedSeconds: 25},
					{Worktree: "/hub/other", Tier: "tier0", Priority: int(PriorityOther), Slots: 1, ExpectedSeconds: 999},
					{Worktree: tree, Tier: "tier0", Priority: int(PriorityImplementer), Slots: 1, ExpectedSeconds: 999},
				},
			},
			want: MachineLocal, wantLocal: 60 * second, wantFarm: 95 * second,
			wantLocalRT: 60 * second, wantFarmRT: 50 * second, wantFarmWait: 45 * second,
		},
		{
			name:    "FarmHoldWaitsAheadUntilItsLastHolderEnds",
			records: slices.Concat(runs(local, "card", 3, 60), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{
				Slots:   2,
				Holders: []farmwire.QueueHolder{{Since: ago(10 * time.Second), Slots: 1, ExpectedSeconds: 30}},
				Hold:    "trim",
			},
			want: MachineLocal, wantLocal: 60 * second, wantFarm: 70 * second,
			wantLocalRT: 60 * second, wantFarmRT: 50 * second, wantFarmWait: 20 * second,
		},
		{
			name:    "EqualFinishesGoToTheFarm",
			records: slices.Concat(runs(local, "card", 3, 30), runs(farm, "card", 3, 30)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineFarm, wantLocal: 30 * second, wantFarm: 30 * second, wantLocalRT: 30 * second, wantFarmRT: 30 * second,
		},
		{
			name:    "WaitingLocallyStaysWhenTheFarmIsLessThanATenthEarlier",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 91)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), waiting: MachineLocal,
			want: MachineLocal, wantLocal: 100 * second, wantFarm: 91 * second, wantLocalRT: 100 * second, wantFarmRT: 91 * second,
		},
		{
			name:    "WaitingLocallyMovesWhenTheFarmIsATenthEarlier",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 90)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), waiting: MachineLocal,
			want: MachineFarm, wantLocal: 100 * second, wantFarm: 90 * second, wantLocalRT: 100 * second, wantFarmRT: 90 * second,
		},
		{
			name:    "WaitingOnTheFarmStaysWhenThisMachineIsLessThanATenthEarlier",
			records: slices.Concat(runs(local, "card", 3, 91), runs(farm, "card", 3, 100)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), waiting: MachineFarm,
			want: MachineFarm, wantLocal: 91 * second, wantFarm: 100 * second, wantLocalRT: 91 * second, wantFarmRT: 100 * second,
		},
		{
			name:    "WaitingOnTheFarmMovesWhenThisMachineIsATenthEarlier",
			records: slices.Concat(runs(local, "card", 3, 90), runs(farm, "card", 3, 100)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), waiting: MachineFarm,
			want: MachineLocal, wantLocal: 90 * second, wantFarm: 100 * second, wantLocalRT: 90 * second, wantFarmRT: 100 * second,
		},
		{
			name:    "NoFarmCandidateWaitsLocally",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 1)),
			local:   LocalQueue{Slots: 1},
			want:    MachineLocal,
		},
		{
			name:    "PinnedToTheFarmWaitsThereThoughThisMachineFinishesFirst",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 2},
			farm: &farmwire.QueueReport{Slots: 2, Holders: []farmwire.QueueHolder{
				{Since: now, Slots: 2, ExpectedSeconds: 120},
			}},
			waiting: MachineFarm, pinned: MachineFarm,
			want: MachineFarm, wantLocal: 100 * second, wantFarm: 160 * second,
			wantLocalRT: 100 * second, wantFarmRT: 40 * second, wantFarmWait: 120 * second,
		},
		{
			name:    "PinnedToTheFarmWithNoFarmCandidateWaitsLocally",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 1)),
			local:   LocalQueue{Slots: 1}, pinned: MachineFarm,
			want: MachineLocal,
		},
		{
			name:    "FarmFirstTakesAFreeFarmSlotThoughThisMachineFinishesFirst",
			records: slices.Concat(runs(local, "card", 3, 14), runs(farm, "card", 3, 18)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(2), farmFirst: true,
			want: MachineFarm, wantFarmFirst: true, wantLocal: 14 * second, wantFarm: 18 * second, wantLocalRT: 14 * second, wantFarmRT: 18 * second,
		},
		{
			name:    "FarmFirstWaitingLocallyMovesOnceAFarmSlotFrees",
			records: slices.Concat(runs(local, "card", 3, 14), runs(farm, "card", 3, 18)),
			local:   LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{Slots: 2, Holders: []farmwire.QueueHolder{
				{Since: ago(300 * time.Second), Slots: 1, ExpectedSeconds: 60},
			}},
			waiting: MachineLocal, farmFirst: true,
			want: MachineFarm, wantFarmFirst: true, wantLocal: 14 * second, wantFarm: 18 * second, wantLocalRT: 14 * second, wantFarmRT: 18 * second,
		},
		{
			name:    "FarmFirstRunsHereWhenItFinishesBeforeAFullFarmsSlotComesFree",
			records: slices.Concat(runs(local, "card", 3, 35), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 2},
			farm: &farmwire.QueueReport{Slots: 2, Holders: []farmwire.QueueHolder{
				{Since: now, Slots: 2, ExpectedSeconds: 58},
			}},
			farmFirst: true, wantWaitDecided: true,
			want: MachineLocal, wantLocal: 35 * second, wantFarm: 98 * second,
			wantLocalRT: 35 * second, wantFarmRT: 40 * second, wantFarmWait: 58 * second,
		},
		{
			name:    "FarmFirstQueuesOnAFullFarmWhoseSlotComesFreeFirstThoughItWouldFinishHereEarlier",
			records: slices.Concat(runs(local, "card", 3, 39), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 2},
			farm: &farmwire.QueueReport{Slots: 2, Holders: []farmwire.QueueHolder{
				{Since: now, Slots: 2, ExpectedSeconds: 33},
			}},
			farmFirst: true, wantWaitDecided: true,
			want: MachineFarm, wantLocal: 39 * second, wantFarm: 73 * second,
			wantLocalRT: 39 * second, wantFarmRT: 40 * second, wantFarmWait: 33 * second,
		},
		{
			name:    "FarmFirstWaitingOnTheFarmStaysWhenTheFinishHereIsLessThanATenthEarlierThanItsSlot",
			records: slices.Concat(runs(local, "card", 3, 37), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{Slots: 1, Holders: []farmwire.QueueHolder{
				{Since: now, Slots: 1, ExpectedSeconds: 40},
			}},
			waiting: MachineFarm, farmFirst: true, wantWaitDecided: true,
			want: MachineFarm, wantLocal: 37 * second, wantFarm: 80 * second,
			wantLocalRT: 37 * second, wantFarmRT: 40 * second, wantFarmWait: 40 * second,
		},
		{
			name:    "FarmFirstWaitingBehindAnOverdueHolderMovesHereOnceItHasRunOverForLong",
			records: slices.Concat(runs(local, "card", 3, 35), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{Slots: 1, Holders: []farmwire.QueueHolder{
				{Since: ago(100 * time.Second), Slots: 1, ExpectedSeconds: 60},
			}},
			waiting: MachineFarm, farmFirst: true, wantWaitDecided: true,
			want: MachineLocal, wantLocal: 35 * second, wantFarm: 80 * second,
			wantLocalRT: 35 * second, wantFarmRT: 40 * second, wantFarmWait: 40 * second,
		},
		{
			name:    "AnOverdueHolderEndsNowForARunThatIsNotFarmFirst",
			records: slices.Concat(runs(local, "card", 3, 45), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{Slots: 1, Holders: []farmwire.QueueHolder{
				{Since: ago(100 * time.Second), Slots: 1, ExpectedSeconds: 60},
			}},
			want: MachineFarm, wantLocal: 45 * second, wantFarm: 40 * second, wantLocalRT: 45 * second, wantFarmRT: 40 * second,
		},
		{
			name:    "FarmFirstWaitingOnTheFarmCountsNoRequestBehindItsOwn",
			records: slices.Concat(runs(local, "card", 3, 39), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{
				Slots:   1,
				Holders: []farmwire.QueueHolder{{Since: ago(10 * time.Second), Slots: 1, ExpectedSeconds: 30}},
				Queued: []farmwire.QueueHolder{
					{Worktree: tree, Tier: "tier0", Slots: 1, ExpectedSeconds: 40},
					{Worktree: "/hub/other", Tier: "tier0", Slots: 1, ExpectedSeconds: 999},
				},
			},
			waiting: MachineFarm, farmFirst: true, wantWaitDecided: true,
			want: MachineFarm, wantLocal: 39 * second, wantFarm: 60 * second,
			wantLocalRT: 39 * second, wantFarmRT: 40 * second, wantFarmWait: 20 * second,
		},
		{
			name:    "FarmFirstWithARequestQueuedAheadWeighsItsWait",
			records: slices.Concat(runs(local, "card", 3, 14), runs(farm, "card", 3, 18)),
			local:   LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{Slots: 1, Queued: []farmwire.QueueHolder{
				{Worktree: "/hub/other", Tier: "tier0", Slots: 1, ExpectedSeconds: 25},
			}},
			farmFirst: true, wantWaitDecided: true,
			want: MachineLocal, wantLocal: 14 * second, wantFarm: 43 * second,
			wantLocalRT: 14 * second, wantFarmRT: 18 * second, wantFarmWait: 25 * second,
		},
		{
			name:     "ARequestThatWaitsForTheFarmAloneIsAheadWhateverThePriorities",
			records:  slices.Concat(runs(local, "card", 3, 60), runs(farm, "card", 3, 50)),
			priority: PriorityImplementer,
			local:    LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{Slots: 2, Queued: []farmwire.QueueHolder{
				{Worktree: "/hub/other", Tier: "tier0", Slots: 1, ExpectedSeconds: 30},
				{Worktree: "/hub/other", Tier: "tier2", Slots: 2, ExpectedSeconds: 100, Alone: true},
				{Worktree: "/hub/other", Tier: "tier0", Slots: 1, ExpectedSeconds: 999},
			}},
			want: MachineLocal, wantLocal: 60 * second, wantFarm: 180 * second,
			wantLocalRT: 60 * second, wantFarmRT: 50 * second, wantFarmWait: 130 * second,
		},
		{
			name:     "ALandingPassesARequestThatWaitsForTheFarmAlone",
			records:  slices.Concat(runs(local, "card", 3, 60), runs(farm, "card", 3, 50)),
			priority: PriorityLockHolder,
			local:    LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{Slots: 2, Queued: []farmwire.QueueHolder{
				{Worktree: "/hub/other", Tier: "tier2", Slots: 2, ExpectedSeconds: 100, Alone: true},
			}},
			want: MachineFarm, wantLocal: 60 * second, wantFarm: 50 * second, wantLocalRT: 60 * second, wantFarmRT: 50 * second,
		},
		{
			name:    "FarmFirstBehindAnotherPeersRequestForTheFarmAloneWeighsItsWait",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 1},
			farm: &farmwire.QueueReport{Slots: 2, Alone: &farmwire.AloneRun{
				Peer: farm2, Tier: "tier2", Waiting: true, Since: ago(time.Second), ExpectedSeconds: 100,
			}},
			farmFirst: true, wantWaitDecided: true,
			want: MachineLocal, wantLocal: 40 * second, wantFarm: 150 * second,
			wantLocalRT: 40 * second, wantFarmRT: 50 * second, wantFarmWait: 100 * second,
		},
		{
			name:    "FarmFirstUnderAFarmHoldWeighsTheFinishes",
			records: slices.Concat(runs(local, "card", 3, 14), runs(farm, "card", 3, 18)),
			local:   LocalQueue{Slots: 1}, farm: &farmwire.QueueReport{Slots: 1, Hold: "trim"}, farmFirst: true,
			want: MachineLocal, wantLocal: 14 * second, wantFarm: 18 * second, wantLocalRT: 14 * second, wantFarmRT: 18 * second,
		},
		{
			name:    "FarmOfNoSlotForThisPeerIsNotWaitedOn",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(0), farmFirst: true, wantWaitDecided: true,
			want: MachineLocal, wantLocal: 40 * second, wantFarm: 365*24*time.Hour + 50*second,
			wantLocalRT: 40 * second, wantFarmRT: 50 * second, wantFarmWait: 365 * 24 * time.Hour,
		},
		{
			name:    "AFasterSecondPeerTakesTheRunFromTheFirst",
			records: slices.Concat(runs(local, "card", 3, 200), runs(farm, "card", 3, 100), runs(farm2, "card", 3, 80)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), second: idleFarm(1),
			want: MachineFarm, wantSecond: true, wantLocal: 200 * second, wantFarm: 80 * second, wantLocalRT: 200 * second, wantFarmRT: 80 * second,
		},
		{
			name:    "ASecondPeerInsideTheMarginLeavesTheRunToTheFirst",
			records: slices.Concat(runs(local, "card", 3, 200), runs(farm, "card", 3, 100), runs(farm2, "card", 3, 95)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), second: idleFarm(1),
			want: MachineFarm, wantLocal: 200 * second, wantFarm: 100 * second, wantLocalRT: 200 * second, wantFarmRT: 100 * second,
		},
		{
			name:    "APeerWithNoRunTakesTheFirstRunTimeAnotherCandidateHas",
			records: runs(farm, "card", 3, 100),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), second: idleFarm(1), localBarred: true,
			want: MachineFarm, wantLocal: 100 * second, wantFarm: 100 * second, wantLocalRT: 100 * second, wantFarmRT: 100 * second,
		},
		{
			name:    "ABarredMachineLeavesTheRunToAPeerThoughItFinishesFirst",
			records: slices.Concat(runs(local, "card", 3, 10), runs(farm, "card", 3, 100)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), localBarred: true,
			want: MachineFarm, wantLocal: 10 * second, wantFarm: 100 * second, wantLocalRT: 10 * second, wantFarmRT: 100 * second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			placement := Placement{
				Now: now, Tier: "tier0", GateKey: "card", Slots: 1, Priority: tt.priority, PID: self, Worktree: tree,
				History: NewPlacementHistory(tt.records, caller), Host: caller, Local: tt.local, Waiting: tt.waiting, WaitingPeer: farm, Pinned: tt.pinned,
				FarmFirst: tt.farmFirst, LocalBarred: tt.localBarred,
				Retained: func(string) RunHistory { return NewRunHistory(slices.Concat(tt.retained, tt.records), caller) },
			}
			if tt.farm != nil {
				placement.Farms = append(placement.Farms, FarmQueue{Peer: farm, Host: farm, Report: *tt.farm})
			}
			if tt.second != nil {
				placement.Farms = append(placement.Farms, FarmQueue{Peer: farm2, Host: farm2, Report: *tt.second})
			}
			want := Choice{
				Machine: tt.want, LocalFinish: tt.wantLocal, FarmFinish: tt.wantFarm,
				LocalRunTime: tt.wantLocalRT, FarmRunTime: tt.wantFarmRT, LocalWait: tt.wantLocalWait, FarmWait: tt.wantFarmWait,
				FarmFirst: tt.wantFarmFirst, WaitDecided: tt.wantWaitDecided, LocalOverrun: tt.wantOverrun,
			}
			switch {
			case tt.wantSecond:
				want.Peer, want.FarmHost = farm2, farm2
			case tt.farm != nil:
				want.Peer, want.FarmHost = farm, farm
			}
			if got := ChooseMachine(placement); got != want {
				t.Errorf("ChooseMachine() = %+v; want %+v", got, want)
			}
		})
	}
}

func TestPlacementRecord_KeepsTheInputsThatDecideThePick(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const self = 4242
	tests := []struct {
		name        string
		waiting     Machine
		wantWaiting string
		// farmFirst marks a pick a farm-first run's free farm slots decided.
		farmFirst bool
	}{
		{"ARunThatWaitsNowhereYetRecordsNoWaitingMachine", MachineNone, "", false},
		{"ARunWaitingHereRecordsThisMachine", MachineLocal, "local", false},
		{"ARunWaitingOnTheFarmRecordsTheFarm", MachineFarm, "farm", false},
		{"AFarmFirstPickRecordsThatFarmFirstDecided", MachineNone, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			placement := Placement{
				Priority: PriorityImplementer, PID: self, Waiting: tt.waiting,
				Local: LocalQueue{Slots: 1, Waiters: []Waiter{
					{Priority: PriorityOther, Tier: "tier0", Slots: 1, PID: 1},
					{Priority: PriorityImplementer, Tier: "tier0", Slots: 1, PID: self},
				}},
			}

			record := placement.Record(Choice{Machine: MachineLocal, FarmFirst: tt.farmFirst, LocalOverrun: 2.5})

			// A later weighing reads the overrun back to unscale the local run time this weighing expected.
			if record.LocalOverrun != 2.5 {
				t.Errorf("Record() local overrun = %v; want 2.5", record.LocalOverrun)
			}
			if record.FarmFirst != tt.farmFirst {
				t.Errorf("Record() farm first = %v; want %v", record.FarmFirst, tt.farmFirst)
			}
			if record.Waiting != tt.wantWaiting || record.Priority != int(PriorityImplementer) {
				t.Errorf("Record() waiting %q, priority %d; want waiting %q, priority %d",
					record.Waiting, record.Priority, tt.wantWaiting, int(PriorityImplementer))
			}
			if len(record.LocalWaiters) != 2 || record.LocalWaiters[0].Own || !record.LocalWaiters[1].Own {
				t.Errorf("Record() local waiters = %+v; want only the second, this process's own, marked own", record.LocalWaiters)
			}
		})
	}
}

// withRecord returns records after mutate changed every one of them.
func withRecord(records []RunRecord, mutate func(*RunRecord)) []RunRecord {
	for i := range records {
		mutate(&records[i])
	}
	return records
}
