//go:build !windows

// endedpair_integration_test.go drives a pair teardown end to end over one hub with an origin.
// It covers the removal of an ended pair, the busy refusals and the board claim.
// It also covers the removals of pairs no run owns, the hand-over of a run to another machine and the run read.

package pairteardown_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTeardown_EndedPairFlow runs its steps one after another over one hub, each step over pairs of its own.
func TestTeardown_EndedPairFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyTeardownHub(t)
	boardkit.InstallReplay(t)

	run := func(t *testing.T, request pairteardown.Request) error {
		t.Helper()
		teardown, err := pairteardown.New(h.Location)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		_, err = teardown.Run(context.Background(), request)
		return err
	}
	locate := func(t *testing.T, slug string) *lymcwd.Location {
		t.Helper()
		pair, err := lymcwd.NamedWorktree(h.Path, slug)
		if err != nil {
			t.Fatalf("locate the pair %s: %v", slug, err)
		}
		return pair
	}
	// parkRun writes the park marker, which leaves a teardown's quiet probe to the locks alone.
	parkRun := func(t *testing.T, slug string) {
		t.Helper()
		marker := shedrun.ParkMarker(locate(t, slug), shedrun.SelfRunID)
		if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
			t.Fatalf("create the park marker's directory: %v", err)
		}
		if err := os.WriteFile(marker, nil, 0o644); err != nil {
			t.Fatalf("write the park marker: %v", err)
		}
	}
	requireClaim := func(t *testing.T, board *boardengine.Board, slug, want string) {
		t.Helper()
		task, found, err := board.GetTask(slug)
		if err != nil || !found || task.Status == nil || *task.Status != want {
			t.Errorf("board entry %s = %+v, %v, %v; want the status %q", slug, task, found, err, want)
		}
	}
	setDone := func(t *testing.T, board *boardengine.Board, slug string) {
		t.Helper()
		done := boardengine.StatusDone
		if err := board.SetStatus(slug, &done); err != nil {
			t.Fatalf("mark the board entry %s done: %v", slug, err)
		}
	}
	leaveUncommitted := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
			t.Fatalf("write the uncommitted file: %v", err)
		}
	}

	t.Run("AnEndedPairIsArchivedAndRemoved", func(t *testing.T) {
		const slug = "ended"
		hubforge.AddPair(t, h, slug)
		recordsTip := gitkit.CommitFile(t, h.PairRecordsSibling(slug), "run.txt", "run\n", "records of the run")
		requirePairState(t, h, slug, true)

		if err := run(t, pairteardown.Request{Slug: slug, Remote: true, Landed: true, Verdict: fabriclayout.EntryEnded}); err != nil {
			t.Fatalf("Run() error = %v; want nil", err)
		}

		requirePairState(t, h, slug, false)
		tag := fabriclayout.ArchiveTagName(slug, recordsTip)
		if got := gitkit.RevParse(t, h.RecordsBare, tag+"^{commit}"); got != recordsTip {
			t.Errorf("records origin tag %s = %s; want the records tip %s", tag, got, recordsTip)
		}
		if got := gitkit.Git(t, h.CodeBare, "branch", "--list", slug); got != "" {
			t.Errorf("code origin branch = %q; want it deleted", got)
		}
		if got := gitkit.Git(t, h.RecordsBare, "branch", "--list", fabriclayout.RecordsBranchName(slug)); got != "" {
			t.Errorf("records origin branch = %q; want it deleted", got)
		}
	})

	t.Run("ALiveProcessHoldingTheRunLockRefusesTheTeardown", func(t *testing.T) {
		const slug = "run-locked"
		hubforge.AddPair(t, h, slug)
		parkRun(t, slug)
		holdRunLockFromLiveProcess(t, h, slug)

		err := run(t, pairteardown.Request{Slug: slug, RefuseWhenBusy: true})

		if !errors.Is(err, pairteardown.ErrDriverBusy) {
			t.Errorf("Run() error = %v; want ErrDriverBusy", err)
		}
		requirePairState(t, h, slug, true)
	})

	t.Run("AHeldDriverLockRefusesTheTeardownUntilTheClaimReadsDone", func(t *testing.T) {
		const slug = "driver-locked"
		hubforge.AddPair(t, h, slug)
		parkRun(t, slug)
		board := holdBoardEntry(t, h, slug)
		lockPath := shedrun.DriverLock(locate(t, slug), shedrun.SelfRunID)
		file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			t.Fatalf("open the driver lock: %v", err)
		}
		if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatalf("take the driver lock: %v", err)
		}
		registerLiveProcess(t, h, slug, file)
		// The registered process inherited the lock, so it alone holds it from here.
		if err := file.Close(); err != nil {
			t.Fatalf("close the driver lock: %v", err)
		}
		request := pairteardown.Request{Slug: slug, RefuseWhenBusy: true}

		if err := run(t, request); !errors.Is(err, pairteardown.ErrDriverBusy) {
			t.Errorf("Run() error = %v; want ErrDriverBusy", err)
		}
		requirePairState(t, h, slug, true)

		// A done claim skips the quiet wait, so the registered process is ended and its lock released.
		setDone(t, board, slug)
		if err := run(t, request); err != nil {
			t.Fatalf("Run() with a done claim error = %v; want nil", err)
		}
		requirePairState(t, h, slug, false)
		requireClaim(t, board, slug, boardengine.StatusDone)
	})

	t.Run("ARemovalSettlesTheBoardClaim", func(t *testing.T) {
		tests := []struct {
			slug   string
			landed bool
			want   string
		}{
			{"claim-landed", true, boardengine.StatusDone},
			{"claim-abandoned", false, boardengine.StatusDraft},
		}
		for _, tt := range tests {
			hubforge.AddPair(t, h, tt.slug)
			board := holdBoardEntry(t, h, tt.slug)

			if err := run(t, pairteardown.Request{Slug: tt.slug, Landed: tt.landed, Verdict: fabriclayout.EntryEnded}); err != nil {
				t.Fatalf("Run(%s) error = %v; want nil", tt.slug, err)
			}

			requirePairState(t, h, tt.slug, false)
			requireClaim(t, board, tt.slug, tt.want)
		}
	})

	t.Run("AnOrphanPairIsRemovedOnceNothingNamesIt", func(t *testing.T) {
		const slug = "orphan"
		hubforge.AddPair(t, h, slug)
		code := h.PairCodeWorktree(slug)
		gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
		leaveUncommitted(t, code)
		requireRefused := func(t *testing.T) {
			t.Helper()
			if _, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug); err == nil {
				t.Error("RemoveOrphanPair() error = nil; want a refusal")
			}
			requirePairState(t, h, slug, true)
		}

		runDir := shedrun.RunDir(h.Location, slug)
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatalf("create the batten run directory: %v", err)
		}
		requireRefused(t)
		if err := os.Remove(runDir); err != nil {
			t.Fatalf("remove the batten run directory: %v", err)
		}

		if _, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug); err != nil {
			t.Fatalf("RemoveOrphanPair() error = %v; want nil", err)
		}

		requirePairState(t, h, slug, false)
		tags := ownerArchiveTags(t, h.CodeBare, slug)
		if len(tags) != 1 {
			t.Fatalf("owner archive tags on the code origin = %q; want exactly one", tags)
		}
		for file, want := range map[string]string{"uncommitted.txt": "uncommitted", "local.txt": "local"} {
			if got := gitkit.Git(t, h.CodeBare, "show", tags[0]+":"+file); got != want {
				t.Errorf("%s at the archive tag = %q; want %q", file, got, want)
			}
		}
	})

	t.Run("BenchPairsAreRemovedAndOtherPairsStay", func(t *testing.T) {
		const (
			task         = "ta"
			ended        = "ta-b1"
			kept         = "ta-b2"
			sharedPrefix = "ta-notes"
		)
		for _, slug := range []string{ended, kept, sharedPrefix} {
			hubforge.AddPair(t, h, slug)
		}
		holdRunLockFromLiveProcess(t, h, ended)
		holdBoardEntry(t, h, kept)

		removed, err := pairteardown.RemoveBenchPairs(context.Background(), context.Background(), h.Location, task)

		if err != nil || !slices.Equal(removed, []string{ended}) {
			t.Fatalf("RemoveBenchPairs() = %q, %v; want %q", removed, err, []string{ended})
		}
		requirePairState(t, h, ended, false)
		requirePairState(t, h, kept, true)
		requirePairState(t, h, sharedPrefix, true)
	})

	t.Run("AReviewPairsRemovalsLeaveOriginAsItWas", func(t *testing.T) {
		tests := []struct {
			slug   string
			remove func(t *testing.T, slug string) error
		}{
			{"review-landed", func(t *testing.T, slug string) error {
				return run(t, pairteardown.Request{Slug: slug, Remote: true, Landed: true, Verdict: fabriclayout.EntryEnded})
			}},
			{"review-cancelled", func(t *testing.T, slug string) error {
				return run(t, pairteardown.Request{Slug: slug, Remote: true, Force: true, Snapshot: true, LeaveClaim: true, Verdict: fabriclayout.EntryEnded})
			}},
			{"review-orphaned", func(_ *testing.T, slug string) error {
				_, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug)
				return err
			}},
		}
		for _, tt := range tests {
			gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/"+tt.slug, "HEAD")
			gitkit.Git(t, h.PrimeRecords(), "push", "--quiet", "origin", fabriclayout.RecordsBranchName("main")+":refs/heads/"+fabriclayout.RecordsBranchName(tt.slug))
			hubforge.AddPairWith(t, h, tt.slug, fabricengine.AddOptions{OriginBranch: tt.slug})
			code := h.PairCodeWorktree(tt.slug)
			gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
			leaveUncommitted(t, code)
			codeBefore := gitkit.Git(t, h.CodeBare, "for-each-ref")
			recordsBefore := gitkit.Git(t, h.RecordsBare, "for-each-ref")

			if err := tt.remove(t, tt.slug); err != nil {
				t.Fatalf("removal of %s error = %v; want nil", tt.slug, err)
			}

			requirePairGone(t, h, tt.slug)
			if got := gitkit.Git(t, h.CodeBare, "for-each-ref"); got != codeBefore {
				t.Errorf("code origin refs after the removal of %s = %q; want %q", tt.slug, got, codeBefore)
			}
			if got := gitkit.Git(t, h.RecordsBare, "for-each-ref"); got != recordsBefore {
				t.Errorf("records origin refs after the removal of %s = %q; want %q", tt.slug, got, recordsBefore)
			}
		}
	})

	const otherMachine = "oslo-takeover-test"
	requireMark := func(t *testing.T, slug string) {
		t.Helper()
		mark, found, err := fabricengine.ReadHandOverMark(h.Path, slug)
		if err != nil || !found || mark.Machine != otherMachine {
			t.Errorf("ReadHandOverMark(%s) = %+v, %v, %v; want a mark naming %q", slug, mark, found, err, otherMachine)
		}
	}

	t.Run("ARunOwnedElsewhereIsPushedThenHandedOver", func(t *testing.T) {
		const slug = "owned-elsewhere"
		hubforge.AddPair(t, h, slug)
		recordsTip := gitkit.CommitFile(t, h.PairRecordsSibling(slug), "run.txt", "run\n", "records of the run")

		if err := pairteardown.HandOverOwnedElsewhere(h.Location, slug, otherMachine, pairteardown.RunPush{BackoffSleep: skipBackoff}); err != nil {
			t.Fatalf("HandOverOwnedElsewhere() error = %v; want nil", err)
		}

		if got := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+fabriclayout.RecordsBranchName(slug)); got != recordsTip {
			t.Errorf("records origin tip = %s; want the owed commit %s", got, recordsTip)
		}
		requirePairGone(t, h, slug)
		requireMark(t, slug)
	})

	t.Run("APushThatMeetsATakeoverHandsTheRunOver", func(t *testing.T) {
		const slug = "taken-over"
		hubforge.AddPair(t, h, slug)
		records := h.PairRecordsSibling(slug)
		recordsBranch := fabriclayout.RecordsBranchName(slug)
		pair := locate(t, slug)
		push := pairteardown.RunPush{LockWait: fabriclayout.LockWaitUnbounded, BackoffSleep: skipBackoff}
		first := gitkit.CommitFile(t, records, "first.txt", "first\n", "records before the takeover")

		if _, err := pairteardown.PushRun(h.Location, pair, slug, push); err != nil {
			t.Fatalf("PushRun() error = %v; want nil", err)
		}
		if got := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+recordsBranch); got != first {
			t.Errorf("records origin tip = %s; want %s", got, first)
		}

		entry := shedengine.Takeover{Machine: otherMachine, Subject: "sub", At: "2026-11-16T10:00:00Z"}
		(&handOverFixture{h: h}).plantRunRecord(t, recordsBranch, slug, shedengine.Status{State: shedengine.StateRunning}, &entry)
		gitkit.CommitFile(t, records, "second.txt", "second\n", "records after the takeover")

		if _, err := pairteardown.PushRun(h.Location, pair, slug, push); !errors.Is(err, fabricengine.ErrHandedOver) {
			t.Errorf("PushRun() error = %v; want one wrapping ErrHandedOver", err)
		}
		requirePairGone(t, h, slug)
		requireMark(t, slug)
	})

	t.Run("TheRunReadTakesThePairsRunFromItsRecords", func(t *testing.T) {
		const slug = hubforge.TemplatePairSlug
		writeStatus(t, h.Location, slug, shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Run-Shed"})

		records, _, err := pairteardown.ReadRun(h.Location, slug)

		if got := runfsm.Derive(records).State; err != nil || got != runfsm.Running {
			t.Errorf("ReadRun() = state %q, %v; want %q", got, err, runfsm.Running)
		}
	})
}
