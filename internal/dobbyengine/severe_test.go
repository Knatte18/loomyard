// severe_test.go pins the severe posts, the stall chase, their reminders and the Slack reach warning.
// It drives them over the notice harness's fake child and fake Slack, orch and reach seams.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// severeFake is what the severe seams of one test read, and what they sent.
type severeFake struct {
	level     AutonomyLevel
	reach     SlackReach
	decision  bool
	questions []QuestionReading
	// attempts and battenAttempts are the arbiter attempts of the run's child and of the batten run itself.
	attempts, battenAttempts []ArbiterAttemptReading
	// arbiterLive and childLocked are what the arbiter strand lookup and the child's driver lock read.
	arbiterLive, childLocked bool
	// arbitersErr and arbiterLiveErr fail the arbiter attempt and arbiter strand reads while set.
	arbitersErr, arbiterLiveErr error
	// battenHalt is the halt facts of the batten run's own stop.
	battenHalt HaltReading
	// levelErr, reachErr and questionsErr fail their reads while set.
	levelErr, reachErr, questionsErr error
	// slackFails, orchFails and noticeFails are consumed one per call of their send, a nil entry succeeding.
	slackFails, orchFails, noticeFails []error
	// slack and orch are the lines sent to the hub's Slack program and to the dobby's orch, in order.
	slack, orch []string
}

// failNext takes the next scripted failure off queue.
func failNext(queue *[]error) error {
	if len(*queue) == 0 {
		return nil
	}
	err := (*queue)[0]
	*queue = (*queue)[1:]
	return err
}

// newSevereHarness returns a notice harness whose dobby runs the severe posts with a ten-minute beam.halt_chase_min,
// and the fakes its seams read.
// The run's level is true, and the orch's slack button is on with an operator configured.
func newSevereHarness(t *testing.T) (*passHarness, *noticeFake, *severeFake) {
	t.Helper()
	h, f := newNoticeHarness(t)
	s := &severeFake{level: AutonomyOn, reach: SlackReach{ButtonOn: true, Operator: true}}
	h.d.deps.LoadConfig = func() (Config, error) { return Config{MaxRuns: h.fake.maxRuns, HaltChaseMin: 10}, nil }
	notice := h.d.deps.Notice
	h.d.deps.Notice = func(ctx context.Context, line string) error {
		if err := failNext(&s.noticeFails); err != nil {
			return err
		}
		return notice(ctx, line)
	}
	h.d.deps.Severe = SevereDeps{
		Level: func(string) (AutonomyLevel, error) { return s.level, s.levelErr },
		Slack: func(_ context.Context, line string) error {
			if err := failNext(&s.slackFails); err != nil {
				return err
			}
			s.slack = append(s.slack, line)
			return nil
		},
		Orch: func(_ context.Context, _, line string) error {
			if err := failNext(&s.orchFails); err != nil {
				return err
			}
			s.orch = append(s.orch, line)
			return nil
		},
		Reach: func() (SlackReach, error) { return s.reach, s.reachErr },
		Questions: func(context.Context, string) ([]QuestionReading, error) {
			return s.questions, s.questionsErr
		},
		DecisionAfter: func(string, time.Time) (bool, error) { return s.decision, nil },
		Arbiters: func(_ string, battenRun bool) ([]ArbiterAttemptReading, error) {
			if s.arbitersErr != nil {
				return nil, s.arbitersErr
			}
			if battenRun {
				return s.battenAttempts, nil
			}
			return s.attempts, nil
		},
		ArbiterLive:     func(context.Context, string, bool) (bool, error) { return s.arbiterLive, s.arbiterLiveErr },
		ChildDriverLock: func(string) (bool, error) { return s.childLocked, nil },
		BattenHalt:      func(string) (HaltReading, error) { return s.battenHalt, nil },
	}
	return h, f, s
}

// stoppedAt makes the harness's child halted in state at row with history length 4 and no settle stamp, written now.
func stoppedAt(h *passHarness, f *noticeFake, state, row string) {
	f.child = ChildReading{State: state, CurrentProducer: row, HistoryLen: 4, Modified: h.clock.now(), PairDir: "/wt/task"}
}

// haltedBattenRun lists the harness's one run halted in state at its own batten row, with history length 7, written now.
func haltedBattenRun(h *passHarness, state, row string) {
	run := runningRun("task")
	run.State, run.Producer, run.HistoryLen, run.StatusModified = state, row, 7, h.clock.now()
	h.fake.runs = []RunView{run}
}

// haltAt makes the harness's child halted at Code-Review under key, with settle as its verdict, written now.
func haltAt(h *passHarness, f *noticeFake, key, settle string) {
	f.child = ChildReading{
		State: "blocked", CurrentProducer: "Code-Review", Modified: h.clock.now(), PairDir: "/wt/task",
		Halt: HaltReading{Class: "unnamed", Settle: settle, HaltsAtRow: 3, Key: key},
	}
}

// deadDriver makes the harness's child running at Plan-Write with its driver dead past the respawn cap.
func deadDriver(h *passHarness, f *noticeFake) {
	f.child = ChildReading{State: childStateRunning, CurrentProducer: "Plan-Write", Modified: h.clock.now(), PairDir: "/wt/task", RespawnCap: 3}
	f.alive = false
}

// probeAfter moves the clock by d and runs one probe tick, which moves it ten seconds more.
func (h *passHarness) probeAfter(d time.Duration) {
	h.t.Helper()
	h.advance(d)
	h.tick(true)
}

// listAs makes the harness's one run list in batten state state.
func (h *passHarness) listAs(state string) {
	run := runningRun("task")
	run.State = state
	h.fake.runs = []RunView{run}
}

func TestSevereHalts_OperatorVerdictIsPosted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	posted := func(key string) string {
		return "[operator] severe halt task " + key + ": blocked at Code-Review, class unnamed, halt 3 at this row; " +
			"lym settled what its bounds allow and handed the halt back; way forward: reply here with how to settle it"
	}

	tests := []struct {
		name  string
		level AutonomyLevel
		act   func(h *passHarness, f *noticeFake, s *severeFake)
		want  []string
	}{
		{
			name: "OnePostUnderTrueWhateverTheTicks", level: AutonomyOn,
			act:  func(h *passHarness, _ *noticeFake, _ *severeFake) { h.probeAfter(time.Minute); h.probeAfter(time.Hour) },
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "OnePostUnderFull", level: AutonomyFull,
			act:  func(h *passHarness, _ *noticeFake, _ *severeFake) { h.probeAfter(time.Minute) },
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "NoneUnderFalse", level: AutonomyOff,
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) { h.probeAfter(time.Minute) },
		},
		{
			name: "ASecondHaltOfTheRowGetsAKeyAndAPostOfItsOwn", level: AutonomyOn,
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(time.Minute)
				haltAt(h, f, "Code-Review/k2", "operator")
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1"), posted("Code-Review/k2")},
		},
		{
			name: "ARestartedDobbyDoesNotPostAgain", level: AutonomyOn,
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(time.Minute)
				h.restartDobby()
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "AnOrchVerdictIsNotPosted", level: AutonomyOn,
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				haltAt(h, f, "Code-Review/k1", "orch")
				h.probeAfter(time.Minute)
			},
		},
		{
			name: "APauseAndResumeOfTheRunPostsNoSecondTime", level: AutonomyOn,
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(time.Minute)
				h.listAs(runStatePaused)
				h.probeAfter(time.Minute)
				h.listAs(runStateRunning)
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "ACancelUnderWayKeepsThePostedKey", level: AutonomyOn,
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(time.Minute)
				run := runningRun("task")
				run.CancelMarker = true
				h.fake.runs = []RunView{run}
				h.probeAfter(time.Minute)
				h.listAs(runStateRunning)
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "AFailedLevelReadKeepsThePostedKey", level: AutonomyOn,
			act: func(h *passHarness, _ *noticeFake, s *severeFake) {
				h.probeAfter(time.Minute)
				s.level, s.levelErr = AutonomyOff, errors.New("unread")
				h.probeAfter(time.Minute)
				s.level, s.levelErr = AutonomyOn, nil
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "AChildReadAsAbsentOrWithAnUnreadHaltKeepsThePostedKey", level: AutonomyOn,
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(time.Minute)
				f.childMissing = true
				h.probeAfter(time.Minute)
				f.childMissing = false
				halt := f.child.Halt
				f.child.Halt, f.child.HaltUnread = HaltReading{}, true
				h.probeAfter(time.Minute)
				f.child.Halt, f.child.HaltUnread = halt, false
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "AFailedPostIsTriedOnTheNextProbeTick", level: AutonomyOn,
			act: func(h *passHarness, _ *noticeFake, s *severeFake) {
				s.slackFails = []error{errors.New("slack down")}
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "ARunThatLeftTheListingLosesItsMemory", level: AutonomyOn,
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(time.Minute)
				h.fake.runs = nil
				h.probeAfter(time.Minute)
				h.listAs(runStateRunning)
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1"), posted("Code-Review/k1")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newSevereHarness(t)
			s.level = tt.level
			haltAt(h, f, "Code-Review/k1", "operator")
			tt.act(h, f, s)
			if diff := cmp.Diff(tt.want, s.slack); diff != "" {
				t.Errorf("Slack posts mismatch (-want +got):\n%s", diff)
			}
			// The relay mentions the operator on this prefix alone.
			for _, line := range s.slack {
				if !strings.HasPrefix(line, slackengine.SevereHaltPrefix) {
					t.Errorf("post %q does not open with the relay's prefix %q", line, slackengine.SevereHaltPrefix)
				}
			}
		})
	}
}

func TestSevereHalts_StallChase(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		haltChase     = "[dobby chase] task Code-Review/k1: blocked at Code-Review for 11 minutes with settle: orch, and nothing settled it; way forward: settle the halt"
		questionChase = "[dobby chase] task question-7: the question #7 from ly:task:driver is unanswered for 11 minutes; " +
			"way forward: answer it with `lym creel post --reply 7 \"<text>\"` when you hold it, else read it with `lym creel log --id 7`"
	)
	haltPost := func(t0 time.Time) string {
		return stallPost(t0, "Code-Review/k1", "blocked at Code-Review with settle: orch", 22)
	}
	// asked makes the child a running one with a live driver and one open question sent now.
	asked := func(h *passHarness, f *noticeFake, s *severeFake) {
		f.child = ChildReading{State: childStateRunning, CurrentProducer: "Code-Fix", Modified: h.clock.now(), PairDir: "/wt/task"}
		s.questions = []QuestionReading{{ID: 7, From: "ly:task:driver", Asked: h.clock.now()}}
	}

	tests := []struct {
		name string
		// setup runs on the fresh harness; act then drives its clock and ticks.
		setup     func(h *passHarness, f *noticeFake, s *severeFake)
		act       func(h *passHarness, f *noticeFake, s *severeFake)
		wantOrch  func(t0 time.Time) []string
		wantSlack func(t0 time.Time) []string
	}{
		{
			name: "AHaltWithSettleOrchIsChasedOnceAfterTheIntervalAndNeverPostedUnderTrue",
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(9 * time.Minute)
				h.probeAfter(2 * time.Minute)
				h.probeAfter(time.Hour)
			},
			wantOrch: func(time.Time) []string { return []string{haltChase} },
		},
		{
			name:  "AParentDecisionAfterTheHaltNamesLymLoomResume",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.decision = true },
			act:   func(h *passHarness, _ *noticeFake, _ *severeFake) { h.probeAfter(11 * time.Minute) },
			wantOrch: func(time.Time) []string {
				return []string{haltChase + `; a parent decision was recorded after the halt and the run was not resumed: run "lym loom resume" in the task worktree`}
			},
		},
		{
			name:  "UnderFullTheStallIsPostedOneIntervalAfterTheChase",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.level = AutonomyFull },
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(5 * time.Minute)
				h.probeAfter(6 * time.Minute)
				h.probeAfter(time.Hour)
			},
			wantOrch:  func(time.Time) []string { return []string{haltChase} },
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0)} },
		},
		{
			name:  "WithTheSlackButtonOffThePostsLineAlsoGoesToTheOrch",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.level, s.reach.ButtonOn = AutonomyFull, false },
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantOrch:  func(t0 time.Time) []string { return []string{haltChase, haltPost(t0)} },
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0)} },
		},
		{
			name: "AnUnreadableReachSendsThePostsLineToTheOrch",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) {
				s.level, s.reachErr = AutonomyFull, errors.New("unread")
			},
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantOrch:  func(t0 time.Time) []string { return []string{haltChase, haltPost(t0)} },
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0)} },
		},
		{
			name:  "AFailedLineToTheOrchWithTheButtonOffIsTriedAgain",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.level, s.reach.ButtonOn = AutonomyFull, false },
			act: func(h *passHarness, _ *noticeFake, s *severeFake) {
				h.probeAfter(11 * time.Minute)
				s.orchFails = []error{errors.New("creel down")}
				h.probeAfter(11 * time.Minute)
				// A button pressed since the post does not bring back the copy the relay dropped.
				s.reach.ButtonOn = true
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch:  func(t0 time.Time) []string { return []string{haltChase, haltPost(t0)} },
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0)} },
		},
		{
			name:  "AFailedChaseIsTriedOnTheNextProbeTick",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.orchFails = []error{errors.New("creel down")} },
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(11*time.Minute - 10*time.Second)
				h.probeAfter(0)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string { return []string{haltChase} },
		},
		{
			name: "WithNoOrchStrandTheStallIsStillPostedUnderFull",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) {
				s.level, s.orchFails = AutonomyFull, []error{ErrNoOrchStrand}
			},
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0)} },
		},
		{
			name:  "WithNoOrchStrandUnderTrueTheChaseWaitsForOne",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.orchFails = []error{ErrNoOrchStrand} },
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(11*time.Minute - 10*time.Second)
				h.probeAfter(0)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string { return []string{haltChase} },
		},
		{
			name:  "AFailedStallPostIsTriedOnTheNextProbeTick",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.level = AutonomyFull },
			act: func(h *passHarness, _ *noticeFake, s *severeFake) {
				h.probeAfter(11 * time.Minute)
				s.slackFails = []error{errors.New("slack down")}
				h.probeAfter(11*time.Minute - 10*time.Second)
				h.probeAfter(0)
				h.probeAfter(time.Minute)
			},
			wantOrch:  func(time.Time) []string { return []string{haltChase} },
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0)} },
		},
		{
			name: "ATransitionEndsTheChase",
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(5 * time.Minute)
				f.child = ChildReading{State: childStateRunning, CurrentProducer: "Code-Fix", Modified: h.clock.now(), PairDir: "/wt/task"}
				h.probeAfter(time.Minute)
				h.probeAfter(30 * time.Minute)
			},
		},
		{
			name: "AParkedRunIsNeverChased",
			setup: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.fake.runs = []RunView{parkedRun("task", true)}
			},
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(time.Hour)
			},
		},
		{
			name:  "APausedRunIsNeverChased",
			setup: func(_ *passHarness, f *noticeFake, _ *severeFake) { f.pause.Covered = true },
			act:   func(h *passHarness, _ *noticeFake, _ *severeFake) { h.probeAfter(time.Hour) },
		},
		{
			name:  "AHoldAfterTheChaseGetsNoSeverePostEvenOnceLifted",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.level = AutonomyFull },
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(11 * time.Minute)
				f.pause.Covered = true
				h.probeAfter(time.Hour)
				f.pause.Covered = false
				h.probeAfter(time.Minute)
				h.probeAfter(time.Hour)
			},
			wantOrch: func(time.Time) []string { return []string{haltChase} },
		},
		{
			name: "AHoldBeforeTheChaseCountsTheIntervalFromTheLift",
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(time.Minute)
				f.pause.Covered = true
				h.probeAfter(time.Hour)
				f.pause.Covered = false
				h.probeAfter(time.Minute)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string {
				return []string{strings.Replace(haltChase, "for 11 minutes", "for 72 minutes", 1)}
			},
		},
		{
			name:  "AHaltOpenedUnderAPauseCountsTheIntervalFromTheLift",
			setup: func(_ *passHarness, f *noticeFake, _ *severeFake) { f.pause.Covered = true },
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(time.Hour)
				f.pause.Covered = false
				h.probeAfter(time.Minute)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string {
				return []string{strings.Replace(haltChase, "for 11 minutes", "for 71 minutes", 1)}
			},
		},
		{
			name: "AQuestionAskedUnderAPauseCountsTheIntervalFromTheLift",
			setup: func(h *passHarness, f *noticeFake, s *severeFake) {
				asked(h, f, s)
				// The hour of pause leaves the idle agents past the quiet window.
				// A zero quiet window keeps the idle stall out of the orch's lines.
				h.d.deps.RunNotices.Quiet = 0
				f.pause.Covered = true
			},
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(time.Hour)
				f.pause.Covered = false
				h.probeAfter(time.Minute)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string {
				return []string{strings.Replace(questionChase, "for 11 minutes", "for 71 minutes", 1)}
			},
		},
		{
			name: "ARestartedDobbySendsNoChaseAgain",
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(11 * time.Minute)
				h.restartDobby()
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string { return []string{haltChase} },
		},
		{
			name: "ADeadDriverPastItsCapIsChasedOnce",
			setup: func(h *passHarness, f *noticeFake, _ *severeFake) {
				deadDriver(h, f)
			},
			act: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(time.Hour)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{driverChase(driverKey(t0))}
			},
		},
		{
			name: "ADriverRevivedAndDeadAgainBetweenTwoTicksIsChasedAgain",
			setup: func(h *passHarness, f *noticeFake, _ *severeFake) {
				deadDriver(h, f)
			},
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
				f.child.Modified = h.clock.now()
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
			},
			wantOrch: func(t0 time.Time) []string {
				// The second death is first read at the third probe tick.
				second := fmt.Sprintf("driver-Plan-Write-%d", t0.Add(11*time.Minute+30*time.Second).Unix())
				return []string{driverChase(driverKey(t0)), driverChase(second)}
			},
		},
		{
			name: "ARevivedDriverEndsTheChase",
			setup: func(h *passHarness, f *noticeFake, _ *severeFake) {
				deadDriver(h, f)
			},
			act: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.probeAfter(0)
				f.alive = true
				h.probeAfter(time.Hour)
			},
		},
		{
			name: "AnOpenQuestionIsChasedOnceAndPostedUnderFull",
			setup: func(h *passHarness, f *noticeFake, s *severeFake) {
				asked(h, f, s)
				s.level = AutonomyFull
			},
			act: func(h *passHarness, _ *noticeFake, s *severeFake) {
				h.probeAfter(11 * time.Minute)
				// An unread listing keeps the stall and sends nothing for it.
				s.questionsErr = errors.New("creel down")
				h.probeAfter(11 * time.Minute)
				s.questionsErr = nil
				h.probeAfter(time.Minute)
				h.probeAfter(time.Hour)
			},
			wantOrch: func(time.Time) []string { return []string{questionChase} },
			wantSlack: func(t0 time.Time) []string {
				return []string{fmt.Sprintf("[operator] severe halt task question-7: the question #7 from ly:task:driver is unanswered for 23 minutes; "+
					"nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
					t0.Add(11*time.Minute+10*time.Second).UTC().Format(time.RFC3339))}
			},
		},
		{
			name:  "AnAnsweredQuestionIsNotChased",
			setup: asked,
			act: func(h *passHarness, _ *noticeFake, s *severeFake) {
				h.probeAfter(5 * time.Minute)
				s.questions = nil
				h.probeAfter(time.Hour)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newSevereHarness(t)
			t0 := h.clock.now()
			haltAt(h, f, "Code-Review/k1", "orch")
			if tt.setup != nil {
				tt.setup(h, f, s)
			}
			tt.act(h, f, s)
			var wantOrch, wantSlack []string
			if tt.wantOrch != nil {
				wantOrch = tt.wantOrch(t0)
			}
			if tt.wantSlack != nil {
				wantSlack = tt.wantSlack(t0)
			}
			if diff := cmp.Diff(wantOrch, s.orch); diff != "" {
				t.Errorf("orch lines mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(wantSlack, s.slack); diff != "" {
				t.Errorf("Slack posts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSevereHalts_ArbiterStall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	chase := func(key, row string, minutes int) string {
		return fmt.Sprintf("[dobby chase] task %s: blocked at %s with its arbiter missing for %d minutes, no driver holding the run and no arbiter strand live; "+
			"way forward: settle the stop yourself as a hand-back of the arbiter", key, row, minutes)
	}
	// unspawned is attempt number at the child's Code-Review stop, with no strand recorded and its deadline an hour out.
	unspawned := func(t0 time.Time, number int) ArbiterAttemptReading {
		return ArbiterAttemptReading{Number: number, Row: "Code-Review", HistoryLen: 4, State: "blocked", Deadline: t0.Add(time.Hour)}
	}
	// briefly ticks for five minutes, inside the unsettled-halt chase's interval.
	briefly := func(h *passHarness) {
		h.probeAfter(0)
		h.probeAfter(5 * time.Minute)
	}

	tests := []struct {
		name string
		// setup runs on a harness whose child is blocked at Code-Review with no stamp beside attempt 1 left unspawned.
		setup func(h *passHarness, s *severeFake, t0 time.Time)
		// halt is the halt facts of the child, none when zero.
		halt HaltReading
		act  func(h *passHarness)
		want []string
		// wantSlack is the Slack posts, none when nil.
		wantSlack func(t0 time.Time) []string
	}{
		{
			name: "AnAttemptWithNoStrandAndNoDriverIsChasedOnceTheGraceHasPassed",
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
				h.probeAfter(time.Hour)
			},
			want: []string{chase("arbiter-Code-Review-1", "Code-Review", 1)},
		},
		{
			name: "NotBeforeTheGrace",
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(40 * time.Second)
			},
		},
		{
			name: "AMachineSleepCountsNothingTowardTheGrace",
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.clock.suspend(5 * time.Minute)
				h.probeAfter(0)
				h.probeAfter(30 * time.Second)
				h.probeAfter(0)
			},
			want: []string{chase("arbiter-Code-Review-1", "Code-Review", 6)},
		},
		{
			name:  "AHeldDriverLockLeavesTheAttemptToTheDriver",
			setup: func(_ *passHarness, s *severeFake, _ time.Time) { s.childLocked = true },
			act:   briefly,
		},
		{
			name:  "ALiveArbiterStrandHoldsIt",
			setup: func(_ *passHarness, s *severeFake, _ time.Time) { s.arbiterLive = true },
			act:   briefly,
		},
		{
			name: "AnAttemptPastItsDeadlineIsChased",
			setup: func(_ *passHarness, s *severeFake, t0 time.Time) {
				s.attempts[0].StrandGUID, s.attempts[0].Deadline = "g1", t0.Add(time.Minute)
			},
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(2 * time.Minute)
				h.probeAfter(time.Minute)
			},
			want: []string{chase("arbiter-Code-Review-1", "Code-Review", 1)},
		},
		{
			name:  "AnAttemptWithItsStrandRecordedInsideItsDeadlineIsTheDrivers",
			setup: func(_ *passHarness, s *severeFake, _ time.Time) { s.attempts[0].StrandGUID = "g1" },
			act:   briefly,
		},
		{
			name:  "AnAttemptAtAnEarlierStopKeyIsNot",
			setup: func(_ *passHarness, s *severeFake, _ time.Time) { s.attempts[0].HistoryLen = 3 },
			act:   briefly,
		},
		{
			name:  "AnAttemptWithItsEnvelopeWrittenIsNot",
			setup: func(_ *passHarness, s *severeFake, _ time.Time) { s.attempts[0].Settled = true },
			act:   briefly,
		},
		{
			name: "OnlyTheNewestAttemptAtTheStopCounts",
			setup: func(_ *passHarness, s *severeFake, t0 time.Time) {
				newer := unspawned(t0, 2)
				newer.StrandGUID = "g2"
				s.attempts = append(s.attempts, newer)
			},
			act: briefly,
		},
		{
			name: "AnAttemptOfABattenRunBlockedAtABattenRowIsChased",
			setup: func(h *passHarness, s *severeFake, t0 time.Time) {
				haltedBattenRun(h, "blocked", "Land")
				// The child's attempts and lock belong to the task pair, not to the batten run's own stop.
				s.childLocked = true
				s.battenAttempts = []ArbiterAttemptReading{{Number: 1, Row: "Land", HistoryLen: 7, State: "blocked", Deadline: t0.Add(time.Hour)}}
			},
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
			},
			want: []string{chase("arbiter-Land-1", "Land", 1)},
		},
		{
			name: "ABattenRunsHeldDriverLockHoldsIt",
			setup: func(h *passHarness, s *severeFake, t0 time.Time) {
				haltedBattenRun(h, "blocked", "Land")
				h.fake.runs[0].DriverLockHeld = true
				s.battenAttempts = []ArbiterAttemptReading{{Number: 1, Row: "Land", HistoryLen: 7, State: "blocked", Deadline: t0.Add(time.Hour)}}
			},
			act: briefly,
		},
		{
			name: "AnOrphanedAttemptBesideAHaltStampedOrchIsChasedAsTheArbiterStall",
			halt: HaltReading{Class: "unnamed", Settle: "orch", HaltsAtRow: 3, Key: "Code-Review/k1"},
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
			},
			want: []string{chase("arbiter-Code-Review-1", "Code-Review", 1)},
		},
		{
			name:  "UnderFullTheArbiterStallIsPostedOneIntervalAfterItsChase",
			setup: func(_ *passHarness, s *severeFake, _ time.Time) { s.level = AutonomyFull },
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
				h.probeAfter(10 * time.Minute)
			},
			want: []string{chase("arbiter-Code-Review-1", "Code-Review", 1)},
			wantSlack: func(t0 time.Time) []string {
				return []string{fmt.Sprintf("[operator] severe halt task arbiter-Code-Review-1: blocked at Code-Review with its arbiter missing for 11 minutes; "+
					"nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
					t0.Add(70*time.Second).UTC().Format(time.RFC3339))}
			},
		},
		{
			name:  "AFailedArbiterStrandReadLeavesAStampedHaltItsOrchChase",
			halt:  HaltReading{Class: "unnamed", Settle: "orch", HaltsAtRow: 3, Key: "Code-Review/k1"},
			setup: func(_ *passHarness, s *severeFake, _ time.Time) { s.arbiterLiveErr = errors.New("unread") },
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
			},
			want: []string{"[dobby chase] task Code-Review/k1: blocked at Code-Review for 11 minutes with settle: orch, and nothing settled it; way forward: settle the halt"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newSevereHarness(t)
			t0 := h.clock.now()
			stoppedAt(h, f, "blocked", "Code-Review")
			f.child.Halt = tt.halt
			s.attempts = []ArbiterAttemptReading{unspawned(t0, 1)}
			if tt.setup != nil {
				tt.setup(h, s, t0)
			}
			tt.act(h)
			if diff := cmp.Diff(tt.want, s.orch); diff != "" {
				t.Errorf("orch lines mismatch (-want +got):\n%s", diff)
			}
			var wantSlack []string
			if tt.wantSlack != nil {
				wantSlack = tt.wantSlack(t0)
			}
			if diff := cmp.Diff(wantSlack, s.slack); diff != "" {
				t.Errorf("Slack posts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSevereHalts_UnsettledHalt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	unsettled := func(key, state, row string) string {
		return fmt.Sprintf("[dobby chase] task %s: %s at %s for 10 minutes with no settle stamp, no driver holding the run and no arbiter strand live; "+
			"way forward: settle the halt", key, state, row)
	}
	orchHalt := func(key, row string) string {
		return fmt.Sprintf("[dobby chase] task %s: blocked at %s for 10 minutes with settle: orch, and nothing settled it; way forward: settle the halt", key, row)
	}
	operatorPost := func(key, row string) string {
		return fmt.Sprintf("[operator] severe halt task %s: blocked at %s, class unnamed, halt 1 at this row; "+
			"lym settled what its bounds allow and handed the halt back; way forward: reply here with how to settle it", key, row)
	}
	stamped := func(settle, key string) HaltReading {
		return HaltReading{Class: "unnamed", Settle: settle, HaltsAtRow: 1, Key: key}
	}
	// pastTheInterval ticks to the first probe tick past beam.halt_chase_min after the first sight.
	pastTheInterval := func(h *passHarness) {
		h.probeAfter(0)
		h.probeAfter(9 * time.Minute)
		h.probeAfter(time.Minute)
	}

	tests := []struct {
		name string
		// setup runs on a harness whose child is blocked at Code-Review with no stamp; act defaults to pastTheInterval.
		setup     func(h *passHarness, f *noticeFake, s *severeFake)
		act       func(h *passHarness)
		wantOrch  []string
		wantSlack func(t0 time.Time) []string
	}{
		{
			// A driver that died before tracking its stop leaves its park marker and no stop record, which read as no stamp.
			name:     "AHaltWhoseDriverDiedBeforeTrackingItIsChased",
			wantOrch: []string{unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review")},
		},
		{
			name: "NotBeforeTheInterval",
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(9 * time.Minute)
			},
		},
		{
			name:     "ARestepOrNetworkFailureHaltWithNoStampIsChased",
			setup:    func(h *passHarness, f *noticeFake, _ *severeFake) { stoppedAt(h, f, "failed", "Code-Fix") },
			wantOrch: []string{unsettled("unsettled-Code-Fix-4-0", "failed", "Code-Fix")},
		},
		{
			name:     "AnEscalationTheArbiterRefusedHandedBackWithNoStampIsChased",
			setup:    func(h *passHarness, f *noticeFake, _ *severeFake) { stoppedAt(h, f, "awaiting", "Plan-Review") },
			wantOrch: []string{unsettled("unsettled-Plan-Review-4-0", "awaiting", "Plan-Review")},
		},
		{
			name:     "AHandBackAfterAHandOverFailedOnAnUnreadableBuildIsChased",
			setup:    func(h *passHarness, f *noticeFake, _ *severeFake) { stoppedAt(h, f, "blocked", "Code-Bouncer") },
			wantOrch: []string{unsettled("unsettled-Code-Bouncer-4-0", "blocked", "Code-Bouncer")},
		},
		{
			name: "AHaltAtARowTheWaitRemindersReadAsAWaitIsChased",
			setup: func(h *passHarness, f *noticeFake, _ *severeFake) {
				h.d.deps.WaitReminders.Rows = []string{"PR-Review"}
				stoppedAt(h, f, "blocked", "PR-Review")
			},
			wantOrch: []string{unsettled("unsettled-PR-Review-4-0", "blocked", "PR-Review")},
		},
		{
			name:  "AHeldDriverLockHoldsIt",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.childLocked = true },
		},
		{
			name:  "ALiveArbiterStrandHoldsIt",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.arbiterLive = true },
		},
		{
			name: "AHandOverWhoseSuccessorFailedIsStampedAndStaysTheHaltChases",
			setup: func(_ *passHarness, f *noticeFake, _ *severeFake) {
				f.child.Halt = stamped("orch", "Code-Review/k1")
			},
			wantOrch: []string{orchHalt("Code-Review/k1", "Code-Review")},
		},
		{
			name: "AHaltStampedOperatorIsPostedAndNotChased",
			setup: func(_ *passHarness, f *noticeFake, _ *severeFake) {
				f.child.Halt = stamped("operator", "Code-Review/k1")
			},
			wantSlack: func(time.Time) []string { return []string{operatorPost("Code-Review/k1", "Code-Review")} },
		},
		{
			name:  "UnderFullItIsPostedOneIntervalAfterItsChase",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.level = AutonomyFull },
			act: func(h *passHarness) {
				pastTheInterval(h)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: []string{unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review")},
			wantSlack: func(t0 time.Time) []string {
				return []string{fmt.Sprintf("[operator] severe halt task unsettled-Code-Review-4-0: blocked at Code-Review with no settle stamp for 20 minutes; "+
					"nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
					t0.Add(10*time.Minute+30*time.Second).UTC().Format(time.RFC3339))}
			},
		},
		{
			name:     "ABattenRunBlockedAtLandWithNoStampIsChased",
			setup:    func(h *passHarness, _ *noticeFake, _ *severeFake) { haltedBattenRun(h, "blocked", "Land") },
			wantOrch: []string{unsettled("unsettled-Land-7-0", "blocked", "Land")},
		},
		{
			name: "ABattenRunStampedOrchIsChased",
			setup: func(h *passHarness, _ *noticeFake, s *severeFake) {
				haltedBattenRun(h, "blocked", "Land")
				s.battenHalt = stamped("orch", "Land/k1")
			},
			wantOrch: []string{orchHalt("Land/k1", "Land")},
		},
		{
			name: "ABattenRunStampedOperatorIsPostedAsSevere",
			setup: func(h *passHarness, _ *noticeFake, s *severeFake) {
				haltedBattenRun(h, "blocked", "Land")
				s.battenHalt = stamped("operator", "Land/k1")
			},
			wantSlack: func(time.Time) []string { return []string{operatorPost("Land/k1", "Land")} },
		},
		{
			name: "ABattenRunAwaitingAtABattenRowWithNoStampIsChased",
			setup: func(h *passHarness, _ *noticeFake, s *severeFake) {
				haltedBattenRun(h, "awaiting", "Worktree-Create")
				// The child's driver lock is the task pair's, not the batten run's own.
				s.childLocked = true
			},
			wantOrch: []string{unsettled("unsettled-Worktree-Create-7-0", "awaiting", "Worktree-Create")},
		},
		{
			name: "ABattenRunWithItsDriverLockHeldIsNot",
			setup: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				haltedBattenRun(h, "blocked", "Land")
				h.fake.runs[0].DriverLockHeld = true
			},
		},
		{
			name: "ABattenRunWithACancelUnderWayIsNot",
			setup: func(h *passHarness, _ *noticeFake, _ *severeFake) {
				haltedBattenRun(h, "blocked", "Land")
				h.fake.runs[0].CancelMarker = true
			},
		},
		{
			name: "ABattenRunAPauseCoversIsNot",
			setup: func(h *passHarness, f *noticeFake, _ *severeFake) {
				haltedBattenRun(h, "blocked", "Land")
				f.pause.Covered = true
			},
		},
		{
			name: "AMachineSleepCountsNothingTowardTheInterval",
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.clock.suspend(30 * time.Minute)
				h.probeAfter(0)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: []string{strings.Replace(unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review"), "for 10 minutes", "for 40 minutes", 1)},
		},
		{
			name:  "AParentDecisionAfterTheHaltNamesLymLoomResume",
			setup: func(_ *passHarness, _ *noticeFake, s *severeFake) { s.decision = true },
			wantOrch: []string{unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review") +
				`; a parent decision was recorded after the halt and the run was not resumed: run "lym loom resume" in the task worktree`},
		},
		{
			name: "AStampedOrchHaltWhoseArbiterAttemptsDoNotReadIsStillChased",
			setup: func(_ *passHarness, f *noticeFake, s *severeFake) {
				f.child.Halt = stamped("orch", "Code-Review/k1")
				s.arbitersErr = errors.New("unread")
			},
			wantOrch: []string{orchHalt("Code-Review/k1", "Code-Review")},
		},
		{
			name: "AStampedOperatorHaltWhoseArbiterAttemptsDoNotReadIsStillPosted",
			setup: func(_ *passHarness, f *noticeFake, s *severeFake) {
				f.child.Halt = stamped("operator", "Code-Review/k1")
				s.arbitersErr = errors.New("unread")
			},
			wantSlack: func(time.Time) []string { return []string{operatorPost("Code-Review/k1", "Code-Review")} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newSevereHarness(t)
			t0 := h.clock.now()
			stoppedAt(h, f, "blocked", "Code-Review")
			if tt.setup != nil {
				tt.setup(h, f, s)
			}
			act := tt.act
			if act == nil {
				act = pastTheInterval
			}
			act(h)
			var wantSlack []string
			if tt.wantSlack != nil {
				wantSlack = tt.wantSlack(t0)
			}
			if diff := cmp.Diff(tt.wantOrch, s.orch); diff != "" {
				t.Errorf("orch lines mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(wantSlack, s.slack); diff != "" {
				t.Errorf("Slack posts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSevereHalts_ARecordedArbiterStallKeepsItsMemoryThroughAFailedRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h, f, s := newSevereHarness(t)
	t0 := h.clock.now()
	stoppedAt(h, f, "blocked", "Code-Review")
	f.child.Halt = HaltReading{Class: "unnamed", Settle: "orch", HaltsAtRow: 3, Key: "Code-Review/k1"}
	s.attempts = []ArbiterAttemptReading{{Number: 1, Row: "Code-Review", HistoryLen: 4, State: "blocked", Deadline: t0.Add(time.Hour)}}

	h.probeAfter(0)
	h.probeAfter(50 * time.Second)
	s.arbitersErr = errors.New("unread")
	h.probeAfter(11 * time.Minute)
	s.arbitersErr = nil
	h.probeAfter(time.Minute)

	want := []string{"[dobby chase] task arbiter-Code-Review-1: blocked at Code-Review with its arbiter missing for 1 minutes, " +
		"no driver holding the run and no arbiter strand live; way forward: settle the stop yourself as a hand-back of the arbiter"}
	if diff := cmp.Diff(want, s.orch); diff != "" {
		t.Errorf("orch lines mismatch (-want +got):\n%s", diff)
	}
}

// driverChase is the chase line of a dead driver at Plan-Write keyed key, chased eleven minutes after it began.
func driverChase(key string) string {
	return fmt.Sprintf("[dobby chase] task %s: the driver at Plan-Write is dead past its respawn cap for 11 minutes; way forward: %s", key, loomStartRemedy)
}

// stallPost is the severe post of a stall that began at t0 and was chased at its first probe tick past eleven minutes.
func stallPost(t0 time.Time, key, what string, minutes int) string {
	chased := t0.Add(11*time.Minute + 10*time.Second).UTC().Format(time.RFC3339)
	return fmt.Sprintf("[operator] severe halt task %s: %s for %d minutes; nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
		key, what, minutes, chased)
}

// driverKey is the key of a dead driver at Plan-Write first read at the harness's first probe tick after t0.
func driverKey(t0 time.Time) string {
	return fmt.Sprintf("driver-Plan-Write-%d", t0.Add(10*time.Second).Unix())
}

func TestSevereHalts_RemindersStopAtTheEndEvent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reminder := func(key, minutes string) string {
		return "task: severe halt " + key + " open for " + minutes + " minutes"
	}

	tests := []struct {
		name string
		act  func(h *passHarness, f *noticeFake, s *severeFake, r *reminderFake)
		want func(t0 time.Time) []string
	}{
		{
			name: "AnOpenHaltPostIsRemindedOfEachInterval",
			act: func(h *passHarness, f *noticeFake, _ *severeFake, _ *reminderFake) {
				haltAt(h, f, "Code-Review/k1", "operator")
				h.probeAfter(0)
				h.minutes(65)
			},
			want: func(time.Time) []string {
				return []string{reminder("Code-Review/k1", "30"), reminder("Code-Review/k1", "60")}
			},
		},
		{
			name: "RemindersStopOnceTheRunLeavesTheHalt",
			act: func(h *passHarness, f *noticeFake, _ *severeFake, _ *reminderFake) {
				haltAt(h, f, "Code-Review/k1", "operator")
				h.probeAfter(0)
				h.minutes(31)
				f.child = ChildReading{State: childStateRunning, CurrentProducer: "Code-Fix", Modified: h.clock.now(), PairDir: "/wt/task"}
				h.probeAfter(0)
				h.minutes(40)
			},
			want: func(time.Time) []string { return []string{reminder("Code-Review/k1", "30")} },
		},
		{
			name: "RemindersOfADeadDriverStallStopOnceItIsRevived",
			act: func(h *passHarness, f *noticeFake, s *severeFake, _ *reminderFake) {
				s.level = AutonomyFull
				deadDriver(h, f)
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.minutes(31)
				f.alive = true
				h.probeAfter(0)
				h.minutes(40)
			},
			want: func(t0 time.Time) []string { return []string{reminder(driverKey(t0), "30")} },
		},
		{
			name: "RemindersOfAStallStopWhileItsRunIsPaused",
			act: func(h *passHarness, f *noticeFake, s *severeFake, _ *reminderFake) {
				s.level = AutonomyFull
				deadDriver(h, f)
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.minutes(31)
				h.listAs(runStatePaused)
				h.probeAfter(0)
				h.minutes(40)
			},
			want: func(t0 time.Time) []string { return []string{reminder(driverKey(t0), "30")} },
		},
		{
			name: "AReturnToAwayRemindsAtOnce",
			act: func(h *passHarness, f *noticeFake, _ *severeFake, r *reminderFake) {
				haltAt(h, f, "Code-Review/k1", "operator")
				h.probeAfter(0)
				h.minutes(31)
				r.away = false
				h.minutes(2)
				r.away = true
				h.minutes(1)
			},
			want: func(time.Time) []string {
				return []string{reminder("Code-Review/k1", "30"), reminder("Code-Review/k1", "34")}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newSevereHarness(t)
			t0 := h.clock.now()
			r := &reminderFake{away: true}
			h.d.deps.WaitReminders = WaitReminderDeps{
				Rows:         []string{"PR-Review"},
				LatestResume: func(string) (time.Time, error) { return time.Time{}, nil },
				Away:         func() (bool, error) { return r.away, nil },
				Interval:     func() (time.Duration, error) { return 30 * time.Minute, nil },
				Post: func(_ context.Context, line string) error {
					r.posts = append(r.posts, line)
					return nil
				},
			}
			tt.act(h, f, s, r)
			if diff := cmp.Diff(tt.want(t0), r.posts); diff != "" {
				t.Errorf("reminders mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSevereHalts_SlackReachWarning(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		opening    = "prime: beam.autonomy is on for task, but "
		closing    = ", so the severe halts and stalls lym posts reach no one on Slack; way forward: "
		check      = ", then check with `lym slack status`"
		buttonOff  = opening + "the slack button of this worktree's orch is off" + closing + "press the slack button on the orch's status bar" + check
		noOperator = opening + "no operator is configured for the relay to mention" + closing +
			"run `lym slack setup --operator <user-id>` from the operator's terminal" + check
	)

	tests := []struct {
		name  string
		level AutonomyLevel
		act   func(h *passHarness, s *severeFake)
		want  []string
	}{
		{
			name: "OneWarningPerEpisodeWithTheButtonOff", level: AutonomyOn,
			act: func(h *passHarness, s *severeFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
			},
			want: []string{buttonOff},
		},
		{
			name: "NoOperatorConfiguredWarnsUnderFull", level: AutonomyFull,
			act: func(h *passHarness, s *severeFake) {
				s.reach.Operator = false
				h.probeAfter(time.Minute)
			},
			want: []string{noOperator},
		},
		{
			name: "TheCauseClearedAndReturnedWarnsAgain", level: AutonomyOn,
			act: func(h *passHarness, s *severeFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
				s.reach.ButtonOn = true
				h.probeAfter(time.Minute)
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
			},
			want: []string{buttonOff, buttonOff},
		},
		{
			name: "AutonomyTurnedOffAndOnWarnsAgain", level: AutonomyOn,
			act: func(h *passHarness, s *severeFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
				s.level = AutonomyOff
				h.probeAfter(time.Minute)
				s.level = AutonomyOn
				h.probeAfter(time.Minute)
			},
			want: []string{buttonOff, buttonOff},
		},
		{
			name: "APausedRunEndsNoEpisode", level: AutonomyOn,
			act: func(h *passHarness, s *severeFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
				h.listAs(runStatePaused)
				h.probeAfter(time.Minute)
				h.listAs(runStateRunning)
				h.probeAfter(time.Minute)
			},
			want: []string{buttonOff},
		},
		{
			name: "AFailedLevelReadEndsNoEpisode", level: AutonomyOn,
			act: func(h *passHarness, s *severeFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
				s.levelErr = errors.New("unread")
				h.probeAfter(time.Minute)
				s.levelErr = nil
				h.probeAfter(time.Minute)
			},
			want: []string{buttonOff},
		},
		{
			name: "AFailedWarningIsTriedOnTheNextProbeTick", level: AutonomyOn,
			act: func(h *passHarness, s *severeFake) {
				s.reach.ButtonOn = false
				s.noticeFails = []error{errors.New("no orch")}
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
			},
			want: []string{buttonOff},
		},
		{
			name: "NoneWhileAutonomyIsOff", level: AutonomyOff,
			act: func(h *passHarness, s *severeFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, _, s := newSevereHarness(t)
			s.level = tt.level
			tt.act(h, s)
			var got []string
			for _, line := range h.fake.notices {
				if strings.HasPrefix(line, "prime: ") {
					got = append(got, line)
				}
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("warnings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
