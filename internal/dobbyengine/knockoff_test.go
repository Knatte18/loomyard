// knockoff_test.go pins the knock-off posts, the stall chase, their reminders and the Slack reach warning.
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

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// knockOffFake is what the knock-off seams of one test read, and what they sent.
type knockOffFake struct {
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

// newKnockOffHarness returns a notice harness whose dobby runs the knock-off posts with a ten-minute beam.halt_chase_min,
// and the fakes its seams read.
// The run's level is halts, and the orch's slack button is on with an operator configured.
func newKnockOffHarness(t *testing.T) (*passHarness, *noticeFake, *knockOffFake) {
	t.Helper()
	h, f := newNoticeHarness(t)
	s := &knockOffFake{level: AutonomyHalts, reach: SlackReach{ButtonOn: true, Operator: true}}
	h.d.deps.LoadConfig = func() (Config, error) { return Config{MaxRuns: h.fake.maxRuns, HaltChaseMin: 10}, nil }
	notice := h.d.deps.Notice
	h.d.deps.Notice = func(ctx context.Context, line string) error {
		if err := failNext(&s.noticeFails); err != nil {
			return err
		}
		return notice(ctx, line)
	}
	h.d.deps.KnockOff = KnockOffDeps{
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

func TestKnockOffs_OperatorVerdictIsPosted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	posted := func(key string) string {
		return "[operator] knock-off task " + key + ": blocked at Code-Review, class unnamed, halt 3 at this row; " +
			"lym settled what its bounds allow and handed the halt back; way forward: reply here with how to settle it"
	}

	tests := []struct {
		name  string
		level AutonomyLevel
		act   func(h *passHarness, f *noticeFake, s *knockOffFake)
		want  []string
	}{
		{
			name: "OnePostUnderHaltsWhateverTheTicks", level: AutonomyHalts,
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(time.Minute)
				h.probeAfter(time.Hour)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "OnePostUnderFull", level: AutonomyFull,
			act:  func(h *passHarness, _ *noticeFake, _ *knockOffFake) { h.probeAfter(time.Minute) },
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "NoneUnderOff", level: AutonomyOff,
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) { h.probeAfter(time.Minute) },
		},
		{
			name: "ASecondHaltOfTheRowGetsAKeyAndAPostOfItsOwn", level: AutonomyHalts,
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				h.probeAfter(time.Minute)
				haltAt(h, f, "Code-Review/k2", "operator")
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1"), posted("Code-Review/k2")},
		},
		{
			name: "ARestartedDobbyDoesNotPostAgain", level: AutonomyHalts,
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(time.Minute)
				h.restartDobby()
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "AnOrchVerdictIsNotPosted", level: AutonomyHalts,
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				haltAt(h, f, "Code-Review/k1", "orch")
				h.probeAfter(time.Minute)
			},
		},
		{
			name: "APauseAndResumeOfTheRunPostsNoSecondTime", level: AutonomyHalts,
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(time.Minute)
				h.listAs(runStatePaused)
				h.probeAfter(time.Minute)
				h.listAs(runStateRunning)
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "ACancelUnderWayKeepsThePostedKey", level: AutonomyHalts,
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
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
			name: "AFailedLevelReadKeepsThePostedKey", level: AutonomyHalts,
			act: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				h.probeAfter(time.Minute)
				s.level, s.levelErr = AutonomyOff, errors.New("unread")
				h.probeAfter(time.Minute)
				s.level, s.levelErr = AutonomyHalts, nil
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "AChildReadAsAbsentOrWithAnUnreadHaltKeepsThePostedKey", level: AutonomyHalts,
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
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
			name: "AFailedPostIsTriedOnTheNextProbeTick", level: AutonomyHalts,
			act: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				s.slackFails = []error{errors.New("slack down")}
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
			},
			want: []string{posted("Code-Review/k1")},
		},
		{
			name: "ARunThatLeftTheListingLosesItsMemory", level: AutonomyHalts,
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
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
			h, f, s := newKnockOffHarness(t)
			s.level = tt.level
			haltAt(h, f, "Code-Review/k1", "operator")
			tt.act(h, f, s)
			if diff := cmp.Diff(tt.want, s.slack); diff != "" {
				t.Errorf("Slack posts mismatch (-want +got):\n%s", diff)
			}
			// The relay mentions the operator on this prefix alone.
			for _, line := range s.slack {
				if !strings.HasPrefix(line, slackengine.KnockOffPrefix) {
					t.Errorf("post %q does not open with the relay's prefix %q", line, slackengine.KnockOffPrefix)
				}
			}
		})
	}
}

func TestKnockOffs_StallChase(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		haltChase     = "[dobby chase] task Code-Review/k1: blocked at Code-Review for 11 minutes with settle: orch, and nothing settled it; way forward: settle the halt"
		questionChase = "[dobby chase] task question-7: the question #7 from ly:task:driver is unanswered for 11 minutes; " +
			"way forward: answer it with `lym creel post --reply 7 \"<text>\"` when you hold it, else read it with `lym creel log --id 7`"
	)
	haltPost := func(t0 time.Time, minutes int) string {
		return stallPost(t0, "Code-Review/k1", "blocked at Code-Review with settle: orch", minutes)
	}
	// again is line sent again as chase n, the stall standing minutes since it began, after its first chase at first.
	again := func(line string, minutes, n int, first time.Time) string {
		return strings.Replace(line, "for 11 minutes", fmt.Sprintf("for %d minutes", minutes), 1) +
			fmt.Sprintf(rechaseTailFormat, n, first.UTC().Format(time.RFC3339))
	}
	// chased is when a stall that began at t0 was first chased by an act that opens with an eleven-minute probe.
	chased := func(t0 time.Time) time.Time { return t0.Add(11*time.Minute + 10*time.Second) }
	// asked makes the child a running one with a live driver and one open question sent now.
	asked := func(h *passHarness, f *noticeFake, s *knockOffFake) {
		f.child = ChildReading{State: childStateRunning, CurrentProducer: "Code-Fix", Modified: h.clock.now(), PairDir: "/wt/task"}
		s.questions = []QuestionReading{{ID: 7, From: "ly:task:driver", Asked: h.clock.now()}}
	}
	const pushCheckReason = "the pre-push check stopped the run: origin rewound task"
	// lymPaused makes a pause that lym alone set cover the run since now.
	lymPaused := func(h *passHarness, f *noticeFake, _ *knockOffFake) {
		f.pause = pauserecord.Coverage{Covered: true, Entry: pauserecord.Entry{Scope: "task", PausedAt: h.clock.now()}, LymReason: pushCheckReason}
	}
	pauseChase := func(t0 time.Time) string {
		return fmt.Sprintf("[dobby chase] task pause-%d: blocked at Code-Review, paused by lym since %s: %s, and no one has lifted or held the pause; way forward: %s",
			t0.Unix(), t0.UTC().Format(time.RFC3339), pushCheckReason, fmt.Sprintf(pauseWayForwardFormat, "task", "task"))
	}

	tests := []struct {
		name string
		// setup runs on the fresh harness; act then drives its clock and ticks.
		setup     func(h *passHarness, f *noticeFake, s *knockOffFake)
		act       func(h *passHarness, f *noticeFake, s *knockOffFake)
		wantOrch  func(t0 time.Time) []string
		wantSlack func(t0 time.Time) []string
	}{
		{
			name: "AHaltWithSettleOrchIsChasedEachIntervalItStandsAndNeverPostedUnderHalts",
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(9 * time.Minute)
				h.probeAfter(2 * time.Minute)
				h.probeAfter(time.Hour)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{haltChase, again(haltChase, 71, 2, t0.Add(11*time.Minute+20*time.Second))}
			},
		},
		{
			name:  "AParentDecisionAfterTheHaltNamesLymLoomResume",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.decision = true },
			act:   func(h *passHarness, _ *noticeFake, _ *knockOffFake) { h.probeAfter(11 * time.Minute) },
			wantOrch: func(time.Time) []string {
				return []string{haltChase + `; a parent decision was recorded after the halt and the run was not resumed: run "lym loom resume" in the task worktree`}
			},
		},
		{
			name:  "UnderFullTheStallIsChasedAgainAndPostedOneIntervalAfterItsSecondChase",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.level = AutonomyFull },
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{haltChase, again(haltChase, 22, 2, chased(t0)), again(haltChase, 33, 3, chased(t0))}
			},
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0, 33)} },
		},
		{
			name:  "WithTheSlackButtonOffThePostsLineAlsoGoesToTheOrch",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.level, s.reach.ButtonOn = AutonomyFull, false },
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{haltChase, again(haltChase, 22, 2, chased(t0)), haltPost(t0, 33), again(haltChase, 33, 3, chased(t0))}
			},
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0, 33)} },
		},
		{
			name: "AnUnreadableReachSendsThePostsLineToTheOrch",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) {
				s.level, s.reachErr = AutonomyFull, errors.New("unread")
			},
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{haltChase, again(haltChase, 22, 2, chased(t0)), haltPost(t0, 33), again(haltChase, 33, 3, chased(t0))}
			},
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0, 33)} },
		},
		{
			name:  "AFailedLineToTheOrchWithTheButtonOffIsTriedAgain",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.level, s.reach.ButtonOn = AutonomyFull, false },
			act: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				s.orchFails = []error{errors.New("creel down")}
				h.probeAfter(11 * time.Minute)
				// A button pressed since the post does not bring back the copy the relay dropped.
				s.reach.ButtonOn = true
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{haltChase, again(haltChase, 22, 2, chased(t0)), again(haltChase, 33, 3, chased(t0)), haltPost(t0, 33)}
			},
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0, 33)} },
		},
		{
			name:  "AFailedChaseIsTriedOnTheNextProbeTick",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.orchFails = []error{errors.New("creel down")} },
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(11*time.Minute - 10*time.Second)
				h.probeAfter(0)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string { return []string{haltChase} },
		},
		{
			name: "WithNoOrchStrandTheStallIsStillPostedUnderFull",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) {
				s.level, s.orchFails = AutonomyFull, []error{ErrNoOrchStrand, ErrNoOrchStrand, ErrNoOrchStrand}
			},
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0, 33)} },
		},
		{
			name:  "WithNoOrchStrandUnderHaltsTheChaseWaitsForOne",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.orchFails = []error{ErrNoOrchStrand} },
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(11*time.Minute - 10*time.Second)
				h.probeAfter(0)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string { return []string{haltChase} },
		},
		{
			name:  "AFailedStallPostIsTriedOnTheNextProbeTick",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.level = AutonomyFull },
			act: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				s.slackFails = []error{errors.New("slack down")}
				h.probeAfter(11 * time.Minute)
				h.probeAfter(0)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{haltChase, again(haltChase, 22, 2, chased(t0)), again(haltChase, 33, 3, chased(t0))}
			},
			wantSlack: func(t0 time.Time) []string { return []string{haltPost(t0, 33)} },
		},
		{
			name: "ATransitionEndsTheChase",
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				h.probeAfter(5 * time.Minute)
				f.child = ChildReading{State: childStateRunning, CurrentProducer: "Code-Fix", Modified: h.clock.now(), PairDir: "/wt/task"}
				h.probeAfter(time.Minute)
				h.probeAfter(30 * time.Minute)
			},
		},
		{
			name: "AParkedRunIsNeverChased",
			setup: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.fake.runs = []RunView{parkedRun("task", true)}
			},
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				h.probeAfter(time.Hour)
			},
		},
		{
			name:  "APausedRunIsNeverChased",
			setup: func(_ *passHarness, f *noticeFake, _ *knockOffFake) { f.pause.Covered = true },
			act:   func(h *passHarness, _ *noticeFake, _ *knockOffFake) { h.probeAfter(time.Hour) },
		},
		{
			name:  "APauseLymSetIsChasedAnIntervalAfterItStandsPastTheQuietWindow",
			setup: lymPaused,
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(45 * time.Minute)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(t0 time.Time) []string { return []string{pauseChase(t0)} },
		},
		{
			name:  "APauseLymSetIsNotChasedInsideTheQuietWindowAndTheInterval",
			setup: lymPaused,
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(44 * time.Minute)
				h.probeAfter(10 * time.Minute)
			},
		},
		{
			name:  "AHoldAfterTheChaseIsQuietAndTheChaseRepeatsAnIntervalAfterTheLift",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.level = AutonomyFull },
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				f.pause.Covered = true
				h.probeAfter(time.Hour)
				f.pause.Covered = false
				h.probeAfter(time.Minute)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(t0 time.Time) []string { return []string{haltChase, again(haltChase, 82, 2, chased(t0))} },
		},
		{
			name:  "AnotherPauseOverALymOneHoldsItsStallAndTheIntervalCountsFromTheLift",
			setup: lymPaused,
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				h.probeAfter(45 * time.Minute)
				f.pause.LymReason = ""
				h.probeAfter(time.Hour)
				f.pause.LymReason = pushCheckReason
				h.probeAfter(time.Minute)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
			},
			wantOrch: func(t0 time.Time) []string { return []string{pauseChase(t0)} },
		},
		{
			name: "AHoldBeforeTheChaseCountsTheIntervalFromTheLift",
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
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
			setup: func(_ *passHarness, f *noticeFake, _ *knockOffFake) { f.pause.Covered = true },
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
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
			setup: func(h *passHarness, f *noticeFake, s *knockOffFake) {
				asked(h, f, s)
				// The hour of pause leaves the idle agents past the quiet window.
				// A zero quiet window keeps the idle stall out of the orch's lines.
				h.d.deps.RunNotices.Quiet = 0
				f.pause.Covered = true
			},
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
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
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				h.restartDobby()
				h.probeAfter(time.Minute)
			},
			wantOrch: func(time.Time) []string { return []string{haltChase} },
		},
		{
			name: "ADeadDriverPastItsCapIsChased",
			setup: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				deadDriver(h, f)
			},
			act: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(5 * time.Minute)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{driverChase(driverKey(t0))}
			},
		},
		{
			name: "ADriverRevivedAndDeadAgainBetweenTwoTicksIsChasedAgain",
			setup: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				deadDriver(h, f)
			},
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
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
			setup: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				deadDriver(h, f)
			},
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				h.probeAfter(0)
				f.alive = true
				h.probeAfter(time.Hour)
			},
		},
		{
			name: "AnOpenQuestionIsChasedWhileItStandsAndPostedUnderFull",
			setup: func(h *passHarness, f *noticeFake, s *knockOffFake) {
				asked(h, f, s)
				s.level = AutonomyFull
			},
			act: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				h.probeAfter(11 * time.Minute)
				// An unread listing keeps the stall and sends nothing for it.
				s.questionsErr = errors.New("creel down")
				h.probeAfter(11 * time.Minute)
				s.questionsErr = nil
				h.probeAfter(time.Minute)
				h.probeAfter(time.Hour)
			},
			wantOrch: func(t0 time.Time) []string {
				return []string{questionChase, again(questionChase, 23, 2, chased(t0)), again(questionChase, 83, 3, chased(t0))}
			},
			wantSlack: func(t0 time.Time) []string {
				return []string{fmt.Sprintf("[operator] knock-off task question-7: the question #7 from ly:task:driver is unanswered for 83 minutes; "+
					"nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
					chased(t0).UTC().Format(time.RFC3339))}
			},
		},
		{
			name:  "AnAnsweredQuestionIsNotChased",
			setup: asked,
			act: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				h.probeAfter(5 * time.Minute)
				s.questions = nil
				h.probeAfter(time.Hour)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newKnockOffHarness(t)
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

func TestKnockOffs_ArbiterStall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// chase is the chase line of the arbiter stall key at row, first read seen after the harness clock's start.
	chase := func(key, row string, seen time.Duration, wayForward string) string {
		return fmt.Sprintf("[dobby chase] task %s: blocked at %s with its arbiter missing since %s, no driver holding the run and no arbiter strand live; "+
			"way forward: %s", key, row, newLoopClock().now().Add(seen).Format(time.RFC3339), wayForward)
	}
	// battenChase is chase's line for a stall at the batten run's own stop, which names the batten run as what stands.
	battenChase := func(key, row string, seen time.Duration) string {
		return strings.Replace(chase(key, row, seen, battenStopWayForward), "blocked at "+row, "the batten run blocked at its own row "+row, 1)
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
		setup func(h *passHarness, s *knockOffFake, t0 time.Time)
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
				h.probeAfter(5 * time.Minute)
			},
			want: []string{chase("arbiter-Code-Review-1", "Code-Review", 10*time.Second, stopWayForward)},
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
			want: []string{chase("arbiter-Code-Review-1", "Code-Review", 10*time.Second, stopWayForward)},
		},
		{
			name:  "AHeldDriverLockLeavesTheAttemptToTheDriver",
			setup: func(_ *passHarness, s *knockOffFake, _ time.Time) { s.childLocked = true },
			act:   briefly,
		},
		{
			name:  "ALiveArbiterStrandHoldsIt",
			setup: func(_ *passHarness, s *knockOffFake, _ time.Time) { s.arbiterLive = true },
			act:   briefly,
		},
		{
			name: "AnAttemptPastItsDeadlineIsChased",
			setup: func(_ *passHarness, s *knockOffFake, t0 time.Time) {
				s.attempts[0].StrandGUID, s.attempts[0].Deadline = "g1", t0.Add(time.Minute)
			},
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(2 * time.Minute)
				h.probeAfter(time.Minute)
			},
			want: []string{chase("arbiter-Code-Review-1", "Code-Review", 2*time.Minute+20*time.Second, stopWayForward)},
		},
		{
			name:  "AnAttemptWithItsStrandRecordedInsideItsDeadlineIsTheDrivers",
			setup: func(_ *passHarness, s *knockOffFake, _ time.Time) { s.attempts[0].StrandGUID = "g1" },
			act:   briefly,
		},
		{
			name:  "AnAttemptAtAnEarlierStopKeyIsNot",
			setup: func(_ *passHarness, s *knockOffFake, _ time.Time) { s.attempts[0].HistoryLen = 3 },
			act:   briefly,
		},
		{
			name:  "AnAttemptWithItsEnvelopeWrittenIsNot",
			setup: func(_ *passHarness, s *knockOffFake, _ time.Time) { s.attempts[0].Settled = true },
			act:   briefly,
		},
		{
			name: "OnlyTheNewestAttemptAtTheStopCounts",
			setup: func(_ *passHarness, s *knockOffFake, t0 time.Time) {
				newer := unspawned(t0, 2)
				newer.StrandGUID = "g2"
				s.attempts = append(s.attempts, newer)
			},
			act: briefly,
		},
		{
			name: "AnAttemptOfABattenRunBlockedAtABattenRowIsChased",
			setup: func(h *passHarness, s *knockOffFake, t0 time.Time) {
				haltedBattenRun(h, "blocked", "Land")
				// The child's attempts and lock belong to the task pair, not to the batten run's own stop.
				s.childLocked = true
				s.battenAttempts = []ArbiterAttemptReading{{Number: 1, Row: "Land", HistoryLen: 7, State: "blocked", Deadline: t0.Add(time.Hour)}}
			},
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
			},
			want: []string{battenChase("arbiter-Land-1", "Land", 10*time.Second)},
		},
		{
			name: "ABattenRunsHeldDriverLockHoldsIt",
			setup: func(h *passHarness, s *knockOffFake, t0 time.Time) {
				haltedBattenRun(h, "blocked", "Land")
				h.fake.runs[0].DriverLockHeld = true
				s.battenAttempts = []ArbiterAttemptReading{{Number: 1, Row: "Land", HistoryLen: 7, State: "blocked", Deadline: t0.Add(time.Hour)}}
			},
			act: briefly,
		},
		{
			name:  "UnderFullTheArbiterStallIsPostedOneIntervalAfterItsSecondChase",
			setup: func(_ *passHarness, s *knockOffFake, _ time.Time) { s.level = AutonomyFull },
			act: func(h *passHarness) {
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
				h.probeAfter(10 * time.Minute)
				h.probeAfter(10 * time.Minute)
			},
			want: []string{
				chase("arbiter-Code-Review-1", "Code-Review", 10*time.Second, stopWayForward),
				chase("arbiter-Code-Review-1", "Code-Review", 10*time.Second, stopWayForward) +
					fmt.Sprintf(rechaseTailFormat, 2, newLoopClock().now().Add(70*time.Second).Format(time.RFC3339)),
				chase("arbiter-Code-Review-1", "Code-Review", 10*time.Second, stopWayForward) +
					fmt.Sprintf(rechaseTailFormat, 3, newLoopClock().now().Add(70*time.Second).Format(time.RFC3339)),
			},
			wantSlack: func(t0 time.Time) []string {
				return []string{fmt.Sprintf("[operator] knock-off task arbiter-Code-Review-1: blocked at Code-Review with its arbiter missing for 21 minutes; "+
					"nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
					t0.Add(70*time.Second).UTC().Format(time.RFC3339))}
			},
		},
		{
			name:  "AFailedArbiterStrandReadLeavesAStampedHaltItsOrchChase",
			halt:  HaltReading{Class: "unnamed", Settle: "orch", HaltsAtRow: 3, Key: "Code-Review/k1"},
			setup: func(_ *passHarness, s *knockOffFake, _ time.Time) { s.arbiterLiveErr = errors.New("unread") },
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
			h, f, s := newKnockOffHarness(t)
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

func TestKnockOffs_UnsettledHalt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// unsettled is the chase line of the unsettled-halt stall key in state at row.
	// The stall is first read ten seconds after the clock's start.
	unsettledWhat := func(key, what, wayForward string) string {
		return fmt.Sprintf("[dobby chase] task %s: %s since %s with no settle stamp, no driver holding the run and no arbiter strand live; "+
			"way forward: %s", key, what, newLoopClock().now().Add(10*time.Second).Format(time.RFC3339), wayForward)
	}
	unsettled := func(key, state, row, wayForward string) string {
		return unsettledWhat(key, state+" at "+row, wayForward)
	}
	orchHalt := func(key, row string) string {
		return fmt.Sprintf("[dobby chase] task %s: blocked at %s for 10 minutes with settle: orch, and nothing settled it; way forward: settle the halt", key, row)
	}
	// battenOrchHalt is the chase line of a halt handed to the orch at the batten run's own row.
	// It names the batten run and its verbs.
	battenOrchHalt := func(key, row string) string {
		return fmt.Sprintf("[dobby chase] task %s: the batten run blocked at its own row %s for 10 minutes with settle: orch, and nothing settled it; way forward: %s",
			key, row, battenStopWayForward)
	}
	operatorPost := func(key, row string) string {
		return fmt.Sprintf("[operator] knock-off task %s: blocked at %s, class unnamed, halt 1 at this row; "+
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
		setup     func(h *passHarness, f *noticeFake, s *knockOffFake)
		act       func(h *passHarness)
		wantOrch  []string
		wantSlack func(t0 time.Time) []string
	}{
		{
			// A driver that died before tracking its stop leaves its park marker and no stop record, which read as no stamp.
			name:     "AHaltWhoseDriverDiedBeforeTrackingItIsChased",
			wantOrch: []string{unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review", stopWayForward)},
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
			setup:    func(h *passHarness, f *noticeFake, _ *knockOffFake) { stoppedAt(h, f, "failed", "Code-Fix") },
			wantOrch: []string{unsettled("unsettled-Code-Fix-4-0", "failed", "Code-Fix", stopWayForward)},
		},
		{
			name:     "AnEscalationTheArbiterRefusedHandedBackWithNoStampIsChased",
			setup:    func(h *passHarness, f *noticeFake, _ *knockOffFake) { stoppedAt(h, f, "awaiting", "Plan-Review") },
			wantOrch: []string{unsettled("unsettled-Plan-Review-4-0", "awaiting", "Plan-Review", stopWayForward)},
		},
		{
			name:     "AHandBackAfterAHandOverFailedOnAnUnreadableBuildIsChased",
			setup:    func(h *passHarness, f *noticeFake, _ *knockOffFake) { stoppedAt(h, f, "blocked", "Code-Bouncer") },
			wantOrch: []string{unsettled("unsettled-Code-Bouncer-4-0", "blocked", "Code-Bouncer", stopWayForward)},
		},
		{
			name: "AHaltAtARowTheWaitRemindersReadAsAWaitIsChased",
			setup: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
				h.d.deps.WaitReminders.Rows = []string{"PR-Review"}
				stoppedAt(h, f, "blocked", "PR-Review")
			},
			wantOrch: []string{unsettled("unsettled-PR-Review-4-0", "blocked", "PR-Review", stopWayForward)},
		},
		{
			name:  "AHeldDriverLockHoldsIt",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.childLocked = true },
		},
		{
			name:  "ALiveArbiterStrandHoldsIt",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.arbiterLive = true },
		},
		{
			name: "AHandOverWhoseSuccessorFailedIsStampedAndStaysTheHaltChases",
			setup: func(_ *passHarness, f *noticeFake, _ *knockOffFake) {
				f.child.Halt = stamped("orch", "Code-Review/k1")
			},
			wantOrch: []string{orchHalt("Code-Review/k1", "Code-Review")},
		},
		{
			name: "AHaltStampedOperatorIsPostedAndNotChased",
			setup: func(_ *passHarness, f *noticeFake, _ *knockOffFake) {
				f.child.Halt = stamped("operator", "Code-Review/k1")
			},
			wantSlack: func(time.Time) []string { return []string{operatorPost("Code-Review/k1", "Code-Review")} },
		},
		{
			name:  "UnderFullItIsPostedOneIntervalAfterItsSecondChase",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.level = AutonomyFull },
			act: func(h *passHarness) {
				pastTheInterval(h)
				h.probeAfter(9 * time.Minute)
				h.probeAfter(time.Minute)
				h.probeAfter(10 * time.Minute)
			},
			wantOrch: []string{
				unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review", stopWayForward),
				unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review", stopWayForward) +
					fmt.Sprintf(rechaseTailFormat, 2, newLoopClock().now().Add(10*time.Minute+30*time.Second).Format(time.RFC3339)),
				unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review", stopWayForward) +
					fmt.Sprintf(rechaseTailFormat, 3, newLoopClock().now().Add(10*time.Minute+30*time.Second).Format(time.RFC3339)),
			},
			wantSlack: func(t0 time.Time) []string {
				return []string{fmt.Sprintf("[operator] knock-off task unsettled-Code-Review-4-0: blocked at Code-Review with no settle stamp for 30 minutes; "+
					"nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
					t0.Add(10*time.Minute+30*time.Second).UTC().Format(time.RFC3339))}
			},
		},
		{
			name:     "ABattenRunBlockedAtLandWithNoStampIsChased",
			setup:    func(h *passHarness, _ *noticeFake, _ *knockOffFake) { haltedBattenRun(h, "blocked", "Land") },
			wantOrch: []string{unsettledWhat("unsettled-Land-7-0", "the batten run blocked at its own row Land", battenStopWayForward)},
		},
		{
			name: "ABattenRunStampedOrchIsChasedByItsBattenVerbs",
			setup: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				haltedBattenRun(h, "blocked", "Land")
				s.battenHalt = stamped("orch", "Land/k1")
			},
			wantOrch: []string{battenOrchHalt("Land/k1", "Land")},
		},
		{
			name: "ABattenRunsHaltWithAParentDecisionAfterItNamesLymBattenRun",
			setup: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				haltedBattenRun(h, "failed", "Run-Shed")
				s.battenHalt = stamped("orch", "Run-Shed/k1")
				s.decision = true
			},
			wantOrch: []string{strings.Replace(battenOrchHalt("Run-Shed/k1", "Run-Shed"), "blocked", "failed", 1) +
				`; a parent decision was recorded after the halt and the batten run was not resumed: run "lym batten run task" from the prime`},
		},
		{
			name: "ABattenRunStampedOperatorIsPostedAsAKnockOffNamingTheBattenRun",
			setup: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				haltedBattenRun(h, "blocked", "Land")
				s.battenHalt = stamped("operator", "Land/k1")
			},
			wantSlack: func(time.Time) []string {
				return []string{"[operator] knock-off task Land/k1: the batten run blocked at its own row Land, class unnamed, halt 1 at this row; " +
					"lym settled what its bounds allow and handed the halt back; way forward: " + battenPostWayForward}
			},
		},
		{
			name: "ABattenRunAwaitingAtABattenRowWithNoStampIsChased",
			setup: func(h *passHarness, _ *noticeFake, s *knockOffFake) {
				haltedBattenRun(h, "awaiting", "Worktree-Create")
				// The child's driver lock is the task pair's, not the batten run's own.
				s.childLocked = true
			},
			wantOrch: []string{unsettledWhat("unsettled-Worktree-Create-7-0", "the batten run awaiting at its own row Worktree-Create", battenStopWayForward)},
		},
		{
			name: "ABattenRunWithItsDriverLockHeldIsNot",
			setup: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				haltedBattenRun(h, "blocked", "Land")
				h.fake.runs[0].DriverLockHeld = true
			},
		},
		{
			name: "ABattenRunWithACancelUnderWayIsNot",
			setup: func(h *passHarness, _ *noticeFake, _ *knockOffFake) {
				haltedBattenRun(h, "blocked", "Land")
				h.fake.runs[0].CancelMarker = true
			},
		},
		{
			name: "ABattenRunAPauseCoversIsNot",
			setup: func(h *passHarness, f *noticeFake, _ *knockOffFake) {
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
			wantOrch: []string{unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review", stopWayForward)},
		},
		{
			name:  "AParentDecisionAfterTheHaltNamesLymLoomResume",
			setup: func(_ *passHarness, _ *noticeFake, s *knockOffFake) { s.decision = true },
			wantOrch: []string{unsettled("unsettled-Code-Review-4-0", "blocked", "Code-Review", stopWayForward) +
				`; a parent decision was recorded after the halt and the run was not resumed: run "lym loom resume" in the task worktree`},
		},
		{
			name: "AStampedOrchHaltWhoseArbiterAttemptsDoNotReadIsStillChased",
			setup: func(_ *passHarness, f *noticeFake, s *knockOffFake) {
				f.child.Halt = stamped("orch", "Code-Review/k1")
				s.arbitersErr = errors.New("unread")
			},
			wantOrch: []string{orchHalt("Code-Review/k1", "Code-Review")},
		},
		{
			name: "AStampedOperatorHaltWhoseArbiterAttemptsDoNotReadIsStillPosted",
			setup: func(_ *passHarness, f *noticeFake, s *knockOffFake) {
				f.child.Halt = stamped("operator", "Code-Review/k1")
				s.arbitersErr = errors.New("unread")
			},
			wantSlack: func(time.Time) []string { return []string{operatorPost("Code-Review/k1", "Code-Review")} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newKnockOffHarness(t)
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

func TestKnockOffs_ARecordedArbiterStallKeepsItsMemoryThroughAFailedRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h, f, s := newKnockOffHarness(t)
	t0 := h.clock.now()
	stoppedAt(h, f, "blocked", "Code-Review")
	f.child.Halt = HaltReading{Class: "unnamed", Settle: "orch", HaltsAtRow: 3, Key: "Code-Review/k1"}
	s.attempts = []ArbiterAttemptReading{{Number: 1, Row: "Code-Review", HistoryLen: 4, State: "blocked", Deadline: t0.Add(time.Hour)}}

	h.probeAfter(0)
	h.probeAfter(50 * time.Second)
	s.arbitersErr = errors.New("unread")
	h.probeAfter(5 * time.Minute)
	s.arbitersErr = nil
	h.probeAfter(time.Minute)

	want := []string{"[dobby chase] task arbiter-Code-Review-1: blocked at Code-Review with its arbiter missing since " +
		t0.Add(10*time.Second).Format(time.RFC3339) + ", no driver holding the run and no arbiter strand live; way forward: " + stopWayForward}
	if diff := cmp.Diff(want, s.orch); diff != "" {
		t.Errorf("orch lines mismatch (-want +got):\n%s", diff)
	}
}

func TestKnockOffs_ChasePrecedence(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// stalledArbiter makes the child blocked at Code-Review with history length 4 and no settle stamp, written now.
	// Beside it stands attempt 1 at that stop with no strand recorded.
	stalledArbiter := func(h *passHarness, f *noticeFake, s *knockOffFake) {
		stoppedAt(h, f, "blocked", "Code-Review")
		s.attempts = []ArbiterAttemptReading{{Number: 1, Row: "Code-Review", HistoryLen: 4, State: "blocked", Deadline: h.clock.now().Add(time.Hour)}}
	}
	// verifying makes the run's tree run a verify started now, past the harness's zero beam.gate_hold_min at once.
	verifying := func(h *passHarness, st *stallFake) {
		st.verify, st.verifyRunning = VerifyReading{Started: h.clock.now(), PID: 300}, true
	}
	// asks makes an agent of the run ask question 7 now.
	asks := func(h *passHarness, s *knockOffFake) {
		s.questions = []QuestionReading{{ID: 7, From: "ly:task:driver", Asked: h.clock.now()}}
	}
	// chasedIdle ticks the run, idle since the clock's start, to the chase of its idle stall at 57m20s.
	chasedIdle := func(t *testing.T, h *passHarness, s *knockOffFake) {
		h.probeAfter(46 * time.Minute)
		h.probeAfter(11 * time.Minute)
		requireChases(t, s, 1)
	}
	idleKey := func(row string, since time.Time) string { return fmt.Sprintf("task idle-%s-%d", row, since.Unix()) }
	verifyKey := func(started time.Time) string { return fmt.Sprintf("task verify-300-%d", started.Unix()) }

	tests := []struct {
		name string
		// full runs the row under full autonomy; quiet keeps the idle stall on, which a zero quiet window keeps off.
		full, quiet bool
		// act drives the harness, whose child runs at Plan-Write since the clock's start with no agent run.
		act func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, st *stallFake)
		// wantChases and wantPosts are the slug and key each chase and knock-off post names, given the clock's start.
		wantChases, wantPosts func(t0 time.Time) []string
		// wantLines counts every chase line the orch got, the chases sent again included.
		wantLines int
	}{
		{
			name:      "AnArbiterChaseCoversTheOrchHaltAtItsStopAcrossARestart",
			wantLines: 3,
			act: func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, _ *stallFake) {
				stalledArbiter(h, f, s)
				f.child.Halt = HaltReading{Class: "unnamed", Settle: "orch", HaltsAtRow: 3, Key: "Code-Review/k1"}
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
				requireChases(t, s, 1)
				h.probeAfter(11 * time.Minute)
				h.restartDobby()
				h.probeAfter(time.Hour)
			},
			wantChases: func(time.Time) []string { return []string{"task arbiter-Code-Review-1"} },
		},
		{
			name: "AnIdleChaseCoversNoLaterQuestion", full: true, quiet: true, wantLines: 7,
			act: func(t *testing.T, h *passHarness, _ *noticeFake, s *knockOffFake, _ *stallFake) {
				chasedIdle(t, h, s)
				asks(h, s)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantChases: func(t0 time.Time) []string { return []string{idleKey("Plan-Write", t0), "task question-7"} },
			wantPosts:  func(t0 time.Time) []string { return []string{idleKey("Plan-Write", t0), "task question-7"} },
		},
		{
			name: "AnIdleChaseCoversNoLaterVerifyStall", full: true, quiet: true, wantLines: 6,
			act: func(t *testing.T, h *passHarness, _ *noticeFake, s *knockOffFake, st *stallFake) {
				chasedIdle(t, h, s)
				verifying(h, st)
				h.probeAfter(time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantChases: func(t0 time.Time) []string {
				return []string{idleKey("Plan-Write", t0), verifyKey(t0.Add(57*time.Minute + 20*time.Second))}
			},
			wantPosts: func(t0 time.Time) []string {
				return []string{idleKey("Plan-Write", t0), verifyKey(t0.Add(57*time.Minute + 20*time.Second))}
			},
		},
		{
			name: "AnIdleStallAfterAnEndedArbiterStallIsChased", full: true, quiet: true, wantLines: 3,
			act: func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, _ *stallFake) {
				stalledArbiter(h, f, s)
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
				requireChases(t, s, 1)
				f.child = ChildReading{State: childStateRunning, CurrentProducer: "Code-Review", HistoryLen: 4, Modified: h.clock.now(), PairDir: "/wt/task"}
				h.probeAfter(46 * time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(time.Hour)
			},
			wantChases: func(t0 time.Time) []string {
				return []string{"task arbiter-Code-Review-1", idleKey("Code-Review", t0.Add(70*time.Second))}
			},
		},
		{
			name: "AnAnsweredQuestionCoversNoLaterIdleStall", quiet: true, wantLines: 2,
			act: func(t *testing.T, h *passHarness, _ *noticeFake, s *knockOffFake, _ *stallFake) {
				asks(h, s)
				h.probeAfter(11 * time.Minute)
				requireChases(t, s, 1)
				s.questions = nil
				h.probeAfter(35 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantChases: func(t0 time.Time) []string { return []string{"task question-7", idleKey("Plan-Write", t0)} },
		},
		{
			name:      "AnUnsettledHaltCoveredByAnArbiterStallIsChasedOnAwakeTimeOnceItEnds",
			wantLines: 3,
			act: func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, _ *stallFake) {
				stalledArbiter(h, f, s)
				h.probeAfter(0)
				h.probeAfter(50 * time.Second)
				h.probeAfter(15 * time.Minute)
				requireChases(t, s, 1)
				s.attempts[0].Settled = true
				h.probeAfter(0)
				h.clock.suspend(30 * time.Minute)
				h.probeAfter(0)
				h.probeAfter(9 * time.Minute)
				requireChases(t, s, 1)
				h.probeAfter(time.Minute)
			},
			wantChases: func(time.Time) []string {
				return []string{"task arbiter-Code-Review-1", "task unsettled-Code-Review-4-0"}
			},
		},
		{
			name: "AQuestionCoveredByAVerifyChaseIsChasedOnceTheVerifyEnds", full: true, wantLines: 5,
			act: func(t *testing.T, h *passHarness, _ *noticeFake, s *knockOffFake, st *stallFake) {
				verifying(h, st)
				h.probeAfter(0)
				requireChases(t, s, 1)
				asks(h, s)
				h.probeAfter(11 * time.Minute)
				requireChases(t, s, 1)
				st.verifyRunning = false
				h.probeAfter(0)
				h.probeAfter(9 * time.Minute)
				requireChases(t, s, 1)
				h.probeAfter(time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantChases: func(t0 time.Time) []string { return []string{verifyKey(t0), "task question-7"} },
			// The verify ended before its second chase had stood an interval, so it was never posted.
			wantPosts: func(time.Time) []string { return []string{"task question-7"} },
		},
		{
			name: "AQuestionCoveredByAVerifyChaseStaysCoveredOnceAPauseThatHeldBothLifts", full: true, wantLines: 4,
			act: func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, st *stallFake) {
				verifying(h, st)
				h.probeAfter(0)
				asks(h, s)
				h.probeAfter(time.Minute)
				f.pause.Covered = true
				h.probeAfter(time.Hour)
				f.pause.Covered = false
				h.probeAfter(0)
				h.probeAfter(9 * time.Minute)
				requireLines(t, s, 1)
				h.probeAfter(time.Minute)
				h.probeAfter(11 * time.Minute)
				h.probeAfter(11 * time.Minute)
			},
			wantChases: func(t0 time.Time) []string { return []string{verifyKey(t0)} },
			wantPosts:  func(t0 time.Time) []string { return []string{verifyKey(t0)} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s, st := newStallHarness(t)
			t0 := h.clock.now()
			if tt.full {
				s.level = AutonomyFull
			}
			if !tt.quiet {
				h.d.deps.RunNotices.Quiet = 0
			}
			tt.act(t, h, f, s, st)
			if diff := cmp.Diff(tt.wantChases(t0), firstChaseKeys(s.orch)); diff != "" {
				t.Errorf("chased stalls mismatch (-want +got):\n%s", diff)
			}
			requireLines(t, s, tt.wantLines)
			var wantPosts []string
			if tt.wantPosts != nil {
				wantPosts = tt.wantPosts(t0)
			}
			if diff := cmp.Diff(wantPosts, postKeys(s.slack)); diff != "" {
				t.Errorf("posted stalls mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestKnockOffs_ChaseWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const haltChase = "[dobby chase] task Code-Review/k1: blocked at Code-Review for 11 minutes with settle: orch, and nothing settled it; way forward: settle the halt"

	t.Run("AWaitKeepsTheChasedStallQuietUntilItsTime", func(t *testing.T) {
		t.Parallel()
		h, f, s := newKnockOffHarness(t)
		t0 := h.clock.now()
		haltAt(h, f, "Code-Review/k1", "orch")
		h.probeAfter(11 * time.Minute)
		if err := RecordChaseWait(h.d.geom.StatePath, "task", "Code-Review/k1", t0.Add(40*time.Minute), h.clock.now()); err != nil {
			t.Fatalf("RecordChaseWait() = %v; want nil", err)
		}
		h.probeAfter(11 * time.Minute)
		h.probeAfter(11 * time.Minute)
		if len(s.orch) != 1 {
			t.Fatalf("orch lines while the wait stands = %q; want the first chase alone", s.orch)
		}
		h.probeAfter(11 * time.Minute)
		want := []string{haltChase, strings.Replace(haltChase, "for 11 minutes", "for 44 minutes", 1) +
			fmt.Sprintf(rechaseTailFormat, 2, t0.Add(11*time.Minute+10*time.Second).UTC().Format(time.RFC3339))}
		if diff := cmp.Diff(want, s.orch); diff != "" {
			t.Errorf("orch lines mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AWaitOnAChasedVerifyLeavesAQuestionAtItsRowItsChase", func(t *testing.T) {
		t.Parallel()
		h, _, s, st := newStallHarness(t)
		h.d.deps.RunNotices.Quiet = 0
		t0 := h.clock.now()
		st.verify, st.verifyRunning = VerifyReading{Started: t0, PID: 300}, true
		h.probeAfter(0)
		verifyKey := fmt.Sprintf("verify-300-%d", t0.Unix())
		if err := RecordChaseWait(h.d.geom.StatePath, "task", verifyKey, t0.Add(3*time.Hour), h.clock.now()); err != nil {
			t.Fatalf("RecordChaseWait() = %v; want nil", err)
		}
		s.questions = []QuestionReading{{ID: 7, From: "ly:task:driver", Asked: h.clock.now()}}
		h.probeAfter(time.Minute)
		h.probeAfter(11 * time.Minute)
		if diff := cmp.Diff([]string{"task " + verifyKey, "task question-7"}, chaseKeys(s.orch)); diff != "" {
			t.Errorf("chased stalls mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AWaitOnAStallNotYetChasedIsRefused", func(t *testing.T) {
		t.Parallel()
		h, f, _ := newKnockOffHarness(t)
		haltAt(h, f, "Code-Review/k1", "orch")
		h.probeAfter(5 * time.Minute)
		err := RecordChaseWait(h.d.geom.StatePath, "task", "Code-Review/k1", h.clock.now().Add(time.Hour), h.clock.now())
		if !errors.Is(err, ErrNoChasedStall) {
			t.Errorf("RecordChaseWait() = %v; want ErrNoChasedStall", err)
		}
	})
}

// postKeys returns the slug and stall key each knock-off post names, in order.
func postKeys(lines []string) []string {
	var keys []string
	for _, line := range lines {
		head, _, _ := strings.Cut(strings.TrimPrefix(line, knockOffPrefix+" "), ":")
		keys = append(keys, head)
	}
	return keys
}

// driverChase is the chase line of a dead driver at Plan-Write keyed key, chased eleven minutes after it began.
func driverChase(key string) string {
	return fmt.Sprintf("[dobby chase] task %s: the driver at Plan-Write is dead past its respawn cap for 11 minutes; way forward: %s", key, loomStartRemedy)
}

// stallPost is the knock-off post of a stall that began at t0 and was chased at its first probe tick past eleven minutes.
func stallPost(t0 time.Time, key, what string, minutes int) string {
	chased := t0.Add(11*time.Minute + 10*time.Second).UTC().Format(time.RFC3339)
	return fmt.Sprintf("[operator] knock-off task %s: %s for %d minutes; nothing settled it since its chase fell due at %s; way forward: reply here with how to settle it",
		key, what, minutes, chased)
}

// driverKey is the key of a dead driver at Plan-Write first read at the harness's first probe tick after t0.
func driverKey(t0 time.Time) string {
	return fmt.Sprintf("driver-Plan-Write-%d", t0.Add(10*time.Second).Unix())
}

func TestKnockOffs_RemindersStopAtTheEndEvent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reminder := func(key, minutes string) string {
		return "task: knock-off " + key + " open for " + minutes + " minutes"
	}

	tests := []struct {
		name string
		act  func(h *passHarness, f *noticeFake, s *knockOffFake, r *reminderFake)
		want func(t0 time.Time) []string
	}{
		{
			name: "AnOpenHaltPostIsRemindedOfEachInterval",
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake, _ *reminderFake) {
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
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake, _ *reminderFake) {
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
			act: func(h *passHarness, f *noticeFake, s *knockOffFake, _ *reminderFake) {
				s.level = AutonomyFull
				deadDriver(h, f)
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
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
			act: func(h *passHarness, f *noticeFake, s *knockOffFake, _ *reminderFake) {
				s.level = AutonomyFull
				deadDriver(h, f)
				h.probeAfter(0)
				h.probeAfter(11 * time.Minute)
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
			act: func(h *passHarness, f *noticeFake, _ *knockOffFake, r *reminderFake) {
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
			h, f, s := newKnockOffHarness(t)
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

func TestKnockOffs_AnotherSendersKnockOffIsRemindedOfUntilItsEndEvent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		post string
		act  func(h *passHarness, f *noticeFake)
		want []string
	}{
		{
			name: "HeldLineStandsWhileTheHoldDoes",
			post: "[operator] held task: the gate hangs",
			act: func(h *passHarness, f *noticeFake) {
				f.pause = pauserecord.Coverage{Covered: true}
				h.minutes(65)
				f.pause = pauserecord.Coverage{}
				h.minutes(40)
			},
			want: []string{"task: held open for 30 minutes", "task: held open for 60 minutes"},
		},
		{
			name: "KeylessKnockOffStandsUntilTheRunLeavesItsStop",
			post: "[operator] knock-off task: the scope changed",
			act: func(h *passHarness, f *noticeFake) {
				stoppedAt(h, f, "blocked", "Code-Review")
				h.minutes(31)
				f.child = ChildReading{State: childStateRunning, CurrentProducer: "Code-Fix", HistoryLen: 5, Modified: h.clock.now(), PairDir: "/wt/task"}
				h.minutes(40)
			},
			want: []string{"task: knock-off open for 30 minutes"},
		},
		{
			name: "PostAboutARunTheDobbyDoesNotListIsNotRecorded",
			post: "[operator] held other: the gate hangs",
			act: func(h *passHarness, f *noticeFake) {
				f.pause = pauserecord.Coverage{Covered: true}
				h.minutes(65)
			},
		},
		{
			name: "StatusLineIsNotRecorded",
			post: "task settled and resumed",
			act: func(h *passHarness, f *noticeFake) {
				f.pause = pauserecord.Coverage{Covered: true}
				h.minutes(65)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, _ := newKnockOffHarness(t)
			r := &reminderFake{away: true}
			var relay []RelayPost
			h.d.deps.WaitReminders = WaitReminderDeps{
				Rows:         []string{"PR-Review"},
				LatestResume: func(string) (time.Time, error) { return time.Time{}, nil },
				Away:         func() (bool, error) { return r.away, nil },
				Interval:     func() (time.Duration, error) { return 30 * time.Minute, nil },
				Post: func(_ context.Context, line string) error {
					r.posts = append(r.posts, line)
					return nil
				},
				RelayPosts: func(since time.Time) ([]RelayPost, error) {
					var stored []RelayPost
					for _, post := range relay {
						if !post.At.Before(since) {
							stored = append(stored, post)
						}
					}
					return stored, nil
				},
			}
			// The first check sets the scan time, so the post comes after it.
			h.minutes(1)
			relay = append(relay, RelayPost{Subject: tt.post, At: h.clock.now()})
			tt.act(h, f)
			if diff := cmp.Diff(tt.want, r.posts); diff != "" {
				t.Errorf("reminders mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestKnockOffs_SlackReachWarning(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		opening    = "prime: lym chases the stalls of task under beam.autonomy and posts them to Slack, but "
		closing    = ", so the knock-offs lym posts reach no one on Slack; way forward: "
		check      = ", then check with `lym slack status`"
		buttonOff  = opening + "the slack button of this worktree's orch is off" + closing + "press the slack button on the orch's status bar" + check
		noOperator = opening + "no operator is configured for the relay to mention" + closing +
			"run `lym slack setup --operator <user-id>` from the operator's terminal" + check
	)

	tests := []struct {
		name  string
		level AutonomyLevel
		act   func(h *passHarness, s *knockOffFake)
		want  []string
	}{
		{
			name: "OneWarningPerEpisodeWithTheButtonOff", level: AutonomyHalts,
			act: func(h *passHarness, s *knockOffFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
				h.probeAfter(time.Minute)
			},
			want: []string{buttonOff},
		},
		{
			name: "NoOperatorConfiguredWarnsUnderFull", level: AutonomyFull,
			act: func(h *passHarness, s *knockOffFake) {
				s.reach.Operator = false
				h.probeAfter(time.Minute)
			},
			want: []string{noOperator},
		},
		{
			name: "TheCauseClearedAndReturnedWarnsAgain", level: AutonomyHalts,
			act: func(h *passHarness, s *knockOffFake) {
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
			name: "AutonomyTurnedOffAndOnWarnsAgain", level: AutonomyHalts,
			act: func(h *passHarness, s *knockOffFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
				s.level = AutonomyOff
				h.probeAfter(time.Minute)
				s.level = AutonomyHalts
				h.probeAfter(time.Minute)
			},
			want: []string{buttonOff, buttonOff},
		},
		{
			name: "APausedRunEndsNoEpisode", level: AutonomyHalts,
			act: func(h *passHarness, s *knockOffFake) {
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
			name: "AFailedLevelReadEndsNoEpisode", level: AutonomyHalts,
			act: func(h *passHarness, s *knockOffFake) {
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
			name: "AFailedWarningIsTriedOnTheNextProbeTick", level: AutonomyHalts,
			act: func(h *passHarness, s *knockOffFake) {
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
			act: func(h *passHarness, s *knockOffFake) {
				s.reach.ButtonOn = false
				h.probeAfter(time.Minute)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, _, s := newKnockOffHarness(t)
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
