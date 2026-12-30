// holdreading_test.go pins HoldReading over a synthetic task worktree on disk.

package arbiterstop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// holdFixture is one task worktree under a temp hub, with the loom config seeded.
type holdFixture struct {
	t        *testing.T
	location *lymcwd.Location
	status   shedengine.Status
	attempts int
}

// holdBase is the fixed time the fixture's records are written at, so every expected time derives from it.
var holdBase = time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)

// newHoldFixture returns a fixture whose status puts producer in state, with the loom config seeded.
func newHoldFixture(t *testing.T, producer string, state shedengine.State) *holdFixture {
	t.Helper()
	location := locationkit.Location(t.TempDir(), "pair", ".")
	f := &holdFixture{
		t:        t,
		location: location,
		status: shedengine.Status{
			CurrentProducer: producer,
			State:           state,
			History:         []shedengine.HistoryEntry{{Producer: "Plan-Write", Outcome: shedengine.Done}},
		},
	}
	f.writeConfig(loomengine.ConfigTemplate())
	return f
}

// writeConfig writes content as loom.yaml in both the board dir and the anchor, as a seeded hub holds it.
func (f *holdFixture) writeConfig(content string) {
	f.t.Helper()
	f.writeModuleConfig("loom.yaml", content)
}

// writeModuleConfig writes content to the named file under _lym/config/ in both the board directory and the anchor.
func (f *holdFixture) writeModuleConfig(name, content string) {
	f.t.Helper()
	for _, base := range []string{fabriclayout.BoardDir(f.location.HubPath), f.location.AnchorPath()} {
		dir := filepath.Join(base, "_lym", "config")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
}

// seedRecipe writes the child's seed for recipe, as the run's start leaves it.
func (f *holdFixture) seedRecipe(recipe string) {
	f.t.Helper()
	if err := shedrun.WriteSeed(f.location, shedrun.SelfRunID, shedrun.Seed{Recipe: recipe, Driver: shedrun.DriverGo}); err != nil {
		f.t.Fatal(err)
	}
}

// escalate lays out Plan-Bouncer's run directory with a round-1 review and an escalation of cause.
// It also writes the round-1 circling decision file when decision is non-empty.
func (f *holdFixture) escalate(cause, decision string) {
	f.t.Helper()
	runDir := filepath.Join(loomengine.LoomReviewsDir(f.location), "plan")
	files := map[string]string{
		"round-1/reviewer/round-1-review.md": "review\n",
		"round-1-escalation.md":              "---\nround: 1\ncause: " + cause + "\n---\nbrief\n",
	}
	if decision != "" {
		files["round-1-circling-decision.md"] = "---\nround: 1\ndecision: " + decision + "\ncause: " + cause + "\n---\n"
	}
	for name, content := range files {
		path := filepath.Join(runDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
}

// attempt writes the next attempt record at key with deadline, and returns its directory.
func (f *holdFixture) attempt(key sheddriver.StopKey, deadline time.Time) string {
	f.t.Helper()
	f.attempts++
	dir := filepath.Join(shedrun.ArbiterDir(f.location, shedrun.SelfRunID), "attempt-"+string(rune('0'+f.attempts)))
	if err := sheddriver.WriteAttempt(dir, sheddriver.Attempt{Number: f.attempts, StopKey: key, Deadline: deadline}); err != nil {
		f.t.Fatal(err)
	}
	return dir
}

// envelope writes the attempt directory's envelope with verdict, then sets the file's times to at.
func (f *holdFixture) envelope(dir, verdict string, at time.Time) {
	f.t.Helper()
	if err := sheddriver.WriteAttemptEnvelope(dir, loomengine.ArbiterEnvelope{Verdict: verdict}); err != nil {
		f.t.Fatal(err)
	}
	f.chtimes(sheddriver.AttemptEnvelopePath(dir), at)
}

// applied marks the attempt directory applied, and sets the applied file's times to at.
func (f *holdFixture) applied(dir string, at time.Time) {
	f.t.Helper()
	if err := sheddriver.MarkAttemptApplied(dir); err != nil {
		f.t.Fatal(err)
	}
	f.chtimes(sheddriver.AttemptAppliedPath(dir), at)
}

// chtimes sets the access and modification times of the file at path to at.
func (f *holdFixture) chtimes(path string, at time.Time) {
	f.t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		f.t.Fatal(err)
	}
}

// settle appends a settle record at key with action and the time at.
func (f *holdFixture) settle(key sheddriver.StopKey, action string, at time.Time) {
	f.t.Helper()
	path := shedrun.SettleRecords(f.location, shedrun.SelfRunID)
	if err := sheddriver.AppendSettleRecord(path, sheddriver.SettleRecord{StopKey: key, Settler: shedrun.SettlerGoRule, Action: action, At: at}); err != nil {
		f.t.Fatal(err)
	}
}

// utc normalizes every time in the reading to UTC.
// This lets readings compare the same regardless of the zone a file time came back in.
func utc(reading battenshed.ChildArbiterStop) battenshed.ChildArbiterStop {
	reading.AttemptDeadline = reading.AttemptDeadline.UTC()
	reading.HandOnAt = reading.HandOnAt.UTC()
	reading.AppliedAt = reading.AppliedAt.UTC()
	reading.HandOverAt = reading.HandOverAt.UTC()
	return reading
}

func TestHoldReading(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const timeout = 30 * time.Minute
	eligible := battenshed.ChildArbiterStop{Eligible: true, On: true, Timeout: timeout, SpawnsLeft: true}
	deadline := holdBase.Add(timeout)
	handOnAt := holdBase.Add(time.Minute)
	appliedAt := holdBase.Add(2 * time.Minute)
	otherKey := sheddriver.StopKey{CurrentProducer: "Plan-Bouncer", HistoryLength: 9, State: "awaiting"}
	withAttempt := eligible
	withAttempt.Attempt, withAttempt.AttemptDeadline = true, deadline
	withHandOn := withAttempt
	withHandOn.HandOnAt = handOnAt
	withMarks := withAttempt
	withMarks.HandOnAt, withMarks.AppliedAt = handOnAt, appliedAt
	withHandOver := eligible
	withHandOver.HandOverAt = handOnAt
	arbiterOff := battenshed.ChildArbiterStop{Eligible: true, Timeout: timeout}
	arbiterOffFor := func(recipe string) func(f *holdFixture, _ sheddriver.StopKey) {
		return func(f *holdFixture, _ sheddriver.StopKey) {
			f.seedRecipe(recipe)
			f.writeModuleConfig("shed.yaml", strings.Replace(sheddriver.ConfigTemplate(), "arbiter_max_spawns: 3", "arbiter_max_spawns: 0", 1))
		}
	}

	tests := []struct {
		name     string
		producer string
		state    shedengine.State
		setup    func(f *holdFixture, key sheddriver.StopKey)
		want     battenshed.ChildArbiterStop
	}{
		{name: "blocked stop at Plan-Write", producer: "Plan-Write", state: shedengine.StateBlocked, want: eligible},
		{name: "failed status is not eligible", producer: "Plan-Write", state: shedengine.StateFailed},
		{
			name: "awaiting at a budget escalation with no attempt", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *holdFixture, _ sheddriver.StopKey) { f.escalate("budget", "") },
			want:  eligible,
		},
		{
			name: "awaiting at a circling escalation with no attempt", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *holdFixture, _ sheddriver.StopKey) { f.escalate("circling", "") },
			want:  eligible,
		},
		{name: "shed.yaml's arbiter_max_spawns of 0 reads off for a tapestry run", producer: "Plan-Write", state: shedengine.StateBlocked, setup: arbiterOffFor(shedrun.RecipeTapestry), want: arbiterOff},
		{name: "shed.yaml's arbiter_max_spawns of 0 reads off for a darn run", producer: "Plan-Write", state: shedengine.StateBlocked, setup: arbiterOffFor(shedrun.RecipeDarn), want: arbiterOff},
		{name: "shed.yaml's arbiter_max_spawns of 0 reads off for a pawl run", producer: "Plan-Write", state: shedengine.StateBlocked, setup: arbiterOffFor(shedrun.RecipePawl), want: arbiterOff},
		{
			name: "attempts at the cap, none at this key, read no spawns left", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *holdFixture, _ sheddriver.StopKey) {
				for range 3 {
					f.attempt(otherKey, deadline)
				}
			},
			want: battenshed.ChildArbiterStop{Eligible: true, On: true, Timeout: timeout},
		},
		{
			name: "an attempt at the key reads its deadline, hand-on time and applied time", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *holdFixture, key sheddriver.StopKey) {
				f.attempt(otherKey, holdBase)
				dir := f.attempt(key, deadline)
				f.envelope(dir, loomengine.ArbiterVerdictHandOn, handOnAt)
				f.applied(dir, appliedAt)
			},
			want: withMarks,
		},
		{
			name: "an applied attempt already handed to the parent reads as no attempt", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *holdFixture, key sheddriver.StopKey) {
				f.applied(f.attempt(key, deadline), appliedAt)
				f.settle(key, shedrun.SettleHandBack, holdBase)
			},
			want: eligible,
		},
		{
			name: "a hand-on keeps its time once the driver has recorded the hand-back", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *holdFixture, key sheddriver.StopKey) {
				f.envelope(f.attempt(key, deadline), loomengine.ArbiterVerdictHandOn, handOnAt)
				f.settle(key, shedrun.SettleHandBack, handOnAt)
			},
			want: withHandOn,
		},
		{
			name: "a resume envelope leaves HandOnAt zero", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *holdFixture, key sheddriver.StopKey) {
				f.envelope(f.attempt(key, deadline), loomengine.ArbiterVerdictResume, handOnAt)
			},
			want: withAttempt,
		},
		{
			name: "a newest hand-over settle record at the key fills HandOverAt", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *holdFixture, key sheddriver.StopKey) {
				f.settle(key, shedrun.SettleHandBack, holdBase)
				f.settle(key, shedrun.SettleHandOver, handOnAt)
				f.settle(otherKey, shedrun.SettleHandBack, appliedAt)
			},
			want: withHandOver,
		},
		{
			name: "a newer hand-back at the key leaves HandOverAt zero", producer: "Plan-Write", state: shedengine.StateBlocked,
			setup: func(f *holdFixture, key sheddriver.StopKey) {
				f.settle(key, shedrun.SettleHandOver, holdBase)
				f.settle(key, shedrun.SettleHandBack, handOnAt)
			},
			want: eligible,
		},
		{
			name: "awaiting past the arbiter's own decision stays eligible until applied", producer: "Plan-Bouncer", state: shedengine.StateAwaiting,
			setup: func(f *holdFixture, key sheddriver.StopKey) {
				f.escalate("circling", "continue")
				f.envelope(f.attempt(key, deadline), loomengine.ArbiterVerdictResume, handOnAt)
			},
			want: withAttempt,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newHoldFixture(t, tt.producer, tt.state)
			if tt.setup != nil {
				tt.setup(f, sheddriver.StopKeyOf(f.status))
			}
			got, err := HoldReading(f.location, f.status)
			if err != nil {
				t.Fatalf("HoldReading = %v; want nil", err)
			}
			if utc(got) != utc(tt.want) {
				t.Errorf("HoldReading = %+v; want %+v", got, tt.want)
			}
		})
	}
}
