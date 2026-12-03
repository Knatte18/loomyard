// innerrun_respawncap_test.go covers the cap on respawning a running child whose driver keeps dying.
// The count runs across passes, and a reader outside the row reads the cap from the memory record.
// A write to the child's progress record counts as progress.
// A child waiting on a bounded condition is therefore respawned past the cap.

package battenshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// respawnHarness drives passes of a running child with no driver at work.
type respawnHarness struct {
	t          *testing.T
	clock      *fakeClock
	scratchDir string
	spawns     *int
	deps       InnerRunDeps
	// driverUp is what the fake driver liveness reads, and strand what the fake driver strand reads.
	driverUp bool
	strand   ChildDriverStrand
	notified []string
}

// newRespawnHarness builds a harness whose spawn rewrites the child's status file, as the bootstrap does.
func newRespawnHarness(t *testing.T) *respawnHarness {
	t.Helper()
	h := &respawnHarness{t: t, clock: &fakeClock{}, scratchDir: t.TempDir(), driverUp: true, strand: ChildDriverNone}
	_, spawns, deps := newInnerRunDeps(t, nil, nil, []statusResult{{status: shedengine.Status{State: shedengine.StateRunning}, found: true}}, h.clock)
	h.spawns = spawns
	deps.NoticeProbe = time.Second
	deps.Spawn = func(context.Context) error {
		*spawns++
		h.clock.bumpStatus()
		return nil
	}
	deps.DriverAlive = func(context.Context) (bool, error) { return h.driverUp, nil }
	deps.DriverStrand = func(context.Context) (ChildDriverStrand, error) { return h.strand, nil }
	deps.Notify = func(_ context.Context, line string) (bool, error) {
		h.notified = append(h.notified, line)
		return true, nil
	}
	deps.PairDir = func() (string, error) { return "/wt/task", nil }
	h.deps = deps
	return h
}

// pass runs one pass as a new process.
func (h *respawnHarness) pass() {
	h.t.Helper()
	h.passOf(h.producer())
}

// producer builds the row over the harness's deps as they stand, as a new process does.
func (h *respawnHarness) producer() shedengine.ShedProducer {
	return NewInnerRun("innerrun", "myslug", h.deps, time.Second, h.scratchDir, testGrace)
}

// passOf runs one pass of producer; the spawn marker names a foreign pid, so the child reads as not spawned here.
func (h *respawnHarness) passOf(producer shedengine.ShedProducer) {
	h.t.Helper()
	if err := os.WriteFile(SpawnConfirmedFile(h.scratchDir, "innerrun"), []byte(strconv.Itoa(os.Getpid()+1)+"\n"), 0o644); err != nil {
		h.t.Fatal(err)
	}
	h.clock.advance(2 * time.Second)
	outcome, _, err := producer.Call(context.Background())
	if err != nil || outcome != shedengine.Yield {
		h.t.Fatalf("pass = %q, %v; want a Yield", outcome, err)
	}
}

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

// TestInnerRun_RespawnCapStopsWithoutProgress asserts a running child with no driver at work stops at the respawn cap.
// The child is respawned respawnCap times with no status write between.
// It asserts the pass after spawns nothing and sends no notice.
// It asserts RespawnCapReached reads the cap from the memory record.
// It asserts a live driver strand between two respawns does not reset the count.
// It asserts a respawn whose driver is still starting counts toward the cap, so slow drivers never stack past it.
// It asserts a rewrite of the status file starts the count again.
// It asserts a rewrite of the progress record between passes starts the count again, with the status file never written.
// It asserts a rewrite of the progress record while the spawn runs does the same.
// It asserts a resumed parked run's first pass spawns a child already at the cap.
// The later passes of that process stop at the cap again.
// A pass without the flag spawns nothing there.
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

// aheadPlanUnapproved returns the files of a one-card plan that is not approved.
func aheadPlanUnapproved() map[string][]byte {
	return plankit.Render(plankit.Plan{Approved: false, Language: "none", Framing: "Framing.", Cards: []plankit.Card{{
		Number: 1, Slug: "only", ImpactSummary: "impact", Groups: []plankit.Group{{Label: "Prosa", Targets: []string{"README.md"}}},
	}}})
}

// TestInnerRun_RespawnCapPassedUntilAheadCheckGivesItsWaitVerdict covers a real Ahead-Check as the child's row.
// It asserts the row respawns it past the cap.
// The check waits on a dependency whose snapshot plan stays unapproved, and each pass rewrites its plan-ahead record.
// It asserts the spawns outnumber the cap and the check ends with the verdict wait and the reason not approved.
// Each check pass runs after the spawn that started it returned, as a child's own row runs after its bootstrap.
func TestInnerRun_RespawnCapPassedUntilAheadCheckGivesItsWaitVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newRespawnHarness(t)
	root := t.TempDir()
	aheadNow := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	checkDeps := loomshed.AheadCheckDeps{
		RecordPath:     filepath.Join(root, "plan-ahead.json"),
		RecordLockPath: filepath.Join(root, "locks", "plan-ahead.json.lock"),
		SnapshotsDir:   filepath.Join(root, "ahead"),
		VerdictPath:    filepath.Join(root, "ahead-verdict.yaml"),
		Dependencies: func() ([]loomshed.AheadDependency, error) {
			return []loomshed.AheadDependency{{Slug: "dep", Planned: true}}, nil
		},
		Snapshot: func(string) (loomshed.AheadSnapshot, error) {
			return loomshed.AheadSnapshot{Tip: "tip", Plan: aheadPlanUnapproved()}, nil
		},
		SetAheadOf:   func([]string) error { return nil },
		SnapshotWait: func() (time.Duration, error) { return 60 * time.Minute, nil },
		Now:          func() time.Time { return aheadNow },
	}
	sessionReached := false
	session := producerFunc(func(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
		sessionReached = true
		return shedengine.Done, shedengine.OutputPointer{}, nil
	})
	check := loomshed.NewAheadCheck(loomshed.NameAheadCheck, session, checkDeps)

	h.deps.ChildProgress = progressModTime(checkDeps.RecordPath)
	h.deps.Spawn = func(context.Context) error {
		*h.spawns++
		aheadNow = aheadNow.Add(20 * time.Minute)
		return nil
	}
	maxPasses := respawnCap + 3
	for pass := 0; pass < maxPasses; pass++ {
		h.pass()
		if _, _, err := check.Call(context.Background()); err != nil {
			t.Fatalf("Ahead-Check Call() error = %v", err)
		}
		if err := os.Chtimes(checkDeps.RecordPath, aheadNow, aheadNow); err != nil {
			t.Fatal(err)
		}
		if record, _, err := loomshed.ReadPlanAhead(checkDeps.RecordPath, checkDeps.RecordLockPath); err == nil && record.Verdict != "" {
			break
		}
	}

	if *h.spawns <= respawnCap {
		t.Errorf("spawns = %d; want more than the cap of %d while the check keeps rewriting its record", *h.spawns, respawnCap)
	}
	record, found, err := loomshed.ReadPlanAhead(checkDeps.RecordPath, checkDeps.RecordLockPath)
	if err != nil || !found {
		t.Fatalf("ReadPlanAhead() = %v, %v; want the record", found, err)
	}
	if record.Verdict != loomshed.AheadVerdictWait {
		t.Errorf("verdict = %q; want %q", record.Verdict, loomshed.AheadVerdictWait)
	}
	if len(record.Dependencies) != 1 || record.Dependencies[0].Reason != loomshed.AheadReasonNotApproved {
		t.Errorf("dependencies = %+v; want one with the reason %q", record.Dependencies, loomshed.AheadReasonNotApproved)
	}
	if sessionReached {
		t.Error("the check session was reached; want the wait verdict given without it")
	}
}
