// stopcount_test.go pins CountAtRow: which stops at a row count toward its halt count, once each.
// It also pins which of lym's settles count toward a class's bound.

package sheddriver

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// historyIndex returns a pointer to index, as a settle record names a halt entry.
func historyIndex(index int) *int {
	return &index
}

func TestCountAtRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	plan := shedengine.HistoryEntry{Producer: "Plan", Outcome: shedengine.Done}
	stuck := shedengine.HistoryEntry{Producer: "Build", Outcome: shedengine.Stuck}
	awaiting := shedengine.HistoryEntry{Producer: "Build", Outcome: shedengine.Awaiting}
	failedKey := StopKey{CurrentProducer: "Build", HistoryLength: 1, State: "failed"}
	blockedKey := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "blocked"}
	awaitingKey := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "awaiting"}
	runningKey := StopKey{CurrentProducer: "Build", HistoryLength: 1, State: "running"}
	record := func(key StopKey, id string, class stopclass.Class, index *int, settler, action string) SettleRecord {
		return SettleRecord{StopKey: key, StopID: id, Class: string(class), HistoryIndex: index, Settler: settler, Action: action, At: driveTestEpoch}
	}
	repeated := stuck
	repeated.Repeats = 2
	routed := stuck
	routed.RoutedTo = "Fix"

	tests := []struct {
		name          string
		history       []shedengine.HistoryEntry
		records       []SettleRecord
		wantHalts     int
		wantLymSettle int
	}{
		{name: "a halt entry with repeats counts one plus its repeats", history: []shedengine.HistoryEntry{plan, repeated}, wantHalts: 3},
		{name: "a Stuck that routed the run on counts nothing", history: []shedengine.HistoryEntry{plan, routed}},
		{
			name: "a stop with no history entry counts once through its identity, whatever settled it",
			records: []SettleRecord{
				record(failedKey, "s-1", stopclass.ClassUnnamed, nil, shedrun.SettlerTackler, shedrun.SettleSpawn),
				record(failedKey, "s-1", stopclass.ClassUnnamed, nil, shedrun.SettlerTackler, shedrun.SettleRestep),
				record(failedKey, "s-1", stopclass.ClassUnnamed, nil, shedrun.SettlerParent, shedrun.SettleHandBack),
			},
			wantHalts: 1,
		},
		{
			name:      "a settle record naming a halt entry adds no stop of its own",
			history:   []shedengine.HistoryEntry{plan, stuck},
			records:   []SettleRecord{record(blockedKey, "s-1", stopclass.ClassUnnamed, historyIndex(1), shedrun.SettlerParent, shedrun.SettleHandBack)},
			wantHalts: 1,
		},
		{
			name:    "a halt entry the tackler resumed counts once, its spawn and re-step records adding nothing",
			history: []shedengine.HistoryEntry{plan, stuck},
			records: []SettleRecord{
				record(blockedKey, "s-1", stopclass.ClassUnnamed, historyIndex(1), shedrun.SettlerTackler, shedrun.SettleSpawn),
				record(blockedKey, "s-1", stopclass.ClassUnnamed, historyIndex(1), shedrun.SettlerTackler, shedrun.SettleRestep),
			},
			wantHalts: 1,
		},
		{
			name:      "a hand-over to a newer build adds nothing to the halt it hands over",
			history:   []shedengine.HistoryEntry{plan, stuck},
			records:   []SettleRecord{record(blockedKey, "s-1", stopclass.ClassUnnamed, historyIndex(1), shedrun.SettlerGoRule, shedrun.SettleHandOver)},
			wantHalts: 1,
		},
		{
			name: "network waits count nothing",
			records: []SettleRecord{
				record(failedKey, "s-1", "", nil, shedrun.SettlerGoRule, shedrun.SettleRestep),
				record(failedKey, "s-2", "", nil, shedrun.SettlerGoRule, shedrun.SettleRestep),
			},
		},
		{
			name:    "an interrupted-reinvoke re-step after a driver wake counts nothing",
			records: []SettleRecord{record(runningKey, "s-1", "", nil, shedrun.SettlerGoRule, shedrun.SettleRestep)},
		},
		{
			name:    "a pause counts nothing",
			records: []SettleRecord{record(StopKey{CurrentProducer: "Build", HistoryLength: 1, State: "paused"}, "s-1", stopclass.ClassPause, nil, shedrun.SettlerParent, shedrun.SettleHandBack)},
		},
		{
			name:    "an escalation the arbiter resumed counts nothing",
			history: []shedengine.HistoryEntry{plan, awaiting},
			records: []SettleRecord{
				record(awaitingKey, "s-1", stopclass.ClassReviewEscalation, historyIndex(1), shedrun.SettlerArbiter, shedrun.SettleSpawn),
				record(awaitingKey, "s-1", stopclass.ClassReviewEscalation, historyIndex(1), shedrun.SettlerArbiter, shedrun.SettleRestep),
			},
		},
		{name: "an escalation the arbiter accepted counts nothing", history: []shedengine.HistoryEntry{plan, awaiting, {Producer: "Build", Outcome: shedengine.Done}}},
		{
			name:    "an escalation the arbiter handed on counts its Awaiting entry once",
			history: []shedengine.HistoryEntry{plan, awaiting},
			records: []SettleRecord{
				record(awaitingKey, "s-1", stopclass.ClassReviewEscalation, historyIndex(1), shedrun.SettlerArbiter, shedrun.SettleSpawn),
				record(awaitingKey, "s-1", stopclass.ClassReviewEscalation, historyIndex(1), shedrun.SettlerParent, shedrun.SettleHandBack),
			},
			wantHalts: 1,
		},
		{
			name:      "a handed-on budget escalation counts its Awaiting entry once",
			history:   []shedengine.HistoryEntry{plan, awaiting},
			records:   []SettleRecord{record(awaitingKey, "s-1", stopclass.ClassBudgetEscalation, historyIndex(1), shedrun.SettlerParent, shedrun.SettleHandBack)},
			wantHalts: 1,
		},
		{
			name:      "an awaiting stop handed back under any class a halt counts counts its Awaiting entry once",
			history:   []shedengine.HistoryEntry{plan, awaiting},
			records:   []SettleRecord{record(awaitingKey, "s-1", stopclass.ClassUnnamed, historyIndex(1), shedrun.SettlerParent, shedrun.SettleHandBack)},
			wantHalts: 1,
		},
		{
			name:    "a wait by design handed back counts nothing",
			history: []shedengine.HistoryEntry{plan, awaiting},
			records: []SettleRecord{record(awaitingKey, "s-1", "", historyIndex(1), shedrun.SettlerParent, shedrun.SettleHandBack)},
		},
		{
			name:    "stops at another row count nothing",
			history: []shedengine.HistoryEntry{plan, {Producer: "Plan", Outcome: shedengine.Stuck}},
			records: []SettleRecord{record(StopKey{CurrentProducer: "Plan", HistoryLength: 1, State: "failed"}, "s-1", stopclass.ClassUnnamed, nil, shedrun.SettlerParent, shedrun.SettleHandBack)},
		},
		{
			name:    "a record written before stops had an identity counts nothing",
			records: []SettleRecord{record(failedKey, "", "", nil, shedrun.SettlerParent, shedrun.SettleHandBack)},
		},
		{
			name: "lym's re-steps of the class count over the whole history, an hour apart, and each stop they settled counts once",
			records: []SettleRecord{
				record(failedKey, "s-1", stopclass.ClassAgentFailure, nil, shedrun.SettlerGoRule, shedrun.SettleRestep),
				func() SettleRecord {
					later := record(failedKey, "s-2", stopclass.ClassAgentFailure, nil, shedrun.SettlerGoRule, shedrun.SettleRestep)
					later.At = driveTestEpoch.Add(time.Hour)
					return later
				}(),
				record(failedKey, "s-3", stopclass.ClassUnnamed, nil, shedrun.SettlerGoRule, shedrun.SettleRestep),
			},
			wantHalts: 3, wantLymSettle: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			halts, lymSettles := CountAtRow(tt.history, tt.records, "Build", stopclass.ClassAgentFailure)
			if halts != tt.wantHalts || lymSettles != tt.wantLymSettle {
				t.Errorf("CountAtRow = (%d, %d); want (%d, %d)", halts, lymSettles, tt.wantHalts, tt.wantLymSettle)
			}
		})
	}
}
