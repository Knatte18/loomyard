// stallchain_test.go drives one stall of a running run through the whole chain at the level halts:
// the dobby's nudge, the piecer, the chases and the knock-off post.
// It also pins when a run's time at a row, a gate hold or a verify opens a stall.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStallChain_AStallGoesFromItsNudgeAndPiecerToAKnockOff(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const agent = "ly:task:impl"
	tests := []struct {
		name string
		// stall makes the harness's running child stall, and returns the stall's key.
		stall func(h *passHarness, f *noticeFake) string
		// opens is how long the stall takes to open, and wantNudges the agents the dobby nudges before the piecer.
		opens      time.Duration
		wantNudges []string
	}{
		{
			name: "AnIdleAgentIsNudgedFirst",
			stall: func(h *passHarness, f *noticeFake) string {
				f.runs = []AgentRun{{Producer: agent, LastActivity: h.clock.now()}}
				return fmt.Sprintf("idle-Plan-Write-%d", h.clock.now().Unix())
			},
			opens: 46 * time.Minute, wantNudges: []string{agent},
		},
		{
			name: "ADeadDriverGoesStraightToThePiecer",
			stall: func(h *passHarness, f *noticeFake) string {
				deadDriver(h, f)
				return driverKey(h.clock.now())
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newKnockOffHarness(t)
			p := wirePiecer(t, h)
			var nudges []string
			h.d.deps.KnockOff.Nudge = func(_ context.Context, _, to, _ string) (int64, error) {
				nudges = append(nudges, to)
				return 41, nil
			}
			h.d.deps.KnockOff.NudgeReply = func(context.Context, int64) (NudgeReading, error) { return NudgeReading{}, nil }
			key := tt.stall(h, f)

			h.probeAfter(tt.opens)
			h.probeAfter(11 * time.Minute)
			if diff := cmp.Diff(tt.wantNudges, nudges); diff != "" {
				t.Fatalf("nudged agents mismatch (-want +got):\n%s", diff)
			}
			if len(tt.wantNudges) > 0 {
				if chased := chasePiecers(h); len(chased) != 0 {
					t.Fatalf("chase piecers while the nudge waits = %+v; want none", chased)
				}
				h.probeAfter(11 * time.Minute)
			}

			chased := chasePiecers(h)
			if len(chased) != 1 || chased[0].Key != key || len(s.orch) != 0 {
				t.Fatalf("chase piecers = %+v, orch lines = %q; want one piecer on %s and no line", chased, s.orch, key)
			}
			prompt := ""
			for _, spec := range p.shuttle.started {
				if strings.Contains(spec.Prompt, chasePrefix) {
					prompt = spec.Prompt
				}
			}
			for _, verb := range []string{"resume", "respawn", "nudge", "goto", "hold"} {
				if !strings.Contains(prompt, "- `"+verb+"`: ") {
					t.Errorf("the piecer's prompt does not name the verb %s", verb)
				}
			}

			// The piecer leaves no verdict, so its deadline hands the stall on to the orch, whose chases then go unheeded.
			h.probeAfter(11 * time.Minute)
			if len(s.orch) != 1 || !strings.HasSuffix(s.orch[0], "; the piecer wrote no verdict by its deadline") {
				t.Fatalf("orch lines at the piecer's deadline = %q; want the stall handed on", s.orch)
			}
			h.probeAfter(11 * time.Minute)
			if len(s.orch) != 2 || len(s.slack) != 0 {
				t.Fatalf("orch lines = %q, Slack posts = %q an interval later; want a second chase and no post", s.orch, s.slack)
			}
			h.probeAfter(11 * time.Minute)
			if diff := cmp.Diff([]string{"task " + key}, postKeys(s.slack)); diff != "" {
				t.Errorf("posted stalls mismatch (-want +got):\n%s", diff)
			}
			knockOff := fmt.Sprintf("%s///", hubevents.KindKnockOff)
			if !strings.Contains(strings.Join(p.events, "\n"), knockOff) {
				t.Errorf("events = %q; want one opening %q", p.events, knockOff)
			}
		})
	}

	// A darn run at Darn-Write is bounded at 90 minutes by medians of 1800 seconds over five runs.
	medians := map[string]map[string]PhaseMedianReading{"darn": {"write": {Seconds: 1800, Runs: 5}}}
	// atDarnWrite returns a stall harness whose child stands at that row with no idle stall to open.
	// A zero Modified makes the first probe tick the row's first sight, so only the recorded sight keeps it.
	atDarnWrite := func(t *testing.T) (*passHarness, *noticeFake, *knockOffFake, *stallFake) {
		t.Helper()
		h, f, s, st := newStallHarness(t)
		h.d.deps.RunNotices.Quiet = 0
		f.child.CurrentProducer, f.child.Recipe, f.child.HistoryLen, f.child.Modified = "Darn-Write", "darn", 4, time.Time{}
		return h, f, s, st
	}

	t.Run("TimeAsleepOrPausedIsNotTimeAtTheRowAndTheSightSurvivesARestart", func(t *testing.T) {
		t.Parallel()
		h, f, s, st := atDarnWrite(t)
		st.medians = medians
		h.probeAfter(time.Minute)
		h.probeAfter(30 * time.Minute)
		h.clock.suspend(20 * time.Minute)
		// A dobby sees a sleep only across two of its own ticks, and dates it to end at the second.
		// So this tick comes before the restart and before the pause, which would otherwise overlap the recorded sleep.
		h.tick(true)
		h.restartDobby()
		from := h.clock.now()
		interval := pauserecord.Interval{Start: from, End: from.Add(20 * time.Minute)}
		f.pause = pauserecord.Coverage{Covered: true, Intervals: []pauserecord.Interval{interval}}
		h.probeAfter(20 * time.Minute)
		f.pause = pauserecord.Coverage{Intervals: []pauserecord.Interval{interval}}

		h.probeAfter(39 * time.Minute)
		h.probeAfter(11 * time.Minute)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 0)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 1)
	})

	t.Run("AFailedMediansComputationKeepsThePreviousOnes", func(t *testing.T) {
		t.Parallel()
		h, _, s, st := atDarnWrite(t)
		computedAt := h.clock.now().Add(-timingMediansMaxAge - time.Hour)
		err := UpdateState(h.d.geom.StatePath, func(state *State) error {
			state.TimingMedians = &TimingMediansState{ComputedAt: computedAt, Phases: medians}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		st.mediansErr = errors.New("archive unreadable")

		h.probeAfter(time.Minute)
		h.probeAfter(91 * time.Minute)
		h.probeAfter(11 * time.Minute)

		requireChases(t, s, 1)
		if kept := h.stateRecord().TimingMedians; st.medianCalls == 0 || kept == nil || !kept.ComputedAt.Equal(computedAt) {
			t.Errorf("computations = %d, recorded medians = %+v; want a failed try and the previous ones kept", st.medianCalls, kept)
		}
	})

	holds := []struct {
		name string
		// hold opens a slot hold or a verify at start, and bound is how long it may run.
		hold  func(st *stallFake, g *gateHoldFake, start time.Time)
		bound time.Duration
		key   func(start time.Time) string
	}{
		{
			name:  "AGateHoldPastItsBoundOpensAStall",
			hold:  func(*stallFake, *gateHoldFake, time.Time) {},
			bound: 53 * time.Minute,
			key:   func(start time.Time) string { return fmt.Sprintf("task gate-100|%d", start.UnixNano()) },
		},
		{
			name: "AVerifyPastItsBoundOpensAStall",
			hold: func(st *stallFake, g *gateHoldFake, start time.Time) {
				g.cfg.GateHoldFactor = 0
				st.verify, st.verifyRunning = VerifyReading{Started: start, PID: 300}, true
			},
			bound: 30 * time.Minute,
			key:   func(start time.Time) string { return fmt.Sprintf("task verify-300-%d", start.Unix()) },
		},
	}
	for _, tt := range holds {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s, st := newStallHarness(t)
			g := wireGateHolds(h)
			h.d.deps.LoadConfig = func() (Config, error) {
				return Config{MaxRuns: h.fake.maxRuns, HaltChaseMin: 10, GateHoldFactor: g.cfg.GateHoldFactor, GateHoldMin: g.cfg.GateHoldMin}, nil
			}
			// A live wait keeps the idle stall from opening.
			f.waitLive = true
			start := h.clock.now()
			tt.hold(st, g, start)

			h.tickAt(start, tt.bound-time.Minute)
			requireChases(t, s, 0)
			h.tickAt(start, tt.bound)

			if diff := cmp.Diff([]string{tt.key(start)}, firstChaseKeys(s.orch)); diff != "" {
				t.Errorf("chased stalls mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
