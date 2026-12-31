// agentrun_test.go pins the life every helper agent of the dobby has in common, over each kind of agent.
// It covers the restart of one whose start line never started a turn, the deadline and the start that is not recorded.

package dobbyengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// helperAgent is one started helper agent and the dobby that watches it.
type helperAgent struct {
	shuttle *tidyShuttleFake
	// after moves the clock on and runs the dobby's step once.
	after func(d time.Duration) error
	// recordPath is the file that names the agent, and stands reports whether it names one in flight.
	recordPath string
	stands     func() bool
	logged     *[]string
}

// mustAfter runs a step d later and fails the test when the step fails.
func (a helperAgent) mustAfter(t *testing.T, d time.Duration) {
	t.Helper()
	if err := a.after(d); err != nil {
		t.Fatalf("the dobby's step = %v; want nil", err)
	}
}

// startedTidy returns the board-tidy agent the harness has in flight.
func startedTidy(h *tidyHarness) helperAgent {
	return helperAgent{
		shuttle: h.shuttle, recordPath: h.d.geom.StatePath, logged: &h.logged,
		after: func(d time.Duration) error {
			h.now = h.now.Add(d)
			return h.d.tidyStep(context.Background(), h.now)
		},
		stands: func() bool { return h.state().Tidy != nil },
	}
}

func TestAHelperAgentIsRestartedEndedAndNeverLeftUnrecorded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// label is what the dobby log calls the agent of the strand <strand>.
		label   string
		timeout time.Duration
		// stoppedFirst says a restart stops the agent before its record goes, where the others clear the record first.
		stoppedFirst bool
		// startedElsewhere says the dobby does not start the agent itself.
		startedElsewhere bool
		start            func(t *testing.T) helperAgent
	}{
		{
			name: "BoardTidy", label: "board-tidy agent <strand>", timeout: 30 * time.Minute,
			start: func(t *testing.T) helperAgent {
				h := newTidyHarness(t, 1)
				h.step()
				h.landed = []string{"a"}
				h.step()
				return startedTidy(h)
			},
		},
		{
			name: "BoardTidyOverWaitsAlone", label: "board-tidy agent <strand>", timeout: 30 * time.Minute,
			start: func(t *testing.T) helperAgent {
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
				return startedTidy(h)
			},
		},
		{
			name: "Describer", label: "describer agent <strand> of b", timeout: describeTimeout,
			start: func(t *testing.T) helperAgent {
				h := newDescribeHarness(t)
				h.step()
				h.landed = []string{"m1"}
				h.step()
				return helperAgent{
					shuttle: h.shuttle, recordPath: h.d.geom.StatePath, logged: &h.logged,
					after: func(d time.Duration) error {
						h.now = h.now.Add(d)
						return h.d.describeStep(context.Background(), h.now)
					},
					stands: func() bool { return h.state().Describe != nil },
				}
			},
		},
		{
			name: "FrictionReflection", label: "friction reflection agent <strand>", timeout: 30 * time.Minute,
			start: func(t *testing.T) helperAgent {
				h := newReflectHarness(t)
				prime := h.dobby("prime")
				h.handOn("alpha", "a-1.md")
				h.handOn("beta", "b-1.md")
				h.step(prime)
				return helperAgent{
					shuttle: h.shuttle, recordPath: prime.geom.FrictionReflectRecord, logged: &h.logged,
					after: func(d time.Duration) error {
						h.now = h.now.Add(d)
						return prime.frictionReflectStep(h.now)
					},
					stands: func() bool { return h.record(prime).Starter != "" },
				}
			},
		},
		{
			name: "Piecer", label: "piecer " + piecerStrand, timeout: 10 * time.Minute, stoppedFirst: true,
			start: func(t *testing.T) helperAgent {
				h, f := newNoticeHarness(t)
				p := wirePiecer(t, h)
				logged := h.recordOwnLog()
				f.alive = false
				h.tick(true)
				h.advance(driverStartGrace)
				h.tick(true)
				return helperAgent{
					shuttle: p.shuttle, recordPath: h.d.geom.StatePath, logged: logged,
					after: func(d time.Duration) error {
						h.advance(d)
						h.d.probeDue = true
						return h.d.tick(context.Background(), h.clock.now())
					},
					stands: func() bool { return len(piecers(h)) != 0 },
				}
			},
		},
		{
			name: "Triage", label: "triage agent " + triageAgentStrand, timeout: 20 * time.Minute, stoppedFirst: true, startedElsewhere: true,
			start: func(t *testing.T) helperAgent {
				h, f := newTriageAgentHarness(t)
				logged := &[]string{}
				h.d.deps.Log = func(_, line string, _ bool) {
					_, text, _ := strings.Cut(line, " ")
					*logged = append(*logged, text)
				}
				h.notes = []NoteView{immediateNote("alpha")}
				triageTick(h, triageMinute(1))
				return helperAgent{
					shuttle: f.shuttle.tidyShuttleFake, recordPath: h.d.geom.TriageRecord, logged: logged,
					after:  func(d time.Duration) error { triageTick(h, h.now.Add(d)); return nil },
					stands: func() bool { _, found := standingRecord(t, h); return found },
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			agent := tt.start(t)
			var stoodAtStop []bool
			agent.shuttle.onStop = func() { stoodAtStop = append(stoodAtStop, agent.stands()) }
			agent.shuttle.reading = AgentLineReading{Taken: true, Idle: true}
			for range 4 {
				agent.mustAfter(t, time.Minute)
			}
			if len(agent.shuttle.started) != 1 || len(agent.shuttle.stopped) != 0 {
				t.Fatalf("an idle agent that took its line: starts %d, strands stopped %q; want 1 and none", len(agent.shuttle.started), agent.shuttle.stopped)
			}
			agent.shuttle.reading = AgentLineReading{Idle: true}
			agent.mustAfter(t, time.Minute)
			agent.mustAfter(t, time.Minute)
			if len(agent.shuttle.stopped) != 0 {
				t.Fatalf("within the grace: strands stopped %q; want none", agent.shuttle.stopped)
			}
			// The third agent stands past the cap, and no agent reaches its deadline.
			for range 9 {
				agent.mustAfter(t, time.Minute)
			}
			if len(agent.shuttle.started) != 3 || !slices.Equal(agent.shuttle.stopped, []string{"strand-1", "strand-2"}) {
				t.Errorf("starts %d, strands stopped %q; want 3, and strand-1 then strand-2", len(agent.shuttle.started), agent.shuttle.stopped)
			}
			if want := []bool{tt.stoppedFirst, tt.stoppedFirst}; !slices.Equal(stoodAtStop, want) {
				t.Errorf("the agent's record stood at each restart's stop = %v; want %v", stoodAtStop, want)
			}
			label := func(strand string) string { return strings.Replace(tt.label, "<strand>", strand, 1) }
			wantLines := []string{
				label("strand-1") + " restarted: its session sat idle and its line never started a turn",
				label("strand-2") + " restarted: its session sat idle and its line never started a turn",
				label("strand-3") + " sits idle with its line never started after 2 restarts, so it stands until its deadline",
			}
			lines := slices.DeleteFunc(slices.Clone(*agent.logged), func(line string) bool { return !strings.Contains(line, "its line never started") })
			if !slices.Equal(lines, wantLines) {
				t.Errorf("log lines about the start line = %q; want %q", lines, wantLines)
			}

			waited := tt.start(t)
			stoodAtStop = nil
			waited.shuttle.onStop = func() { stoodAtStop = append(stoodAtStop, waited.stands()) }
			waited.shuttle.reading = AgentLineReading{Taken: true}
			waited.shuttle.usageWait = 20 * time.Minute
			// A strand that does not stop is not stopped again: the agent ends at its own timeout.
			waited.shuttle.stopErr = errors.New("the strand is gone")
			waited.mustAfter(t, tt.timeout+time.Minute)
			if len(waited.shuttle.stopped) != 0 {
				t.Fatalf("past the deadline by less than the wait at a usage limit: strands stopped %q; want none", waited.shuttle.stopped)
			}
			waited.mustAfter(t, waited.shuttle.usageWait)
			waited.mustAfter(t, time.Minute)
			if !slices.Equal(waited.shuttle.stopped, []string{"strand-1"}) || !slices.Equal(stoodAtStop, []bool{true}) {
				t.Errorf("past the moved deadline: strands stopped %q, record stood at the stop %v; want strand-1 once, before its record went",
					waited.shuttle.stopped, stoodAtStop)
			}

			unread := tt.start(t)
			unread.shuttle.reading = AgentLineReading{Taken: true}
			unread.shuttle.usageWait, unread.shuttle.usageWaitErr = 20*time.Minute, errors.New("the run record is unreadable")
			unread.mustAfter(t, tt.timeout+time.Minute)
			if !slices.Equal(unread.shuttle.stopped, []string{"strand-1"}) {
				t.Errorf("past the deadline with an unreadable wait: strands stopped %q; want strand-1", unread.shuttle.stopped)
			}

			if tt.startedElsewhere {
				return
			}
			unrecorded := tt.start(t)
			unrecorded.shuttle.reading = AgentLineReading{Idle: true}
			// The restart's start is the one whose record cannot be written.
			unrecorded.shuttle.onStart = func() {
				if err := errors.Join(os.Remove(unrecorded.recordPath), os.MkdirAll(filepath.Join(unrecorded.recordPath, "blocked"), 0o755)); err != nil {
					t.Errorf("block %s = %v; want nil", unrecorded.recordPath, err)
				}
			}
			for range 5 {
				if len(unrecorded.shuttle.started) == 1 {
					_ = unrecorded.after(time.Minute)
				}
			}
			if !slices.Equal(unrecorded.shuttle.stopped, []string{"strand-1", "strand-2"}) {
				t.Errorf("a second agent that could not be recorded: strands stopped %q; want strand-1, then strand-2", unrecorded.shuttle.stopped)
			}
		})
	}
}
