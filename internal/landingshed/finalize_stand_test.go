// finalize_stand_test.go covers a run that can only land alone while other runs are queued:
// when it waits behind them, that it holds no lock meanwhile, and what ends the wait.

package landingshed

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestFinalize_WaitsBehindQueuedRunsBeforeItLandsAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// queued returns a fixture whose landing queue holds the run and the live run "other", both with no outcome.
	queued := func(t *testing.T) (*finalizeGateFixture, *landingqueue.Store) {
		t.Helper()
		fx := newFinalizeGateFixture(t)
		fx.fz.guard = newParentGuard(fx.deps)
		queue := &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
		for _, slug := range []string{"me", "other"} {
			if err := queue.Join(landingqueue.Entry{Slug: slug, TaskHead: "head", JoinedAt: gatherEpoch}); err != nil {
				t.Fatalf("Join(%s) = %v; want nil", slug, err)
			}
		}
		fx.fz.deps.Queue = queue
		fx.fz.deps.RecordsHead = func() (string, error) { return "records-head", nil }
		fx.fz.deps.MemberDeps = func(string) (Deps, error) {
			return Deps{TaskHead: func() (string, error) { return "head", nil }}, nil
		}
		return fx, queue
	}
	setOutcome := func(t *testing.T, queue *landingqueue.Store, slug string, outcome landingqueue.Outcome) {
		t.Helper()
		if err := queue.SetOutcome(slug, outcome, "c1"); err != nil {
			t.Errorf("SetOutcome(%s) = %v; want nil", slug, err)
		}
	}

	waits := []struct {
		name string
		// atSleep changes the queue during the wait's sleep of the given number, counted from 1.
		atSleep func(t *testing.T, queue *landingqueue.Store, sleep int)
		// want are the sleeps the run waits through before it lands.
		want []time.Duration
		// pauseCoversOnce makes a pause cover the run at the first read of it alone.
		pauseCoversOnce bool
	}{
		{
			name: "until the queued run landed",
			atSleep: func(t *testing.T, queue *landingqueue.Store, sleep int) {
				if sleep == 2 {
					setOutcome(t, queue, "other", landingqueue.OutcomeLanded)
				}
			},
			want: []time.Duration{5 * time.Second, 10 * time.Second},
		},
		{
			name: "and not for a run that joins meanwhile",
			atSleep: func(t *testing.T, queue *landingqueue.Store, _ int) {
				setOutcome(t, queue, "other", landingqueue.OutcomeLanded)
				if err := queue.Join(landingqueue.Entry{Slug: "late", TaskHead: "head", JoinedAt: gatherEpoch}); err != nil {
					t.Errorf("Join(late) = %v; want nil", err)
				}
			},
			want: []time.Duration{5 * time.Second},
		},
		{
			name: "again after a pause that covered it ended its wait",
			atSleep: func(t *testing.T, queue *landingqueue.Store, _ int) {
				setOutcome(t, queue, "other", landingqueue.OutcomeLanded)
			},
			want:            []time.Duration{5 * time.Second},
			pauseCoversOnce: true,
		},
		{
			name:    "until the lock stayed free too long",
			atSleep: func(*testing.T, *landingqueue.Store, int) {},
			want:    []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second},
		},
	}
	for _, tt := range waits {
		t.Run("a run with an unjudged fixer change waits "+tt.name, func(t *testing.T) {
			t.Parallel()
			fx, queue := queued(t)
			fx.head = "f1"
			fx.lineChange = fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a.go"}}
			fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Judged: "f1"})
			fx.scriptGate(verifytree.Result{Status: verifytree.StatusPassed})
			if tt.pauseCoversOnce {
				reads := 0
				fx.fz.deps.PullRequest.PauseCovered = func() (bool, error) {
					reads++
					return reads == 1, nil
				}
			}
			now := gatherEpoch
			var slept []time.Duration
			fx.fz.deps.Gather = GatherDeps{
				Now: func() time.Time { return now },
				Sleep: func(_ context.Context, d time.Duration) error {
					if _, held, err := fx.deps.Lock.Store.Read("main"); err != nil || held {
						t.Errorf("parent lock held during the wait = %v, %v; want it free for the queued run", held, err)
					}
					if len(fx.merger.calls) != 0 {
						t.Errorf("parent-side merges before the wait ended = %d; want none", len(fx.merger.calls))
					}
					slept = append(slept, d)
					now = now.Add(d)
					tt.atSleep(t, queue, len(slept))
					return nil
				},
			}

			outcome, ptr := fx.call(t)

			fx.requireLanded(t, outcome, ptr)
			if !slices.Equal(slept, tt.want) {
				t.Errorf("sleeps before the landing = %v; want %v", slept, tt.want)
			}
		})
	}

	stands := []struct {
		name    string
		landing prLanding
		action  queueAction
		// arrange, when set, changes the run or its queue before the decision.
		arrange func(t *testing.T, fx *finalizeGateFixture, queue *landingqueue.Store)
		held    bool
		want    bool
	}{
		{name: "a landing that merges a pull request", landing: prLanding{merge: true}, action: queueOff, want: true},
		{name: "a landing that drops a pull request", landing: prLanding{dropBeamRecord: true}, action: queueLead, want: true},
		{name: "a pull-request landing with no entry yet", landing: prLanding{merge: true}, action: queueOff, want: true, arrange: func(t *testing.T, _ *finalizeGateFixture, queue *landingqueue.Store) {
			if err := queue.Remove("me"); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a landing with neither a pull request nor a fixer change", action: queueLead},
		{name: "a run whose fixer change its pre-verify judged", action: queueAlone, arrange: func(t *testing.T, fx *finalizeGateFixture, _ *landingqueue.Store) {
			fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t1", Judged: fx.head})
			fx.fz.preVerified = preVerified{taskHead: fx.head, parentTip: testParentTip}
		}},
		{name: "a run that has waited behind queued runs before", landing: prLanding{merge: true}, action: queueOff, arrange: func(_ *testing.T, fx *finalizeGateFixture, _ *landingqueue.Store) {
			fx.fz.stand.stood = true
		}},
		{name: "a run whose work the parent holds", landing: prLanding{dropBeamRecord: true}, action: queueLead, held: true},
		{name: "a run beside one that lands alone too", landing: prLanding{merge: true}, action: queueOff, arrange: func(t *testing.T, _ *finalizeGateFixture, queue *landingqueue.Store) {
			setOutcome(t, queue, "other", landingqueue.OutcomeFailed)
		}},
	}
	for _, tt := range stands {
		t.Run("the lock is freed for queued runs only when due: "+tt.name, func(t *testing.T) {
			t.Parallel()
			fx, queue := queued(t)
			fx.fz.lockHeld = true
			if tt.arrange != nil {
				tt.arrange(t, fx, queue)
			}

			got, end := fx.fz.standBehindQueue(context.Background(), tt.action, tt.landing, tt.held)

			if end != nil || got != tt.want || fx.fz.lockHeld == tt.want {
				t.Fatalf("standBehindQueue() = %v, %+v with the lock held %v; want %v and the lock freed only then", got, end, fx.fz.lockHeld, tt.want)
			}
			entry, _, err := queue.Read("me")
			if err != nil {
				t.Fatal(err)
			}
			if failed := entry.Outcome == landingqueue.OutcomeFailed; failed != tt.want {
				t.Errorf("entry of the run has outcome %q; want the failed one only while it waits", entry.Outcome)
			}
		})
	}
}
