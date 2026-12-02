// chooser_test.go covers the choice of the machine a tier run waits on.
// It covers the expected run time from the records, each machine's simulated queue, the tie and the move margin.

package gateslot

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestChooseMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		caller = "neve"
		farm   = "septim"
		self   = 4242
		tree   = "/hub/wt"
	)
	now := time.Unix(1_700_000_000, 0)
	// runs returns count records of runs to a verdict of tier0 under key on host, each of wall seconds.
	runs := func(host, key string, count int, wall float64) []RunRecord {
		var records []RunRecord
		for range count {
			records = append(records, RunRecord{Tier: 0, GateKey: key, Host: host, Command: "go test", Outcome: "passed", WallSec: wall})
		}
		return records
	}
	// local holds a record's host as the caller's records name it: none.
	const local = ""
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	idleFarm := func(slots int) *farmwire.QueueReport { return &farmwire.QueueReport{Slots: slots} }

	tests := []struct {
		name     string
		records  []RunRecord
		priority Priority
		local    LocalQueue
		// farm is the farm's report; nil makes the farm no candidate.
		farm       *farmwire.QueueReport
		waiting    Machine
		pinned     Machine
		want       Machine
		wantLocal  time.Duration
		wantFarm   time.Duration
		wantFarmRT time.Duration
	}{
		{
			name:    "FreeSlowMachineBeatsBusyFastOne",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 2},
			farm: &farmwire.QueueReport{Slots: 2, Holders: []farmwire.QueueHolder{
				{Since: now, Slots: 2, ExpectedSeconds: 120},
			}},
			want: MachineLocal, wantLocal: 100 * time.Second, wantFarm: 160 * time.Second, wantFarmRT: 40 * time.Second,
		},
		{
			name:    "BusyFastMachineThatFreesFirstWins",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 40)),
			local:   LocalQueue{Slots: 2},
			farm: &farmwire.QueueReport{Slots: 2, Holders: []farmwire.QueueHolder{
				{Since: ago(90 * time.Second), Slots: 2, ExpectedSeconds: 120},
			}},
			want: MachineFarm, wantLocal: 100 * time.Second, wantFarm: 70 * time.Second, wantFarmRT: 40 * time.Second,
		},
		{
			name: "MedianOfTheTierAndGateKey",
			records: slices.Concat(
				runs(local, "card", 1, 10), runs(local, "card", 1, 20), runs(local, "card", 1, 90),
				runs(local, "finalize", 3, 500), runs(farm, "card", 3, 50),
			),
			local: LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineLocal, wantLocal: 20 * time.Second, wantFarm: 50 * time.Second, wantFarmRT: 50 * time.Second,
		},
		{
			name: "FewerThanThreeOfTheKeyTakeEveryKeyOfTheTier",
			records: slices.Concat(
				runs(local, "card", 1, 10), runs(local, "card", 1, 20), runs(local, "finalize", 1, 90), runs(local, "finalize", 1, 100),
				runs(farm, "card", 3, 50),
			),
			local: LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineFarm, wantLocal: 55 * time.Second, wantFarm: 50 * time.Second, wantFarmRT: 50 * time.Second,
		},
		{
			name:    "NoRunOnTheFarmTakesThisMachinesFigure",
			records: runs(local, "card", 3, 30),
			local: LocalQueue{Slots: 1, Holders: []Holder{
				{Slot: 1, Tier: "tier0", GateKey: "card", Started: ago(10 * time.Second)},
			}},
			farm: idleFarm(1),
			want: MachineFarm, wantLocal: 50 * time.Second, wantFarm: 30 * time.Second, wantFarmRT: 30 * time.Second,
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
			want: MachineLocal, wantLocal: 10 * time.Second, wantFarm: 20 * time.Second, wantFarmRT: 20 * time.Second,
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
			want: MachineLocal, wantLocal: 40 * time.Second, wantFarm: 50 * time.Second, wantFarmRT: 50 * time.Second,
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
			want: MachineFarm, wantLocal: 160 * time.Second, wantFarm: 50 * time.Second, wantFarmRT: 50 * time.Second,
		},
		{
			name:    "OtherPriorityCallWaitsBehindOtherPriorityWaiters",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local: LocalQueue{Slots: 1, Waiters: []Waiter{
				{Tier: "tier0", GateKey: "card", Slots: 1, PID: 1},
				{Tier: "tier0", GateKey: "card", Slots: 1, PID: 2},
			}},
			farm: idleFarm(1),
			want: MachineFarm, wantLocal: 120 * time.Second, wantFarm: 50 * time.Second, wantFarmRT: 50 * time.Second,
		},
		{
			name:    "HolderOfASlotAboveALoweredCountBlocksNone",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 1, Holders: []Holder{{Slot: 2, Tier: "tier0", GateKey: "card", Started: now}}},
			farm:    idleFarm(1),
			want:    MachineLocal, wantLocal: 40 * time.Second, wantFarm: 50 * time.Second, wantFarmRT: 50 * time.Second,
		},
		{
			// The holder starts in the future so that reading it as a tier run would show: a start of now gives 0 either way.
			name:    "HolderThatIsNoTierRunFreesNow",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 1, Holders: []Holder{{Slot: 1, Started: now.Add(time.Minute)}}},
			farm:    idleFarm(1),
			want:    MachineLocal, wantLocal: 40 * time.Second, wantFarm: 50 * time.Second, wantFarmRT: 50 * time.Second,
		},
		{
			name:    "WaiterOfEverySlotRunsBeforeASingleSlotRun",
			records: slices.Concat(runs(local, "card", 3, 40), runs(farm, "card", 3, 50)),
			local:   LocalQueue{Slots: 2, Waiters: []Waiter{{Tier: "tier0", GateKey: "card", Slots: 0, PID: 1}}},
			farm:    idleFarm(1),
			want:    MachineFarm, wantLocal: 80 * time.Second, wantFarm: 50 * time.Second, wantFarmRT: 50 * time.Second,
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
			want: MachineLocal, wantLocal: 60 * time.Second, wantFarm: 95 * time.Second, wantFarmRT: 50 * time.Second,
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
			want: MachineLocal, wantLocal: 60 * time.Second, wantFarm: 70 * time.Second, wantFarmRT: 50 * time.Second,
		},
		{
			name:    "EqualFinishesGoToTheFarm",
			records: slices.Concat(runs(local, "card", 3, 30), runs(farm, "card", 3, 30)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1),
			want: MachineFarm, wantLocal: 30 * time.Second, wantFarm: 30 * time.Second, wantFarmRT: 30 * time.Second,
		},
		{
			name:    "WaitingLocallyStaysWhenTheFarmIsLessThanATenthEarlier",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 91)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), waiting: MachineLocal,
			want: MachineLocal, wantLocal: 100 * time.Second, wantFarm: 91 * time.Second, wantFarmRT: 91 * time.Second,
		},
		{
			name:    "WaitingLocallyMovesWhenTheFarmIsATenthEarlier",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 90)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), waiting: MachineLocal,
			want: MachineFarm, wantLocal: 100 * time.Second, wantFarm: 90 * time.Second, wantFarmRT: 90 * time.Second,
		},
		{
			name:    "WaitingOnTheFarmStaysWhenThisMachineIsLessThanATenthEarlier",
			records: slices.Concat(runs(local, "card", 3, 91), runs(farm, "card", 3, 100)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), waiting: MachineFarm,
			want: MachineFarm, wantLocal: 91 * time.Second, wantFarm: 100 * time.Second, wantFarmRT: 100 * time.Second,
		},
		{
			name:    "WaitingOnTheFarmMovesWhenThisMachineIsATenthEarlier",
			records: slices.Concat(runs(local, "card", 3, 90), runs(farm, "card", 3, 100)),
			local:   LocalQueue{Slots: 1}, farm: idleFarm(1), waiting: MachineFarm,
			want: MachineLocal, wantLocal: 90 * time.Second, wantFarm: 100 * time.Second, wantFarmRT: 100 * time.Second,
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
			want: MachineFarm, wantLocal: 100 * time.Second, wantFarm: 160 * time.Second, wantFarmRT: 40 * time.Second,
		},
		{
			name:    "PinnedToTheFarmWithNoFarmCandidateWaitsLocally",
			records: slices.Concat(runs(local, "card", 3, 100), runs(farm, "card", 3, 1)),
			local:   LocalQueue{Slots: 1}, pinned: MachineFarm,
			want: MachineLocal,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			placement := Placement{
				Now: now, Tier: "tier0", GateKey: "card", Slots: 1, Priority: tt.priority, PID: self, Worktree: tree,
				Records: tt.records, Host: caller, Local: tt.local, Waiting: tt.waiting, Pinned: tt.pinned,
			}
			if tt.farm != nil {
				placement.Farm = &FarmQueue{Host: farm, Report: *tt.farm}
			}
			want := Choice{Machine: tt.want, LocalFinish: tt.wantLocal, FarmFinish: tt.wantFarm, FarmRunTime: tt.wantFarmRT}
			if got := ChooseMachine(placement); got != want {
				t.Errorf("ChooseMachine() = %+v; want %+v", got, want)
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
