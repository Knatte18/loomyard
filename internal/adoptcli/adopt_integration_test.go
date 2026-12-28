// adopt_integration_test.go drives the foreground adopt over two hub clones of one remote:
// a task's run moves from the first clone's machine to the second clone, which runs the adopt check green.

package adoptcli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/adoptcli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/statuscommit"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	firstMachine = "otherbox"
	taskSlug     = "alpha"
)

// hubWithPushedRun returns a hub the first machine owns, whose task has a pair and a running run, both pushed to origin.
// It also returns the path of the run's status file relative to the pair's records worktree.
func hubWithPushedRun(t *testing.T) (first *hubforge.Hub, pairStatusRel string) {
	t.Helper()
	first = hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, first, taskSlug)

	board, err := boardengine.OpenHub(first.Path)
	if err != nil {
		t.Fatalf("open the first hub's board: %v", err)
	}
	if _, err := board.UpsertTask(map[string]any{"slug": taskSlug, "title": taskSlug, "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed the board entry: %v", err)
	}
	runStatus := "running · Worktree-Create"
	if err := board.SetStatus(taskSlug, &runStatus); err != nil {
		t.Fatalf("hold the board entry under a run: %v", err)
	}
	if _, err := boardengine.SetOwners(first.BoardDir(), boardengine.OwnerRequest{Machine: firstMachine, Prime: true, Takeover: true}); err != nil {
		t.Fatalf("record the first machine as the prime's owner: %v", err)
	}

	// The adopt moves only a run whose record at origin is not done, on the prime's records branch and on the pair's own.
	status, err := json.Marshal(shedengine.Status{CurrentProducer: "Worktree-Create", State: shedengine.StateRunning, History: []shedengine.HistoryEntry{}})
	if err != nil {
		t.Fatalf("marshal the run status: %v", err)
	}
	for path, content := range map[string]string{shedrun.StatusFile(first.Location, taskSlug): string(status), shedrun.SeedFile(first.Location, taskSlug): "{}"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create the run directory: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write the run record: %v", err)
		}
	}
	rels := []string{shedrun.SeedRel(first.Location, taskSlug), shedrun.StatusRel(first.Location, taskSlug)}
	if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), first.Location, rels, "test: run record", fabricengine.EnvSyncOptions()); err != nil || !committed {
		t.Fatalf("commit the run record: committed=%v err=%v", committed, err)
	}
	if _, err := fabricengine.PushPairAnchored(first.Location, fabricengine.EnvSyncOptions(), fabriclayout.PairPush{LockWait: fabriclayout.StatusPushLockWait}); err != nil {
		t.Fatalf("push the run record: %v", err)
	}
	_, pairStatusRel, err = shedrun.TreeRunFileRels(taskSlug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q): %v", taskSlug, err)
	}
	pairRecords := first.PairRecordsSibling(taskSlug)
	gitkit.CommitFile(t, pairRecords, pairStatusRel, string(status), "test: the pair's own run record")
	gitkit.MustRun(t, pairRecords, "git", "push", "origin", gitkit.CurrentBranch(t, pairRecords))
	return first, pairStatusRel
}

func TestAdoptIntegration_AnAdoptStoppedWhileAddingAPairFinishesWhenRunAgain(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// killedInCheckout leaves the staging worktree of an add killed while git checked out the records worktree.
		killedInCheckout bool
	}{
		{"StoppedBeforeTheRecordsWorktree", false},
		{"KilledInTheRecordsCheckout", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardkit.InstallReplay(t)

			first, _ := hubWithPushedRun(t)
			second := hubforge.CloneSecond(t, first)
			seedAdoptGate(t, second)
			// The stopped adopt made the pair's code worktree.
			branch := gitkit.CurrentBranch(t, first.PairCodeWorktree(taskSlug))
			gitkit.MustRun(t, first.PairCodeWorktree(taskSlug), "git", "push", "origin", branch)
			gitkit.MustRun(t, second.PrimeWorktree(), "git", "fetch", "origin")
			gitkit.MustRun(t, second.PrimeWorktree(), "git", "worktree", "add", "-b", branch, second.PairCodeWorktree(taskSlug), "origin/"+branch)
			if tt.killedInCheckout {
				clearRefusedStagingLeftover(t, first, second)
			}

			got, err := adoptcli.AdoptAs(second.Location, machinename.Name, []string{boardengine.RootSubject}, false)
			if err != nil {
				t.Fatalf("the adopt over the half pair = %+v, %v; want the pair completed and the run taken over", got.Slugs, err)
			}

			if moved := slugOutcomeOf(t, got, taskSlug); !moved.PairAdded || moved.Run != "taken over" {
				t.Errorf("outcome of the half pair's run = %+v; want the pair added and the run taken over", moved)
			}
			pair, err := lymcwd.ResolveWorktree(second.PairCodeWorktree(taskSlug))
			if err != nil {
				t.Fatalf("the completed pair does not resolve: %v", err)
			}
			if wired, err := fabricengine.LymJunctionWiredHere(pair); err != nil || !wired {
				t.Errorf("LymJunctionWiredHere(the completed pair) = %v, %v; want its links in place", wired, err)
			}
			if _, err := adoptcli.AdoptAs(second.Location, machinename.Name, []string{boardengine.RootSubject}, false); err != nil {
				t.Errorf("the rerun over the completed pair should pass: %v", err)
			}
		})
	}
}

// clearRefusedStagingLeftover leaves in second a locked staging worktree holding the task's records branch.
// It checks that the adopt refuses, naming the command that removes that worktree, and then runs the command.
func clearRefusedStagingLeftover(t *testing.T, first, second *hubforge.Hub) {
	t.Helper()
	branch := gitkit.CurrentBranch(t, first.PairRecordsSibling(taskSlug))
	records := second.PairRecordsSibling(taskSlug)
	staging := filepath.Join(filepath.Dir(records), fabriclayout.WorktreeStagingPrefix+"killed", filepath.Base(records))
	gitkit.MustRun(t, second.PrimeRecords(), "git", "fetch", "origin")
	gitkit.MustRun(t, second.PrimeRecords(), "git", "worktree", "add", "--lock", "-b", branch, staging, "origin/"+branch)

	got, err := adoptcli.AdoptAs(second.Location, machinename.Name, []string{boardengine.RootSubject}, false)
	if want := `worktree remove --force --force "` + staging + `"`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("the adopt over the staging leftover = %+v, %v; want a refusal naming %q", got.Slugs, err, want)
	}
	gitkit.MustRun(t, second.PrimeRecords(), "git", "worktree", "remove", "--force", "--force", staging)
}

func TestAdoptIntegration_SecondCloneTakesOver(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	boardkit.InstallReplay(t)

	first, pairStatusRel := hubWithPushedRun(t)
	second := hubforge.CloneSecond(t, first)
	seedAdoptGate(t, second)
	firstState := runStateOf(t, first)
	commitTransitionLocally(t, first.Location)
	if ahead, err := fabricengine.RunCommitsAhead(first.Location); err != nil || !ahead {
		t.Fatalf("RunCommitsAhead(first clone) = %v, %v; want true, since the transition's pusher did not start and origin lacks the commit", ahead, err)
	}

	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	// The task is moved with root, which the first machine owns, so the second clone adopts root.
	got, err := adoptcli.AdoptAs(second.Location, machinename.Name, []string{boardengine.RootSubject}, false)
	if err != nil {
		t.Fatalf("the second clone's adopt: %v", err)
	}

	moved := slugOutcomeOf(t, got, taskSlug)
	if !moved.PairAdded || moved.Run != "taken over" || moved.OwnerRecorded || moved.Error != "" || !got.PrimeRecorded || got.PrimeCheck != "green" {
		t.Errorf("second clone's outcome = %+v, prime recorded = %v, prime check = %q; want the pair added, the run taken over, no owner of the task's own and a green check of root", moved, got.PrimeRecorded, got.PrimeCheck)
	}
	if got.Hold != nil {
		t.Errorf("second clone's outcome holds %+v; want the hold cleared by the green check", got.Hold)
	}
	owners, err := boardengine.ReadOwners(second.BoardDir())
	if err != nil || owners.Prime != machine || owners.Entries[taskSlug].Owner != "" || len(owners.Holds) != 0 {
		t.Errorf("second clone's owners = %+v, %v; want the prime owned by %s, no owner on %s and no hold left", owners, err, machine, taskSlug)
	}
	if _, err := os.Stat(second.PairCodeWorktree(taskSlug)); err != nil {
		t.Errorf("the second clone has no pair worktree for %s: %v", taskSlug, err)
	}
	gitkit.MustRun(t, second.PrimeRecords(), "git", "fetch", "origin")
	entry, found, err := fabricengine.ReadUpstreamTakeover(second.Location, second.PrimeRecords(), taskSlug)
	if err != nil || !found || entry.Machine != machine || entry.Subject != boardengine.RootSubject {
		t.Errorf("origin's takeover entry of %s = %+v, found %v, %v; want one naming %s and root", taskSlug, entry, found, err, machine)
	}
	if secondState := runStateOf(t, second); secondState != firstState {
		t.Errorf("the run reads %v on the second clone, want the %v it read on the first", secondState, firstState)
	}

	primeBranch := gitkit.CurrentBranch(t, second.PrimeRecords())
	emptied := gitkit.CommitOnBare(t, first.RecordsBare, primeBranch, pairStatusRel, "", "test: empty the run record")
	_, _, err = adoptcli.ReadOriginRun(second.Location, taskSlug)
	want := fmt.Sprintf("parse %s at %s in %s", pairStatusRel, emptied, second.PrimeRecords())
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("origin run read of an emptied record error = %v; want one holding %q", err, want)
	}
}

// commitTransitionLocally commits one more running transition of the task's run at the prime l.
// Under go test no pusher is spawned, so the commit stays off origin.
func commitTransitionLocally(t *testing.T, l *lymcwd.Location) {
	t.Helper()
	status, err := json.Marshal(shedengine.Status{CurrentProducer: "Seed-Child", State: shedengine.StateRunning, History: []shedengine.HistoryEntry{}})
	if err != nil {
		t.Fatalf("marshal the run status: %v", err)
	}
	if err := os.WriteFile(shedrun.StatusFile(l, taskSlug), status, 0o644); err != nil {
		t.Fatalf("write the run status: %v", err)
	}
	target, err := runpusher.TargetOf(l, taskSlug)
	if err != nil {
		t.Fatalf("TargetOf(%q): %v", taskSlug, err)
	}
	seam := statuscommit.New(statuscommit.Deps{
		MergeActive: func() (bool, error) { return fabricengine.MergeStateActive(l) },
		Commit: func(msg string) (bool, error) {
			trailers := []fabriclayout.Trailer{{Key: fabriclayout.TransitionTrailerKey, Value: taskSlug}}
			_, committed, err := fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(""), l, []string{shedrun.StatusRel(l, taskSlug)}, msg, trailers, fabricengine.EnvSyncOptions())
			return committed, err
		},
		StartPush: func() bool {
			started, err := runpusher.Start(target)
			return err == nil && started
		},
	}, "batten", "adopttest", nil)
	if err := seam("Seed-Child", "running"); err != nil {
		t.Fatalf("commit the transition: %v", err)
	}
}

// seedAdoptGate commits a gate config to h's Bolt whose adopt key runs one tier that holds no test.
// The check then goes green.
func seedAdoptGate(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	tier := map[string]any{"command": "true", "all_targets": ".", "timeout_min": 1, "counter": "go-json"}
	gate, err := yaml.Marshal(map[string]any{
		"slots":  1,
		"scoper": "none",
		"tiers":  map[string]any{"tier0": tier},
		"gates": map[string]any{
			"finalize": map[string]any{"tiers": []int{0}, "scope": "all"},
			"adopt":    map[string]any{"tiers": []int{0}, "scope": "all"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	gitkit.CommitFile(t, h.BoardDir(), configengine.ConfigFileRel("gate"), string(gate), "fixture: a gate whose adopt tier holds no test")
}

// runStateOf returns the state of the task's run as the hub's records and machine-local facts read.
func runStateOf(t *testing.T, h *hubforge.Hub) runfsm.State {
	t.Helper()
	records, _, err := pairteardown.ReadRun(h.Location, taskSlug)
	if err != nil {
		t.Fatalf("read the run of %s: %v", taskSlug, err)
	}
	return runfsm.Derive(records).State
}

// slugOutcomeOf returns the outcome of slug in the verb's result.
func slugOutcomeOf(t *testing.T, got adoptcli.Outcome, slug string) adoptcli.SlugOutcome {
	t.Helper()
	for _, entry := range got.Slugs {
		if entry.Slug == slug {
			return entry
		}
	}
	t.Fatalf("outcome has no entry for %q: %+v", slug, got.Slugs)
	return adoptcli.SlugOutcome{}
}
