// boltsquash_test.go pins the prime dobby's daily board squash over a fake verb and a temp state record:
// when an attempt is due and allowed, when the day ends, and when an outcome is recorded as an event.

package dobbyengine

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// boltSquashHarness drives a daemon's board squash step over a fake verb.
type boltSquashHarness struct {
	t *testing.T
	d *daemon
	// enabled, elsewhere and paused are what the switch, owner and pause seams read.
	enabled, elsewhere, paused bool
	// report and err are what each attempt returns, and calls counts the attempts started.
	report BoltSquashReport
	err    error
	calls  int
	// drafts holds the events recorded.
	drafts []hubevents.Draft
	now    time.Time
}

func newBoltSquashHarness(t *testing.T) *boltSquashHarness {
	t.Helper()
	h := &boltSquashHarness{
		t: t, enabled: true, report: BoltSquashReport{Outcome: BoltSquashSquashed},
		now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
	}
	h.d = &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)},
		deps: Deps{
			Owner:       func() (string, bool, error) { return "", h.elsewhere, nil },
			PauseCovers: func(string) (bool, error) { return h.paused, nil },
			RecordEvents: func(drafts ...hubevents.Draft) error {
				h.drafts = append(h.drafts, drafts...)
				return nil
			},
			BoltSquash: BoltSquashDeps{
				Enabled: func() (bool, error) { return h.enabled, nil },
				Squash: func(context.Context, time.Time) (BoltSquashReport, error) {
					h.calls++
					return h.report, h.err
				},
			},
		},
	}
	return h
}

// step runs the squash step at the harness's clock and waits for an attempt it started.
// It then runs the step again so the attempt's outcome is finished.
func (h *boltSquashHarness) step() {
	h.t.Helper()
	if err := h.d.squashBoard(context.Background(), h.now); err != nil {
		h.t.Fatalf("squashBoard() = %v; want nil", err)
	}
	if h.d.boltSquash == nil {
		return
	}
	outcome := <-h.d.boltSquash
	kept := make(chan boltSquashOutcome, 1)
	kept <- outcome
	h.d.boltSquash = kept
	if err := h.d.squashBoard(context.Background(), h.now); err != nil {
		h.t.Fatalf("squashBoard() = %v; want nil", err)
	}
}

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
