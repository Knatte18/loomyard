// cachetrim_test.go pins the prime dobby's build cache trim over a fake trim and a temp state record:
// when a trim is due, that one runs at a time, and how its outcome is logged.

package dobbyengine

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cacheTrimHarness drives a daemon's landing count and build cache trim over a fake trim.
type cacheTrimHarness struct {
	t *testing.T
	d *daemon
	// trims counts the trims started, and release, when set, holds each one until it is closed.
	trims   int
	release chan struct{}
	// result and err are what each trim returns.
	result string
	err    error
	// logged holds the dobby log lines written, without their timestamps.
	logged []string
	landed []string
	// machineLanded holds the landings on the machine under any parent, which the trim's landing mark reads.
	machineLanded []string
	now           time.Time
}

func newCacheTrimHarness(t *testing.T) *cacheTrimHarness {
	t.Helper()
	h := &cacheTrimHarness{t: t, result: "removed 3 entries", now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	h.d = &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)},
		deps: Deps{
			Landings:        func() ([]string, error) { return slices.Clone(h.landed), nil },
			MachineLandings: func() ([]string, error) { return slices.Clone(h.machineLanded), nil },
			TrimBuildCache: func(context.Context, time.Time) (string, error) {
				if h.release != nil {
					<-h.release
				}
				return h.result, h.err
			},
			Log: func(_, line string, _ bool) {
				_, text, _ := strings.Cut(line, " ")
				h.logged = append(h.logged, text)
			},
		},
	}
	return h
}

// seed writes a baselined record whose last trim started ago before the harness's clock, and none when ago is zero.
func (h *cacheTrimHarness) seed(ago time.Duration) {
	h.t.Helper()
	err := UpdateState(h.d.geom.StatePath, func(s *State) error {
		s.LandingsBaselined, s.LandingsMachineOnly = true, true
		if ago != 0 {
			s.CacheTrim.LastStart = h.now.Add(-ago)
		}
		return nil
	})
	if err != nil {
		h.t.Fatalf("UpdateState() = %v; want nil", err)
	}
}

// step runs the landing count and the trim step at the harness's clock, counting the trim it starts.
func (h *cacheTrimHarness) step() {
	h.t.Helper()
	if err := h.d.countLandings(h.now); err != nil {
		h.t.Fatalf("countLandings() = %v; want nil", err)
	}
	inFlight := h.d.cacheTrim
	if err := h.d.trimBuildCache(context.Background(), h.now); err != nil {
		h.t.Fatalf("trimBuildCache() = %v; want nil", err)
	}
	if h.d.cacheTrim != nil && h.d.cacheTrim != inFlight {
		h.trims++
	}
}

// awaitTrim waits for the trim in flight to end and leaves its outcome for the next step to read.
func (h *cacheTrimHarness) awaitTrim() {
	h.t.Helper()
	outcome := <-h.d.cacheTrim
	kept := make(chan cacheTrimOutcome, 1)
	kept <- outcome
	h.d.cacheTrim = kept
}

func (h *cacheTrimHarness) state() State {
	h.t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current
}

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
