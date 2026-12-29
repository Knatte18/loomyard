// undeliveredline_test.go pins the restart of an idle agent whose start line never started a turn.
// It covers the board-tidy, describer, reflection and piecer agents.

package dobbyengine

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAnAgentWhoseLineNeverStartedIsRestartedTwice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// start starts the agent and returns its shuttle and a step that runs the dobby once, a minute later.
		start func(t *testing.T) (shuttle *tidyShuttleFake, minute func())
	}{
		{"BoardTidy", func(t *testing.T) (*tidyShuttleFake, func()) {
			h := newTidyHarness(t, 1)
			h.step()
			h.landed = []string{"a"}
			h.step()
			return h.shuttle, func() { h.now = h.now.Add(time.Minute); h.step() }
		}},
		{"BoardTidyOverWaitsAlone", func(t *testing.T) (*tidyShuttleFake, func()) {
			h := newTidyHarness(t, 10)
			h.d.deps.LoadConfig = func() (Config, error) {
				return Config{MaxRuns: 1, BoardTidyEvery: 10, BoardTidyTimeoutMin: 30}, nil
			}
			draft := boardengine.StatusDraft
			h.d.deps.Tasks = func() ([]TaskView, error) {
				return []TaskView{{Slug: "a", Status: &draft}, {Slug: "b", Status: &draft}}, nil
			}
			h.d.deps.PauseCovers = func(string) (bool, error) { return false, nil }
			h.d.deps.TidyWaits = func() ([]boardengine.CandidateWait, error) {
				return []boardengine.CandidateWait{{Task: "b", Dependency: "a", Fingerprint: "1"}}, nil
			}
			h.step()
			h.now = h.now.Add(time.Minute)
			h.step()
			return h.shuttle, func() { h.now = h.now.Add(time.Minute); h.step() }
		}},
		{"Describer", func(t *testing.T) (*tidyShuttleFake, func()) {
			h := newDescribeHarness(t)
			h.step()
			h.landed = []string{"m1"}
			h.step()
			return h.shuttle, func() { h.now = h.now.Add(time.Minute); h.step() }
		}},
		{"FrictionReflection", func(t *testing.T) (*tidyShuttleFake, func()) {
			h := newReflectHarness(t)
			prime := h.dobby("prime")
			h.handOn("alpha", "a-1.md")
			h.handOn("beta", "b-1.md")
			h.step(prime)
			return h.shuttle, func() { h.now = h.now.Add(time.Minute); h.step(prime) }
		}},
		{"Piecer", func(t *testing.T) (*tidyShuttleFake, func()) {
			h, f := newNoticeHarness(t)
			p := wirePiecer(t, h)
			f.alive = false
			h.advance(driverStartGrace)
			h.tick(true)
			return p.shuttle, func() { h.advance(time.Minute); h.tick(true) }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shuttle, minute := tt.start(t)
			shuttle.reading = AgentLineReading{Taken: true, Idle: true}
			for range 4 {
				minute()
			}
			if len(shuttle.started) != 1 || len(shuttle.stopped) != 0 {
				t.Fatalf("an idle agent that took its line: starts %d, strands stopped %q; want 1 and none", len(shuttle.started), shuttle.stopped)
			}

			shuttle.reading = AgentLineReading{Idle: true}
			minute()
			minute()
			if len(shuttle.stopped) != 0 {
				t.Fatalf("within the grace: strands stopped %q; want none", shuttle.stopped)
			}
			// The third agent stands past the cap, and no agent reaches its deadline.
			for range 9 {
				minute()
			}
			if len(shuttle.started) != 3 || !slices.Equal(shuttle.stopped, []string{"strand-1", "strand-2"}) {
				t.Errorf("starts %d, strands stopped %q; want 3, and strand-1 then strand-2", len(shuttle.started), shuttle.stopped)
			}
		})
	}
}
