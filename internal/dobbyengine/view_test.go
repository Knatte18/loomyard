// view_test.go pins BuildView: the runs a dobby drives and the reasons each released task waits.

package dobbyengine

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBuildView(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	exited := now.Add(-5 * time.Minute)
	draft := "draft"

	tests := []struct {
		name   string
		mutate func(in *ViewInput)
		want   View
	}{
		{
			name: "AReleasedTaskWithNothingHoldingItIsReady",
			mutate: func(in *ViewInput) {
				in.Tasks = []TaskView{readyTask("a")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{{Slug: "a"}}},
		},
		{
			name: "EachEntryReasonIsListed",
			mutate: func(in *ViewInput) {
				deps, owned, paused, finished := readyTask("deps"), readyTask("owned"), readyTask("paused"), readyTask("finished")
				deps.PendingDependencies = []string{"x", "y"}
				owned.OwnedElsewhere = true
				finished.StartRefusal = "already completed"
				in.Tasks = []TaskView{deps, owned, paused, finished}
				in.Covers = func(slug string) bool { return slug == "paused" }
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{
				{Slug: "deps", Dependencies: []string{"x", "y"}},
				{Slug: "owned", OwnedElsewhere: true},
				{Slug: "paused", Paused: true},
				{Slug: "finished", StartRefusal: "already completed"},
			}},
		},
		{
			name: "ARefusedStartShowsItsTextAndTheNextTryUntilTheBackoffRunsOut",
			mutate: func(in *ViewInput) {
				in.Tasks = []TaskView{readyTask("backing"), readyTask("due"), readyTask("changed")}
				changed := in.Tasks[2]
				changed.Fingerprint = "changed-v2"
				in.Tasks[2] = changed
				in.Record.Starts = map[string]StartState{
					"backing": {Refusal: "pre-run refused", NextTry: now.Add(4 * time.Minute), EntryFingerprint: "backing-v1"},
					"due":     {Refusal: "pre-run refused", NextTry: now.Add(-time.Minute), EntryFingerprint: "due-v1"},
					"changed": {Refusal: "pre-run refused", NextTry: now.Add(4 * time.Minute), EntryFingerprint: "changed-v1"},
				}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{
				{Slug: "backing", Refusal: "pre-run refused", NextTry: now.Add(4 * time.Minute)},
				{Slug: "due", Refusal: "pre-run refused"},
				{Slug: "changed"},
			}},
		},
		{
			name: "MaxRunsHoldsBackTheTasksPastTheFreeSlotsInBoardOrder",
			mutate: func(in *ViewInput) {
				in.Runs = []RunView{runningRun("r")}
				held := readyTask("held")
				held.PendingDependencies = []string{"x"}
				in.Tasks = []TaskView{held, readyTask("first"), readyTask("second")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{{Slug: "r", State: runStateRunning, Producer: producerRunShed}}, Waiting: []WaitingTask{
				{Slug: "held", Dependencies: []string{"x"}},
				{Slug: "first"},
				{Slug: "second", AtMaxRuns: true},
			}},
		},
		{
			name: "ATaskThePlanAheadCheckAdmitsIsReadyNotHeldByItsDependencies",
			mutate: func(in *ViewInput) {
				in.Tasks = []TaskView{aheadTask("ahead", "x")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{{Slug: "ahead", Dependencies: []string{"x"}, PlanAhead: true}}},
		},
		{
			name: "RunsAheadOfTheirDependenciesAtMaxRunsHoldBackAPlanAheadStartButNotAPlainOne",
			mutate: func(in *ViewInput) {
				in.Runs = []RunView{parkedAheadRun("p1"), parkedAheadRun("p2")}
				in.Tasks = []TaskView{aheadTask("ahead", "x"), readyTask("plain")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{
				{Slug: "p1", State: runStateRunning, Producer: producerRunShed},
				{Slug: "p2", State: runStateRunning, Producer: producerRunShed},
			}, Waiting: []WaitingTask{
				{Slug: "ahead", Dependencies: []string{"x"}, PlanAhead: true, AtPlanAheadMax: true},
				{Slug: "plain"},
			}},
		},
		{
			name: "AnOpenFrontTaskStartingAheadIsStillHeldAtThePlanAheadBound",
			mutate: func(in *ViewInput) {
				front := aheadTask("fix", "x")
				front.Front = true
				in.Runs = []RunView{parkedAheadRun("p1"), parkedAheadRun("p2")}
				in.Tasks = []TaskView{front}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{
				{Slug: "p1", State: runStateRunning, Producer: producerRunShed},
				{Slug: "p2", State: runStateRunning, Producer: producerRunShed},
			}, Waiting: []WaitingTask{{Slug: "fix", Dependencies: []string{"x"}, PlanAhead: true, AtPlanAheadMax: true}}},
		},
		{
			name: "APlanAheadStartEarlierInTheQueueCountsTowardTheBound",
			mutate: func(in *ViewInput) {
				in.Runs = []RunView{parkedAheadRun("p1")}
				in.Tasks = []TaskView{aheadTask("a1", "x"), aheadTask("a2", "x")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{{Slug: "p1", State: runStateRunning, Producer: producerRunShed}}, Waiting: []WaitingTask{
				{Slug: "a1", Dependencies: []string{"x"}, PlanAhead: true},
				{Slug: "a2", Dependencies: []string{"x"}, PlanAhead: true, AtPlanAheadMax: true},
			}},
		},
		{
			name: "ATaskHeldAtThePlanAheadBoundTakesNoSlot",
			mutate: func(in *ViewInput) {
				marked := runningRun("marked")
				marked.AheadMarked = true
				in.Runs = []RunView{marked, parkedAheadRun("p1")}
				in.Tasks = []TaskView{aheadTask("ahead", "x"), readyTask("plain")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{
				{Slug: "marked", State: runStateRunning, Producer: producerRunShed},
				{Slug: "p1", State: runStateRunning, Producer: producerRunShed},
			}, Waiting: []WaitingTask{
				{Slug: "ahead", Dependencies: []string{"x"}, PlanAhead: true, AtPlanAheadMax: true},
				{Slug: "plain"},
			}},
		},
		{
			name: "ATaskWithAStartRefusalTakesNoMaxRunsSlot",
			mutate: func(in *ViewInput) {
				in.Config.MaxRuns = 1
				finished := readyTask("finished")
				finished.StartRefusal = "already completed"
				in.Tasks = []TaskView{finished, readyTask("ready")}
			},
			want: View{Alive: true, MaxRuns: 1, Runs: []ViewRun{}, Waiting: []WaitingTask{
				{Slug: "finished", StartRefusal: "already completed"},
				{Slug: "ready"},
			}},
		},
		{
			name: "MaxRunsZeroHoldsBackEveryTask",
			mutate: func(in *ViewInput) {
				in.Config.MaxRuns = 0
				in.Tasks = []TaskView{readyTask("a")}
			},
			want: View{Alive: true, Runs: []ViewRun{}, Waiting: []WaitingTask{{Slug: "a", AtMaxRuns: true}}},
		},
		{
			name: "RunsShowTheirRecordAndDoneOrOwnedElsewhereRunsTakeNoSlot",
			mutate: func(in *ViewInput) {
				done, flying, away := runningRun("done"), runningRun("flying"), runningRun("away")
				done.State = runStateDone
				flying.DriverLockHeld, flying.Producer = true, "Land"
				in.Runs = []RunView{flying, done, away}
				in.Record.Runs = map[string]RunState{
					"flying": {LastPassExit: exited, FailingPassError: "boom", FailingPassCount: 2},
					"away":   {OwnedElsewhere: true, FullPassOwed: true},
				}
				in.Tasks = []TaskView{readyTask("a")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{
				{Slug: "away", State: runStateRunning, Producer: producerRunShed, OwnedElsewhere: true, FullPassOwed: true},
				{Slug: "flying", State: runStateRunning, Producer: "Land", PassInFlight: true, LastPassExit: exited, FailingPassError: "boom", FailingPassCount: 2},
			}, Waiting: []WaitingTask{{Slug: "a"}}},
		},
		{
			name: "ADoneRunHoldingItsDriverLockStillTakesASlot",
			mutate: func(in *ViewInput) {
				finishing := runningRun("finishing")
				finishing.State, finishing.DriverLockHeld = runStateDone, true
				in.Runs = []RunView{runningRun("r"), finishing}
				in.Tasks = []TaskView{readyTask("a")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{{Slug: "r", State: runStateRunning, Producer: producerRunShed}}, Waiting: []WaitingTask{{Slug: "a", AtMaxRuns: true}}},
		},
		{
			name: "ACancelledRunIsNotListedAndTakesNoSlotWhileItsKeptPairShows",
			mutate: func(in *ViewInput) {
				in.Config.MaxRuns = 1
				kept := runningRun("kept")
				kept.State, kept.Producer, kept.Run = runStateCancelled, "PR-Review", runfsm.Cancelled
				kept.PairKept, kept.PairPresent, kept.KeptSince = true, true, exited
				in.Runs = []RunView{kept}
				in.Record.Runs = map[string]RunState{"kept": {FullPassOwed: true}}
				in.Tasks = []TaskView{readyTask("a")}
			},
			want: View{Alive: true, MaxRuns: 1, Runs: []ViewRun{}, Waiting: []WaitingTask{{Slug: "a"}}, Kept: []KeptPair{{Slug: "kept", Since: exited}}},
		},
		{
			name: "APawlRunWithoutItsHoldTakesNoSlotAndWithItTakesOne",
			mutate: func(in *ViewInput) {
				waiting, holding := runningRun("waiting"), runningRun("holding")
				waiting.WaitsOnOthers = true
				in.Runs = []RunView{waiting, holding}
				in.Tasks = []TaskView{readyTask("first"), readyTask("second")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{
				{Slug: "holding", State: runStateRunning, Producer: producerRunShed},
				{Slug: "waiting", State: runStateRunning, Producer: producerRunShed},
			}, Waiting: []WaitingTask{{Slug: "first"}, {Slug: "second", AtMaxRuns: true}}},
		},
		{
			name: "TheHubCapHoldsBackTheTasksPastTheSlotsTheHubLeavesFree",
			mutate: func(in *ViewInput) {
				in.Config.MaxRuns = 4
				in.Hub = &HubSlots{MaxRuns: 3, OtherRuns: 1}
				in.Runs = []RunView{runningRun("r")}
				in.Tasks = []TaskView{readyTask("first"), readyTask("second")}
			},
			want: View{Alive: true, MaxRuns: 4, HubMaxRuns: new(3), Runs: []ViewRun{{Slug: "r", State: runStateRunning, Producer: producerRunShed}}, Waiting: []WaitingTask{
				{Slug: "first"},
				{Slug: "second", AtHubMaxRuns: true},
			}},
		},
		{
			name: "AReviewIsNotHeldByFullRunCaps",
			mutate: func(in *ViewInput) {
				in.Config.MaxRuns = 1
				in.Hub = &HubSlots{MaxRuns: 1}
				in.Runs = []RunView{runningRun("r")}
				review := readyTask("review")
				review.Review = true
				in.Tasks = []TaskView{review, readyTask("ordinary")}
			},
			want: View{Alive: true, MaxRuns: 1, HubMaxRuns: new(1), Runs: []ViewRun{{Slug: "r", State: runStateRunning, Producer: producerRunShed}}, Waiting: []WaitingTask{
				{Slug: "review"},
				{Slug: "ordinary", AtMaxRuns: true, AtHubMaxRuns: true},
			}},
		},
		{
			name: "AnUnreadHubHoldsBackEveryTaskAwaitingATurn",
			mutate: func(in *ViewInput) {
				in.HubUnread = true
				in.Tasks = []TaskView{readyTask("a")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{{Slug: "a", HubUnread: true}}},
		},
		{
			name: "OnlyTasksReleasedToThisWorktreeWait",
			mutate: func(in *ViewInput) {
				other, drafted, project := readyTask("other"), readyTask("drafted"), readyTask("project")
				other.Parent = "beam"
				drafted.Status = &draft
				project.Kind = "project"
				in.Tasks = []TaskView{other, drafted, project}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{}},
		},
		{
			name: "ARunShowsItsRememberedLandNoticeRequest",
			mutate: func(in *ViewInput) {
				in.Runs = []RunView{runningRun("remembered"), runningRun("plain")}
				in.Record.LandNotices = map[string]LandNoticeState{"remembered": {Requested: true}, "plain": {}}
				in.Config.MaxRuns = 4
			},
			want: View{Alive: true, MaxRuns: 4, Runs: []ViewRun{
				{Slug: "plain", State: runStateRunning, Producer: producerRunShed},
				{Slug: "remembered", State: runStateRunning, Producer: producerRunShed, LandNotice: true},
			}, Waiting: []WaitingTask{}},
		},
		{
			name: "ATaskUnderAnOpenFrontTaskReadsFrontFirstAndNotReady",
			mutate: func(in *ViewInput) {
				running := "running · Run-Shed"
				front := TaskView{Slug: "fix", Kind: "task", Status: &running, Front: true}
				in.Tasks = []TaskView{front, readyTask("next")}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{{Slug: "next", FrontFirst: "fix"}}},
		},
		{
			name: "AnAdoptHoldReadsHeldByAndTakesNoMaxRunsSlot",
			mutate: func(in *ViewInput) {
				in.Config.MaxRuns = 1
				held := readyTask("held")
				held.HeldBy = "oslo"
				in.Tasks = []TaskView{held, readyTask("ready")}
			},
			want: View{Alive: true, MaxRuns: 1, Runs: []ViewRun{}, Waiting: []WaitingTask{
				{Slug: "held", HeldBy: "oslo"},
				{Slug: "ready"},
			}},
		},
		{
			name: "AReadyHoldInTheRecordHoldsEveryWaitingTaskAndTakesNoSlot",
			mutate: func(in *ViewInput) {
				in.Config.MaxRuns = 1
				in.Record.ReadyHold = &ReadyHoldState{}
				in.Tasks = []TaskView{readyTask("first"), readyTask("second")}
			},
			want: View{Alive: true, MaxRuns: 1, Runs: []ViewRun{}, Waiting: []WaitingTask{
				{Slug: "first", ReadyHold: true},
				{Slug: "second", ReadyHold: true},
			}},
		},
		{
			name: "ATaskWaitingForAccountRoomIsNotReadyAndTakesNoSlot",
			mutate: func(in *ViewInput) {
				in.Config.MaxRuns = 1
				in.Record.Starts = map[string]StartState{
					"held": {EntryFingerprint: "held-v1", AccountWait: &AccountWait{Account: "A [1]", Forecast: "5h 82%, 7d 60%"}},
				}
				in.Tasks = []TaskView{readyTask("held"), readyTask("ready")}
			},
			want: View{Alive: true, MaxRuns: 1, Runs: []ViewRun{}, Waiting: []WaitingTask{
				{Slug: "held", AccountWait: &AccountWait{Account: "A [1]", Forecast: "5h 82%, 7d 60%"}},
				{Slug: "ready"},
			}},
		},
		{
			name: "ACatchUpWaitInTheRecordShowsInTheView",
			mutate: func(in *ViewInput) {
				in.Record.CatchUp = &CatchUpWait{Reason: CatchUpWaitOrigin, Detail: "fetch failed", At: now}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{}, CatchUp: &CatchUpWait{Reason: CatchUpWaitOrigin, Detail: "fetch failed", At: now}},
		},
		{
			name: "ARunCarriesTheOwedPushOrCodeTipItsVerdictWaitsOn",
			mutate: func(in *ViewInput) {
				push, tip, other := runningRun("push"), runningRun("tip"), runningRun("other")
				push.Verdict = runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonPushOwed, PushOwedError: "dial tcp: i/o timeout"}
				tip.Verdict = runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonCodeTip, CodeTip: "0123abcd", CodeTipMachine: "oslo"}
				// A verdict that waits on anything else carries neither, whatever push error it copied.
				other.Verdict = runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonPaused, PushOwedError: "stale"}
				in.Runs = []RunView{push, tip, other}
			},
			want: View{Alive: true, MaxRuns: 2, Runs: []ViewRun{
				{Slug: "other", State: runStateRunning, Producer: producerRunShed},
				{Slug: "push", State: runStateRunning, Producer: producerRunShed, PushOwed: true, PushOwedError: "dial tcp: i/o timeout"},
				{Slug: "tip", State: runStateRunning, Producer: producerRunShed, CodeTipOwed: "0123abcd", CodeTipMachine: "oslo"},
			}, Waiting: []WaitingTask{}},
		},
		{
			name: "AStartingTaskShowsSoAndTakesItsSlotUntilItsRunIsListed",
			mutate: func(in *ViewInput) {
				claim := "running · " + producerWorktreeCreate
				claimed, begun := readyTask("claimed"), readyTask("begun")
				claimed.Status, claimed.Parent = &claim, ""
				begun.Status, begun.Parent = &claim, ""
				in.Config.MaxRuns = 3
				in.Runs = []RunView{runningRun("begun")}
				in.Tasks = []TaskView{begun, readyTask("next"), readyTask("last"), claimed}
				in.Record.Starts = map[string]StartState{"claimed": {Starting: true}, "begun": {Starting: true}}
			},
			want: View{Alive: true, MaxRuns: 3, Runs: []ViewRun{{Slug: "begun", State: runStateRunning, Producer: producerRunShed}}, Waiting: []WaitingTask{
				{Slug: "next"},
				{Slug: "last", AtMaxRuns: true},
				{Slug: "claimed", Starting: true},
			}},
		},
		{
			name: "ADeadDobbyReadsNotAliveAndStartsNothing",
			mutate: func(in *ViewInput) {
				in.Alive = false
				in.Tasks = []TaskView{readyTask("a")}
				in.Record.Starts = map[string]StartState{"a": {Starting: true}}
			},
			want: View{MaxRuns: 2, Runs: []ViewRun{}, Waiting: []WaitingTask{{Slug: "a"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := ViewInput{
				Worktree: "prime", Alive: true, Config: Config{MaxRuns: 2},
				Covers: func(string) bool { return false }, Now: now,
			}
			tt.mutate(&in)
			got := BuildView(in)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("BuildView() mismatch (-want +got):\n%s", diff)
			}
			for _, waiting := range got.Waiting {
				if waiting.AccountWait != nil && waiting.Ready() {
					t.Errorf("Ready() of %q = true; want false while it waits for account room", waiting.Slug)
				}
				if (waiting.AtHubMaxRuns || waiting.HubUnread) && waiting.Ready() {
					t.Errorf("Ready() of %q = true; want false while the hub holds it", waiting.Slug)
				}
				if waiting.PlanAhead && waiting.Ready() == waiting.AtPlanAheadMax {
					t.Errorf("Ready() of %q = %v; want it ready unless the plan-ahead bound holds it", waiting.Slug, waiting.Ready())
				}
			}
		})
	}
}
