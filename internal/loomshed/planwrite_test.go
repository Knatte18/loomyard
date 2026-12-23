// planwrite_test.go covers the Plan-Write row's rotation of a stale plan directory on a fresh spawn.

package loomshed

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// setupPlanDir creates a plan directory (_lym/plan) under a fresh t.TempDir() anchor, writes the
// given top-level file names (each with content equal to its own name) directly under it, and
// returns the anchor path and the plan directory's absolute path.
func setupPlanDir(t *testing.T, fileNames ...string) (anchorPath, planDir string) {
	t.Helper()
	anchorPath = t.TempDir()
	planDir = planparser.PlanDir(anchorPath)
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", planDir, err)
	}
	for _, name := range fileNames {
		writeTestFile(t, filepath.Join(planDir, name), name)
	}
	return anchorPath, planDir
}

// fixedPlanClock is the pinned stamp every rotation-naming assertion in this file resolves against.
func fixedPlanClock() time.Time {
	return time.Date(2026, 8, 24, 17, 0, 0, 0, time.UTC)
}

// noRunRecordArchive is the archiveRunRecord seam of a rotation with no run record.
func noRunRecordArchive(string) error { return nil }

// runRecordArchiveRecorder is an archiveRunRecord seam that records each destination it is handed.
// It also records what the plan directory held at the time.
type runRecordArchiveRecorder struct {
	planDir string
	err     error
	dests   []string
	// planFilesAtCall is the number of top-level plan entries present at each call.
	planFilesAtCall []int
}

func (r *runRecordArchiveRecorder) archive(dest string) error {
	entries, _ := os.ReadDir(r.planDir)
	n := 0
	for _, e := range entries {
		if !e.IsDir() {
			n++
		}
	}
	r.dests = append(r.dests, dest)
	r.planFilesAtCall = append(r.planFilesAtCall, n)
	return r.err
}

func TestNewPlanDirRotator(t *testing.T) {
	tiergate.Require(t, 0)
	stamp := fixedPlanClock().UTC().Format(archiveTimestampFormat)

	t.Run("MovesEveryTopLevelMDFilePreservingContent", func(t *testing.T) {
		const lensReport = "lens-review.lens-generic.md"
		names := []string{"00-overview.md", "01-card-one.md", planparser.LensReviewFileName, lensReport}
		anchorPath, planDir := setupPlanDir(t, names...)
		recorder := &runRecordArchiveRecorder{planDir: planDir}

		amendment, err := NewPlanDirRotator(anchorPath, stencilkit.Seed(t), recorder.archive, fixedPlanClock)()
		if err != nil {
			t.Fatalf("rotate() error = %v; want nil", err)
		}
		archiveDir := filepath.Join(planDir, planparser.ArchiveDirName(stamp, ""))
		for _, want := range []string{archiveDir, "00-overview.md", "01-card-one.md"} {
			if !strings.Contains(amendment, want) {
				t.Errorf("rotate() amendment = %q; want it to contain %q", amendment, want)
			}
		}
		for _, unannounced := range []string{planparser.LensReviewFileName, lensReport} {
			if strings.Contains(amendment, unannounced) {
				t.Errorf("rotate() amendment = %q; want it not to name %q", amendment, unannounced)
			}
		}
		for _, name := range names {
			if got := mustRead(t, filepath.Join(archiveDir, name)); got != name {
				t.Errorf("archived %s content = %q; want %q", name, got, name)
			}
			if exists(filepath.Join(planDir, name)) {
				t.Errorf("%s still present at plan directory root after rotation", name)
			}
		}

		// The record is archived once, into the archive's weaver subdirectory, before the plan files move.
		wantDest := filepath.Join(archiveDir, "weaver")
		if len(recorder.dests) != 1 || recorder.dests[0] != wantDest || recorder.planFilesAtCall[0] != len(names) {
			t.Errorf("run record archive calls = %v with %v plan files at call; want one call to %q with every plan file still in place", recorder.dests, recorder.planFilesAtCall, wantDest)
		}
	})

	t.Run("LensReviewAloneMovesWithAnEmptyAmendment", func(t *testing.T) {
		anchorPath, planDir := setupPlanDir(t, planparser.LensReviewFileName)

		amendment, err := NewPlanDirRotator(anchorPath, stencilkit.Seed(t), noRunRecordArchive, fixedPlanClock)()
		if err != nil || amendment != "" {
			t.Fatalf("rotate() = %q, %v; want an empty amendment, since no plan is left to carry forward", amendment, err)
		}
		if !exists(filepath.Join(planDir, planparser.ArchiveDirName(stamp, ""), planparser.LensReviewFileName)) {
			t.Errorf("lens review not moved into the archive")
		}
	})

	t.Run("NothingToRotateNeverArchivesTheRunRecord", func(t *testing.T) {
		emptyAnchor, emptyPlanDir := setupPlanDir(t)
		absentAnchor := t.TempDir()
		for name, anchorPath := range map[string]string{"empty plan directory": emptyAnchor, "absent plan directory": absentAnchor} {
			recorder := &runRecordArchiveRecorder{planDir: planparser.PlanDir(anchorPath)}
			amendment, err := NewPlanDirRotator(anchorPath, stencilkit.Seed(t), recorder.archive, fixedPlanClock)()
			if err != nil || amendment != "" || len(recorder.dests) != 0 {
				t.Errorf("%s: rotate() = %q, %v with archive calls %v; want a no-op", name, amendment, err, recorder.dests)
			}
		}
		if entries, err := os.ReadDir(emptyPlanDir); err != nil || len(entries) != 0 {
			t.Errorf("empty plan directory = %v, %v after rotation; want it still empty", entries, err)
		}
		if exists(planparser.PlanDir(absentAnchor)) {
			t.Errorf("rotation created the absent plan directory")
		}
	})

	t.Run("AnArchiveFailureLeavesEveryPlanFileInPlaceAndARetryRotates", func(t *testing.T) {
		anchorPath, planDir := setupPlanDir(t, "00-overview.md", "01-card-one.md")
		busy := fmt.Errorf("%w: %q (run.lock held); way forward: wait for the run to finish, then retry", weaverengine.ErrRunBusy, "scratch")
		recorder := &runRecordArchiveRecorder{planDir: planDir, err: busy}
		rotate := NewPlanDirRotator(anchorPath, stencilkit.Seed(t), recorder.archive, fixedPlanClock)

		_, err := rotate()
		if !errors.Is(err, weaverengine.ErrRunBusy) || !strings.Contains(err.Error(), "wait for the run to finish") {
			t.Fatalf("rotate() error = %v; want the busy refusal with its way forward", err)
		}
		for _, name := range []string{"00-overview.md", "01-card-one.md"} {
			if !exists(filepath.Join(planDir, name)) {
				t.Errorf("%s not left in place by the failed archive", name)
			}
		}

		recorder.err = nil
		if amendment, err := rotate(); err != nil || !strings.Contains(amendment, "00-overview.md") {
			t.Fatalf("retry rotate() = %q, %v; want the plan rotated and announced", amendment, err)
		}
	})

	t.Run("SameSecondCollisionNamesTheSuffixedDirectory", func(t *testing.T) {
		anchorPath, planDir := setupPlanDir(t, "00-overview.md")
		colliding := filepath.Join(planDir, planparser.ArchiveDirName(stamp, ""))
		writeTestFile(t, filepath.Join(colliding, "00-overview.md"), "old")

		amendment, err := NewPlanDirRotator(anchorPath, stencilkit.Seed(t), noRunRecordArchive, fixedPlanClock)()
		if err != nil {
			t.Fatalf("rotate() error = %v; want nil", err)
		}
		suffixed := filepath.Join(planDir, planparser.ArchiveDirName(stamp, "-1"))
		if !strings.Contains(amendment, suffixed) || strings.Contains(strings.ReplaceAll(amendment, suffixed, ""), colliding) {
			t.Errorf("amendment = %q; want it to name %q and not the colliding %q", amendment, suffixed, colliding)
		}
		if got := mustRead(t, filepath.Join(colliding, "00-overview.md")); got != "old" || exists(filepath.Join(colliding, filepath.Base(suffixed))) {
			t.Errorf("earlier archive = %q; want it untouched, with nothing nested in it", got)
		}
	})

	t.Run("MissingStencilWithPriorFilesIsAnErrorAndMovesNothing", func(t *testing.T) {
		anchorPath, planDir := setupPlanDir(t, "00-overview.md")

		if _, err := NewPlanDirRotator(anchorPath, t.TempDir(), noRunRecordArchive, fixedPlanClock)(); err == nil {
			t.Fatalf("rotate() error = nil; want a render error when the stencil is missing")
		}
		// The render runs before any move,
		// so the failed attempt leaves the plan where a retry finds it again -- otherwise the retry would rotate nothing and announce nothing.
		entries, err := os.ReadDir(planDir)
		if err != nil {
			t.Fatalf("ReadDir(%q) error = %v", planDir, err)
		}
		if len(entries) != 1 || entries[0].Name() != "00-overview.md" {
			t.Errorf("plan directory entries after a failed render = %v; want only 00-overview.md, with no archive directory", entries)
		}
	})
}
