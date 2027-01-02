// replayfinalize_integration_test.go pins what a records replay makes of shed's status records.
// It covers whether this machine's own landing of a run origin ended has passed its Finalize merge.
// It also covers what a replay refuses when the process lacks the status codec.

package shedengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// endedRun is the slug of the run origin's ledger holds as ended.
const endedRun = "neve"

// endedRunBoard returns a board file holding the run endedRun with the given status.
func endedRunBoard(status string) string {
	return boardkit.BoardFile(`{"slug":"` + endedRun + `","title":"` + endedRun +
		`","kind":"task","labels":["bug"],"issues":[],"depends_on":[],"status":"` + status + `"}`)
}

// runAt returns a running status at producer whose history holds one finished row per name in history.
func runAt(producer string, history ...string) *shedengine.Status {
	status := &shedengine.Status{CurrentProducer: producer, State: shedengine.StateRunning}
	for i, row := range history {
		at := time.Date(2026, 11, 16, 9, i, 0, 0, time.UTC).Format(time.RFC3339)
		status.History = append(status.History, shedengine.HistoryEntry{Producer: row, Outcome: shedengine.Done, At: at})
	}
	return status
}

func TestReplayFinalizeCheck(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// Each row names the rule of the Finalize check it alone guards.
	tests := []struct {
		name string
		// pair is the status of the run's own pair, nil for a pair that is gone unless undecodable is set.
		pair        *shedengine.Status
		undecodable bool
		// prime is the status the prime holds of the run, which the local commit carries.
		prime *shedengine.Status
		// taskWork commits work on the pair's task branch that its parent branch lacks.
		taskWork bool
		// landedThenChanged lands the task work on the parent branch, which then changes the landed file again.
		landedThenChanged bool
		// workAfterLanding commits more work on the task branch once the parent holds the landing.
		workAfterLanding bool
		wantSetAside     bool
	}{
		{name: "ThePairsSelfRunStatusWithAFinalizeRowKeepsTheCommit", pair: runAt("Land", "Finalize"), prime: runAt("Run-Shed")},
		{name: "AParentHoldingTheTaskWorkKeepsTheCommitOfARunAtFinalize", pair: runAt("Finalize"), prime: runAt("Run-Shed")},
		{name: "AParentLackingTheTaskWorkSetsTheCommitAside", pair: runAt("Finalize"), prime: runAt("Run-Shed"), taskWork: true, wantSetAside: true},
		{name: "AParentThatChangedTheLandedFileLaterKeepsTheCommitOfARunAtFinalize", pair: runAt("Finalize"), prime: runAt("Run-Shed"), taskWork: true, landedThenChanged: true},
		{name: "ALandingThatLacksLaterTaskWorkSetsTheCommitAside", pair: runAt("Finalize"), prime: runAt("Run-Shed"), taskWork: true, landedThenChanged: true, workAfterLanding: true, wantSetAside: true},
		{name: "APairAtRaddleFileKeepsTheCommitOfARunOriginShowsDone", pair: runAt("Raddle-File"), prime: runAt("Run-Shed")},
		{name: "ThePrimesStatusAtTheSlugKeepsTheCommitOfAGonePair", prime: runAt("Land")},
		{name: "APairStatusThatDoesNotDecodeCountsAsEntered", undecodable: true, prime: runAt("Run-Shed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			boardkit.InstallReplay(t)
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			records := h.PrimeRecords()
			branch := gitkit.CurrentBranch(t, records)
			gitkit.Git(t, records, "push", "--set-upstream", "origin", branch)
			if tt.pair != nil || tt.undecodable {
				hubforge.AddPair(t, h, endedRun)
				pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(endedRun))
				if err != nil {
					t.Fatalf("ResolveWorktree: %v", err)
				}
				statusPath := shedrun.StatusFile(pair, shedrun.SelfRunID)
				if tt.undecodable {
					if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
						t.Fatalf("MkdirAll: %v", err)
					}
					if err := os.WriteFile(statusPath, []byte("{not json"), 0o644); err != nil {
						t.Fatalf("WriteFile(%s): %v", statusPath, err)
					}
				} else {
					writeShedStatus(t, statusPath, filepath.Join(t.TempDir(), "pair.lock"), *tt.pair)
				}
				if tt.taskWork {
					gitkit.CommitFile(t, h.PairCodeWorktree(endedRun), "feature.txt", "task work\n", "task work")
				}
				if tt.landedThenChanged {
					gitkit.CommitFile(t, h.PrimeWorktree(), "feature.txt", "task work\n", "Land the run\n\n"+fabriclayout.LandingTrailerKey+": "+endedRun)
					gitkit.CommitFile(t, h.PrimeWorktree(), "feature.txt", "another run's work\n", "another run's work")
				}
				if tt.workAfterLanding {
					gitkit.CommitFile(t, h.PairCodeWorktree(endedRun), "later.txt", "later work\n", "later task work")
				}
			}
			_, statusRel, err := shedrun.TreeRunFileRels(endedRun)
			if err != nil {
				t.Fatalf("TreeRunFileRels: %v", err)
			}
			writeShedStatus(t, filepath.Join(records, filepath.FromSlash(statusRel)), filepath.Join(t.TempDir(), "prime.lock"), *tt.prime)
			gitkit.Git(t, records, "add", statusRel)
			gitkit.Git(t, records, "commit", "-m", "the run's local commit")
			local := gitkit.RevParse(t, records, "HEAD")
			upstream := gitkit.CommitOnBare(t, h.RecordsBare, branch, "notes/up.md", "up\n", "upstream work")
			board := h.BoardDir()
			gitkit.CommitOnBare(t, h.RecordsBare, gitkit.CurrentBranch(t, board), boardengine.BoardFileRel(), endedRunBoard("done"), "the run ends")
			gitkit.Git(t, board, "fetch")

			result, err := hubforge.OpenFabric(t, h).Pull(fabricengine.SyncOptions{})

			if err != nil {
				t.Fatalf("Pull() error = %v; want nil", err)
			}
			subjects := strings.Split(gitkit.Git(t, records, "log", "--format=%s"), "\n")
			replayed := slices.Contains(subjects, "the run's local commit")
			tags := gitkit.Git(t, records, "tag", "--list", "set-aside/*")
			if !tt.wantSetAside {
				if !replayed || tags != "" {
					t.Errorf("records history = %q, set-aside tags = %q; want the local commit replayed", subjects, tags)
				}
				return
			}
			tag := "set-aside/" + endedRun + "/" + local[:12]
			if replayed || tags != tag {
				t.Errorf("records history = %q, set-aside tags = %q; want the local commit set aside as %s", subjects, tags, tag)
			}
			// The prime's records worktree is its repository's main one, a direct child of the hub.
			target := filepath.Base(records)
			want := []fabriclayout.Mutation{
				{Kind: "tag_created", Target: target, Detail: tag},
				{Kind: "repo_advanced", Target: target, Detail: upstream},
			}
			if got := result.Mutations.Entries(); !slices.Equal(got, want) {
				t.Errorf("Pull() mutations = %#v; want %#v", got, want)
			}
		})
	}
}

// TestReplayRefusesAnUnsuppliedCodec is not parallel: it unsets a process-global seam.
func TestReplayRefusesAnUnsuppliedCodec(t *testing.T) {
	tiergate.Require(t, 1)

	boardkit.InstallReplay(t)
	// boardOfEndedRun returns a hub whose board holds a local commit of a run origin's ledger has since ended.
	boardOfEndedRun := func(t *testing.T) (h *hubforge.Hub, tip string) {
		t.Helper()
		h = hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		board := h.BoardDir()
		branch := gitkit.CurrentBranch(t, board)
		gitkit.CommitFile(t, board, boardengine.BoardFileRel(), endedRunBoard(""), "base board")
		gitkit.Git(t, board, "push", "origin", branch)
		tip = gitkit.CommitFile(t, board, boardengine.BoardFileRel(), endedRunBoard(boardengine.RunStatus("running", "Implementer")), "the run runs")
		gitkit.CommitOnBare(t, h.RecordsBare, branch, boardengine.BoardFileRel(), endedRunBoard("done"), "the run ends")
		return h, tip
	}
	pulled, pulledTip := boardOfEndedRun(t)
	pushed, pushedTip := boardOfEndedRun(t)
	restore := fabricengine.SetStatusCodec(nil)
	defer restore()

	requireRefusal := func(t *testing.T, h *hubforge.Hub, tip string, err error) {
		t.Helper()
		var refusal *fabriccore.Refusal
		if !errors.As(err, &refusal) || !strings.Contains(err.Error(), string(fabriccore.SeamStatusCodec)) {
			t.Errorf("error = %v; want a refusal naming %s", err, fabriccore.SeamStatusCodec)
		}
		if tags := gitkit.Git(t, h.BoardDir(), "tag", "--list", "set-aside/*"); tags != "" {
			t.Errorf("set-aside tags = %q; want none", tags)
		}
		if got := gitkit.RevParse(t, h.BoardDir(), "HEAD"); got != tip {
			t.Errorf("board tip = %s; want it left at %s", got, tip)
		}
	}

	t.Run("ABoltPullOfAnEndedRunsCommitIsRefused", func(t *testing.T) {
		_, _, err := fabricengine.NewBolt(pulled.BoardDir()).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(pulled.Path))

		requireRefusal(t, pulled, pulledTip, err)
	})

	t.Run("ARejectedBoltPushReturnsTheRefusalWithNoFailedPushRecord", func(t *testing.T) {
		options := fabricengine.SyncOptions{
			BackoffSleep: func(delay time.Duration) { t.Errorf("push waited %s; want the refusal to end it", delay) },
			Notifier: func(_ string, notice fabriclayout.PushNotice) (bool, error) {
				t.Errorf("push mailed %q; want no mail", notice.Line)
				return true, nil
			},
		}

		err := fabricengine.NewBolt(pushed.BoardDir()).PushRecorded(options, fabricengine.NewMutations(pushed.Path))

		requireRefusal(t, pushed, pushedTip, err)
		if failed, listErr := fabricengine.ListFailedPushes(pushed.Path); listErr != nil || len(failed) != 0 {
			t.Errorf("failed-push records = %+v, %v; want none", failed, listErr)
		}
	})
}
