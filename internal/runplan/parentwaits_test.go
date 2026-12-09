// parentwaits_test.go pins the parent waits a batch record keeps: opening, carrying and closing at terminal.
// Tier 0: states built in memory.

package runplan

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParentWaits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	const (
		earlier = "2026-06-01T10:00:00Z"
		middle  = "2026-06-01T11:00:00Z"
		atNow   = "2026-06-01T12:00:00Z"
	)
	tests := []struct {
		name  string
		prior []ParentWait
		// act applies the operation to the batch and returns the waits it produced.
		act  func(b *BatchState) []ParentWait
		want []ParentWait
		// priorKept is set for a read-only operation: the batch's own waits must equal prior afterwards.
		priorKept bool
	}{
		{
			name: "OpenOnNoWaitsAddsOneOpenWait",
			act: func(b *BatchState) []ParentWait {
				b.OpenParentWait(now)
				return b.ParentWaits
			},
			want: []ParentWait{{From: atNow}},
		},
		{
			name:  "OpenWhileLastWaitIsOpenKeepsOneWait",
			prior: []ParentWait{{From: earlier}},
			act: func(b *BatchState) []ParentWait {
				b.OpenParentWait(now)
				return b.ParentWaits
			},
			want: []ParentWait{{From: earlier}},
		},
		{
			name:  "OpenAfterClosedWaitAddsSecond",
			prior: []ParentWait{{From: earlier, To: middle}},
			act: func(b *BatchState) []ParentWait {
				b.OpenParentWait(now)
				return b.ParentWaits
			},
			want: []ParentWait{{From: earlier, To: middle}, {From: atNow}},
		},
		{
			name:      "CarryClosesOpenLastWaitAndLeavesPriorUnchanged",
			prior:     []ParentWait{{From: earlier, To: middle}, {From: middle}},
			act:       func(b *BatchState) []ParentWait { return CarriedParentWaits(b, now) },
			want:      []ParentWait{{From: earlier, To: middle}, {From: middle, To: atNow}},
			priorKept: true,
		},
		{
			name:      "CarryOfClosedWaitsReturnsThemEqual",
			prior:     []ParentWait{{From: earlier, To: middle}},
			act:       func(b *BatchState) []ParentWait { return CarriedParentWaits(b, now) },
			want:      []ParentWait{{From: earlier, To: middle}},
			priorKept: true,
		},
		{
			name: "CarryOfNilPriorIsNil",
			act:  func(*BatchState) []ParentWait { return CarriedParentWaits(nil, now) },
		},
		{
			name:  "MarkTerminalClosesOpenWaitAtItsEndedAt",
			prior: []ParentWait{{From: middle}},
			act: func(b *BatchState) []ParentWait {
				b.MarkTerminal("done", now)
				return b.ParentWaits
			},
			want: []ParentWait{{From: middle, To: atNow}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			batch := &BatchState{ParentWaits: append([]ParentWait(nil), tt.prior...)}
			if diff := cmp.Diff(tt.want, tt.act(batch)); diff != "" {
				t.Errorf("parent waits mismatch (-want +got):\n%s", diff)
			}
			if tt.priorKept {
				if diff := cmp.Diff(tt.prior, batch.ParentWaits); diff != "" {
					t.Errorf("prior waits changed (-want +got):\n%s", diff)
				}
			}
		})
	}
}
