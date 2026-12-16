// prepush_test.go pins the pre-push check's verdicts over stub seams.
// It covers when a push goes, stops or goes to rescue branches, and whether it pauses;
// the notices it posts, the skip condition, and how a stop reaches the seams it guards.

package loomcli

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPrePushCheckGuard asserts each origin verdict maps to a push or a stop, with the right pause and notice.
// The pusher's check pushes the tips origin cannot take to rescue branches instead, pausing nothing.
// On any other stop but another machine's ownership it pauses the run and lets the push go.
func TestPrePushCheckGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "task"
	ownNamed := func(name string, state fabriclayout.BranchState, moved bool) fabriclayout.BranchOutcome {
		return fabriclayout.BranchOutcome{Branch: name, Repo: fabriclayout.RepoCode, Slug: slug, State: state, Moved: moved}
	}
	own := func(state fabriclayout.BranchState, moved bool) fabriclayout.BranchOutcome {
		return ownNamed(slug, state, moved)
	}
	parent := func(state fabriclayout.BranchState) fabriclayout.BranchOutcome {
		return fabriclayout.BranchOutcome{Branch: "main", Repo: fabriclayout.RepoCode, Prime: true, State: state}
	}
	boltMain := fabriclayout.BranchOutcome{Branch: "main", Repo: fabriclayout.RepoBolt, State: fabriclayout.BranchFastForward, Moved: true}
	entry := func(state fabriclayout.EntryState) fabriclayout.EntryOutcome {
		return fabriclayout.EntryOutcome{Slug: slug, State: state}
	}
	diverged := fabriclayout.OriginReport{
		Branches: []fabriclayout.BranchOutcome{
			{Branch: slug, Repo: fabriclayout.RepoCode, Slug: slug, State: fabriclayout.BranchDiverged, WayForward: "merge origin's task"},
			parent(fabriclayout.BranchLevel),
		},
		Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "commit the dirty work"}},
	}
	codeRescue := fabriclayout.Rescue{Repo: fabriclayout.RepoCode, Branch: slug, Name: "rescue/task/20261207T101500Z"}
	recordsRescue := fabriclayout.Rescue{Repo: fabriclayout.RepoRecords, Branch: "task-records", Name: "rescue/task-records/20261207T101500Z"}
	const rescueAlarm = "; this machine's %s is kept on origin's rescue branch %s, pushed again on each attempt until that is settled; the run is not paused"
	tests := []struct {
		name         string
		skip         bool
		skipErr      error
		report       fabriclayout.OriginReport
		reconcileErr error
		parentErr    error
		landed       bool
		landedErr    error
		pauseErr     error
		// alreadyPaused makes the pause seam pause nothing, as under a pause that covers the run.
		alreadyPaused bool
		notifyErr     error
		repeat        bool
		// pusher builds the pusher's check, whose rescue seam answers rescued and rescueErr.
		pusher      bool
		rescued     []rescued
		rescueErr   error
		wantStop    bool
		wantOwed    bool
		wantCalls   []string
		wantNotices []string
	}{
		{name: "Skipped", skip: true},
		{name: "SkipUnreadable", skipErr: errors.New("status locked")},
		{name: "ReconcileFails", reconcileErr: errors.New("ls-remote refused"), wantCalls: []string{"reconcile"}},
		{name: "Unreachable", report: fabriclayout.OriginReport{Unreachable: true}, wantCalls: []string{"reconcile"}},
		{
			name:      "ActiveNothingMoved",
			report:    fabriclayout.OriginReport{Branches: []fabriclayout.BranchOutcome{own(fabriclayout.BranchAhead, false)}, Entries: []fabriclayout.EntryOutcome{entry(fabriclayout.EntryActive)}},
			wantCalls: []string{"reconcile"},
		},
		{
			name: "ActiveOwnBranchMoved",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{own(fabriclayout.BranchLevel, true), boltMain},
				Entries:  []fabriclayout.EntryOutcome{entry(fabriclayout.EntryActive)},
			},
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: origin moved task; the run took the new tips before its push"},
		},
		{
			name: "ActiveSeveralOwnBranchesMoved",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{own(fabriclayout.BranchLevel, true), ownNamed("task-records", fabriclayout.BranchAhead, true)},
				Entries:  []fabriclayout.EntryOutcome{entry(fabriclayout.EntryActive)},
			},
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: origin moved task, task-records; the run took the new tips before its push"},
		},
		{
			name: "ActiveParentBranchFastForward",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{parent(fabriclayout.BranchFastForward)},
				Entries:  []fabriclayout.EntryOutcome{entry(fabriclayout.EntryActive)},
			},
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: origin moved the parent branch main (fast_forward) past this machine's tip"},
		},
		{
			name: "ActiveParentBranchDiverged",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{parent(fabriclayout.BranchDiverged)},
				Entries:  []fabriclayout.EntryOutcome{entry(fabriclayout.EntryActive)},
			},
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: origin moved the parent branch main (diverged) past this machine's tip"},
		},
		{
			name: "ActiveParentBranchLevelAndBoltBranchOfTheSameNameMoved",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{parent(fabriclayout.BranchLevel), boltMain},
				Entries:  []fabriclayout.EntryOutcome{entry(fabriclayout.EntryActive)},
			},
			wantCalls: []string{"reconcile"},
		},
		{
			name: "ActiveParentBranchUnreadable",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{parent(fabriclayout.BranchFastForward)},
				Entries:  []fabriclayout.EntryOutcome{entry(fabriclayout.EntryActive)},
			},
			parentErr: errors.New("no origin record"),
			wantCalls: []string{"reconcile"},
		},
		{
			name: "ActiveParentBranchNoticePostedOncePerTip",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{parent(fabriclayout.BranchFastForward)},
				Entries:  []fabriclayout.EntryOutcome{entry(fabriclayout.EntryActive)},
			},
			repeat:      true,
			wantCalls:   []string{"reconcile", "reconcile"},
			wantNotices: []string{"task: origin moved the parent branch main (fast_forward) past this machine's tip"},
		},
		{
			name: "StoppedLeavesOutAParentBranchOriginDidNotMove",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{own(fabriclayout.BranchDiverged, false), parent(fabriclayout.BranchLive)},
				Entries:  []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "merge origin's task"}},
			},
			wantStop:    true,
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: stopped before its push: origin moved task (diverged): merge origin's task"},
		},
		{
			name:        "NoticePostFails",
			report:      fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryOwnedElsewhere, Owner: "neve"}}},
			notifyErr:   errors.New("no orch"),
			wantStop:    true,
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: stopped before its push: the run is owned by machine \"neve\"; take it over with `lym adopt task` from this machine's prime"},
		},
		{
			name:      "EntryOfAnotherSlug",
			report:    fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "other", State: fabriclayout.EntryStopped, WayForward: "lym fabric pull"}}},
			wantCalls: []string{"reconcile"},
		},
		{
			name:        "OwnedElsewhere",
			report:      fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryOwnedElsewhere, Owner: "neve", AdoptSubject: "beam"}}},
			wantStop:    true,
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: stopped before its push: the run is owned by machine \"neve\"; take it over with `lym adopt beam` from this machine's prime"},
		},
		{
			name:        "OwnedElsewhereNoSubject",
			report:      fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryOwnedElsewhere, Owner: "neve"}}},
			wantStop:    true,
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: stopped before its push: the run is owned by machine \"neve\"; take it over with `lym adopt task` from this machine's prime"},
		},
		{
			name: "StoppedOwnBranch",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{own(fabriclayout.BranchDiverged, false)},
				Entries:  []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "merge origin's task"}},
			},
			wantStop:    true,
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: stopped before its push: origin moved task (diverged): merge origin's task"},
		},
		{
			name: "StoppedNamesOnlyTheStoppingOwnBranch",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{
					ownNamed("task-level", fabriclayout.BranchLevel, false),
					own(fabriclayout.BranchDiverged, false),
					ownNamed("task-ahead", fabriclayout.BranchAhead, false),
				},
				Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "merge origin's task"}},
			},
			wantStop:    true,
			wantCalls:   []string{"reconcile"},
			wantNotices: []string{"task: stopped before its push: origin moved task (diverged): merge origin's task"},
		},
		{
			name: "StoppedNamesTheParentBranch",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{own(fabriclayout.BranchLevel, false), parent(fabriclayout.BranchDiverged)},
				Entries:  []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "merge origin's main"}},
			},
			wantStop:    true,
			wantCalls:   []string{"reconcile", "pause"},
			wantNotices: []string{"task: paused before its push: origin moved main (diverged): merge origin's main; then `lym tender resume task`"},
		},
		{
			name:        "StoppedSharedBranch",
			report:      fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "lym fabric pull"}}},
			wantStop:    true,
			wantCalls:   []string{"reconcile", "pause"},
			wantNotices: []string{"task: paused before its push: origin moved a branch every run shares: lym fabric pull; then `lym tender resume task`"},
		},
		{
			name: "StoppedSharedBranchBesideOwnNeedsReplay",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{ownNamed("task-records", fabriclayout.BranchNeedsReplay, false)},
				Entries:  []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "lym fabric pull"}},
			},
			wantStop:    true,
			wantCalls:   []string{"reconcile", "pause"},
			wantNotices: []string{"task: paused before its push: origin moved a branch every run shares: lym fabric pull; then `lym tender resume task`"},
		},
		{
			name: "StoppedSharedBranchBesideOwnBusyRecords",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{{Branch: "task-records", Repo: fabriclayout.RepoRecords, Slug: slug, State: fabriclayout.BranchBusy}},
				Entries:  []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "lym fabric pull"}},
			},
			wantStop:    true,
			wantCalls:   []string{"reconcile", "pause"},
			wantNotices: []string{"task: paused before its push: origin moved a branch every run shares: lym fabric pull; then `lym tender resume task`"},
		},
		{
			name:      "EndedAfterOwnLanding",
			report:    fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryEnded, How: "done"}}},
			landed:    true,
			wantCalls: []string{"reconcile", "landed"},
		},
		{
			name:        "EndedElsewhere",
			report:      fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryEnded, How: "removed"}}},
			wantStop:    true,
			wantCalls:   []string{"reconcile", "landed"},
			wantNotices: []string{"task: stopped before its push: origin shows the run removed; `lym cleanup --apply` from the prime removes its pair"},
		},
		{
			name:      "EndedWithUnreadableLanding",
			report:    fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryEnded, How: "removed"}}},
			landedErr: errors.New("prime unreadable"),
			wantCalls: []string{"reconcile", "landed"},
		},
		{
			name:        "PusherRescuesADivergedOwnBranchAndPausesNothing",
			report:      diverged,
			pusher:      true,
			rescued:     []rescued{{Rescue: codeRescue, opened: true}},
			wantOwed:    true,
			wantCalls:   []string{"reconcile", "rescue code records"},
			wantNotices: []string{"task: origin moved task (diverged): merge origin's task" + fmt.Sprintf(rescueAlarm, "task", codeRescue.Name)},
		},
		{
			name:      "PusherKeepsAnOpenRescueBranchCurrentQuietly",
			report:    diverged,
			pusher:    true,
			rescued:   []rescued{{Rescue: codeRescue}},
			wantOwed:  true,
			wantCalls: []string{"reconcile", "rescue code records"},
		},
		{
			name:      "PusherRescueThatKeepsFailingIsOwedAndAlarmsOnce",
			report:    diverged,
			pusher:    true,
			rescueErr: errors.New("origin refused"),
			repeat:    true,
			wantOwed:  true,
			wantCalls: []string{"reconcile", "rescue code records", "reconcile", "rescue code records"},
			wantNotices: []string{
				"task: origin moved task (diverged): merge origin's task; the rescue failed (origin refused), and the pusher tries it again on each attempt; the run is not paused",
			},
		},
		{
			name:      "PusherRescueThatIsDeferredAlarmsNoOne",
			report:    diverged,
			pusher:    true,
			rescueErr: fmt.Errorf("%w: origin unreachable", fabricengine.ErrRescueDeferred),
			wantOwed:  true,
			wantCalls: []string{"reconcile", "rescue code records"},
		},
		{
			name:      "PusherRescuesBothSidesOfARunOriginEnded",
			report:    fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryEnded, How: "removed"}}},
			pusher:    true,
			rescued:   []rescued{{Rescue: codeRescue, opened: true}, {Rescue: recordsRescue, opened: true}},
			wantOwed:  true,
			wantCalls: []string{"reconcile", "landed", "rescue code records"},
			wantNotices: []string{
				"task: origin shows the run removed; `lym cleanup --apply` from the prime removes its pair" + fmt.Sprintf(rescueAlarm, "task", codeRescue.Name),
				"task: origin shows the run removed; `lym cleanup --apply` from the prime removes its pair" + fmt.Sprintf(rescueAlarm, "task-records", recordsRescue.Name),
			},
		},
		{
			name: "PusherPausesOnAParentStopAndLetsThePushGo",
			report: fabriclayout.OriginReport{
				Branches: []fabriclayout.BranchOutcome{own(fabriclayout.BranchAhead, false), parent(fabriclayout.BranchDiverged)},
				Entries:  []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "merge origin's main"}},
			},
			pusher:      true,
			wantCalls:   []string{"reconcile", "pause"},
			wantNotices: []string{"task: paused, its push goes on: origin moved main (diverged): merge origin's main; then `lym tender resume task`"},
		},
		{
			name:          "PusherOnAnAlreadyPausedRunPostsNothing",
			report:        fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "lym fabric pull"}}},
			pusher:        true,
			alreadyPaused: true,
			wantCalls:     []string{"reconcile", "pause"},
		},
		{
			name:          "AlreadyPaused",
			report:        fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "lym fabric pull"}}},
			alreadyPaused: true,
			wantStop:      true,
			wantCalls:     []string{"reconcile", "pause"},
			wantNotices:   []string{"task: stopped before its push, already paused: origin moved a branch every run shares: lym fabric pull; then `lym tender resume task`"},
		},
		{
			name:        "PauseFails",
			report:      fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: slug, State: fabriclayout.EntryStopped, WayForward: "lym fabric pull"}}},
			pauseErr:    errors.New("record locked"),
			wantStop:    true,
			wantCalls:   []string{"reconcile", "pause"},
			wantNotices: []string{"task: paused before its push: origin moved a branch every run shares: lym fabric pull; then `lym tender resume task`; the pause failed (record locked), so the run's next push stops again"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls, notices []string
			announced := map[string]bool{}
			check := prePushCheck{
				slug: slug,
				skip: func() (bool, error) { return tt.skip, tt.skipErr },
				reconcile: func() (fabriclayout.OriginReport, error) {
					calls = append(calls, "reconcile")
					return tt.report, tt.reconcileErr
				},
				parentBranch: func() (string, error) { return "main", tt.parentErr },
				parentNoticed: func(key string) bool {
					seen := announced[key]
					announced[key] = true
					return seen
				},
				landed: func() (bool, error) {
					calls = append(calls, "landed")
					return tt.landed, tt.landedErr
				},
				pause: func(string) (bool, error) {
					calls = append(calls, "pause")
					return !tt.alreadyPaused && tt.pauseErr == nil, tt.pauseErr
				},
				notify: func(line string) error {
					notices = append(notices, line)
					return tt.notifyErr
				},
			}
			if tt.pusher {
				check.rescueFailureNoticed = check.parentNoticed
				check.rescue = func(repos []string) ([]rescued, error) {
					calls = append(calls, "rescue "+strings.Join(repos, " "))
					return tt.rescued, tt.rescueErr
				}
			}

			err := check.guard()
			if tt.repeat {
				err = check.guard()
			}

			if got := errors.Is(err, errPushStopped); got != tt.wantStop {
				t.Errorf("guard() = %v; want stopped %t", err, tt.wantStop)
			}
			if got := errors.Is(err, runpusher.ErrRescueOwed); got != tt.wantOwed {
				t.Errorf("guard() = %v; want owed for its rescue %t", err, tt.wantOwed)
			}
			if !tt.wantStop && !tt.wantOwed && err != nil {
				t.Errorf("guard() = %v; want nil", err)
			}
			if !reflect.DeepEqual(calls, tt.wantCalls) {
				t.Errorf("calls = %q; want %q", calls, tt.wantCalls)
			}
			if !reflect.DeepEqual(notices, tt.wantNotices) {
				t.Errorf("notices = %q; want %q", notices, tt.wantNotices)
			}
		})
	}
}

// TestAnnouncedBefore asserts a key is announced once: the first call records it and reads as new;
// a repeat reads as announced, and a different key reads as new again.
func TestAnnouncedBefore(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), "scratch", "parent-notice")
	steps := []struct {
		key  string
		want bool
	}{
		{"main fast_forward abc", false},
		{"main fast_forward abc", true},
		{"main fast_forward def", false},
		{"main fast_forward def", true},
	}

	for _, step := range steps {
		if got := announcedBefore(path, step.key); got != step.want {
			t.Errorf("announcedBefore(%q) = %t; want %t", step.key, got, step.want)
		}
	}
}

// TestSkipsCheck asserts which runs keep the pre-push check off:
// pushes or git off, the prime, a run a pause covers, and a run at Finalize; the other runs do not.
func TestSkipsCheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name             string
		opts             fabricengine.SyncOptions
		prime            bool
		primeErr         error
		paused           bool
		producer         string
		runState         shedengine.State
		producerErr      error
		want             bool
		wantErr          bool
		wantProducerRead bool
	}{
		{name: "PushesOff", opts: fabricengine.SyncOptions{SkipPush: true}, want: true},
		{name: "GitOff", opts: fabricengine.SyncOptions{SkipGit: true}, want: true},
		{name: "Prime", prime: true, want: true},
		{name: "PrimeUnreadable", primeErr: errors.New("no hub"), wantErr: true},
		{name: "PauseCoversTheRun", paused: true, want: true},
		{name: "AtFinalize", producer: loomshed.NameFinalize, runState: shedengine.StateRunning, want: true, wantProducerRead: true},
		{name: "DoneAtFinalize", producer: loomshed.NameFinalize, runState: shedengine.StateDone, wantProducerRead: true},
		{name: "AtAnotherProducer", producer: "Code-Review", wantProducerRead: true},
		{name: "NoStatusFile", wantProducerRead: true},
		{name: "StatusUnreadable", producerErr: errors.New("status locked"), wantErr: true, wantProducerRead: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			producerRead := false

			got, err := skipsCheck(
				tt.opts,
				func() (bool, error) { return tt.prime, tt.primeErr },
				func() bool { return tt.paused },
				func() (string, shedengine.State, error) {
					producerRead = true
					return tt.producer, tt.runState, tt.producerErr
				},
			)

			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("skipsCheck() = %t, %v; want %t, error %t", got, err, tt.want, tt.wantErr)
			}
			if producerRead != tt.wantProducerRead {
				t.Errorf("the status was read = %t; want %t", producerRead, tt.wantProducerRead)
			}
		})
	}
}

// stoppingPrePushCheck returns a check that stops every push: its run's entry is owned by another machine.
func stoppingPrePushCheck() prePushCheck {
	return prePushCheck{
		slug: "task",
		skip: func() (bool, error) { return false, nil },
		reconcile: func() (fabriclayout.OriginReport, error) {
			return fabriclayout.OriginReport{Entries: []fabriclayout.EntryOutcome{{Slug: "task", State: fabriclayout.EntryOwnedElsewhere, Owner: "neve"}}}, nil
		},
		notify: func(string) error { return nil },
	}
}

// TestPrePushCheckWiredIntoDeps asserts the PR-Review row runs behind its check:
// a stopping check stops PushTask with its error, and it does not reach git.
func TestPrePushCheckWiredIntoDeps(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	location := &lymcwd.Location{RepoName: "repo", HubPath: t.TempDir(), WorktreeName: "task", AnchorRel: "."}

	pullRequest := pullRequestDepsGuardedBy(stoppingPrePushCheck(), location, "main", false, &shuttleengine.Runner{})
	if err := pullRequest.PushTask(); !errors.Is(err, errPushStopped) {
		t.Errorf("PushTask() error = %v; want it to wrap errPushStopped", err)
	}
}

// TestPrePushCheckGuardedSeams asserts a stop reaches the commit and push seams it guards as documented;
// a passing check runs each seam and returns its result.
func TestPrePushCheckGuardedSeams(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	passing := prePushCheck{slug: "task", skip: func() (bool, error) { return true, nil }}
	stopping := stoppingPrePushCheck()
	boom := errors.New("boom")
	seams := map[string]func(check prePushCheck, call func() error) error{
		"Commit": func(check prePushCheck, call func() error) error {
			_, err := check.guardedCommit(func(string) (bool, error) { return true, call() })("message")
			return err
		},
		"Push": func(check prePushCheck, call func() error) error { return check.guardedPush(call)() },
	}
	tests := []struct {
		seam        string
		wantStopErr bool
	}{
		{seam: "Commit", wantStopErr: true},
		{seam: "Push", wantStopErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.seam+"_StoppedCheck", func(t *testing.T) {
			t.Parallel()
			calls := 0

			err := seams[tt.seam](stopping, func() error { calls++; return boom })

			if got := errors.Is(err, errPushStopped); got != tt.wantStopErr || (!tt.wantStopErr && err != nil) {
				t.Errorf("%s with a stopped check = %v; want stop error %t", tt.seam, err, tt.wantStopErr)
			}
			if calls != 0 {
				t.Errorf("%s ran its work %d times after a stop; want 0", tt.seam, calls)
			}
		})
		t.Run(tt.seam+"_PassingCheck", func(t *testing.T) {
			t.Parallel()
			calls := 0

			err := seams[tt.seam](passing, func() error { calls++; return boom })

			if !errors.Is(err, boom) {
				t.Errorf("%s with a passing check = %v; want the work's error", tt.seam, err)
			}
			if calls != 1 {
				t.Errorf("%s ran its work %d times; want 1", tt.seam, calls)
			}
		})
	}
}
