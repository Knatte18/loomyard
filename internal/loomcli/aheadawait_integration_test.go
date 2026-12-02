// aheadawait_integration_test.go drives the Ahead-Await and Dependency-Await rows on a hub with a bare origin.
// The rows are built by their registry entry over the real wiring, and the hub is forged by hubforge.
// It covers the park mark in the records checkout and the board's pending dependencies and plan-ahead mark.
// It covers the parent merge with its merge record, and the branch point a drift capture is admitted on.
// It also drives the goto guard that refuses Ahead-Check once the code branch holds a commit of its own.
// It drives Dependency-Await's drift re-capture after the merge, as far as Drift-Await counting it.
// It drives the goto of a parked run and the start of a --resume-parked pass, driven by the dobby or not.
// This package's own testmain_test.go arms the hermetic git test environment for the whole binary,
// so this file adds no TestMain.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// awaitDependency is the slug of the board entry the run depends on.
const awaitDependency = "dependency"

// awaitHub is a hub whose prime branch is on origin, with the template pair as the run that depends on awaitDependency.
type awaitHub struct {
	t            *testing.T
	h            *hubforge.Hub
	location     *lymcwd.Location
	board        *boardengine.Board
	parentBranch string
	taskBranch   string
}

// newAwaitHub forges the hub, pushes the prime branch to origin and seeds the run's and the dependency's board entries.
// It also writes and commits the run's status file, which a running run always holds.
// The dependency's run is past its plan's approval, and the run's entry carries it as its plan-ahead mark.
func newAwaitHub(t *testing.T) *awaitHub {
	t.Helper()
	h := hubforge.CopyHub(t, pairHubShape)
	gitkit.Git(t, h.PrimeWorktree(), "push", "-q", "-u", "origin", "HEAD")
	location, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree() error = %v", err)
	}
	boardConfig, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	boardConfig.Path = h.BoardDir()
	board := boardengine.New(boardConfig)
	for _, entry := range []struct {
		slug, status string
		depends      []string
	}{
		{awaitDependency, "running · Weave", nil},
		{hubforge.TemplatePairSlug, "running · Ahead-Await", []string{awaitDependency}},
	} {
		payload := map[string]any{"slug": entry.slug, "title": "Title of " + entry.slug, "kind": "task", "labels": []string{"bug"}, "recipe": shedrun.RecipeJacquard}
		if entry.depends != nil {
			payload["depends_on"] = entry.depends
		}
		if _, err := board.UpsertTask(payload); err != nil {
			t.Fatalf("seed board task %q: %v", entry.slug, err)
		}
		if err := board.SetRunStatus(entry.slug, entry.status); err != nil {
			t.Fatalf("set run status of %q: %v", entry.slug, err)
		}
	}
	if err := board.SetAheadOf(hubforge.TemplatePairSlug, []string{awaitDependency}); err != nil {
		t.Fatalf("set the run's plan-ahead mark: %v", err)
	}
	status := shedengine.Status{CurrentProducer: loomshed.NameAheadAwait, State: shedengine.StateRunning}
	if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID), status); err != nil {
		t.Fatalf("write the run's status file: %v", err)
	}
	if _, _, err := commitRunStatus(location, hubforge.TemplatePairSlug); err != nil {
		t.Fatalf("commit the run's status file: %v", err)
	}
	return &awaitHub{
		t:            t,
		h:            h,
		location:     location,
		board:        board,
		parentBranch: gitkit.CurrentBranch(t, h.PrimeWorktree()),
		taskBranch:   gitkit.CurrentBranch(t, h.PairCodeWorktree(hubforge.TemplatePairSlug)),
	}
}

// row builds the named row in phase through the DependencyAwait registry entry, over the run's real deps.
func (a *awaitHub) row(name, phase string) shedengine.ShedProducer {
	a.t.Helper()
	construct, err := shedrecipe.Lookup("DependencyAwait")
	if err != nil {
		a.t.Fatalf("shedrecipe.Lookup() error = %v", err)
	}
	env := shedrecipe.Env{Landing: a.landing(), DependencyAwait: dependencyAwaitDeps(a.location, shedrun.SelfRunID)}
	producer, err := construct(shedrecipe.RowIdentity{Name: name}, shedrecipe.Config{"phase": phase}, env)
	if err != nil {
		a.t.Fatalf("build %s: %v", name, err)
	}
	return producer
}

// landing returns the run's real landing deps.
func (a *awaitHub) landing() landingshed.Deps {
	return landingDeps(a.location, shedrun.RecipeJacquard, hubgeom.WebsterGeometry(a.location), a.taskBranch, a.parentBranch,
		false, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, nil, planVerifySource(a.location),
		parentLockDeps(a.location, shedrun.SelfRunID, "", ""))
}

// call runs one pass of producer.
func (a *awaitHub) call(producer shedengine.ShedProducer) (shedengine.Outcome, shedengine.OutputPointer) {
	a.t.Helper()
	outcome, pointer, err := producer.Call(context.Background())
	if err != nil {
		a.t.Fatalf("Call() error = %v", err)
	}
	return outcome, pointer
}

// seedRecord writes a plan-ahead record holding verdict over the dependency.
func (a *awaitHub) seedRecord(verdict string) {
	a.t.Helper()
	err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location), func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
		return loomshed.PlanAheadRecord{Verdict: verdict, Dependencies: []loomshed.PlanAheadDependency{{Slug: awaitDependency}}}, nil
	})
	if err != nil {
		a.t.Fatalf("seed the plan-ahead record: %v", err)
	}
}

// record reads the working plan-ahead record.
func (a *awaitHub) record() loomshed.PlanAheadRecord {
	a.t.Helper()
	record, _, err := loomshed.ReadPlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location))
	if err != nil {
		a.t.Fatalf("ReadPlanAhead() error = %v", err)
	}
	return record
}

// land marks the dependency done on the board.
func (a *awaitHub) land() {
	a.t.Helper()
	done := boardengine.StatusDone
	if err := a.board.SetStatus(awaitDependency, &done); err != nil {
		a.t.Fatalf("land the dependency: %v", err)
	}
}

// aheadOf returns the run's board entry's plan-ahead mark.
func (a *awaitHub) aheadOf() []string {
	a.t.Helper()
	task, found, err := a.board.GetTask(hubforge.TemplatePairSlug)
	if err != nil || !found {
		a.t.Fatalf("GetTask() = %v, %v", found, err)
	}
	return task.AheadOf
}

// recordsHead returns the head of the run's records checkout.
func (a *awaitHub) recordsHead() string {
	a.t.Helper()
	return gitkit.RevParse(a.t, fabricengine.RecordsWorktree(a.location), "HEAD")
}

// taskHead returns the head of the run's code checkout.
func (a *awaitHub) taskHead() string {
	a.t.Helper()
	return gitkit.RevParse(a.t, a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "HEAD")
}

// mergeRecordPath is the run's merge record.
func (a *awaitHub) mergeRecordPath() string {
	return landingshed.MergeRecordPath(loomengine.LoomScratchDir(a.location))
}

// TestAheadAwait_OverRealHub drives the rows on the DependencyAwait engine from a wait verdict to a settled record.
// A wait verdict parks with its mark committed once.
// It merges the parent's upstream tip once the dependency lands, with the local parent branch behind origin.
// The capture's branch point is then the merged tip, which Drift-Baseline's capture check admits.
// A later Dependency-Await on the settled record merges nothing again.
// The subtests share one hub in order, so they are not parallel.
func TestAheadAwait_OverRealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	a := newAwaitHub(t)
	aheadAwait := a.row(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan)

	t.Run("no record, then an ahead verdict, is Done at once with nothing committed", func(t *testing.T) {
		before := a.recordsHead()
		if outcome, _ := a.call(aheadAwait); outcome != shedengine.Done {
			t.Errorf("Call() with no record = %v; want Done", outcome)
		}
		a.seedRecord(loomshed.AheadVerdictAhead)
		if outcome, _ := a.call(aheadAwait); outcome != shedengine.Done || a.record().Parked != "" {
			t.Errorf("Call() on ahead = %v with park mark %q; want Done and no mark", outcome, a.record().Parked)
		}
		if after := a.recordsHead(); after != before {
			t.Errorf("records head = %s; want it still at %s", after, before)
		}
	})

	a.seedRecord(loomshed.AheadVerdictWait)
	var parkCommit string
	t.Run("a wait verdict parks with its mark committed once", func(t *testing.T) {
		if outcome, _ := a.call(aheadAwait); outcome != shedengine.Yield {
			t.Fatalf("Call() = %v; want Yield", outcome)
		}
		data, found, err := fabricengine.CommittedAnchoredFile(a.location, loomengine.PlanAheadRecordRel())
		if err != nil || !found {
			t.Fatalf("committed record = %v, %v; want one", found, err)
		}
		committed, err := loomshed.ParsePlanAhead(data)
		if err != nil || committed.Parked != loomshed.NameAheadAwait {
			t.Errorf("committed park mark = %q, %v; want %q", committed.Parked, err, loomshed.NameAheadAwait)
		}
		parkCommit = a.recordsHead()
		if outcome, _ := a.call(aheadAwait); outcome != shedengine.Yield || a.recordsHead() != parkCommit {
			t.Errorf("second Call() = %v at records head %s; want Yield with no new commit over %s", outcome, a.recordsHead(), parkCommit)
		}
	})

	forkPoint := a.taskHead()
	landed := gitkit.CommitOnBare(t, a.h.CodeBare, a.parentBranch, "landed.txt", "landed\n", "the dependency landed")
	a.land()

	t.Run("once the dependency lands it merges the upstream tip and settles", func(t *testing.T) {
		if outcome, pointer := a.call(aheadAwait); outcome != shedengine.Done {
			t.Fatalf("Call() = %v (%s); want Done", outcome, pointer.Reason)
		}
		if head := a.taskHead(); head != landed {
			t.Errorf("task head = %s; want the upstream tip %s", head, landed)
		}
		if local := gitkit.RevParse(t, a.h.PrimeWorktree(), "refs/heads/"+a.parentBranch); local != forkPoint {
			t.Errorf("local parent = %s; want it left behind origin at %s", local, forkPoint)
		}
		record := a.record()
		if record.Parked != "" || record.MergedTip != landed || !record.Merged || !record.Settled {
			t.Errorf("plan-ahead record = %+v; want unparked, merged and settled at %s", record, landed)
		}
		merge, found, err := landingshed.ReadMergeRecord(a.mergeRecordPath())
		if err != nil || !found || merge.MergedTip != landed || merge.AlignedTip != landed {
			t.Errorf("merge record = %+v, %v, %v; want merged and aligned tips %s", merge, found, err, landed)
		}
		if merge.ParentBranch != a.parentBranch || merge.TaskBase != forkPoint || merge.TaskHead != forkPoint || merge.MergeCommit != landed || merge.UpToDate {
			t.Errorf("merge record = %+v; want parent branch %s, task base and head %s, merge commit %s and not up to date", merge, a.parentBranch, forkPoint, landed)
		}
		if got := a.aheadOf(); len(got) != 0 {
			t.Errorf("ahead_of = %v; want it cleared", got)
		}
		if _, err := os.Stat(landingshed.FixerAttemptsPath(loomengine.LoomDurableDir(a.location), loomshed.NameAheadAwait)); !os.IsNotExist(err) {
			t.Errorf("stat the row's fixer attempts = %v; want none, since no fixer runs", err)
		}
		subjects := strings.Split(strings.TrimSpace(gitkit.Git(t, fabricengine.RecordsWorktree(a.location), "log", "--format=%s", parkCommit+"..HEAD")), "\n")
		want := []string{
			"loom: Ahead-Await settled the plan-ahead record",
			"loom: Ahead-Await merged the parent at " + landed,
			"loom: Ahead-Await cleared the park mark",
		}
		if len(subjects) < len(want) || !reflect.DeepEqual(subjects[:len(want)], want) {
			t.Errorf("records commits since the park, newest first = %q; want %q first", subjects, want)
		}
	})

	t.Run("the branch point is the merged tip, which the capture check admits", func(t *testing.T) {
		base, err := pairMergeBase(a.location)()
		if err != nil || base != landed {
			t.Fatalf("pairMergeBase() = %s, %v; want the merged tip %s", base, err, landed)
		}
		status := shedengine.Status{CurrentProducer: loomshed.NameDriftBaseline, State: shedengine.StateRunning}
		if err := driftengine.CheckMainCapture(status, a.taskHead(), base, nil); err != nil {
			t.Errorf("CheckMainCapture() at Drift-Baseline = %v; want nil", err)
		}
	})

	t.Run("the goto guard admits Ahead-Check over the merged upstream commits", func(t *testing.T) {
		refusal, err := aheadCheckGotoGuard(codeBranchHoldsOwnCommit(a.location))(loomshed.NameAheadCheck)
		if refusal != "" || err != nil {
			t.Errorf("guard(Ahead-Check) after the merge = %q, %v; want admitted", refusal, err)
		}
	})

	t.Run("a later Dependency-Await on the settled record merges nothing again", func(t *testing.T) {
		before, _, err := landingshed.ReadMergeRecord(a.mergeRecordPath())
		if err != nil {
			t.Fatalf("ReadMergeRecord() error = %v", err)
		}
		head := a.taskHead()
		if outcome, _ := a.call(a.row(loomshed.NameDependencyAwait, loomshed.DependencyAwaitAfterPlan)); outcome != shedengine.Done {
			t.Errorf("Call() = %v; want Done", outcome)
		}
		after, _, err := landingshed.ReadMergeRecord(a.mergeRecordPath())
		if err != nil || !reflect.DeepEqual(after, before) || a.taskHead() != head {
			t.Errorf("merge record = %+v, %v at head %s; want %+v unchanged at %s", after, err, a.taskHead(), before, head)
		}
	})
}

// TestRecapture_OverRealHub drives the drift re-capture over the loom wiring.
// It runs on the tree Dependency-Await's merge left, with the local parent branch behind origin.
// The capture passes both through the detached child and in this process.
// Drift-Await then counts it, since its head is HEAD.
func TestRecapture_OverRealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	for _, tt := range []struct {
		name     string
		detached bool
	}{
		{name: "through the detached child", detached: true},
		{name: "in this process, once a detached start is refused breakaway"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newAwaitHub(t)
			driftFile := configengine.ConfigFile(a.h.BoardDir(), "drift")
			if err := os.MkdirAll(filepath.Dir(driftFile), 0o755); err != nil {
				t.Fatalf("make the config directory: %v", err)
			}
			driftYAML := "enabled: true\ncapture:\n  command: 'mkdir -p {baseline_dir} && echo ok > {baseline_dir}/profile.txt'\n  timeout_min: 1\n"
			if err := os.WriteFile(driftFile, []byte(driftYAML), 0o644); err != nil {
				t.Fatalf("write the drift config: %v", err)
			}
			if err := shedrun.WriteSeed(a.location, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeJacquard, Driver: shedrun.DriverGo}); err != nil {
				t.Fatalf("write the run's seed: %v", err)
			}
			statusPath, statusLockPath := shedrun.StatusFile(a.location, shedrun.SelfRunID), shedrun.StatusLock(a.location, shedrun.SelfRunID)
			standAt := func(row string) {
				t.Helper()
				status := shedengine.Status{CurrentProducer: row, State: shedengine.StateRunning}
				if err := state.WriteJSON(statusPath, statusLockPath, status); err != nil {
					t.Fatalf("write the run's status file: %v", err)
				}
			}
			standAt(loomshed.NameDependencyAwait)
			paths := driftengine.NewPaths(a.location.AnchorPath())
			err := driftengine.UpdateScope(paths, func(driftengine.ScopeRecord, bool) (driftengine.ScopeRecord, error) {
				return driftengine.ScopeRecord{Scope: driftengine.ScopeFull, Diff: driftengine.DiffLines}, nil
			})
			if err != nil {
				t.Fatalf("write the scope record: %v", err)
			}

			forkPoint := a.taskHead()
			landed := gitkit.CommitOnBare(t, a.h.CodeBare, a.parentBranch, "landed.txt", "landed\n", "the dependency landed")
			tip, reason, err := landingshed.MergeParent(context.Background(), a.landing(), loomshed.NameDependencyAwait)
			if tip != landed || reason != "" || err != nil {
				t.Fatalf("MergeParent() = %q, %q, %v; want the tip %s", tip, reason, err, landed)
			}
			if local := gitkit.RevParse(t, a.h.PrimeWorktree(), "refs/heads/"+a.parentBranch); local != forkPoint {
				t.Fatalf("local parent = %s; want it left behind origin at %s", local, forkPoint)
			}

			deps := driftDeps(a.location, statusPath, statusLockPath, driftTables{runID: shedrun.SelfRunID})
			// The wiring starts the running binary, which under go test is the test binary, so the start is told here.
			deps.StartCapture = func() error { return driftengine.ErrBreakawayRefused }
			if tt.detached {
				bin := lymbin.Build(t)
				deps.StartCapture = func() error {
					_, err := driftengine.StartCapture(captureSpawnRequest(a.location, paths, bin))
					return err
				}
			}

			reason, err = driftengine.Recapture(context.Background(), loomshed.NameDependencyAwait, deps, tip)

			if reason != "" || err != nil {
				t.Fatalf("Recapture() = %q, %v; want the capture passed", reason, err)
			}
			capture, found, err := driftengine.ReadCapture(paths)
			if err != nil || !found || capture.State != driftengine.CapturePassed || capture.Head != a.taskHead() || capture.Head != landed {
				t.Errorf("capture record = %+v, %v, %v; want a pass at HEAD, the merged tip %s", capture, found, err, landed)
			}
			standAt(loomshed.NameDriftAwait)
			outcome, pointer, err := driftengine.NewDriftAwait(loomshed.NameDriftAwait, deps).Call(context.Background())
			if err != nil || outcome != shedengine.Done {
				t.Errorf("Drift-Await Call() = %v (%s), %v; want Done", outcome, pointer.Reason, err)
			}
		})
	}
}

// TestMergeParent_KeepsTheEarlierAlignedTip drives the merge alone over a merge record that holds an aligned tip.
func TestMergeParent_KeepsTheEarlierAlignedTip(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	a := newAwaitHub(t)
	if err := landingshed.WriteMergeRecord(a.mergeRecordPath(), landingshed.MergeRecord{AlignedTip: "earlier"}); err != nil {
		t.Fatalf("WriteMergeRecord() error = %v", err)
	}
	landed := gitkit.CommitOnBare(t, a.h.CodeBare, a.parentBranch, "landed.txt", "landed\n", "the dependency landed")

	tip, reason, err := landingshed.MergeParent(context.Background(), a.landing(), loomshed.NameAheadAwait)

	if tip != landed || reason != "" || err != nil {
		t.Fatalf("MergeParent() = %q, %q, %v; want the tip %s", tip, reason, err, landed)
	}
	record, _, err := landingshed.ReadMergeRecord(a.mergeRecordPath())
	if err != nil || record.AlignedTip != "earlier" || record.MergedTip != landed {
		t.Errorf("merge record = %+v, %v; want the earlier aligned tip kept beside the merged tip %s", record, err, landed)
	}
}

// TestAheadAwait_RefusesAMergeOfTheTasksOwnWork drives the refusals of a merge of the task's own work.
// Each is a task head that is not an ancestor of the parent's upstream tip, or a task worktree with uncommitted changes.
// Each refusal names its kind of work and its way forward.
// Each refusal leaves the task head, the merge record and the plan-ahead record's merge marks untouched.
func TestAheadAwait_RefusesAMergeOfTheTasksOwnWork(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// arrange leaves the task holding work of its own.
		// It returns the substrings of the reason that only the arranged hub gives.
		arrange func(a *awaitHub) []string
		want    []string
	}{
		{
			name: "a commit of the task branch",
			arrange: func(a *awaitHub) []string {
				gitkit.CommitFile(a.t, a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "own.txt", "own\n", "the task's own work")
				return nil
			},
			want: []string{"which parent branch", "move them off the task branch", "lym loom resume"},
		},
		{
			name: "an owed landing with a failed push record",
			arrange: func(a *awaitHub) []string {
				tip := a.forkFromUnpushedParentCommit()
				now := time.Now()
				landing := pushledger.Landing{Run: "landed-run", Tip: tip, ParentBranch: a.parentBranch, At: now}
				if err := runpusher.RecordLanding(runpusher.LandingTarget(a.h.Location), landing, now); err != nil {
					a.t.Fatalf("record the owed landing: %v", err)
				}
				failure := fabriclayout.FailedPush{Repo: fabriclayout.RepoCode, RepoPath: a.h.PrimeWorktree(), Branch: a.parentBranch, Prime: true, Class: fabriclayout.PushFailureTransport}
				if err := fabricengine.RecordPushFailure(a.h.Path, failure, now); err != nil {
					a.t.Fatalf("record the failed push: %v", err)
				}
				return []string{fabricengine.FailedPushWayForward(failure)}
			},
			want: []string{"forked from the owed landing", "lym loom resume"},
		},
		{
			name: "a hand commit of the local parent",
			arrange: func(a *awaitHub) []string {
				a.forkFromUnpushedParentCommit()
				return nil
			},
			want: []string{"which its upstream lacks", "push those commits of parent branch", "lym loom resume"},
		},
		{
			name: "a commit of the task branch over a hand commit of the local parent",
			arrange: func(a *awaitHub) []string {
				a.forkFromUnpushedParentCommit()
				gitkit.CommitFile(a.t, a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "own.txt", "own\n", "the task's own work")
				return nil
			},
			want: []string{"move them off the task branch", "which its upstream lacks", "push those commits of parent branch"},
		},
		{
			name: "an uncommitted file in the task worktree",
			arrange: func(a *awaitHub) []string {
				path := filepath.Join(a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "dirt.txt")
				if err := os.WriteFile(path, []byte("dirt\n"), 0o644); err != nil {
					a.t.Fatalf("write the uncommitted file: %v", err)
				}
				return nil
			},
			want: []string{"uncommitted changes before the merge-in", "dirt.txt", "remove them from the task worktree", "lym loom resume"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newAwaitHub(t)
			a.seedRecord(loomshed.AheadVerdictWait)
			a.land()
			arranged := tt.arrange(a)
			gitkit.CommitOnBare(t, a.h.CodeBare, a.parentBranch, "landed.txt", "landed\n", "the dependency landed")
			head := a.taskHead()

			outcome, pointer := a.call(a.row(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan))

			if outcome != shedengine.Stuck {
				t.Fatalf("Call() = %v; want Stuck", outcome)
			}
			for _, want := range append(arranged, tt.want...) {
				if !strings.Contains(pointer.Reason, want) {
					t.Errorf("Stuck reason = %q; want it to hold %q", pointer.Reason, want)
				}
			}
			if record := a.record(); record.MergedTip != "" || record.Merged || record.Settled || a.taskHead() != head {
				t.Errorf("plan-ahead record = %+v at task head %s; want no merge marks at %s", record, a.taskHead(), head)
			}
			if _, err := os.Stat(a.mergeRecordPath()); !os.IsNotExist(err) {
				t.Errorf("stat the merge record = %v; want none written", err)
			}
		})
	}
}

// forkFromUnpushedParentCommit commits on the local parent branch without a push and fast-forwards the task to it.
// It returns that commit.
func (a *awaitHub) forkFromUnpushedParentCommit() string {
	a.t.Helper()
	tip := gitkit.CommitFile(a.t, a.h.PrimeWorktree(), "unpushed.txt", "unpushed\n", "a commit origin lacks")
	gitkit.Git(a.t, a.h.PairCodeWorktree(hubforge.TemplatePairSlug), "merge", "-q", "--ff-only", a.parentBranch)
	return tip
}

// TestAheadCheckGotoGuard_RefusesOnceTheCodeBranchHoldsItsOwnCommit drives the run's whole goto guard.
// The guard reads the run's real code branch.
// A branch with no commit of its own admits a goto to Ahead-Check; one with a commit refuses it, naming the way forward.
// A goto to any other row is admitted either way.
func TestAheadCheckGotoGuard_RefusesOnceTheCodeBranchHoldsItsOwnCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	a := newAwaitHub(t)
	c := &loomCLI{
		location:       a.location,
		parentCodeDirt: func() (string, []string, bool, error) { return "", nil, false, nil },
	}
	guard := c.settledGuard()

	if refusal, err := guard(loomshed.NameAheadCheck); refusal != "" || err != nil {
		t.Errorf("guard(Ahead-Check) with no own commit = %q, %v; want admitted", refusal, err)
	}
	gitkit.CommitFile(t, a.h.PairCodeWorktree(hubforge.TemplatePairSlug), filepath.Join("own.txt"), "own\n", "the task's own work")
	refusal, err := guard(loomshed.NameAheadCheck)
	if err != nil || !strings.Contains(refusal, "lym loom goto --to "+loomshed.NamePlanWrite) || !strings.Contains(refusal, "lym loom resume") {
		t.Errorf("guard(Ahead-Check) with an own commit = %q, %v; want a refusal naming the goto to %s and the resume", refusal, err, loomshed.NamePlanWrite)
	}
	if refusal, err := guard(loomshed.NamePlanWrite); refusal != "" || err != nil {
		t.Errorf("guard(Plan-Write) = %q, %v; want admitted", refusal, err)
	}
}

// parkAtAheadAwait parks the run at Ahead-Await on a wait verdict, so its park mark is committed.
func (a *awaitHub) parkAtAheadAwait() {
	a.t.Helper()
	a.seedRecord(loomshed.AheadVerdictWait)
	if outcome, _ := a.call(a.row(loomshed.NameAheadAwait, loomshed.DependencyAwaitBeforePlan)); outcome != shedengine.Yield {
		a.t.Fatalf("Call() = %v; want Yield", outcome)
	}
}

// commitParkedRecord writes the plan-ahead record parked at row, holding mergedTip, and commits it.
func (a *awaitHub) commitParkedRecord(row, mergedTip string) {
	a.t.Helper()
	err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location), func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
		return loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictWait, Parked: row, MergedTip: mergedTip}, nil
	})
	if err != nil {
		a.t.Fatalf("write the parked plan-ahead record: %v", err)
	}
	rel := loomengine.PlanAheadRecordRel()
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), a.location, []string{rel}, "test: park the run", fabricengine.EnvSyncOptions()); err != nil {
		a.t.Fatalf("commit the parked plan-ahead record: %v", err)
	}
}

// holdLock takes the lock at lockPath until the test ends.
func (a *awaitHub) holdLock(lockPath string) {
	a.t.Helper()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		a.t.Fatalf("make the lock's directory: %v", err)
	}
	held, free, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !free {
		a.t.Fatalf("TryAcquireWriteLock() = %v, %v; want the lock taken", free, err)
	}
	a.t.Cleanup(func() { _ = held.Release() })
}

// prime resolves the hub's prime worktree.
func (a *awaitHub) prime() *lymcwd.Location {
	a.t.Helper()
	prime, err := primeOfHub(a.location)
	if err != nil {
		a.t.Fatalf("primeOfHub() error = %v", err)
	}
	return prime
}

// driverLockPath is the run's driver lock.
func (a *awaitHub) driverLockPath() string {
	return shedrun.DriverLock(a.location, shedrun.SelfRunID)
}

// battenRunLockPath is batten's run lock of the run, in the prime.
func (a *awaitHub) battenRunLockPath() string {
	return shedrun.RunLock(a.prime(), seedSlug(a.location.WorktreeName))
}

// heldLocks reports whether the run's driver lock and batten's run lock are held.
func (a *awaitHub) heldLocks() (driver, batten bool) {
	a.t.Helper()
	driver, err := lockHeldAt(a.driverLockPath())
	if err != nil {
		a.t.Fatalf("probe the driver lock: %v", err)
	}
	batten, err = lockHeldAt(a.battenRunLockPath())
	if err != nil {
		a.t.Fatalf("probe batten's run lock: %v", err)
	}
	return driver, batten
}

// committedRecord reads the plan-ahead record at the committed HEAD of the records checkout, zero when it holds none.
func (a *awaitHub) committedRecord() loomshed.PlanAheadRecord {
	a.t.Helper()
	data, found, err := fabricengine.CommittedAnchoredFile(a.location, loomengine.PlanAheadRecordRel())
	if err != nil {
		a.t.Fatalf("CommittedAnchoredFile() error = %v", err)
	}
	if !found {
		return loomshed.PlanAheadRecord{}
	}
	record, err := loomshed.ParsePlanAhead(data)
	if err != nil {
		a.t.Fatalf("ParsePlanAhead() error = %v", err)
	}
	return record
}

// TestParkedGoto_OverRealHub drives `lym loom goto` over the spec the loom receiver arms, against a run parked on a hub.
// A running run whose committed plan-ahead record holds a park mark, with its driver lock free, is moved and left paused.
// The move clears the park mark and commits the clear.
// It does so for a clear left uncommitted and for a run whose working record is gone.
// The driver lock and batten's run lock are both held until the move is done, and free after it.
// A goto to Plan-Write also settles a record holding a merged tip, with or without a mark.
// It commits a settle left uncommitted.
// A running run with no park mark, and a parked one whose driver lock or batten run lock is held, are refused as running.
// A clear that fails on a plan-ahead record that does not decode fails the goto with the move already written.
// Its way forward names the record's path and a goto to Ahead-Check after the record's removal, never the same goto.
func TestParkedGoto_OverRealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// row is the row the run's status stands at.
		row string
		// from is the state the run's status holds, running when empty.
		from   shedengine.State
		target string
		// arrange leaves the run in the state under test.
		arrange func(a *awaitHub)
		// wantErr lists substrings of the goto's error, empty for a goto that succeeds.
		wantErr     []string
		wantState   shedengine.State
		wantParked  string
		wantMerged  bool
		wantSettled bool
		// wantKept is text the committed record's bytes must still hold, unchecked when empty.
		wantKept string
		// wantJudged is the state runfsm.Judge derives for the run after the goto with nothing set aside, unchecked when empty.
		wantJudged runfsm.State
		// wantDriverHeld and wantBattenHeld are the locks the case itself still holds after the goto.
		wantDriverHeld bool
		wantBattenHeld bool
	}{
		{
			name:      "a parked run moves to its own row and is unparked",
			row:       loomshed.NameAheadAwait,
			target:    loomshed.NameAheadAwait,
			arrange:   func(a *awaitHub) { a.parkAtAheadAwait() },
			wantState: shedengine.StatePaused,
		},
		{
			name:        "a goto to Plan-Write settles a merged record that is not settled",
			row:         loomshed.NameDependencyAwait,
			target:      loomshed.NamePlanWrite,
			arrange:     func(a *awaitHub) { a.commitParkedRecord(loomshed.NameDependencyAwait, "merged-tip") },
			wantState:   shedengine.StatePaused,
			wantMerged:  true,
			wantSettled: true,
			wantJudged:  runfsm.Paused,
		},
		{
			name:        "a goto to Plan-Write of a halted run settles a merged record with no park mark",
			row:         loomshed.NameDependencyAwait,
			from:        shedengine.StatePaused,
			target:      loomshed.NamePlanWrite,
			arrange:     func(a *awaitHub) { a.commitParkedRecord("", "merged-tip") },
			wantState:   shedengine.StatePaused,
			wantMerged:  true,
			wantSettled: true,
		},
		{
			name:   "a settle left uncommitted is committed",
			row:    loomshed.NameDependencyAwait,
			from:   shedengine.StatePaused,
			target: loomshed.NamePlanWrite,
			arrange: func(a *awaitHub) {
				a.commitParkedRecord("", "merged-tip")
				err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location),
					func(record loomshed.PlanAheadRecord, _ bool) (loomshed.PlanAheadRecord, error) {
						record.Merged, record.Settled = true, true
						return record, nil
					})
				if err != nil {
					a.t.Fatalf("settle the working record: %v", err)
				}
			},
			wantState:   shedengine.StatePaused,
			wantMerged:  true,
			wantSettled: true,
		},
		{
			name:   "a clear left uncommitted is committed",
			row:    loomshed.NameAheadAwait,
			target: loomshed.NameAheadAwait,
			arrange: func(a *awaitHub) {
				a.parkAtAheadAwait()
				err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(a.location), loomengine.PlanAheadRecordLockPath(a.location),
					func(record loomshed.PlanAheadRecord, _ bool) (loomshed.PlanAheadRecord, error) {
						record.Parked = ""
						return record, nil
					})
				if err != nil {
					a.t.Fatalf("clear the working park mark: %v", err)
				}
			},
			wantState: shedengine.StatePaused,
		},
		{
			name:   "a parked run whose working record is gone is unparked",
			row:    loomshed.NameAheadAwait,
			target: loomshed.NameAheadAwait,
			arrange: func(a *awaitHub) {
				path := loomengine.PlanAheadRecordPath(a.location)
				content := `{"verdict": "wait", "parked": "` + loomshed.NameAheadAwait + `", "undeclared_key": true}`
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					a.t.Fatalf("make the record's directory: %v", err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					a.t.Fatalf("write the parked plan-ahead record: %v", err)
				}
				if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), a.location, []string{loomengine.PlanAheadRecordRel()}, "test: park the run", fabricengine.EnvSyncOptions()); err != nil {
					a.t.Fatalf("commit the parked plan-ahead record: %v", err)
				}
				if err := os.Remove(path); err != nil {
					a.t.Fatalf("remove the working plan-ahead record: %v", err)
				}
			},
			wantState: shedengine.StatePaused,
			wantKept:  "undeclared_key",
		},
		{
			name:      "a running run with no park mark is refused as running",
			row:       loomshed.NameAheadAwait,
			target:    loomshed.NameAheadAwait,
			arrange:   func(a *awaitHub) {},
			wantErr:   []string{"this run is running"},
			wantState: shedengine.StateRunning,
		},
		{
			name:   "a parked run whose driver lock is held is refused as running",
			row:    loomshed.NameAheadAwait,
			target: loomshed.NameAheadAwait,
			arrange: func(a *awaitHub) {
				a.parkAtAheadAwait()
				a.holdLock(a.driverLockPath())
			},
			wantErr:        []string{"this run is running"},
			wantState:      shedengine.StateRunning,
			wantParked:     loomshed.NameAheadAwait,
			wantDriverHeld: true,
		},
		{
			name:   "a parked run whose batten run lock is held is refused as running",
			row:    loomshed.NameAheadAwait,
			target: loomshed.NameAheadAwait,
			arrange: func(a *awaitHub) {
				a.parkAtAheadAwait()
				a.holdLock(a.battenRunLockPath())
			},
			wantErr:        []string{"this run is running"},
			wantState:      shedengine.StateRunning,
			wantParked:     loomshed.NameAheadAwait,
			wantBattenHeld: true,
		},
		{
			name:   "an undecodable record fails the goto with the move written, naming its removal",
			row:    loomshed.NameAheadAwait,
			target: loomshed.NameAheadAwait,
			arrange: func(a *awaitHub) {
				a.parkAtAheadAwait()
				if err := os.WriteFile(loomengine.PlanAheadRecordPath(a.location), []byte("{"), 0o644); err != nil {
					a.t.Fatalf("corrupt the working plan-ahead record: %v", err)
				}
			},
			wantErr: []string{
				"its park mark could not be cleared",
				loomengine.PlanAheadRecordRel() + " does not decode",
				`commit the removal with "lym fabric commit"`,
				`then run "lym loom goto --to ` + loomshed.NameAheadCheck + `"`,
			},
			wantState:  shedengine.StatePaused,
			wantParked: loomshed.NameAheadAwait,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newAwaitHub(t)
			c := &loomCLI{
				location: a.location,
				runID:    shedrun.SelfRunID,
				recipe:   shedrun.RecipeJacquard,
				shedPaths: shedbuild.ShedPaths{
					StatusPath:     shedrun.StatusFile(a.location, shedrun.SelfRunID),
					StatusLockPath: shedrun.StatusLock(a.location, shedrun.SelfRunID),
					LockPath:       shedrun.RunLock(a.location, shedrun.SelfRunID),
				},
				parentCodeDirt: func() (string, []string, bool, error) { return "", nil, false, nil },
				endFixers:      func() error { return nil },
				retireRuns:     func() (int, error) { return 0, nil },
			}
			if err := c.loadRouting(); err != nil {
				t.Fatalf("loadRouting() error = %v", err)
			}
			from := tt.from
			if from == "" {
				from = shedengine.StateRunning
			}
			status := shedengine.Status{CurrentProducer: tt.row, State: from}
			if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, status); err != nil {
				t.Fatalf("write the run's status file: %v", err)
			}
			tt.arrange(a)
			spec := c.specFor("goto")
			admitted := spec.GotoAdmitted
			spec.GotoAdmitted = func(target string) error {
				// Only the admission of a running run takes the two locks.
				wantHeld := from == shedengine.StateRunning
				if driver, batten := a.heldLocks(); driver != wantHeld || batten != wantHeld {
					t.Errorf("locks held after the move = driver %v, batten %v; want both %v", driver, batten, wantHeld)
				}
				return admitted(target)
			}

			_, err := shedverbs.RunGoto(context.Background(), &spec, tt.target, "")

			if len(tt.wantErr) == 0 && err != nil {
				t.Fatalf("RunGoto() error = %v; want none", err)
			}
			if driver, batten := a.heldLocks(); driver != tt.wantDriverHeld || batten != tt.wantBattenHeld {
				t.Errorf("locks held after the goto = driver %v, batten %v; want %v, %v", driver, batten, tt.wantDriverHeld, tt.wantBattenHeld)
			}
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("RunGoto() error = %v; want it to carry %q", err, want)
				}
			}
			moved, _, readErr := state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
			if readErr != nil || moved.State != tt.wantState || moved.CurrentProducer != tt.target {
				t.Errorf("status = %q at %q, %v; want %q at %q", moved.State, moved.CurrentProducer, readErr, tt.wantState, tt.target)
			}
			committed := a.committedRecord()
			if committed.Parked != tt.wantParked || committed.Merged != tt.wantMerged || committed.Settled != tt.wantSettled {
				t.Errorf("committed record = %+v; want parked %q, merged %v and settled %v", committed, tt.wantParked, tt.wantMerged, tt.wantSettled)
			}
			if tt.wantJudged != "" {
				if got := a.judgedState(); got != tt.wantJudged {
					t.Errorf("judged state after the goto = %q; want %q", got, tt.wantJudged)
				}
			}
			if tt.wantKept != "" {
				data, _, err := fabricengine.CommittedAnchoredFile(a.location, loomengine.PlanAheadRecordRel())
				if err != nil || !strings.Contains(string(data), tt.wantKept) {
					t.Errorf("committed record = %s, %v; want it to keep %q", data, err, tt.wantKept)
				}
			}
		})
	}
}

// TestStart_ResumeParkedSetsTheParkAsideOnlyForADrivenRun drives `lym loom start --resume-parked`.
// The flag is the dobby's own.
// A run the dobby does not drive is refused naming the flag and the parked run's way forward,
// and the receiver does not set the park aside.
// A run the dobby drives sets the park aside; another machine owns it here, so the start ends at the next refusal.
func TestStart_ResumeParkedSetsTheParkAsideOnlyForADrivenRun(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name             string
		driven           bool
		wantErr          []string
		wantResumeParked bool
	}{
		{
			name:    "a run the dobby does not drive is refused",
			wantErr: []string{"--resume-parked is the dobby's own flag", "way forward: wait for the owner machine's dobby to resume it"},
		},
		{
			name:             "a run the dobby drives sets the park aside",
			driven:           true,
			wantErr:          []string{`owned by machine "elsewhere"`},
			wantResumeParked: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := newAwaitHub(t)
			if tt.driven {
				prime := a.prime()
				geometry, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
				if err != nil {
					t.Fatalf("hubgeom.DobbyGeometry() error = %v", err)
				}
				if err := dobbyengine.UpdateState(geometry.StatePath, func(dobby *dobbyengine.State) error {
					dobby.Runs = map[string]dobbyengine.RunState{seedSlug(a.location.WorktreeName): {}}
					return nil
				}); err != nil {
					t.Fatalf("dobbyengine.UpdateState() error = %v", err)
				}
			}
			c := &loomCLI{
				location:  a.location,
				runID:     shedrun.SelfRunID,
				shedPaths: shedbuild.ShedPaths{StatusPath: shedrun.StatusFile(a.location, shedrun.SelfRunID)},
				ownerOf: func(*lymcwd.Location, string) (ownerVerdict, error) {
					return ownerVerdict{Owner: "elsewhere", Elsewhere: true}, nil
				},
			}
			ctx, _ := clihelp.NewExitContext(context.Background())
			var out bytes.Buffer
			cmd := c.startCmd()
			cmd.SetContext(ctx)
			cmd.SetOut(&out)
			if err := cmd.Flags().Set(shedrun.ResumeParkedFlag, "true"); err != nil {
				t.Fatalf("set --%s: %v", shedrun.ResumeParkedFlag, err)
			}

			_ = cmd.RunE(cmd, nil)

			var envelope struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("decode envelope %q: %v", out.String(), err)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(envelope.Error, want) {
					t.Errorf("refusal error = %q; want it to carry %q", envelope.Error, want)
				}
			}
			if c.resumeParked != tt.wantResumeParked {
				t.Errorf("resumeParked = %v; want %v", c.resumeParked, tt.wantResumeParked)
			}
		})
	}
}
