// landfriction_test.go covers the Land row's hand-off of the run's friction notes.
// It runs the row over the fake seams of land_test.go with the real note copy over directories in t.TempDir().

package battenshed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// frictionFixture is a task worktree's live friction directory and the run's subdirectory of the hub friction directory.
type frictionFixture struct {
	live, hubRun string
	// enabled answers whether the run's reflection is on.
	enabled bool
	// copyErr, when set, is what the copy answers in place of copying.
	copyErr error
	// lockBusy is the number of contended attempts on the hub friction lock before it is acquired; -1 never frees.
	lockBusy int
}

// newFrictionFixture returns a fixture whose live directory holds two notes and the reflection report.
// Beside the live directory stands an archive sibling holding a note an older reflection covered.
func newFrictionFixture(t *testing.T) *frictionFixture {
	t.Helper()
	durable := t.TempDir()
	f := &frictionFixture{
		live:    filepath.Join(durable, "friction"),
		hubRun:  filepath.Join(t.TempDir(), "friction", "runs", "myslug"),
		enabled: true,
	}
	writeNote(t, filepath.Join(f.live, "a.md"))
	writeNote(t, filepath.Join(f.live, "b.md"))
	writeNote(t, filepath.Join(f.live, friction.ReportFileName))
	writeNote(t, filepath.Join(durable, "friction-20260101-000000", "old.md"))
	return f
}

// writeNote writes a note at path, creating its directory, failing the test on any error.
func writeNote(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("note "+filepath.Base(path)), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// names returns the sorted entry names of dir, none when it is absent.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("ReadDir(%q) = %v; want nil", dir, err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	return got
}

// producer returns the Land row of land over the fixture's hand-off seams, recording the copy as "copy" in land.calls.
func (f *frictionFixture) producer(land *landFixture) shedengine.ShedProducer {
	deps := land.deps()
	deps.FrictionHandOff = FrictionHandOff{
		Enabled: func() (bool, error) { return f.enabled, nil },
		Copy: func(skip []string, handed func(string)) error {
			land.calls = append(land.calls, "copy")
			if f.copyErr != nil {
				return f.copyErr
			}
			return friction.CopyNotes(f.live, f.hubRun, skip, handed)
		},
		Lock: PrimeLock{
			Path: "/lock/friction",
			Acquire: func() (func() error, bool, error) {
				if f.lockBusy != 0 {
					if f.lockBusy > 0 {
						f.lockBusy--
					}
					return nil, false, nil
				}
				return func() error { return nil }, true, nil
			},
		},
	}
	primeLock := PrimeLock{Path: "/lock/prime", Acquire: func() (func() error, bool, error) { return func() error { return nil }, true, nil }}
	return NewLand("Land", "myslug", deps, primeLock, land.scratchDir)
}

// TestLand_HandsFrictionNotesOn asserts the hand-off the row makes before it takes the land lock.
// The live notes alone land under the run's subdirectory, and the task worktree's notes stay.
// A resume copies only the notes the mark lacks.
// So a note it handed on that is gone from the hub is not copied again.
// A run with the reflection off hands nothing on.
// A failed copy and a friction lock still held past the bound warn and leave the row Done.
// A pause during the friction wait is Stuck naming the goto.
// It is serial: it captures the process-global logger.
func TestLand_HandsFrictionNotesOn(t *testing.T) {
	tiergate.Require(t, 0)

	t.Run("CopiesLiveNotesOnceAcrossAResume", func(t *testing.T) {
		land := newLandFixture(t)
		f := newFrictionFixture(t)
		producer := f.producer(land)

		if outcome, _, err := producer.Call(context.Background()); err != nil || outcome != shedengine.Done {
			t.Fatalf("Call() = %q, %v; want Done, nil", outcome, err)
		}
		if want := []string{"copy", "dirty", "pull", "deploy", "prune"}; !slices.Equal(land.calls, want) {
			t.Errorf("calls = %v; want %v, the hand-off first", land.calls, want)
		}
		if got, want := names(t, f.hubRun), []string{"a.md", "b.md"}; !slices.Equal(got, want) {
			t.Errorf("hub run directory holds %v; want %v", got, want)
		}
		if got, want := names(t, f.live), []string{"a.md", "b.md", friction.ReportFileName}; !slices.Equal(got, want) {
			t.Errorf("live directory holds %v after the hand-off; want %v", got, want)
		}

		if err := os.Remove(filepath.Join(f.hubRun, "a.md")); err != nil {
			t.Fatalf("Remove(a.md copy) = %v; want nil", err)
		}
		writeNote(t, filepath.Join(f.live, "c.md"))
		if outcome, _, err := producer.Call(context.Background()); err != nil || outcome != shedengine.Done {
			t.Fatalf("resumed Call() = %q, %v; want Done, nil", outcome, err)
		}
		if got, want := names(t, f.hubRun), []string{"b.md", "c.md"}; !slices.Equal(got, want) {
			t.Errorf("hub run directory holds %v after a resume; want %v, no note handed on twice", got, want)
		}
	})

	t.Run("ReflectionOffHandsNothingOn", func(t *testing.T) {
		land := newLandFixture(t)
		f := newFrictionFixture(t)
		f.enabled = false

		if outcome, _, err := f.producer(land).Call(context.Background()); err != nil || outcome != shedengine.Done {
			t.Fatalf("Call() = %q, %v; want Done, nil", outcome, err)
		}
		if slices.Contains(land.calls, "copy") {
			t.Errorf("calls = %v; want no copy with the reflection off", land.calls)
		}
		if got := names(t, f.hubRun); got != nil {
			t.Errorf("hub run directory holds %v; want it absent", got)
		}
	})

	tests := []struct {
		name      string
		configure func(f *frictionFixture)
		wantWarn  string
	}{
		{name: "FailedCopyWarns", configure: func(f *frictionFixture) { f.copyErr = errors.New("disk full") }, wantWarn: "were not all handed on"},
		{name: "LockHeldPastTheBoundWarns", configure: func(f *frictionFixture) { f.lockBusy = -1 }, wantWarn: "were not handed on"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.CaptureVerbose(t)
			land := newLandFixture(t)
			f := newFrictionFixture(t)
			tt.configure(f)

			if outcome, _, err := f.producer(land).Call(context.Background()); err != nil || outcome != shedengine.Done {
				t.Fatalf("Call() = %q, %v; want Done, nil", outcome, err)
			}
			if !slices.Contains(land.calls, "prune") {
				t.Errorf("calls = %v; want the landing to go on", land.calls)
			}
			if got := countLogLines(buf.String(), "WARN", tt.wantWarn); got != 1 {
				t.Errorf("WARN lines %q = %d; want 1\n%s", tt.wantWarn, got, buf.String())
			}
		})
	}

	t.Run("LockWaitIsBoundedAndDoubles", func(t *testing.T) {
		land := newLandFixture(t)
		f := newFrictionFixture(t)
		f.lockBusy = -1

		if _, _, err := f.producer(land).Call(context.Background()); err != nil {
			t.Fatalf("Call() error = %v; want nil", err)
		}
		var waited time.Duration
		for _, d := range land.slept {
			waited += d
		}
		if waited < frictionLockWaitBound || waited > frictionLockWaitBound+landLockPollCeiling {
			t.Errorf("friction lock wait = %s; want the bound %s, overshot by at most one poll", waited, frictionLockWaitBound)
		}
		if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}; !slices.Equal(land.slept[:3], want) {
			t.Errorf("first sleeps = %v; want %v", land.slept[:3], want)
		}
	})

	t.Run("PauseDuringTheWaitIsHonoured", func(t *testing.T) {
		land := newLandFixture(t)
		land.pauseAfterSleeps = 1
		f := newFrictionFixture(t)
		f.lockBusy = -1

		outcome, ptr, err := f.producer(land).Call(context.Background())
		if err != nil || outcome != shedengine.Stuck {
			t.Fatalf("Call() = %q, %v; want Stuck, nil", outcome, err)
		}
		if !strings.Contains(ptr.Reason, "the friction lock") || !strings.Contains(ptr.Reason, "lym batten goto myslug --to Land") {
			t.Errorf("reason = %q; want it to name the friction lock and the goto", ptr.Reason)
		}
		if slices.Contains(land.calls, "pull") {
			t.Errorf("calls = %v; want no landing after a pause", land.calls)
		}
	})
}
