// boltsquash_test.go pins the prime dobby's daily board squash over a fake verb and a temp state record:
// when an attempt is due and allowed, when the day ends, and when an outcome is recorded as an event.

package dobbyengine

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSquashBoardDaily(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	nextDay := time.Date(2026, 12, 6, 0, 5, 0, 0, time.UTC)

	t.Run("AnAttemptRunsOnlyWithTheSwitchOnTheRootNotOwnedElsewhereAndTheHubNotPaused", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                       string
			enabled, elsewhere, paused bool
			wantCalls                  int
		}{
			{"SwitchOff", false, false, false, 0},
			{"OwnedElsewhere", true, true, false, 0},
			{"HubPaused", true, false, true, 0},
			{"AllClear", true, false, false, 1},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newBoltSquashHarness(t)
				h.enabled, h.elsewhere, h.paused = tt.enabled, tt.elsewhere, tt.paused
				h.step()
				if h.calls != tt.wantCalls {
					t.Errorf("attempts = %d; want %d", h.calls, tt.wantCalls)
				}
			})
		}
	})

	t.Run("APushedSquashOrNothingToFoldEndsTheDay", func(t *testing.T) {
		t.Parallel()
		for _, outcome := range []string{BoltSquashSquashed, BoltSquashNothing} {
			t.Run(outcome, func(t *testing.T) {
				t.Parallel()
				h := newBoltSquashHarness(t)
				h.report = BoltSquashReport{Outcome: outcome}
				h.step()
				h.now = h.now.Add(2 * time.Hour)
				h.step()
				if h.calls != 1 {
					t.Fatalf("attempts two hours on = %d; want 1", h.calls)
				}
				h.now = nextDay
				h.step()
				if h.calls != 2 {
					t.Errorf("attempts at the next UTC day's first tick = %d; want 2", h.calls)
				}
			})
		}
	})

	t.Run("ALeaseRefusalIsTriedAgainWithinTheDayAtMostHourly", func(t *testing.T) {
		t.Parallel()
		h := newBoltSquashHarness(t)
		h.report = BoltSquashReport{Outcome: BoltSquashLeaseRefused}
		start := h.now
		h.step()
		h.now = start.Add(30 * time.Minute)
		h.step()
		if h.calls != 1 {
			t.Fatalf("attempts 30 minutes after a lease refusal = %d; want 1", h.calls)
		}
		h.now = start.Add(61 * time.Minute)
		h.step()
		if h.calls != 2 {
			t.Errorf("attempts 61 minutes after a lease refusal = %d; want 2", h.calls)
		}
	})

	t.Run("AChangedOutcomeRecordsOneEventAndARepeatRecordsNone", func(t *testing.T) {
		t.Parallel()
		h := newBoltSquashHarness(t)
		start := h.now
		refused := BoltSquashReport{Outcome: BoltSquashLeaseRefused, OldTip: "1111111"}
		squashed := BoltSquashReport{
			Outcome: BoltSquashSquashed,
			Folds:   []BoltSquashFold{{Value: "2026-12-01", Commits: 12}, {Value: "2026-12-02", Commits: 3}},
			OldTip:  "1111111", NewTip: "2222222",
		}

		h.report, h.err = refused, errors.New("the tip moved")
		h.step()
		h.now = start.Add(61 * time.Minute)
		h.step()
		h.report, h.err = squashed, nil
		h.now = start.Add(3 * time.Hour)
		h.step()
		h.now = nextDay
		h.step()

		if h.calls != 4 {
			t.Fatalf("attempts = %d; want 4", h.calls)
		}
		wantWhats := []string{
			"board squash: lease refused; old tip 1111111; error: the tip moved",
			"board squash: squashed; folded 2026-12-01 (12 commits), 2026-12-02 (3 commits); old tip 1111111; new tip 2222222",
			"board squash: squashed; folded 2026-12-01 (12 commits), 2026-12-02 (3 commits); old tip 1111111; new tip 2222222",
		}
		var gotWhats []string
		for _, draft := range h.drafts {
			if draft.Kind != hubevents.KindBoltSquash || draft.Entry.Slug != "" {
				t.Errorf("draft = kind %q, slug %q; want kind %q and no slug", draft.Kind, draft.Entry.Slug, hubevents.KindBoltSquash)
			}
			gotWhats = append(gotWhats, draft.What)
		}
		if !slices.Equal(gotWhats, wantWhats) {
			t.Errorf("event whats = %q; want %q", gotWhats, wantWhats)
		}
	})
}
