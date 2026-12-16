// runstall_test.go pins the stalls of a running run.
// They are idle agents, a gate hold or verify past its budget, and a row overrun.
// It drives them over the knock-off harness, with fake declared waits, verify marker, gate holders and timing medians.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stallFake is what the running-run stall seams of one test read.
type stallFake struct {
	// declared holds the rows the run's records declare a wait at.
	declared map[string]bool
	// verify and verifyRunning are what the verify marker read reports.
	verify        VerifyReading
	verifyRunning bool
	// phases maps each row to the phase holding it.
	phases map[string]string
	// medians and mediansErr are what each computation of the timing medians returns; medianCalls counts them.
	medians     map[string]map[string]PhaseMedianReading
	mediansErr  error
	medianCalls int
}

// newStallHarness returns a knock-off harness whose dobby reads the running-run stall seams of the returned stallFake.
// Beam-Await is an await row, and only Darn-Write is held by a phase, write.
func newStallHarness(t *testing.T) (*passHarness, *noticeFake, *knockOffFake, *stallFake) {
	t.Helper()
	h, f, s := newKnockOffHarness(t)
	st := &stallFake{declared: map[string]bool{}, phases: map[string]string{"Darn-Write": "write"}}
	h.d.deps.KnockOff.AwaitRows = []string{"Beam-Await"}
	h.d.deps.KnockOff.DeclaredWait = func(_, row string) (bool, error) { return st.declared[row], nil }
	h.d.deps.KnockOff.VerifyMarker = func(string) (VerifyReading, bool, error) { return st.verify, st.verifyRunning, nil }
	h.d.deps.KnockOff.TimingMedians = func(context.Context, time.Time) (map[string]map[string]PhaseMedianReading, error) {
		st.medianCalls++
		if st.mediansErr != nil {
			return nil, st.mediansErr
		}
		return st.medians, nil
	}
	h.d.deps.KnockOff.RowPhase = func(_, row string) (string, bool) {
		phase, held := st.phases[row]
		return phase, held
	}
	return h, f, s, st
}

// chaseKeys returns the slug and stall key each chase line names, in order.
func chaseKeys(lines []string) []string {
	var keys []string
	for _, line := range lines {
		head, _, _ := strings.Cut(strings.TrimPrefix(line, chasePrefix+" "), ":")
		keys = append(keys, head)
	}
	return keys
}

// firstChaseLines returns the lines of lines that are a stall's first chase, leaving out the chases sent again.
func firstChaseLines(lines []string) []string {
	var first []string
	for _, line := range lines {
		if !strings.Contains(line, rechaseMarker) {
			first = append(first, line)
		}
	}
	return first
}

// firstChaseKeys returns the slug and stall key each first chase line names, in order.
func firstChaseKeys(lines []string) []string {
	return chaseKeys(firstChaseLines(lines))
}

// requireLines fails the test unless the orch got exactly want chase lines so far, the chases sent again included.
func requireLines(t *testing.T, s *knockOffFake, want int) {
	t.Helper()
	if len(s.orch) != want {
		t.Errorf("orch lines = %q; want %d", s.orch, want)
	}
}

// requireChases fails the test unless the orch got exactly want first chase lines so far.
func requireChases(t *testing.T, s *knockOffFake, want int) {
	t.Helper()
	if got := firstChaseLines(s.orch); len(got) != want {
		t.Fatalf("orch lines = %q; want %d first chases", s.orch, want)
	}
}

func TestKnockOffs_IdleStall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// setup runs on the fresh harness, whose child runs at Plan-Write since its clock's start with no agent run.
		setup func(h *passHarness, f *noticeFake, s *knockOffFake, st *stallFake)
		act   func(t *testing.T, h *passHarness, s *knockOffFake)
		// wantChased is whether the idle stall is chased, and wantLines counts every chase line, repeats included.
		wantChased bool
		wantLines  int
	}{
		{
			name:      "OpensAfterTheQuietWindowAndIsChasedAnIntervalLater",
			wantLines: 2,
			act: func(t *testing.T, h *passHarness, s *knockOffFake) {
				h.probeAfter(44 * time.Minute)
				h.probeAfter(time.Minute)
				h.probeAfter(9 * time.Minute)
				requireChases(t, s, 0)
				h.probeAfter(time.Minute)
				h.probeAfter(time.Hour)
			},
			wantChased: true,
		},
		{
			name:      "AMachineSleepInsideEitherSpanDoesNotCount",
			wantLines: 1,
			act: func(t *testing.T, h *passHarness, s *knockOffFake) {
				h.probeAfter(30 * time.Minute)
				h.clock.suspend(20 * time.Minute)
				h.probeAfter(14 * time.Minute)
				h.probeAfter(time.Minute)
				h.probeAfter(5 * time.Minute)
				h.clock.suspend(10 * time.Minute)
				h.probeAfter(4 * time.Minute)
				requireChases(t, s, 0)
				h.probeAfter(time.Minute)
			},
			wantChased: true,
		},
		{
			name:      "UnderFullItIsNotPostedBeforeItStandsAnIntervalPastItsSecondChase",
			wantLines: 2,
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake, _ *stallFake) {
				s.level = AutonomyFull
			},
			act: func(_ *testing.T, h *passHarness, _ *knockOffFake) {
				h.probeAfter(46 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(time.Hour)
			},
			wantChased: true,
		},
		{
			name: "AParkMarkHoldsItOff",
			setup: func(_ *passHarness, _ *noticeFake, _ *knockOffFake, st *stallFake) {
				st.declared["Plan-Write"] = true
			},
		},
		{
			name: "TheRaddleSplitApprovalHoldsItOff",
			setup: func(_ *passHarness, f *noticeFake, _ *knockOffFake, st *stallFake) {
				f.child.CurrentProducer = "Raddle-Write"
				st.declared["Raddle-Write"] = true
			},
		},
		{
			name: "BeamAwaitHoldsItOff",
			setup: func(_ *passHarness, f *noticeFake, _ *knockOffFake, _ *stallFake) {
				f.child.CurrentProducer = "Beam-Await"
			},
		},
		{
			name: "AWaitReminderRowHoldsItOff",
			setup: func(h *passHarness, f *noticeFake, _ *knockOffFake, _ *stallFake) {
				h.d.deps.WaitReminders.Rows = []string{"PR-Review"}
				f.child.CurrentProducer = "PR-Review"
			},
		},
		{
			name: "AZeroQuietWindowSendsNone",
			setup: func(h *passHarness, _ *noticeFake, _ *knockOffFake, _ *stallFake) {
				h.d.deps.RunNotices.Quiet = 0
			},
		},
		{
			name: "AWaitLiveSendsNone",
			setup: func(_ *passHarness, f *noticeFake, _ *knockOffFake, _ *stallFake) {
				f.waitLive = true
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s, st := newStallHarness(t)
			t0 := h.clock.now()
			if tt.setup != nil {
				tt.setup(h, f, s, st)
			}
			if tt.act != nil {
				tt.act(t, h, s)
			} else {
				h.probeAfter(46 * time.Minute)
				h.probeAfter(time.Hour)
			}
			var want []string
			if tt.wantChased {
				want = []string{fmt.Sprintf("task idle-%s-%d", f.child.CurrentProducer, t0.Unix())}
			}
			if diff := cmp.Diff(want, firstChaseKeys(s.orch)); diff != "" {
				t.Errorf("chased stalls mismatch (-want +got):\n%s", diff)
			}
			requireLines(t, s, tt.wantLines)
			for _, line := range firstChaseLines(s.orch) {
				if !strings.HasSuffix(line, "way forward: "+idleWayForward) {
					t.Errorf("chase = %q; want it to end with the idle stall's way forward", line)
				}
			}
			if len(s.slack) != 0 {
				t.Errorf("Slack posts = %q; want none", s.slack)
			}
		})
	}

	t.Run("AFailedAgentsReadDoesNotMakeTheEpisodeChasedTwice", func(t *testing.T) {
		t.Parallel()
		h, f, s, _ := newStallHarness(t)
		t0 := h.clock.now()
		h.probeAfter(46 * time.Minute)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 1)
		f.agentsErr = errors.New("agents unreadable")
		h.probeAfter(time.Minute)
		f.agentsErr = nil
		h.probeAfter(time.Minute)
		h.probeAfter(11 * time.Minute)
		want := []string{fmt.Sprintf("task idle-%s-%d", f.child.CurrentProducer, t0.Unix())}
		if diff := cmp.Diff(want, firstChaseKeys(s.orch)); diff != "" {
			t.Errorf("chased stalls mismatch (-want +got):\n%s", diff)
		}
		requireLines(t, s, 2)
	})

	t.Run("UnderFullItIsChasedAgainAndPostedOnceItStandsAnIntervalPastItsSecondChase", func(t *testing.T) {
		t.Parallel()
		h, _, s, _ := newStallHarness(t)
		t0 := h.clock.now()
		s.level = AutonomyFull
		h.probeAfter(46 * time.Minute)
		h.probeAfter(11 * time.Minute)
		h.probeAfter(11 * time.Minute)
		if len(s.slack) != 0 {
			t.Fatalf("Slack posts at the second chase = %q; want none", s.slack)
		}
		h.probeAfter(11 * time.Minute)
		first := t0.Add(57*time.Minute + 20*time.Second).UTC().Format(time.RFC3339)
		if len(s.orch) != 3 || s.orch[1] != s.orch[0]+fmt.Sprintf(rechaseTailFormat, 2, first) || s.orch[2] != s.orch[0]+fmt.Sprintf(rechaseTailFormat, 3, first) {
			t.Errorf("orch lines = %q; want the chase and two chases again, each naming its count and the first chase", s.orch)
		}
		want := fmt.Sprintf("[operator] knock-off task idle-Plan-Write-%d: running at Plan-Write with every agent idle since %s, stalled for 33 minutes; "+
			"nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it", t0.Unix(), t0.UTC().Format(time.RFC3339), first)
		if diff := cmp.Diff([]string{want}, s.slack); diff != "" {
			t.Errorf("Slack posts mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestKnockOffs_GateAndVerifyStalls(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// newGateStallHarness returns a stall harness whose run holds the gate fake's tier3 slot.
	// It has a 52m30s gate-hold bound, a 30-minute beam.gate_hold_min and a wait live so no idle stall opens.
	newGateStallHarness := func(t *testing.T) (*passHarness, *noticeFake, *knockOffFake, *stallFake, *gateHoldFake) {
		h, f, s, st := newStallHarness(t)
		g := wireGateHolds(h)
		h.d.deps.LoadConfig = func() (Config, error) {
			return Config{MaxRuns: h.fake.maxRuns, HaltChaseMin: 10, GateHoldFactor: g.cfg.GateHoldFactor, GateHoldMin: g.cfg.GateHoldMin}, nil
		}
		f.waitLive = true
		return h, f, s, st, g
	}
	gateKey := func(start time.Time) string { return fmt.Sprintf("task gate-100|%d", start.UnixNano()) }

	tests := []struct {
		name  string
		setup func(f *noticeFake, s *knockOffFake, st *stallFake, g *gateHoldFake, start time.Time)
		act   func(t *testing.T, h *passHarness, s *knockOffFake, start time.Time)
		// wantChases are the slug and key of each chase; wantNotices the count of gate-hold notices.
		// wantLines counts every chase line, repeats included.
		wantChases  func(start time.Time) []string
		wantNotices int
		wantLines   int
	}{
		{
			name:      "AHoldPastItsBoundUnderTrueSendsOneLineTheChase",
			wantLines: 1,
			act: func(t *testing.T, h *passHarness, s *knockOffFake, start time.Time) {
				h.tickAt(start, 52*time.Minute)
				requireChases(t, s, 0)
				h.tickAt(start, 53*time.Minute)
				h.tick(true)
				h.restartDobby()
				h.tick(true)
			},
			wantChases: func(start time.Time) []string { return []string{gateKey(start)} },
		},
		{
			name: "UnderFalseTheNoticeGoesAndNoChase",
			setup: func(_ *noticeFake, s *knockOffFake, _ *stallFake, _ *gateHoldFake, _ time.Time) {
				s.level = AutonomyOff
			},
			act: func(_ *testing.T, h *passHarness, _ *knockOffFake, start time.Time) {
				h.tickAt(start, 53*time.Minute)
				h.tick(true)
			},
			wantNotices: 1,
		},
		{
			name: "AChaseHeldByAPauseLeavesTheNotice",
			setup: func(f *noticeFake, _ *knockOffFake, _ *stallFake, _ *gateHoldFake, _ time.Time) {
				f.pause.Covered = true
			},
			act: func(_ *testing.T, h *passHarness, _ *knockOffFake, start time.Time) {
				h.tickAt(start, 53*time.Minute)
				h.tick(true)
			},
			wantNotices: 1,
		},
		{
			name:      "AFailedChaseSendLeavesTheNotice",
			wantLines: 1,
			setup: func(_ *noticeFake, s *knockOffFake, _ *stallFake, _ *gateHoldFake, _ time.Time) {
				s.orchFails = []error{errors.New("creel down")}
			},
			act: func(_ *testing.T, h *passHarness, _ *knockOffFake, start time.Time) {
				h.tickAt(start, 53*time.Minute)
				h.tick(true)
			},
			wantChases:  func(start time.Time) []string { return []string{gateKey(start)} },
			wantNotices: 1,
		},
		{
			name:      "FactorZeroOpensNoGateStallAndStillTheVerifyStall",
			wantLines: 2,
			setup: func(_ *noticeFake, _ *knockOffFake, st *stallFake, g *gateHoldFake, start time.Time) {
				g.cfg.GateHoldFactor = 0
				st.verify, st.verifyRunning = VerifyReading{Started: start, PID: 300}, true
			},
			act: func(t *testing.T, h *passHarness, s *knockOffFake, start time.Time) {
				h.tickAt(start, 29*time.Minute)
				requireChases(t, s, 0)
				h.tickAt(start, 30*time.Minute)
				h.tickAt(start, 53*time.Minute)
			},
			wantChases: func(start time.Time) []string { return []string{fmt.Sprintf("task verify-300-%d", start.Unix())} },
		},
		{
			name:      "AMachineSleepInsideAGateHoldDoesNotCount",
			wantLines: 1,
			act: func(t *testing.T, h *passHarness, s *knockOffFake, start time.Time) {
				h.tickAt(start, 30*time.Minute)
				h.clock.suspend(10 * time.Minute)
				h.tickAt(start, 53*time.Minute)
				requireChases(t, s, 0)
				h.tickAt(start, 63*time.Minute)
			},
			wantChases: func(start time.Time) []string { return []string{gateKey(start)} },
		},
		{
			name:      "AMachineSleepInsideAVerifyDoesNotCount",
			wantLines: 1,
			setup: func(_ *noticeFake, _ *knockOffFake, st *stallFake, g *gateHoldFake, start time.Time) {
				g.cfg.GateHoldFactor = 0
				st.verify, st.verifyRunning = VerifyReading{Started: start, PID: 300}, true
			},
			act: func(t *testing.T, h *passHarness, s *knockOffFake, start time.Time) {
				h.tickAt(start, 15*time.Minute)
				h.clock.suspend(10 * time.Minute)
				h.tickAt(start, 30*time.Minute)
				requireChases(t, s, 0)
				h.tickAt(start, 41*time.Minute)
			},
			wantChases: func(start time.Time) []string { return []string{fmt.Sprintf("task verify-300-%d", start.Unix())} },
		},
		{
			name: "AHoldUnderAnotherRunsWorktreeIsNeitherChasedNorNoticed",
			setup: func(_ *noticeFake, _ *knockOffFake, _ *stallFake, g *gateHoldFake, _ time.Time) {
				g.holders[0].Worktree = "/hub/other/sub"
			},
			act: func(_ *testing.T, h *passHarness, _ *knockOffFake, start time.Time) {
				h.tickAt(start, 53*time.Minute)
				h.tickAt(start, 2*time.Hour)
			},
		},
		{
			name: "AVerifyThatWaitsForASlotIsNotChased",
			setup: func(_ *noticeFake, _ *knockOffFake, st *stallFake, g *gateHoldFake, start time.Time) {
				g.cfg.GateHoldFactor = 0
				st.verify = VerifyReading{Started: start, PID: 300}
			},
			act: func(_ *testing.T, h *passHarness, _ *knockOffFake, start time.Time) { h.tickAt(start, 2*time.Hour) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s, st, g := newGateStallHarness(t)
			start := h.clock.now()
			if tt.setup != nil {
				tt.setup(f, s, st, g, start)
			}
			tt.act(t, h, s, start)
			var want []string
			if tt.wantChases != nil {
				want = tt.wantChases(start)
			}
			if diff := cmp.Diff(want, firstChaseKeys(s.orch)); diff != "" {
				t.Errorf("chased stalls mismatch (-want +got):\n%s", diff)
			}
			requireLines(t, s, tt.wantLines)
			if len(g.posted) != tt.wantNotices {
				t.Errorf("gate-hold notices = %q; want %d", g.posted, tt.wantNotices)
			}
			for _, line := range firstChaseLines(s.orch) {
				if !strings.HasSuffix(line, "way forward: "+gateWayForward) {
					t.Errorf("chase = %q; want it to end with the gate stall's way forward", line)
				}
			}
		})
	}

	t.Run("AFailedHoldersReadChasesNothingUntilItReadsAgain", func(t *testing.T) {
		t.Parallel()
		h, _, s, _, g := newGateStallHarness(t)
		start := h.clock.now()
		s.orchFails = []error{errors.New("creel down")}
		h.tickAt(start, 53*time.Minute)
		g.holdersErr = errors.New("slots unreadable")
		h.tickAt(start, 54*time.Minute)
		requireChases(t, s, 0)
		g.holdersErr = nil
		h.tickAt(start, 55*time.Minute)
		requireChases(t, s, 1)
		requireLines(t, s, 1)
		wantHead := "[dobby chase] " + gateKey(start) + ": a gate slot is held past its bound: slots 1;"
		if !strings.HasPrefix(s.orch[0], wantHead) {
			t.Errorf("chase = %q; want it to open %q", s.orch[0], wantHead)
		}
	})

	t.Run("AFailedWorktreeReadDoesNotMakeTheHoldChasedTwice", func(t *testing.T) {
		t.Parallel()
		h, _, s, _, g := newGateStallHarness(t)
		start := h.clock.now()
		h.tickAt(start, 53*time.Minute)
		requireChases(t, s, 1)
		g.worktreeErr = errors.New("worktree unresolved")
		h.tickAt(start, 54*time.Minute)
		g.worktreeErr = nil
		h.tickAt(start, 55*time.Minute)
		requireChases(t, s, 1)
		requireLines(t, s, 1)
	})

	t.Run("TheGateChaseNamesTheHoldAsTheNoticeDoes", func(t *testing.T) {
		t.Parallel()
		h, _, s, _, _ := newGateStallHarness(t)
		start := h.clock.now()
		h.tickAt(start, 53*time.Minute)
		requireChases(t, s, 1)
		want := "[dobby chase] " + gateKey(start) + ": a gate slot is held past its bound: slots 1; tier tier3; site gate test tier3; " +
			"started 2026-10-25T12:00:00Z; bound 52m30s; holder pid 100 /bin/lym cpu 1s; " +
			"child pid 102 /tmp/x.test cpu 3s; child pid 101 /bin/go cpu 2s; " +
			"outside the tree, carrying LYM_GATE_TEST_PID=100: pid 200 /usr/bin/tmux cpu 4s; way forward: " + gateWayForward
		if s.orch[0] != want {
			t.Errorf("chase = %q; want %q", s.orch[0], want)
		}
	})

	t.Run("UnderFullTheGateStallIsPostedOneIntervalAfterItsSecondChase", func(t *testing.T) {
		t.Parallel()
		h, _, s, _, _ := newGateStallHarness(t)
		start := h.clock.now()
		s.level = AutonomyFull
		h.tickAt(start, 53*time.Minute)
		h.tickAt(start, 64*time.Minute)
		if len(s.slack) != 0 {
			t.Fatalf("Slack posts at the second chase = %q; want none", s.slack)
		}
		h.tickAt(start, 75*time.Minute)
		h.tickAt(start, 2*time.Hour)
		wantHead := "[operator] knock-off " + gateKey(start) + ": a gate slot held at Plan-Write past its bound for 75 minutes;"
		if len(s.slack) != 1 || !strings.HasPrefix(s.slack[0], wantHead) {
			t.Errorf("Slack posts = %q; want one opening %q", s.slack, wantHead)
		}
	})
}

func TestKnockOffs_RowOverrunStall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	phase := func(seconds int64, runs int) map[string]map[string]PhaseMedianReading {
		return map[string]map[string]PhaseMedianReading{"darn": {"write": {Seconds: seconds, Runs: runs}}}
	}

	t.Run("Bounds", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			row        string
			medians    map[string]map[string]PhaseMedianReading
			mediansErr error
			// boundMin is the bound in minutes the row's stall opens at.
			boundMin int
			// full runs the row under full autonomy, where a stall that is not slowness alone is also posted.
			full bool
		}{
			{name: "APhaseOfFiveLandedRunsBoundsTheRowAtThreeMedians", row: "Darn-Write", medians: phase(1800, 5), boundMin: 90, full: true},
			{name: "TheBoundIsNeverUnderSixtyMinutes", row: "Darn-Write", medians: phase(600, 5), boundMin: 60},
			{name: "AThinPhaseTakesTheFallback", row: "Darn-Write", medians: phase(1800, 4), boundMin: 180},
			{name: "ARecipeWithNoPhasesTakesTheFallback", row: "Darn-Write", medians: map[string]map[string]PhaseMedianReading{}, boundMin: 180},
			{name: "ARowNoPhaseHoldsTakesTheFallback", row: "Odd-Row", medians: phase(1800, 5), boundMin: 180},
			{name: "AFailedFirstComputationTakesTheFallback", row: "Darn-Write", mediansErr: errors.New("archive unreadable"), boundMin: 180},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h, f, s, st := newStallHarness(t)
				t0 := h.clock.now()
				h.d.deps.RunNotices.Quiet = 0
				f.child.CurrentProducer, f.child.Recipe, f.child.HistoryLen = tt.row, "darn", 4
				st.medians, st.mediansErr = tt.medians, tt.mediansErr
				if tt.full {
					s.level = AutonomyFull
				}
				bound := time.Duration(tt.boundMin) * time.Minute

				h.probeAfter(bound - time.Minute)
				h.probeAfter(time.Minute)
				h.probeAfter(9 * time.Minute)
				requireChases(t, s, 0)
				h.probeAfter(time.Minute)
				// The chase goes ten minutes and forty seconds past the bound, the probe ticks' ten seconds each included.
				want := fmt.Sprintf("[dobby chase] task overrun-%s-4: running at %s since %s, %d minutes of awake time, past its bound of %d minutes; way forward: %s",
					tt.row, tt.row, t0.UTC().Format(time.RFC3339), tt.boundMin+10, tt.boundMin, overrunWayForward)
				if diff := cmp.Diff([]string{want}, s.orch); diff != "" {
					t.Errorf("chases mismatch (-want +got):\n%s", diff)
				}
				if len(s.slack) != 0 {
					t.Errorf("Slack posts = %q; want none before the overrun's second chase", s.slack)
				}
			})
		}
	})

	// newOverrunHarness returns a stall harness whose child runs at Darn-Write in a darn run, with a 90-minute row bound.
	// A zero Modified makes the child's first probe tick the row's first sight, so only the persisted sight keeps it.
	newOverrunHarness := func(t *testing.T) (*passHarness, *noticeFake, *knockOffFake) {
		h, f, s, st := newStallHarness(t)
		h.d.deps.RunNotices.Quiet = 0
		f.child.CurrentProducer, f.child.Recipe, f.child.HistoryLen, f.child.Modified = "Darn-Write", "darn", 4, time.Time{}
		st.medians = phase(1800, 5)
		return h, f, s
	}

	t.Run("AMachineSleepIsNotTimeAtTheRow", func(t *testing.T) {
		t.Parallel()
		h, f, s, st := newStallHarness(t)
		h.d.deps.RunNotices.Quiet = 0
		f.child.CurrentProducer, f.child.Recipe, f.child.HistoryLen = "Darn-Write", "darn", 4
		st.medians = phase(1800, 5)
		h.probeAfter(30 * time.Minute)
		h.clock.suspend(20 * time.Minute)
		h.probeAfter(40 * time.Minute)
		h.probeAfter(11 * time.Minute)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 0)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 1)
		requireLines(t, s, 1)
	})

	t.Run("APauseIsNotTimeAtTheRow", func(t *testing.T) {
		t.Parallel()
		h, f, s, st := newStallHarness(t)
		h.d.deps.RunNotices.Quiet = 0
		f.child.CurrentProducer, f.child.Recipe, f.child.HistoryLen = "Darn-Write", "darn", 4
		st.medians = phase(1800, 5)
		h.probeAfter(30 * time.Minute)
		pausedFrom := h.clock.now()
		interval := pauserecord.Interval{Start: pausedFrom, End: pausedFrom.Add(20 * time.Minute)}
		f.pause = pauserecord.Coverage{Covered: true, Intervals: []pauserecord.Interval{interval}}
		h.probeAfter(20 * time.Minute)
		f.pause = pauserecord.Coverage{Intervals: []pauserecord.Interval{interval}}
		h.probeAfter(39 * time.Minute)
		h.probeAfter(11 * time.Minute)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 0)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 1)
		requireLines(t, s, 1)
	})

	t.Run("TheRowSightSurvivesARestart", func(t *testing.T) {
		t.Parallel()
		h, _, s := newOverrunHarness(t)
		h.probeAfter(time.Minute)
		h.probeAfter(40 * time.Minute)
		h.restartDobby()
		h.probeAfter(49 * time.Minute)
		h.probeAfter(time.Minute)
		requireChases(t, s, 0)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 1)
		requireLines(t, s, 1)
	})

	t.Run("TheRowSightSurvivesAPause", func(t *testing.T) {
		t.Parallel()
		h, f, s := newOverrunHarness(t)
		h.probeAfter(time.Minute)
		h.probeAfter(30 * time.Minute)
		pausedFrom := h.clock.now()
		interval := pauserecord.Interval{Start: pausedFrom, End: pausedFrom.Add(20 * time.Minute)}
		f.pause = pauserecord.Coverage{Covered: true, Intervals: []pauserecord.Interval{interval}}
		h.probeAfter(20 * time.Minute)
		f.pause = pauserecord.Coverage{Intervals: []pauserecord.Interval{interval}}
		h.probeAfter(59 * time.Minute)
		h.probeAfter(time.Minute)
		requireChases(t, s, 0)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 1)
		requireLines(t, s, 1)
	})

	t.Run("DeclaredWaitsAreNotChased", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			row      string
			declared bool
		}{
			{name: "ADeclaredWait", row: "Darn-Write", declared: true},
			{name: "BeamAwait", row: "Beam-Await"},
			{name: "TheRaddleSplitApproval", row: "Raddle-Write", declared: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h, f, s, st := newStallHarness(t)
				h.d.deps.RunNotices.Quiet = 0
				f.child.CurrentProducer, f.child.Recipe = tt.row, "darn"
				st.declared[tt.row] = tt.declared
				h.probeAfter(5 * time.Hour)
				h.probeAfter(time.Hour)
				requireChases(t, s, 0)
				if st.medianCalls != 0 {
					t.Errorf("timing median computations = %d; want 0 while the run waits", st.medianCalls)
				}
			})
		}
	})

	t.Run("WorkUnderWayHoldsItOffUntilTheWorkEnds", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// work sets the work under way, and end ends it.
			work func(h *passHarness, f *noticeFake)
			end  func(f *noticeFake)
		}{
			{
				name: "ALiveGateProcess",
				work: func(_ *passHarness, f *noticeFake) { f.waitLive, f.workLive = true, true },
				end:  func(f *noticeFake) { f.waitLive, f.workLive = false, false },
			},
			{
				name: "ADeadDriver",
				work: func(_ *passHarness, f *noticeFake) { f.alive = false },
				end:  func(f *noticeFake) { f.alive = true },
			},
			{
				name: "AnAgentMidTurn",
				work: func(h *passHarness, f *noticeFake) {
					f.runs = []AgentRun{{Producer: "darn-writer", LastActivity: h.clock.now(), SessionState: string(shuttleengine.SessionBusy)}}
				},
				end: func(f *noticeFake) { f.runs[0].SessionState = string(shuttleengine.SessionIdleStalled) },
			},
			{
				name: "AnUnreadableAgentRead",
				work: func(_ *passHarness, f *noticeFake) { f.agentsErr = errors.New("agents unreadable") },
				end:  func(f *noticeFake) { f.agentsErr = nil },
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h, f, s := newOverrunHarness(t)
				h.probeAfter(time.Minute)
				tt.work(h, f)
				h.probeAfter(2 * time.Hour)
				h.probeAfter(time.Hour)
				requireChases(t, s, 0)
				tt.end(f)
				h.probeAfter(time.Minute)
				h.probeAfter(9 * time.Minute)
				requireChases(t, s, 0)
				h.probeAfter(time.Minute)
				if diff := cmp.Diff([]string{"task overrun-Darn-Write-4"}, firstChaseKeys(s.orch)); diff != "" {
					t.Errorf("chased stalls mismatch (-want +got):\n%s", diff)
				}
				requireLines(t, s, 1)
			})
		}
	})

	t.Run("AWaitThatIsNoWorkDoesNotHoldItOff", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			wait func(h *passHarness, f *noticeFake)
		}{
			{name: "AWaitWithNoProcessAtWork", wait: func(_ *passHarness, f *noticeFake) { f.waitLive = true }},
			{
				name: "ATurnEndedOnBackgroundWork",
				wait: func(h *passHarness, f *noticeFake) {
					f.runs = []AgentRun{{
						Producer: "darn-writer", LastActivity: h.clock.now(),
						SessionState: string(shuttleengine.SessionBusy), SessionCause: shuttleengine.SessionCauseBackground,
					}}
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h, f, s := newOverrunHarness(t)
				h.probeAfter(time.Minute)
				tt.wait(h, f)
				h.probeAfter(2 * time.Hour)
				h.probeAfter(11 * time.Minute)
				requireChases(t, s, 1)
				requireLines(t, s, 1)
			})
		}
	})

	t.Run("AChasedStallIsNotReopenedUnchased", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// interrupt sets what hides the row's work or shows it under way, and end ends it.
			interrupt func(f *noticeFake)
			end       func(f *noticeFake)
		}{
			{
				name:      "AfterWorkUnderWay",
				interrupt: func(f *noticeFake) { f.waitLive, f.workLive = true, true },
				end:       func(f *noticeFake) { f.waitLive, f.workLive = false, false },
			},
			{
				name:      "AfterAFailedAgentsRead",
				interrupt: func(f *noticeFake) { f.agentsErr = errors.New("agents unreadable") },
				end:       func(f *noticeFake) { f.agentsErr = nil },
			},
			{
				name:      "AfterADeadDriver",
				interrupt: func(f *noticeFake) { f.alive = false },
				end:       func(f *noticeFake) { f.alive = true },
			},
		}
		for _, tt := range tests {
			for _, level := range []AutonomyLevel{AutonomyHalts, AutonomyFull} {
				t.Run(fmt.Sprintf("%s_%v", tt.name, level), func(t *testing.T) {
					t.Parallel()
					h, f, s := newOverrunHarness(t)
					s.level = level
					h.probeAfter(time.Minute)
					h.probeAfter(2 * time.Hour)
					h.probeAfter(11 * time.Minute)
					requireChases(t, s, 1)
					// Two intervals: long enough for a second chase and then a post to fall due.
					tt.interrupt(f)
					h.probeAfter(11 * time.Minute)
					h.probeAfter(11 * time.Minute)
					requireLines(t, s, 1)
					if len(s.slack) != 0 {
						t.Errorf("Slack posts while the row's work is hidden or under way = %q; want none", s.slack)
					}
					tt.end(f)
					h.probeAfter(time.Minute)
					h.probeAfter(11 * time.Minute)
					if diff := cmp.Diff([]string{"task overrun-Darn-Write-4"}, firstChaseKeys(s.orch)); diff != "" {
						t.Errorf("chased stalls mismatch (-want +got):\n%s", diff)
					}
					requireLines(t, s, 3)
				})
			}
		}
	})

	// standAt moves the harness's child to a new history length at Darn-Write, written now.
	standAt := func(h *passHarness, f *noticeFake, historyLen int) {
		f.child.HistoryLen, f.child.Modified = historyLen, h.clock.now()
	}

	t.Run("KeptMediansAreReusedAfterARestartUntilSixHoursOld", func(t *testing.T) {
		t.Parallel()
		h, f, _, st := newStallHarness(t)
		h.d.deps.RunNotices.Quiet = 0
		f.child.CurrentProducer, f.child.Recipe = "Darn-Write", "darn"
		st.medians = phase(1800, 5)

		h.probeAfter(30 * time.Minute)
		if st.medianCalls != 0 {
			t.Fatalf("timing median computations before a row stood an hour = %d; want 0", st.medianCalls)
		}
		h.probeAfter(31 * time.Minute)
		if diff := cmp.Diff(&TimingMediansState{ComputedAt: h.clock.now(), Phases: st.medians}, h.stateRecord().TimingMedians); diff != "" {
			t.Errorf("kept medians mismatch (-want +got):\n%s", diff)
		}
		h.restartDobby()
		standAt(h, f, 5)
		h.probeAfter(61 * time.Minute)
		if st.medianCalls != 1 {
			t.Errorf("timing median computations after a restart = %d; want the 1 before it", st.medianCalls)
		}
		standAt(h, f, 6)
		h.probeAfter(6 * time.Hour)
		if st.medianCalls != 2 {
			t.Errorf("timing median computations once they are six hours old = %d; want 2", st.medianCalls)
		}
	})

	t.Run("AFailedComputationKeepsThePreviousMedians", func(t *testing.T) {
		t.Parallel()
		h, f, s, st := newStallHarness(t)
		h.d.deps.RunNotices.Quiet = 0
		f.child.CurrentProducer, f.child.Recipe = "Darn-Write", "darn"
		st.medians = phase(1800, 5)
		h.probeAfter(61 * time.Minute)
		// A declared wait lets the medians age past six hours with no row standing.
		st.declared["Darn-Write"] = true
		h.probeAfter(7 * time.Hour)
		st.declared["Darn-Write"] = false
		st.mediansErr = errors.New("archive unreadable")
		standAt(h, f, 5)
		h.probeAfter(89 * time.Minute)
		h.probeAfter(time.Minute)
		h.probeAfter(10 * time.Minute)
		if st.medianCalls != 2 {
			t.Errorf("timing median computations = %d; want the failed second one", st.medianCalls)
		}
		if keys := firstChaseKeys(s.orch); !cmp.Equal(keys, []string{"task overrun-Darn-Write-5"}) || !strings.Contains(s.orch[0], "past its bound of 90 minutes") {
			t.Errorf("chases = %q; want one of overrun-Darn-Write-5 at the earlier medians' 90-minute bound", s.orch)
		}
		requireLines(t, s, 1)
	})
}
