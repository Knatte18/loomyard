// finalize_hold_test.go drives Finalize over a real parent lock and landing queue while a hold stands on the landing.

package landingshed

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// heldLanding is a gate fixture whose landing a hold can stand on.
type heldLanding struct {
	*finalizeGateFixture
	queue *landingqueue.Store
	// standing reports that the hold stands, and written that it was written once.
	standing, written bool
	// unread is the error each read of the hold gives while it stands;
	// nil makes the action A3 the holder.
	unread error
	// statuses are the details shown on the run's board status, in order.
	statuses []string
}

// newHeldLanding builds a Finalize with a landing queue and the hold seams of a heldLanding.
func newHeldLanding(t *testing.T) *heldLanding {
	t.Helper()
	h := &heldLanding{
		finalizeGateFixture: newFinalizeGateFixture(t),
		queue:               &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }},
	}
	h.fz.guard = newParentGuard(h.deps)
	h.fz.deps.Queue = h.queue
	h.fz.deps.RecordsHead = func() (string, error) { return "records-head", nil }
	h.fz.deps.Hold = HoldDeps{
		Actions: func() ([]string, error) {
			switch {
			case !h.standing:
				return nil, nil
			case h.unread != nil:
				return nil, h.unread
			}
			return []string{"A3"}, nil
		},
		ShowStatus: func(detail string) error {
			h.statuses = append(h.statuses, detail)
			return nil
		},
	}
	h.fz.deps.Gather = GatherDeps{
		Now:   func() time.Time { return gateMarkStart },
		Sleep: func(context.Context, time.Duration) error { return errors.New("no wait was expected") },
	}
	return h
}

// write writes the hold, once however often it is called.
func (h *heldLanding) write() {
	if !h.written {
		h.standing, h.written = true, true
	}
}

func TestFinalize_AHeldRunWaitsOutsideTheQueueUntilTheHoldEnds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// arm makes the hold get written at the point of the landing the row is about.
		arm          func(h *heldLanding)
		unread       error
		wantHold     string
		wantStatuses []string
		// wantGates is how many gates ran when the wait began.
		wantGates int
	}{
		{
			name:         "HeldBeforeFinalize",
			arm:          func(h *heldLanding) { h.write() },
			wantHold:     "action A3",
			wantStatuses: []string{"A3", ""},
		},
		{
			name:     "UnreadableBoard",
			arm:      func(h *heldLanding) { h.write() },
			unread:   errors.New("board.json: unexpected end of JSON input"),
			wantHold: "an unreadable board",
		},
		{
			name: "WrittenWhileTheRunWaitedForTheParentLock",
			arm: func(h *heldLanding) {
				h.fz.deps.Reconcile = func() (fabriclayout.OriginReport, error) {
					if _, held, _ := h.deps.Lock.Store.Read("main"); held {
						h.write()
					}
					return fabriclayout.OriginReport{}, nil
				}
			},
			wantHold:     "action A3",
			wantStatuses: []string{"A3", ""},
		},
		{
			name: "WrittenAfterTheGate",
			arm: func(h *heldLanding) {
				h.fz.deps.CommitParentRecords = func() error { h.write(); return nil }
			},
			wantHold:     "action A3",
			wantStatuses: []string{"A3", ""},
			wantGates:    1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHeldLanding(t)
			h.unread = tt.unread
			tt.arm(h)
			sleeps := 0
			h.fz.deps.Gather.Sleep = func(context.Context, time.Duration) error {
				sleeps++
				if _, held, err := h.deps.Lock.Store.Read("main"); err != nil || held || len(h.merger.calls) != 0 {
					t.Errorf("during the wait: parent lock held = %v, %v, parent-side merges = %d; want neither", held, err, len(h.merger.calls))
				}
				if entry, found, err := h.queue.Read("me"); err != nil || found {
					t.Errorf("own queue entry during the wait = %+v, %v, %v; want none", entry, found, err)
				}
				wait, found, err := parentlock.ReadWait(h.deps.Lock.WaitPath, func(int, string) bool { return true })
				if err != nil || !found || wait.Hold != tt.wantHold {
					t.Errorf("wait record during the wait = %+v, %v, %v; want one held by %q", wait, found, err, tt.wantHold)
				}
				if h.gate.fake.verifyCalls != tt.wantGates {
					t.Errorf("gates before the wait = %d; want %d", h.gate.fake.verifyCalls, tt.wantGates)
				}
				h.standing = false
				return nil
			}

			outcome, ptr := h.call(t)

			h.requireLanded(t, outcome, ptr)
			if sleeps != 1 {
				t.Errorf("sleeps before the landing = %d; want 1, until the hold ended", sleeps)
			}
			if !slices.Equal(h.statuses, tt.wantStatuses) {
				t.Errorf("board status details = %q; want %q", h.statuses, tt.wantStatuses)
			}
			if _, found, err := parentlock.ReadWait(h.deps.Lock.WaitPath, func(int, string) bool { return true }); err != nil || found {
				t.Errorf("wait record after the landing = %v, %v; want none", found, err)
			}
		})
	}
}
