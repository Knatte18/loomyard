// stallchain_test.go drives one stall of a running run through the whole chain at the level halts:
// the dobby's nudge, the piecer, the chases and the knock-off post.

package dobbyengine

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStallChain_AtHaltsAStallGoesFromItsNudgeAndPiecerToAKnockOff(t *testing.T) {
	tiergate.Require(t, 1)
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
			p := wirePiecer(t, h, AutonomyHalts)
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
}
