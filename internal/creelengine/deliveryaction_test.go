// deliveryaction_test.go tables what a probe of a live strand does and when a hook strand is rung or belled.

package creelengine

import (
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeliveryAction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Dispatch", func(t *testing.T) {
		t.Parallel()
		owners := QueuedInject{ID: 2, From: "ly:owner"}
		others := QueuedInject{ID: 1, From: "ly:other"}
		notice := Message{ID: 3}
		tests := []struct {
			name       string
			snap       deliverySnapshot
			creelHooks bool
			wantStep   deliveryStep
			wantInject QueuedInject
			wantNotice Message
		}{
			{name: "InjectWithNoHold", snap: deliverySnapshot{injects: []QueuedInject{others, owners}}, creelHooks: true, wantStep: deliveryTypeInject, wantInject: others},
			{name: "HoldSkipsForTheOwnersInject", snap: deliverySnapshot{injects: []QueuedInject{others, owners}, holdOwner: "ly:owner"}, wantStep: deliveryTypeInject, wantInject: owners},
			{name: "EveryInjectHeldBackWakesAHookStrand", snap: deliverySnapshot{injects: []QueuedInject{others}, holdOwner: "ly:owner"}, creelHooks: true, wantStep: deliveryWakeHook},
			{name: "PaneMailStrandWithANotice", snap: deliverySnapshot{notices: []Message{notice, {ID: 4}}}, wantStep: deliveryTypeNotice, wantNotice: notice},
			{name: "UnreadMailOnlyIsReminded", snap: deliverySnapshot{unread: []Message{{ID: 5}}}, wantStep: deliveryRemind},
			{name: "EmptySnapshotIsReminded", wantStep: deliveryRemind},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				step, inject, notice := deliveryAction(tt.snap, tt.creelHooks)
				if step != tt.wantStep || !reflect.DeepEqual(inject, tt.wantInject) || !reflect.DeepEqual(notice, tt.wantNotice) {
					t.Errorf("deliveryAction(%+v, %v) = %v, %+v, %+v; want %v, %+v, %+v",
						tt.snap, tt.creelHooks, step, inject, notice, tt.wantStep, tt.wantInject, tt.wantNotice)
				}
			})
		}
	})

	t.Run("Wake", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
		ago := func(d time.Duration) time.Time { return now.Add(-d) }
		idle := Idleness{NoTurn: true}
		busy := Idleness{}
		tests := []struct {
			name         string
			facts        hookWakeFacts
			wantNext     hookWakeStep
			wantAnswered bool
		}{
			{name: "EmptySet", facts: hookWakeFacts{waiting: true}},
			{name: "IdlenessDue", facts: hookWakeFacts{ids: []int64{1}, waiting: true}, wantNext: hookWakeReadIdleness},
			{
				name:     "RingableSetOnAStrandWithNoTurnRings",
				facts:    hookWakeFacts{ids: []int64{1}, waiting: true, idleRead: true, idleness: idle},
				wantNext: hookWakeRing,
			},
			{
				name: "NewPostAfterARingRingsAgain",
				facts: hookWakeFacts{
					ids: []int64{1, 2}, mark: wakeMark{ids: []int64{1}, at: ago(time.Minute), answered: true}, waiting: true,
					idleRead: true, idleness: Idleness{NoTurn: true, TurnEndedAt: ago(time.Second)},
				},
				wantNext: hookWakeRing,
			},
			{
				name: "SameSetIsNotRungAgain",
				facts: hookWakeFacts{
					ids: []int64{1}, mark: wakeMark{ids: []int64{1}, at: ago(time.Second)}, waiting: true, idleRead: true, idleness: idle,
				},
			},
			{
				name:  "TurnInProgressRingsNothing",
				facts: hookWakeFacts{ids: []int64{1}, waiting: true, idleRead: true, idleness: busy},
			},
			{
				name: "TurnReadAfterARingMarksItAnswered",
				facts: hookWakeFacts{
					ids: []int64{1}, mark: wakeMark{ids: []int64{1}, at: ago(time.Second)}, waiting: true, idleRead: true, idleness: busy,
				},
				wantAnswered: true,
			},
			{
				name: "AnsweredRingDrawsNoBellWhileItsWaiterIsLive",
				facts: hookWakeFacts{
					ids: []int64{1}, mark: wakeMark{ids: []int64{1}, at: ago(time.Minute), answered: true}, waiting: true,
					idleRead: true, idleness: Idleness{NoTurn: true, TurnEndedAt: ago(time.Second)},
				},
			},
			{
				name: "NoBellWithinTheRingAnswerWindow",
				facts: hookWakeFacts{
					ids: []int64{1}, mark: wakeMark{ids: []int64{1}, at: ago(ringAnswerWindow - time.Second)}, idleRead: true, idleness: idle,
				},
			},
			{
				name: "UnansweredRingPastTheWindowBellsAtOnce",
				facts: hookWakeFacts{
					ids: []int64{1}, mark: wakeMark{ids: []int64{1}, at: ago(ringAnswerWindow)}, waiting: true, idleRead: true, idleness: idle,
				},
				wantNext: hookWakeBell,
			},
			{
				name:     "WaiterEndDue",
				facts:    hookWakeFacts{ids: []int64{1}, idleRead: true, idleness: idle},
				wantNext: hookWakeReadWaiterEnd,
			},
			{
				name:  "NoBellWhileAWaiterIsLive",
				facts: hookWakeFacts{ids: []int64{1}, waiting: true, idleRead: true, idleness: busy},
			},
			{
				name:  "NoBellWithinTheGrace",
				facts: hookWakeFacts{ids: []int64{1}, idleRead: true, idleness: idle, waiterEndRead: true, waiterEnd: ago(bellGrace - time.Second)},
			},
			{
				name:     "BellAfterTheGrace",
				facts:    hookWakeFacts{ids: []int64{1}, idleRead: true, idleness: idle, waiterEndRead: true, waiterEnd: ago(bellGrace)},
				wantNext: hookWakeBell,
			},
			{
				name:  "BelledSetDoesNothing",
				facts: hookWakeFacts{ids: []int64{1}, mark: wakeMark{bellIDs: []int64{1}}},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				facts := tt.facts
				facts.now = now
				next, answered := judgeHookWake(facts)
				if next != tt.wantNext || answered != tt.wantAnswered {
					t.Errorf("judgeHookWake(%+v) = %v, %v; want %v, %v", facts, next, answered, tt.wantNext, tt.wantAnswered)
				}
			})
		}
	})
}
