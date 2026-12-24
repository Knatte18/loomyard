// innerrun_respawncap_test.go covers the cap on respawning a running child whose driver keeps dying.
// The count runs across passes,
// and the cap can be read from the memory record.
// A write to the progress record counts as progress, so a child waiting on a bounded condition is respawned past the cap.

package battenshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// progressModTime returns a ChildProgress seam that reads the modification time of the file at path.
// The time is zero while the file is absent.
func progressModTime(path string) func() (time.Time, error) {
	return func() (time.Time, error) {
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			return time.Time{}, nil
		}
		if err != nil {
			return time.Time{}, err
		}
		return info.ModTime(), nil
	}
}

// writeProgress rewrites the file at path and sets its modification time to at.
// Two writes therefore never share a time, whatever the filesystem's resolution.
func writeProgress(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestInnerRun_RespawnCapStopsWithoutProgress(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("AResumeParkedPassSpawnsAChildAlreadyAtTheCap", func(t *testing.T) {
		t.Parallel()
		h := newRespawnHarness(t)
		for pass := 0; pass < respawnCap; pass++ {
			h.pass()
		}
		h.pass()
		if *h.spawns != respawnCap {
			t.Fatalf("spawns = %d; want the cap of %d with no spawn after it", *h.spawns, respawnCap)
		}

		h.deps.ResumeParked = true
		resumed := h.producer()
		h.passOf(resumed)

		if *h.spawns != respawnCap+1 {
			t.Errorf("spawns = %d; want %d: one spawn on the resume pass", *h.spawns, respawnCap+1)
		}

		for pass := 0; pass < respawnCap; pass++ {
			h.passOf(resumed)
		}

		if *h.spawns != 2*respawnCap {
			t.Errorf("spawns = %d; want %d: the count restarts once in the process and stops at the cap again", *h.spawns, 2*respawnCap)
		}
	})

	t.Run("TheCapStopsTheRespawnAndIsReadFromTheMemoryRecord", func(t *testing.T) {
		t.Parallel()
		h := newRespawnHarness(t)
		for pass := 0; pass < respawnCap; pass++ {
			h.pass()
		}
		if *h.spawns != respawnCap {
			t.Fatalf("after %d passes: spawns = %d; want %d", respawnCap, *h.spawns, respawnCap)
		}

		h.driverUp = false
		h.pass()
		h.pass()

		if *h.spawns != respawnCap {
			t.Errorf("spawns = %d; want none after the cap", *h.spawns)
		}
		if len(h.notified) != 0 {
			t.Errorf("notices = %q; want none: a running child's driver-dead notice is its dobby's", h.notified)
		}
		statusModified := statusModTime(h.clock.statusPath)
		if capped, err := RespawnCapReached(h.scratchDir, "innerrun", statusModified); err != nil || !capped {
			t.Errorf("RespawnCapReached() = %v, %v; want true", capped, err)
		}
		if capped, err := RespawnCapReached(h.scratchDir, "innerrun", statusModified.Add(time.Second)); err != nil || capped {
			t.Errorf("RespawnCapReached() after a status write = %v, %v; want false", capped, err)
		}
	})

	t.Run("ARespawnWhoseDriverIsStillStartingCountsTowardTheCap", func(t *testing.T) {
		t.Parallel()
		// Slow drivers must never stack past the cap.
		h := newRespawnHarness(t)
		h.deps.Spawn = func(context.Context) error {
			*h.spawns++
			h.clock.bumpStatus()
			return fmt.Errorf("%w: exit status 1", ErrChildDriverStarting)
		}
		for pass := 0; pass < respawnCap+1; pass++ {
			h.pass()
		}

		if *h.spawns != respawnCap {
			t.Errorf("spawns = %d; want the cap of %d with no spawn after it", *h.spawns, respawnCap)
		}
	})

	t.Run("ALiveDriverStrandBetweenTwoRespawnsDoesNotResetTheCount", func(t *testing.T) {
		t.Parallel()
		h := newRespawnHarness(t)
		h.pass()
		h.strand = ChildDriverLive
		h.pass()
		h.strand = ChildDriverNone
		h.pass()
		h.pass()
		h.pass()

		if *h.spawns != respawnCap {
			t.Errorf("spawns = %d; want the cap of %d: the adopted pass spawns nothing and does not reset the count", *h.spawns, respawnCap)
		}
	})

	t.Run("ARewriteOfTheStatusFileStartsTheCountAgain", func(t *testing.T) {
		t.Parallel()
		h := newRespawnHarness(t)
		for pass := 0; pass < respawnCap+1; pass++ {
			h.pass()
		}
		h.clock.bumpStatus()
		h.pass()

		if *h.spawns != respawnCap+1 {
			t.Errorf("spawns = %d; want %d: the cap, then one more after the status write", *h.spawns, respawnCap+1)
		}
	})

	t.Run("ARewriteOfTheProgressRecordBetweenPassesKeepsTheChildRespawned", func(t *testing.T) {
		t.Parallel()
		h := newRespawnHarness(t)
		progressPath := filepath.Join(h.scratchDir, "progress.json")
		h.deps.ChildProgress = progressModTime(progressPath)
		h.deps.Spawn = func(context.Context) error {
			*h.spawns++
			return nil
		}
		start := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
		passes := respawnCap + 3
		for pass := 0; pass < passes; pass++ {
			h.pass()
			writeProgress(t, progressPath, start.Add(time.Duration(pass)*time.Minute))
		}

		if *h.spawns != passes {
			t.Errorf("spawns = %d; want %d: every pass respawns while the progress record is rewritten between passes", *h.spawns, passes)
		}
	})

	t.Run("ARewriteOfTheProgressRecordDuringTheSpawnKeepsTheChildRespawned", func(t *testing.T) {
		t.Parallel()
		h := newRespawnHarness(t)
		progressPath := filepath.Join(h.scratchDir, "progress.json")
		h.deps.ChildProgress = progressModTime(progressPath)
		start := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
		h.deps.Spawn = func(context.Context) error {
			*h.spawns++
			writeProgress(t, progressPath, start.Add(time.Duration(*h.spawns)*time.Minute))
			return nil
		}
		passes := respawnCap + 3
		for pass := 0; pass < passes; pass++ {
			h.pass()
		}

		if *h.spawns != passes {
			t.Errorf("spawns = %d; want %d: every pass respawns while each spawn's child rewrites the progress record", *h.spawns, passes)
		}
	})
}
