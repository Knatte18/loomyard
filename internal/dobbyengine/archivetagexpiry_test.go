// archivetagexpiry_test.go pins the prime dobby's daily archive tag expiry over a fake verb and a temp state record:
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

// archiveTagExpiryHarness drives a daemon's archive tag expiry step over a fake verb.
type archiveTagExpiryHarness struct {
	t *testing.T
	d *daemon
	// enabled, elsewhere and paused are what the retention, owner and pause seams read.
	enabled, elsewhere, paused bool
	// report and err are what each attempt returns, and calls counts the attempts started.
	report ArchiveTagExpiryReport
	err    error
	calls  int
	// pauseBeforeProceed makes each attempt start a hub pause and then ask to proceed; proceedErr is the answer.
	pauseBeforeProceed bool
	proceedErr         error
	// drafts holds the events recorded.
	drafts []hubevents.Draft
	now    time.Time
}

func newArchiveTagExpiryHarness(t *testing.T) *archiveTagExpiryHarness {
	t.Helper()
	h := &archiveTagExpiryHarness{
		t: t, enabled: true, report: ArchiveTagExpiryReport{Listed: true},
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
			ArchiveTagExpiry: ArchiveTagExpiryDeps{
				Enabled: func() (bool, error) { return h.enabled, nil },
				Expire: func(_ context.Context, _ time.Time, proceed func() error) (ArchiveTagExpiryReport, error) {
					h.calls++
					if h.pauseBeforeProceed {
						h.paused = true
						h.proceedErr = proceed()
					}
					return h.report, h.err
				},
			},
		},
	}
	return h
}

// step runs the expiry step at the harness's clock and waits for an attempt it started.
// It then runs the step again so the attempt's outcome is finished.
func (h *archiveTagExpiryHarness) step() {
	h.t.Helper()
	if err := h.d.expireArchiveTags(context.Background(), h.now); err != nil {
		h.t.Fatalf("expireArchiveTags() = %v; want nil", err)
	}
	if h.d.archiveTagExpiry == nil {
		return
	}
	outcome := <-h.d.archiveTagExpiry
	kept := make(chan archiveTagExpiryOutcome, 1)
	kept <- outcome
	h.d.archiveTagExpiry = kept
	if err := h.d.expireArchiveTags(context.Background(), h.now); err != nil {
		h.t.Fatalf("expireArchiveTags() = %v; want nil", err)
	}
}

func TestExpireArchiveTagsDaily(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	nextDay := time.Date(2026, 12, 6, 0, 5, 0, 0, time.UTC)

	t.Run("AnAttemptRunsOnlyWithTheRetentionOnTheRootNotOwnedElsewhereAndTheHubNotPaused", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                       string
			enabled, elsewhere, paused bool
			wantCalls                  int
		}{
			{"RetentionOff", false, false, false, 0},
			{"OwnedElsewhere", true, true, false, 0},
			{"HubPaused", true, false, true, 0},
			{"AllClear", true, false, false, 1},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newArchiveTagExpiryHarness(t)
				h.enabled, h.elsewhere, h.paused = tt.enabled, tt.elsewhere, tt.paused
				h.step()
				if h.calls != tt.wantCalls {
					t.Errorf("attempts = %d; want %d", h.calls, tt.wantCalls)
				}
			})
		}
	})

	t.Run("AListedAttemptEndsTheDayWhateverItsDeletesDid", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			report ArchiveTagExpiryReport
		}{
			{"Deleted", ArchiveTagExpiryReport{Listed: true, Deleted: 3, Kept: 40}},
			{"RefusedDeletes", ArchiveTagExpiryReport{Listed: true, Refused: 2}},
			{"UndatedTagsKeptWithNoDeletes", ArchiveTagExpiryReport{Listed: true, Kept: 5}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newArchiveTagExpiryHarness(t)
				h.report = tt.report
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

	t.Run("AFailedOrStoppedAttemptIsTriedAgainWithinTheDayAtMostHourly", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			report ArchiveTagExpiryReport
		}{
			{"Unlisted", ArchiveTagExpiryReport{}},
			{"StoppedBeforeDeletes", ArchiveTagExpiryReport{Listed: true, Stopped: true}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newArchiveTagExpiryHarness(t)
				h.report = tt.report
				start := h.now
				h.step()
				h.now = start.Add(30 * time.Minute)
				h.step()
				if h.calls != 1 {
					t.Fatalf("attempts 30 minutes on = %d; want 1", h.calls)
				}
				h.now = start.Add(61 * time.Minute)
				h.step()
				if h.calls != 2 {
					t.Errorf("attempts 61 minutes on = %d; want 2", h.calls)
				}
			})
		}
	})

	t.Run("AChangedOutcomeRecordsOneEventAndARepeatRecordsNone", func(t *testing.T) {
		t.Parallel()
		h := newArchiveTagExpiryHarness(t)
		start := h.now
		listed := ArchiveTagExpiryReport{Listed: true, Deleted: 3, Kept: 40, Refused: 1}

		h.report, h.err = ArchiveTagExpiryReport{}, errors.New("origin unreachable")
		h.step()
		h.now = start.Add(61 * time.Minute)
		h.step()
		h.report, h.err = listed, nil
		h.now = start.Add(3 * time.Hour)
		h.step()
		h.now = nextDay
		h.step()

		if h.calls != 4 {
			t.Fatalf("attempts = %d; want 4", h.calls)
		}
		wantWhats := []string{
			"archive tag expiry: failed; deleted 0, kept 0, refused 0; error: origin unreachable",
			"archive tag expiry: listed; deleted 3, kept 40, refused 1",
			"archive tag expiry: listed; deleted 3, kept 40, refused 1",
		}
		var gotWhats []string
		for _, draft := range h.drafts {
			if draft.Kind != hubevents.KindArchiveTagExpiry || draft.Entry.Slug != "" {
				t.Errorf("draft = kind %q, slug %q; want kind %q and no slug", draft.Kind, draft.Entry.Slug, hubevents.KindArchiveTagExpiry)
			}
			gotWhats = append(gotWhats, draft.What)
		}
		if !slices.Equal(gotWhats, wantWhats) {
			t.Errorf("event whats = %q; want %q", gotWhats, wantWhats)
		}
	})

	t.Run("TheProceedHandedToTheVerbFailsOnceTheHubIsPausedMidAttempt", func(t *testing.T) {
		t.Parallel()
		h := newArchiveTagExpiryHarness(t)
		h.pauseBeforeProceed = true
		h.step()
		if h.calls != 1 {
			t.Fatalf("attempts = %d; want 1", h.calls)
		}
		if h.proceedErr == nil {
			t.Error("proceed() = nil with the hub paused; want an error")
		}
	})
}
