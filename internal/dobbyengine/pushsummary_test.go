// pushsummary_test.go pins the push summary over a real ledger, an injected clock and a recording notice.

package dobbyengine

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const allClear = "prime: every branch is pushed to origin and nothing waits on the network"

func TestPushSummary(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OneSummaryPerOwedPeriodThenOneAllClear", func(t *testing.T) {
		t.Parallel()
		h := newSummaryHarness(t)
		worktree := t.TempDir()
		// early opens the period and is pushed in time, so it counts for no other branch.
		h.write("early-records", pushledger.Entry{Worktree: "/hub/early", FirstOwed: h.start.Add(-5 * time.Minute)}, true)
		h.write(pushledger.BoardKey, pushledger.Entry{FirstOwed: h.start}, true)
		h.write("foo-records", pushledger.Entry{Worktree: worktree, FirstOwed: h.start}, true)
		h.write("fresh-records", pushledger.Entry{Worktree: "/hub/fresh", FirstOwed: h.start.Add(5 * time.Minute)}, true)
		h.waits = []RunView{
			{Slug: "bar", WaitProducer: "Land", WaitSince: h.start},
			{Slug: "new", WaitProducer: "Land", WaitSince: h.start.Add(2 * time.Minute)},
		}

		h.tickAt(4, 0)
		h.write("early-records", pushledger.Entry{}, false)
		h.tickAt(9, 0)
		h.tickAt(10, 1)
		want := "prime: not yet on origin: the board, owed since 2026-11-01 12:00 UTC (10m), no pusher has tried it yet (way forward: `lym board sync` from the prime worktree); " +
			"the branches of " + filepath.Base(worktree) + ", owed since 2026-11-01 12:00 UTC (10m), no pusher has tried it yet. " +
			"waiting on the network: bar at Land for 10m. " +
			"lym retries only a branch whose pusher retries it, so each other one needs the step its reason names"
		if h.notices[0] != want {
			t.Errorf("first notice = %q; want %q", h.notices[0], want)
		}
		h.tickAt(11, 1)

		// new and fresh pass the threshold later, and each gets a notice of its own while the older ones stay owed.
		h.tickAt(12, 2)
		h.wantNotice(1, "prime: waiting on the network: new at Land for 10m.")
		h.tickAt(14, 2)
		h.tickAt(15, 3)
		h.wantNotice(2, "prime: not yet on origin: the branches of fresh, owed since 2026-11-01 12:05 UTC (10m), no pusher has tried it yet. lym retries")

		// foo is pushed and owed again between two ticks, so it is listed again once it passes the threshold anew.
		h.write("foo-records", pushledger.Entry{Worktree: worktree, FirstOwed: h.start.Add(15 * time.Minute)}, true)
		h.tickAt(16, 3)
		h.tickAt(25, 4)
		h.wantNotice(3, "prime: not yet on origin: the branches of "+filepath.Base(worktree)+", owed since 2026-11-01 12:15 UTC (10m)")

		// late is owed, but for less than the threshold, so the period ends and late opens the next.
		h.write("late-records", pushledger.Entry{Worktree: "/hub/late", FirstOwed: h.start.Add(26 * time.Minute)}, true)
		h.write(pushledger.BoardKey, pushledger.Entry{}, false)
		h.write("foo-records", pushledger.Entry{}, false)
		h.write("fresh-records", pushledger.Entry{}, false)
		h.waits = nil
		h.tickAt(27, 5)
		h.wantNotice(4, "no branch and no network wait")
		h.tickAt(35, 5)
		h.tickAt(36, 6)
		h.wantNotice(5, "the branches of late, owed since 2026-11-01 12:26 UTC (10m)")
		h.write("late-records", pushledger.Entry{}, false)
		h.tickAt(37, 7)
		if h.notices[6] != allClear {
			t.Errorf("last notice = %q; want %q", h.notices[6], allClear)
		}
		h.tickAt(38, 7)
	})

	// The run is one the dobby lists nowhere else, as a beam member's is.
	t.Run("AWaitingRunAloneIsSummarisedAWholeThresholdAfterAWake", func(t *testing.T) {
		t.Parallel()
		h := newSummaryHarness(t)
		h.waits = []RunView{{Slug: "member", WaitProducer: "Finalize", WaitSince: h.start}}

		h.tickAt(8, 0)
		err := UpdateState(h.d.geom.StatePath, func(s *State) error {
			s.Sleeps = []pauserecord.Interval{{Start: h.start.Add(8 * time.Minute), End: h.start.Add(60 * time.Minute)}}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		h.tickAt(60, 0)
		h.tickAt(69, 0)
		h.tickAt(70, 1)
		h.wantNotice(0, "member at Finalize for 70m")
	})

	t.Run("ACatchUpWaitingOnOriginIsSummarisedPastTheThreshold", func(t *testing.T) {
		t.Parallel()
		h := newSummaryHarness(t)
		h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return ErrOriginUnreachable })
		h.d.oweCatchUp()
		h.d.catchUp(h.t.Context(), h.start)
		h.tickAt(9, 0)

		h.d.catchUpNext = time.Time{}
		h.d.catchUp(h.t.Context(), h.start.Add(10*time.Minute))
		h.tickAt(10, 1)
		h.wantNotice(0, "the dobby's catch-up from origin for 10m")

		h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return nil })
		h.d.catchUpNext = time.Time{}
		h.d.catchUp(h.t.Context(), h.start.Add(11*time.Minute))
		h.tickAt(11, 2)
		if h.notices[1] != allClear {
			t.Errorf("second notice = %q; want %q", h.notices[1], allClear)
		}
	})

	t.Run("ABeamsCatchUpWaitingOnOriginIsSummarised", func(t *testing.T) {
		t.Parallel()
		h := newSummaryHarness(t)
		h.d.deps.PushSummary.BeamCatchUpWaits = func() (map[string]CatchUpWait, error) {
			return map[string]CatchUpWait{
				"beam":    {Reason: CatchUpWaitOrigin, At: h.start.Add(5 * time.Minute), Since: h.start},
				"refused": {Reason: CatchUpWaitRefused, At: h.start, Since: h.start},
			}, nil
		}

		h.tickAt(9, 0)
		h.tickAt(10, 1)
		want := "prime: waiting on the network: beam's catch-up from origin for 10m. lym retries by itself, so only a refused push needs a step"
		if h.notices[0] != want {
			t.Errorf("notice = %q; want %q", h.notices[0], want)
		}
	})

	t.Run("AWaitRecordedWithoutItsStartCountsFromWhenItWasRead", func(t *testing.T) {
		t.Parallel()
		h := newSummaryHarness(t)
		err := UpdateState(h.d.geom.StatePath, func(s *State) error {
			s.CatchUp = &CatchUpWait{Reason: CatchUpWaitOrigin, At: h.start}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}

		h.tickAt(9, 0)
		h.tickAt(10, 1)
		h.wantNotice(0, "the dobby's catch-up from origin for 10m")
	})

	t.Run("ACatchUpRefusedOrFailedStaysOutOfTheSummary", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			err  error
			// wantNotices counts the catch-up's own notices, which a refusal alone sends at its first try.
			wantNotices int
		}{
			{"Refused", &boardengine.RegistrationError{Reason: "the name is taken", WayForward: "rename this machine"}, 1},
			{"Failed", errors.New("the board diverged"), 0},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newSummaryHarness(t)
				h.d.deps.CatchUp = fakeCatchUpDeps(func() error { return tt.err })
				h.d.oweCatchUp()
				h.d.catchUp(h.t.Context(), h.start)

				h.tickAt(10, tt.wantNotices)
				h.tickAt(60, tt.wantNotices)
			})
		}
	})

	t.Run("HeldEntriesAreListedAndBlockNoAllClear", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			entry pushledger.Entry
		}{
			{"HeldRecordsOnly", pushledger.Entry{Worktree: "/hub/kept", HeldRecords: "abc"}},
			{"DroppedOnly", pushledger.Entry{Worktree: "/hub/kept", Dropped: map[string]string{"run": "abc"}}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newSummaryHarness(t)
				h.write("kept-records", tt.entry, true)
				h.tickAt(30, 0)

				h.write(pushledger.BoardKey, pushledger.Entry{FirstOwed: h.start.Add(30 * time.Minute)}, true)
				h.tickAt(40, 1)
				h.wantNotice(0, "held, until its pair goes or its commit leaves the parent: the branches of kept")

				h.write(pushledger.BoardKey, pushledger.Entry{}, false)
				h.tickAt(41, 2)
				if h.notices[1] != allClear {
					t.Errorf("second notice = %q; want %q", h.notices[1], allClear)
				}
			})
		}
	})

	t.Run("ALandingWhoseWorktreeIsGoneIsNamedGone", func(t *testing.T) {
		t.Parallel()
		h := newSummaryHarness(t)
		gone := filepath.Join(t.TempDir(), "beam")
		h.write("beam-records", pushledger.Entry{
			Worktree: gone,
			Landings: []pushledger.Landing{{Run: "member", Tip: "abc", ParentBranch: "beam", At: h.start}},
		}, true)

		h.tickAt(10, 1)
		h.wantNotice(0, "the branches of beam, owed since 2026-11-01 12:00 UTC (10m)", "its worktree "+gone+" is gone")
	})

	t.Run("ARefusedTargetBlocksTheAllClearUntilItsEntryIsDropped", func(t *testing.T) {
		t.Parallel()
		h := newSummaryHarness(t)
		h.write(pushledger.LandingKey, pushledger.Entry{FirstOwed: h.start}, true)
		h.refused[pushledger.LandingKey] = "run `git push` in /hub/prime"
		// A refused push waits for no wake, so this recent one holds nothing back.
		err := UpdateState(h.d.geom.StatePath, func(s *State) error {
			s.Sleeps = []pauserecord.Interval{{Start: h.start.Add(time.Minute), End: h.start.Add(5 * time.Minute)}}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}

		h.tickAt(10, 1)
		h.wantNotice(0, "the prime's code branch, owed since 2026-11-01 12:00 UTC (10m), refused (way forward: run `git push` in /hub/prime)")
		h.tickAt(60, 1)

		h.write(pushledger.LandingKey, pushledger.Entry{}, false)
		h.tickAt(61, 2)
		if h.notices[1] != allClear {
			t.Errorf("second notice = %q; want %q", h.notices[1], allClear)
		}
	})

	t.Run("EachOwedBranchSaysWhyItIsNotPushed", func(t *testing.T) {
		t.Parallel()
		start := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
		tests := []struct {
			name    string
			entries map[pushledger.Key]pushledger.Entry
			want    string
		}{
			{
				name: "EveryBranchRetried",
				entries: map[pushledger.Key]pushledger.Entry{
					pushledger.BoardKey: {FirstOwed: start, LastAttempt: start, LastFailure: "origin unreachable"},
					"done-records":      {Worktree: "/hub/done", FirstOwed: start, LastAttempt: start},
				},
				want: "prime: not yet on origin: the board, owed since 2026-11-01 12:00 UTC (10m), retried after its last failure: origin unreachable; " +
					"the branches of done, owed since 2026-11-01 12:00 UTC (10m). lym retries by itself, so only a refused push needs a step",
			},
			{
				name: "ABranchItsPusherDoesNotPush",
				entries: map[pushledger.Key]pushledger.Entry{
					pushledger.BoardKey: {FirstOwed: start, LastAttempt: start, LastFailure: "origin unreachable"},
					"paused-records": {
						Worktree: "/hub/paused", FirstOwed: start,
						Declined: "its pre-push check stopped it: origin moved paused (diverged)", CheckStop: true,
					},
				},
				want: "prime: not yet on origin: the board, owed since 2026-11-01 12:00 UTC (10m), retried after its last failure: origin unreachable; " +
					"the branches of paused, owed since 2026-11-01 12:00 UTC (10m), not pushed: its pre-push check stopped it: origin moved paused (diverged). " +
					"lym retries only a branch whose pusher retries it, so each other one needs the step its reason names",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newSummaryHarness(t)
				for key, entry := range tt.entries {
					h.write(key, entry, true)
				}

				h.tickAt(10, 1)
				if h.notices[0] != tt.want {
					t.Errorf("notice = %q; want %q", h.notices[0], tt.want)
				}
			})
		}
	})

	t.Run("AFailedPostIsPostedOnTheNextTickOnce", func(t *testing.T) {
		t.Parallel()
		h := newSummaryHarness(t)
		h.write(pushledger.BoardKey, pushledger.Entry{FirstOwed: h.start}, true)
		h.postErr = errors.New("no orch")

		h.tickAt(10, 0)
		h.postErr = nil
		h.tickAt(11, 1)
		h.tickAt(12, 1)
	})
}
