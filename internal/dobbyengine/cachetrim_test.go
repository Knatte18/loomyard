// cachetrim_test.go pins the prime dobby's build cache trim over a fake trim and a temp state record:
// when a trim is due, that one runs at a time, and how its outcome is logged.

package dobbyengine

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTrimBuildCache(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a due trim runs and a recent one is skipped", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// ago is how long before the step the last trim started, zero for none yet.
			ago      time.Duration
			landing  bool
			wantTrim bool
		}{
			{"NoTrimYet", 0, false, true},
			{"StartedAnHourAgo", time.Hour, false, false},
			{"StartedSevenHoursAgoWithNoLanding", 7 * time.Hour, false, false},
			{"StartedADayAgo", 24 * time.Hour, false, true},
			{"StartedSevenHoursAgoWithALandingSince", 7 * time.Hour, true, true},
			{"StartedTwoHoursAgoWithALandingSince", 2 * time.Hour, true, false},
		}
		// The landing is one into a beam: only the machine-wide read lists it, not the dobby's own.
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newCacheTrimHarness(t)
				h.seed(tt.ago)
				if tt.landing {
					h.machineLanded = []string{"beam-member"}
				}
				h.step()
				if got := h.trims == 1; got != tt.wantTrim {
					t.Errorf("trim started = %v; want %v", got, tt.wantTrim)
				}
				if trim := h.state().CacheTrim; tt.wantTrim && (!trim.LastStart.Equal(h.now) || trim.LandedSince) {
					t.Errorf("state CacheTrim = %+v; want the start at %v and no landing mark", trim, h.now)
				}
				if trim := h.state().CacheTrim; tt.landing && !trim.SeenLandings["beam-member"] {
					t.Errorf("state CacheTrim = %+v; want the beam landing kept as seen, so it marks nothing twice", trim)
				}
			})
		}
	})

	t.Run("one trim runs at a time and its outcome is logged once it ends", func(t *testing.T) {
		t.Parallel()
		h := newCacheTrimHarness(t)
		h.release = make(chan struct{})
		h.step()
		h.now = h.now.Add(25 * time.Hour)
		h.step()
		if h.trims != 1 || len(h.logged) != 0 {
			t.Fatalf("trims, log lines while one runs = %d, %q; want 1 and none", h.trims, h.logged)
		}
		close(h.release)
		h.awaitTrim()
		h.step()
		if want := []string{"build cache trim: removed 3 entries"}; !slices.Equal(h.logged, want) {
			t.Errorf("log lines = %q; want %q", h.logged, want)
		}
		if h.trims != 2 {
			t.Errorf("trims = %d; want a second once the first ended past its due time", h.trims)
		}
	})

	t.Run("a failed trim is logged and waits for the next due time", func(t *testing.T) {
		t.Parallel()
		h := newCacheTrimHarness(t)
		h.err = errors.New("no README")
		h.step()
		h.awaitTrim()
		h.step()
		if want := []string{"build cache trim failed: no README"}; !slices.Equal(h.logged, want) {
			t.Errorf("log lines = %q; want %q", h.logged, want)
		}
		if h.trims != 1 {
			t.Errorf("trims = %d; want no retry before the next due time", h.trims)
		}
	})
}
