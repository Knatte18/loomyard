// takeoverrun_integration_test.go pins what a takeover of a run leaves in shed's status records on a real hub.
// It also pins what a records push and the parent's status read make of the takeover entry in such a record,
// and the status bytes a run's return to its previous transition leaves.

package shedengine_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// takeoverHub is a hub with one pair, the run a takeover moves.
type takeoverHub struct {
	hub  *hubforge.Hub
	pair *lymcwd.Location
	// pairRecords is the records worktree of the pair.
	pairRecords string
	// primeRecords is the records worktree of the prime.
	primeRecords string
}

// newTakeoverHub builds a hub and the pair slug in it.
func newTakeoverHub(t *testing.T, slug string) *takeoverHub {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	return addTakeoverPair(t, &takeoverHub{hub: h, primeRecords: h.PrimeRecords()}, slug)
}

// addTakeoverPair adds the pair slug to the hub h holds and returns that hub with the new pair as its run.
func addTakeoverPair(t *testing.T, h *takeoverHub, slug string) *takeoverHub {
	t.Helper()

	hubforge.AddPair(t, h.hub, slug)
	pair, err := lymcwd.ResolveWorktree(h.hub.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%q): %v", slug, err)
	}
	return &takeoverHub{hub: h.hub, pair: pair, pairRecords: h.hub.PairRecordsSibling(slug), primeRecords: h.primeRecords}
}

// writeShedStatus writes status to the status file at path, as shed's own persist does.
func writeShedStatus(t *testing.T, path, lockPath string, status shedengine.Status) {
	t.Helper()

	err := state.UpdateJSON(path, lockPath, func(shedengine.Status, bool) (shedengine.Status, error) {
		return status, nil
	})
	if err != nil {
		t.Fatalf("UpdateJSON(%s): %v", path, err)
	}
}

// plantShedTakeover commits a status record holding entry on origin's records branch of the records worktree.
// It commits from a second clone and fetches the commit into the records worktree.
// It returns origin's new tip.
func plantShedTakeover(t *testing.T, h *takeoverHub, worktree, slug string, entry shedengine.Takeover) string {
	t.Helper()

	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
	}
	statusPath := filepath.Join(t.TempDir(), "status.json")
	writeShedStatus(t, statusPath, statusPath+".lock", shedengine.Status{State: shedengine.StateRunning, Takeover: &entry})
	content, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", statusPath, err)
	}
	tip := gitkit.CommitOnBare(t, h.hub.RecordsBare, gitkit.CurrentBranch(t, worktree), statusRel, string(content), "takeover of "+slug)
	gitkit.Git(t, worktree, "fetch")
	return tip
}

// pushRun pushes synchronously, as the machine names here, from the records worktree given.
// The pair's records worktree runs the pair's push, and the prime's runs the prime's records push naming runSlug.
func pushRun(t *testing.T, h *takeoverHub, worktree, runSlug string, here fabriclayout.MachineNames) error {
	t.Helper()

	boardkit.InstallReplay(t)
	location := h.pair
	if worktree == h.primeRecords {
		location = h.hub.Location
	}
	// No row records a failed push, so none may mail one.
	options := fabricengine.SyncOptions{Notifier: func(_ string, notice fabriclayout.PushNotice) (bool, error) {
		t.Errorf("push mailed %q; want no mail", notice.Line)
		return true, nil
	}}
	_, err := fabricengine.PushPairAnchored(location, options, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded, RunSlug: runSlug, Here: here})
	return err
}

// TestRejectedRecordsPush_ReadsTheTakeover drives a rejected records push against origin's record of the run,
// and the reads of that record's tip by the parent and by the pair itself.
// Each row names the rule it alone guards.
// The rows that touch their own pair alone share one hub and run in sequence.
func TestRejectedRecordsPush_ReadsTheTakeover(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	shared := newTakeoverHub(t, "takeover-shared")
	const slug = "takeover-read"
	const takenOver, other, ended = "run-taken", "run-other", "run-ended"
	entry := shedengine.Takeover{Machine: "oslo", Subject: "sub", At: "2026-11-16T10:00:00Z"}
	wantEntry := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "sub", At: "2026-11-16T10:00:00Z"}
	here := fabriclayout.MachineNames{Current: "neve"}

	requireNoFailedPush := func(t *testing.T, h *takeoverHub) {
		t.Helper()
		if failed, err := fabricengine.ListFailedPushes(h.hub.Location.HubPath); err != nil || len(failed) != 0 {
			t.Errorf("failed-push records = %+v, %v; want none", failed, err)
		}
	}
	requireTip := func(t *testing.T, repo, ref, want string) {
		t.Helper()
		if got := gitkit.RevParse(t, repo, ref); got != want {
			t.Errorf("%s of %s = %s; want %s", ref, repo, got, want)
		}
	}
	mark := func(t *testing.T, h *takeoverHub, run string) {
		t.Helper()
		err := fabricengine.WriteHandOverMark(h.hub.Location.HubPath, run, fabriclayout.HandOverMark{Machine: entry.Machine, At: entry.At, Written: time.Now()})
		if err != nil {
			t.Fatalf("WriteHandOverMark(%q): %v", run, err)
		}
	}

	// divergedPair is a pushed pair with a local commit on each side, whose records branch origin moved with the entry.
	type divergedPair struct {
		*takeoverHub
		codeBranch, recordsBranch     string
		codeOrigin, recordsOrigin     string
		localCodeTip, localRecordsTip string
	}
	newDivergedPair := func(t *testing.T, slug string) *divergedPair {
		t.Helper()
		h := addTakeoverPair(t, shared, slug)
		d := &divergedPair{takeoverHub: h}
		if err := pushRun(t, h, h.pairRecords, "", fabriclayout.MachineNames{}); err != nil {
			t.Fatalf("priming push error = %v; want nil", err)
		}
		d.codeBranch = gitkit.CurrentBranch(t, h.pair.WorktreePath())
		d.recordsBranch = gitkit.CurrentBranch(t, h.pairRecords)
		d.codeOrigin = gitkit.RevParse(t, h.hub.CodeBare, "refs/heads/"+d.codeBranch)
		d.localCodeTip = gitkit.CommitFile(t, h.pair.WorktreePath(), "code-file.txt", "code\n", "code transition")
		d.localRecordsTip = gitkit.CommitFile(t, h.pairRecords, "records-file.txt", "records\n", "records transition")
		d.recordsOrigin = plantShedTakeover(t, h, h.pairRecords, slug, entry)
		return d
	}
	requireNothingPushed := func(t *testing.T, d *divergedPair) {
		t.Helper()
		requireTip(t, d.hub.RecordsBare, "refs/heads/"+d.recordsBranch, d.recordsOrigin)
		requireTip(t, d.hub.CodeBare, "refs/heads/"+d.codeBranch, d.codeOrigin)
		requireTip(t, d.pairRecords, "HEAD", d.localRecordsTip)
		requireNoFailedPush(t, d.takeoverHub)
	}

	// primeAhead is a hub whose prime records branch holds one unpushed transition per run.
	// Its origin has moved past that branch, so the prime's next push is rejected.
	// A rejected push of the prime's records carries every batten run's commits, so it reads each run's takeover.
	primeAhead := func(t *testing.T, runs ...string) (h *takeoverHub, branch string) {
		t.Helper()
		h = newTakeoverHub(t, slug)
		branch = gitkit.CurrentBranch(t, h.primeRecords)
		gitkit.Git(t, h.primeRecords, "push", "--set-upstream", "origin", branch)
		for _, run := range runs {
			_, statusRel, err := shedrun.TreeRunFileRels(run)
			if err != nil {
				t.Fatalf("TreeRunFileRels(%q): %v", run, err)
			}
			message := "transition of " + run + "\n\n" + fabriclayout.TransitionTrailerKey + ": " + run
			gitkit.CommitFile(t, h.primeRecords, path.Join(path.Dir(statusRel), "transition.txt"), run+"\n", message)
		}
		gitkit.CommitOnBare(t, h.hub.RecordsBare, branch, "other.txt", "other\n", "another machine's commit")
		return h, branch
	}
	requireTakeoversError := func(t *testing.T, h *takeoverHub, err error) {
		t.Helper()
		var takeovers *fabricengine.TakeoversError
		if !errors.As(err, &takeovers) {
			t.Fatalf("push error = %v; want a *TakeoversError", err)
		}
		if len(takeovers.Takeovers) != 1 || takeovers.Takeovers[0].Slug != takenOver || takeovers.Takeovers[0].Entry != wantEntry || takeovers.Takeovers[0].RecordsWorktree != h.primeRecords {
			t.Errorf("TakeoversError = %+v; want the one run %q with entry %+v at %s", takeovers.Takeovers, takenOver, wantEntry, h.primeRecords)
		}
	}
	// requireLandedWithout fails the test unless origin holds the local tip, the other run's commit and none of absent.
	requireLandedWithout := func(t *testing.T, h *takeoverHub, branch string, absent ...string) {
		t.Helper()
		subjects := strings.Split(gitkit.Git(t, h.hub.RecordsBare, "log", "--format=%s", branch), "\n")
		if !slices.Contains(subjects, "transition of "+other) {
			t.Errorf("origin records history = %q; want the other run's commit", subjects)
		}
		for _, run := range absent {
			if slices.Contains(subjects, "transition of "+run) {
				t.Errorf("origin records history = %q; want no commit of the run %q", subjects, run)
			}
		}
		requireTip(t, h.hub.RecordsBare, "refs/heads/"+branch, gitkit.RevParse(t, h.primeRecords, "HEAD"))
		requireNoFailedPush(t, h)
	}

	// Not parallel: the row shares a hub.
	t.Run("AnEntryNamingAnotherMachineStopsThePairsPushWithNothingPushed", func(t *testing.T) {
		const slug = "diverged-other-machine"
		d := newDivergedPair(t, slug)

		err := pushRun(t, d.takeoverHub, d.pairRecords, "", here)

		var takeover *fabricengine.TakeoverError
		if !errors.As(err, &takeover) || errors.Is(err, fabricengine.ErrHandedOver) {
			t.Fatalf("push error = %v; want a *TakeoverError and no ErrHandedOver", err)
		}
		if takeover.Slug != slug || takeover.Entry != wantEntry || takeover.RecordsWorktree != d.pairRecords {
			t.Errorf("TakeoverError = %+v; want slug %q, entry %+v and worktree %s", takeover, slug, wantEntry, d.pairRecords)
		}
		requireNothingPushed(t, d)
	})

	// Not parallel: the row shares a hub.
	t.Run("AMarkNamingTheEntrysMachineStopsThePushAsHandedOver", func(t *testing.T) {
		const slug = "diverged-marked"
		d := newDivergedPair(t, slug)
		mark(t, d.takeoverHub, slug)

		err := pushRun(t, d.takeoverHub, d.pairRecords, "", here)

		if !errors.Is(err, fabricengine.ErrHandedOver) {
			t.Fatalf("push error = %v; want an error wrapping ErrHandedOver", err)
		}
		requireNothingPushed(t, d)
	})

	// Not parallel: the row shares a hub.
	t.Run("ZeroMachineNamesLeaveTheEntryUnreadAndThePushLands", func(t *testing.T) {
		d := newDivergedPair(t, "diverged-unread")

		if err := pushRun(t, d.takeoverHub, d.pairRecords, "", fabriclayout.MachineNames{}); err != nil {
			t.Fatalf("push error = %v; want nil", err)
		}

		replayed := gitkit.RevParse(t, d.pairRecords, "HEAD")
		if replayed == d.recordsOrigin {
			t.Errorf("local records tip = %s; want the local commit replayed past the takeover commit", replayed)
		}
		requireTip(t, d.hub.RecordsBare, "refs/heads/"+d.recordsBranch, replayed)
		requireTip(t, d.hub.CodeBare, "refs/heads/"+d.codeBranch, d.localCodeTip)
	})

	t.Run("APrimeRunTakenOverStopsThePrimePush", func(t *testing.T) {
		t.Parallel()
		h, branch := primeAhead(t, takenOver, other)
		originTip := plantShedTakeover(t, h, h.primeRecords, takenOver, entry)
		localTip := gitkit.RevParse(t, h.primeRecords, "HEAD")

		err := pushRun(t, h, h.primeRecords, "", here)

		requireTakeoversError(t, h, err)
		requireTip(t, h.hub.RecordsBare, "refs/heads/"+branch, originTip)
		requireTip(t, h.primeRecords, "HEAD", localTip)
		requireNoFailedPush(t, h)
	})

	t.Run("APushNamingAnotherRunStillReadsTheTakenOverRun", func(t *testing.T) {
		t.Parallel()
		h, branch := primeAhead(t, takenOver, other)
		originTip := plantShedTakeover(t, h, h.primeRecords, takenOver, entry)

		err := pushRun(t, h, h.primeRecords, other, here)

		requireTakeoversError(t, h, err)
		requireTip(t, h.hub.RecordsBare, "refs/heads/"+branch, originTip)
		requireNoFailedPush(t, h)
	})

	t.Run("AHandedOverRunsCommitsAreSetAsideAndTheOthersLand", func(t *testing.T) {
		t.Parallel()
		h, branch := primeAhead(t, takenOver, other)
		plantShedTakeover(t, h, h.primeRecords, takenOver, entry)
		mark(t, h, takenOver)

		if err := pushRun(t, h, h.primeRecords, "", here); err != nil {
			t.Fatalf("push error = %v; want nil", err)
		}

		requireLandedWithout(t, h, branch, takenOver)
	})

	t.Run("ARunOriginEndedAndARunHandedOverAreBothSetAsideInOneReplay", func(t *testing.T) {
		t.Parallel()
		h, branch := primeAhead(t, takenOver, ended, other)
		plantShedTakeover(t, h, h.primeRecords, takenOver, entry)
		boardkit.InstallReplay(t)
		// A second clone writes the entry, so this hub's board learns of it only by fetching.
		second := hubforge.CloneSecond(t, h.hub)
		cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: second.BoardDir()}, "board")
		if err != nil {
			t.Fatalf("load board config: %v", err)
		}
		cfg.Path = second.BoardDir()
		board := boardengine.New(cfg)
		if _, err := board.UpsertTask(map[string]any{"slug": ended, "title": ended, "kind": "task", "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed the board entry %s: %v", ended, err)
		}
		done := "done"
		if err := board.SetStatusPushed(t.Context(), ended, &done); err != nil {
			t.Fatalf("mark %s done on origin: %v", ended, err)
		}
		mark(t, h, takenOver)

		if err := pushRun(t, h, h.primeRecords, "", here); err != nil {
			t.Fatalf("push error = %v; want nil", err)
		}

		requireLandedWithout(t, h, branch, takenOver, ended)
	})

	t.Run("AFailedTakeoverReadOwesThePushWithNothingPushedOrRecorded", func(t *testing.T) {
		t.Parallel()
		h, branch := primeAhead(t, takenOver, other)
		_, statusRel, err := shedrun.TreeRunFileRels(takenOver)
		if err != nil {
			t.Fatalf("TreeRunFileRels(%q): %v", takenOver, err)
		}
		originTip := gitkit.CommitOnBare(t, h.hub.RecordsBare, branch, statusRel, "{not json", "unreadable status of "+takenOver)

		err = pushRun(t, h, h.primeRecords, "", here)

		if !errors.Is(err, fabricengine.ErrTakeoverPassOwed) || !fabricengine.IsPushOwed(err) {
			t.Fatalf("push error = %v; want an owed error wrapping ErrTakeoverPassOwed", err)
		}
		requireTip(t, h.hub.RecordsBare, "refs/heads/"+branch, originTip)
		requireNoFailedPush(t, h)
	})

	// The parent's status read takes the entry from the record's bytes at its upstream tip, and names that place.
	t.Run("TheParentsStatusReadTakesTheEntryFromItsUpstreamTip", func(t *testing.T) {
		t.Parallel()
		const slug = "moved-run"
		h := newTakeoverHub(t, slug)
		gitkit.Git(t, h.primeRecords, "push", "--set-upstream", "origin", gitkit.CurrentBranch(t, h.primeRecords))
		entry := shedengine.Takeover{Machine: "oslo", Subject: "sub", At: "2026-11-17T10:00:00Z"}
		tip := plantShedTakeover(t, h, h.primeRecords, slug, entry)
		_, statusRel, err := shedrun.TreeRunFileRels(slug)
		if err != nil {
			t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
		}

		data, at, found, err := fabricengine.OriginParentRunStatus(h.hub.Location, slug, "")

		if err != nil || !found {
			t.Fatalf("OriginParentRunStatus() = found %v, %v; want the record", found, err)
		}
		if want := fmt.Sprintf("%s at %s in %s", statusRel, tip, h.primeRecords); at != want {
			t.Errorf("OriginParentRunStatus() at = %q; want %q", at, want)
		}
		status, err := shedengine.ParseStatusTolerant(data)
		if err != nil || status.Takeover == nil || *status.Takeover != entry {
			t.Errorf("record = %+v, %v; want the takeover %+v", status, err, entry)
		}
	})

	// A pair's own run is judged by the status record at its records branch's fetched upstream tip.
	upstreamTests := []struct {
		name string
		slug string
		// upstream is the state of the status origin's tip holds, empty when it holds no status.
		upstream shedengine.State
		want     bool
	}{
		{"ACheckedOutUnfinishedStatusWithADoneUpstreamReadsFinished", "judged-done", shedengine.StateDone, false},
		{"ARunningUpstreamReadsUnfinished", "judged-running", shedengine.StateRunning, true},
		{"AnUpstreamWithNoStatusReadsFinished", "judged-absent", "", false},
	}
	for _, tt := range upstreamTests {
		// Not parallel: the row shares a hub.
		t.Run(tt.name, func(t *testing.T) {
			h := addTakeoverPair(t, shared, tt.slug)
			_, statusRel, err := shedrun.TreeRunFileRels(tt.slug)
			if err != nil {
				t.Fatalf("TreeRunFileRels(%q): %v", tt.slug, err)
			}
			branch := gitkit.CurrentBranch(t, h.pairRecords)
			gitkit.Git(t, h.pairRecords, "push", "--set-upstream", "origin", branch)
			writeShedStatus(t, filepath.Join(h.pairRecords, filepath.FromSlash(statusRel)), filepath.Join(t.TempDir(), "local.lock"),
				shedengine.Status{State: shedengine.StateRunning})
			gitkit.Git(t, h.pairRecords, "add", statusRel)
			gitkit.Git(t, h.pairRecords, "commit", "-m", "local run status")
			if tt.upstream == "" {
				gitkit.CommitOnBare(t, h.hub.RecordsBare, branch, "unrelated.txt", "x\n", "another machine's unrelated commit")
			} else {
				written := filepath.Join(t.TempDir(), "status.json")
				writeShedStatus(t, written, written+".lock", shedengine.Status{State: tt.upstream})
				content, err := os.ReadFile(written)
				if err != nil {
					t.Fatalf("ReadFile(%s): %v", written, err)
				}
				gitkit.CommitOnBare(t, h.hub.RecordsBare, branch, statusRel, string(content), "another machine's run status")
			}
			gitkit.Git(t, h.pairRecords, "fetch")
			names, err := fabricengine.RepoWiredNames(h.pair)
			if err != nil {
				t.Fatalf("RepoWiredNames: %v", err)
			}

			got, err := fabricengine.UpstreamRunUnfinished(h.pair, names)

			if err != nil || got != tt.want {
				t.Errorf("UpstreamRunUnfinished() = %v, %v; want %v, nil", got, err, tt.want)
			}
		})
	}
}

// plantTransitions commits one transition of slug per entry of codeTips in the records worktree at recordsDir.
// It commits them oldest first and pushes them.
// Transition i holds a running status with i+1 history entries.
// Its commit names codeTips[i] and slug in its trailers.
// It returns the commits' SHAs, oldest first.
func plantTransitions(t *testing.T, recordsDir, slug string, codeTips []string) []string {
	t.Helper()

	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
	}
	statusPath := filepath.Join(recordsDir, filepath.FromSlash(statusRel))
	lockPath := filepath.Join(t.TempDir(), "status.lock")

	var history []shedengine.HistoryEntry
	var commits []string
	for i, tip := range codeTips {
		history = append(history, shedengine.HistoryEntry{
			Producer: "Planner",
			Outcome:  shedengine.Done,
			At:       fmt.Sprintf("2026-11-16T09:%02d:00Z", i),
			Machine:  "bergen",
		})
		writeShedStatus(t, statusPath, lockPath, shedengine.Status{
			CurrentProducer: "Implementer",
			State:           shedengine.StateRunning,
			History:         history,
		})
		message := fmt.Sprintf("transition %d\n\n%s: %s\n%s: %s", i, hubforge.CodeTipTrailerKey, tip, fabriclayout.TransitionTrailerKey, slug)
		gitkit.MustRun(t, recordsDir, "git", "add", statusRel)
		gitkit.MustRun(t, recordsDir, "git", "commit", "-m", message)
		commits = append(commits, gitkit.RevParse(t, recordsDir, "HEAD"))
	}
	gitkit.MustRun(t, recordsDir, "git", "push", "--set-upstream", "origin", gitkit.CurrentBranch(t, recordsDir))
	return commits
}

// statusAfterReturn is the status file a return to the first planted transition leaves.
// It holds a key the status type does not declare.
const statusAfterReturn = `{
  "current_producer": "Implementer",
  "state": "running",
  "error": "",
  "pause_requested": false,
  "activity": {
    "now": "",
    "last": "",
    "wait": ""
  },
  "history": [
    {
      "producer": "Planner",
      "outcome": "done",
      "output": "",
      "at": "2026-11-16T09:00:00Z",
      "machine": "bergen"
    }
  ],
  "undeclared_key": {
    "kept": true
  }
}`

// TestReturnToPreviousTransition drives a run's return to its previous transition against shed's status records.
// Each row names the rule it alone guards.
// The rows touch their own pair alone, so they share one hub and run in sequence.
func TestReturnToPreviousTransition(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	shared := newTakeoverHub(t, "return-shared")

	// The return writes the status in shed's own layout, keeps an undeclared key and commits the file byte for byte.
	// Not parallel: the row shares a hub.
	t.Run("KeepsTheStatusFileBytes", func(t *testing.T) {
		const slug = "returned-run"
		f := addTakeoverPair(t, shared, slug)
		_, statusRel, err := shedrun.TreeRunFileRels(slug)
		if err != nil {
			t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
		}
		plantTransitions(t, f.pairRecords, slug, []string{strings.Repeat("a", 40), strings.Repeat("b", 40)})
		path := filepath.Join(f.pairRecords, filepath.FromSlash(statusRel))
		err = state.UpdateJSON(path, shedrun.StatusLock(f.pair, slug), func(cur map[string]json.RawMessage, _ bool) (map[string]json.RawMessage, error) {
			cur["undeclared_key"] = json.RawMessage(`{"kept":true}`)
			return cur, nil
		})
		if err != nil {
			t.Fatalf("UpdateJSON(%s): %v", path, err)
		}

		returned, err := fabricengine.ReturnToPreviousTransition(f.pair, slug)

		if err != nil || !returned {
			t.Fatalf("ReturnToPreviousTransition() = %v, %v; want true, nil", returned, err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", path, err)
		}
		if string(got) != statusAfterReturn {
			t.Errorf("status file %s = %q; want %q", path, got, statusAfterReturn)
		}
		// Equal blob ids mean the commit holds the file byte for byte.
		committed := gitkit.Git(t, f.pairRecords, "rev-parse", "HEAD:"+statusRel)
		if local := gitkit.Git(t, f.pairRecords, "hash-object", "--no-filters", path); committed != local {
			t.Errorf("blob of %s at HEAD = %s; want that of the local file, %s", statusRel, committed, local)
		}
	})

	// givenUp is a pushed pair whose records branch holds two transitions of slug and a later commit marking none.
	// The first transition names the tip origin's code branch holds, and the second a commit only the pair holds.
	type givenUp struct {
		*takeoverHub
		codeBranch, first, second, codeHead string
	}
	newGivenUp := func(t *testing.T, slug string) *givenUp {
		t.Helper()
		f := addTakeoverPair(t, shared, slug)
		if err := pushRun(t, f, f.pairRecords, "", fabriclayout.MachineNames{}); err != nil {
			t.Fatalf("priming push error = %v; want nil", err)
		}
		g := &givenUp{takeoverHub: f, codeBranch: gitkit.CurrentBranch(t, f.pair.WorktreePath())}
		g.first = gitkit.RevParse(t, f.hub.CodeBare, "refs/heads/"+g.codeBranch)
		g.second = gitkit.CommitFile(t, f.pair.WorktreePath(), "second.txt", "second\n", "second tip")
		plantTransitions(t, f.pairRecords, slug, []string{g.first, g.second})
		g.codeHead = gitkit.CommitFile(t, f.pair.WorktreePath(), "later.txt", "later\n", "later local code")
		gitkit.CommitFile(t, f.pairRecords, "note.txt", "note\n", "records note\n\n"+hubforge.CodeTipTrailerKey+": "+g.second)
		gitkit.Git(t, f.pairRecords, "push")
		return g
	}

	// The commit holds the previous transition's status and names its tip, skipping a commit that marks no transition.
	// Not parallel: the row shares a hub.
	t.Run("CommitsThePreviousTransitionsStatusAndNamesItsTipNotThePairsCodeHead", func(t *testing.T) {
		const slug = "giveup-commit"
		g := newGivenUp(t, slug)
		_, statusRel, err := shedrun.TreeRunFileRels(slug)
		if err != nil {
			t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
		}

		returned, err := fabricengine.ReturnToPreviousTransition(g.pair, slug)

		if err != nil || !returned {
			t.Fatalf("ReturnToPreviousTransition(%q) = %v, %v; want true, nil", slug, returned, err)
		}
		message := gitkit.Git(t, g.pairRecords, "log", "-1", "--format=%B")
		for _, want := range []string{
			hubforge.CodeTipTrailerKey + ": " + g.first,
			fabriclayout.TransitionTrailerKey + ": " + slug,
		} {
			if !strings.Contains(message, want) {
				t.Errorf("commit message = %q; want it to hold %q", message, want)
			}
		}
		for _, unwanted := range []string{g.second, g.codeHead} {
			if strings.Contains(message, unwanted) {
				t.Errorf("commit message = %q; want it to name neither the given-up tip nor the pair's code HEAD (%s)", message, unwanted)
			}
		}
		status, err := shedengine.ParseStatusTolerant([]byte(gitkit.Git(t, g.pairRecords, "show", "HEAD:"+statusRel)))
		if err != nil {
			t.Fatalf("decode the committed status: %v", err)
		}
		if len(status.History) != 1 {
			t.Errorf("committed status history = %+v; want the first transition's single entry", status.History)
		}
	})

	// Not parallel: the row shares a hub.
	t.Run("AGivenUpTipStaysOffOriginWhenTheOwingMachineHandsOver", func(t *testing.T) {
		const slug = "giveup-handover"
		g := newGivenUp(t, slug)
		if returned, err := fabricengine.ReturnToPreviousTransition(g.pair, slug); err != nil || !returned {
			t.Fatalf("ReturnToPreviousTransition(%q) = %v, %v; want true, nil", slug, returned, err)
		}
		gitkit.Git(t, g.pairRecords, "push")
		entry := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "sub", At: "2026-11-17T10:00:00Z"}

		res, err := fabricengine.HandOverTips(g.hub.Location, fabricengine.HandOverRequest{Slug: slug, Pair: g.pair, Entry: entry})

		if err != nil {
			t.Fatalf("HandOverTips() error = %v; want none", err)
		}
		if res.TipPushed {
			t.Errorf("HandOverTips() TipPushed = true; want false for a tip the last transition no longer names")
		}
		if got := gitkit.RevParse(t, g.hub.CodeBare, "refs/heads/"+g.codeBranch); got != g.first {
			t.Errorf("origin's code branch = %s; want %s, the tip the previous transition names", got, g.first)
		}
	})

	// Not parallel: the row shares a hub.
	t.Run("ASecondReturnThatCommitsNothingSaysSo", func(t *testing.T) {
		const slug = "giveup-again"
		g := newGivenUp(t, slug)
		if returned, err := fabricengine.ReturnToPreviousTransition(g.pair, slug); err != nil || !returned {
			t.Fatalf("ReturnToPreviousTransition(%q) = %v, %v; want true, nil", slug, returned, err)
		}

		returned, err := fabricengine.ReturnToPreviousTransition(g.pair, slug)

		if returned || err == nil || !strings.Contains(err.Error(), "already equals the previous transition's") {
			t.Errorf("ReturnToPreviousTransition() again = %v, %v; want false and an error saying nothing was committed", returned, err)
		}
	})
}

// statusAfterTakeover is the status file a takeover leaves, captured from a real run of it.
const statusAfterTakeover = `{
  "takeover": {
    "machine": "oslo",
    "subject": "beam",
    "at": "2026-11-17T10:00:00Z"
  },
  "activity": {
    "now": "",
    "last": "",
    "wait": ""
  },
  "current_producer": "Implementer",
  "error": "",
  "history": [
    {
      "producer": "Planner",
      "outcome": "done",
      "output": "",
      "at": "2026-11-16T09:00:00Z",
      "machine": "bergen"
    }
  ],
  "pause_requested": false,
  "state": "running",
  "undeclared_key": {
    "kept": true
  }
}`

func TestTakeOverRun_KeepsTheStatusFileBytes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "moved-run"
	f := newTakeoverHub(t, slug)
	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
	}
	branches := []struct {
		loc     *lymcwd.Location
		records string
	}{
		{f.pair, f.pairRecords},
		{f.hub.Location, f.primeRecords},
	}
	for _, branch := range branches {
		path := filepath.Join(branch.records, filepath.FromSlash(statusRel))
		lockPath := shedrun.StatusLock(branch.loc, slug)
		writeShedStatus(t, path, lockPath, shedengine.Status{
			CurrentProducer: "Implementer",
			State:           shedengine.StateRunning,
			History: []shedengine.HistoryEntry{
				{Producer: "Planner", Outcome: shedengine.Done, At: "2026-11-16T09:00:00Z", Machine: "bergen"},
			},
		})
		err := state.UpdateJSON(path, lockPath, func(cur map[string]json.RawMessage, _ bool) (map[string]json.RawMessage, error) {
			cur["undeclared_key"] = json.RawMessage(`{"kept":true}`)
			return cur, nil
		})
		if err != nil {
			t.Fatalf("UpdateJSON(%s): %v", path, err)
		}
		gitkit.MustRun(t, branch.records, "git", "add", statusRel)
		gitkit.MustRun(t, branch.records, "git", "commit", "-m", "run status")
		gitkit.MustRun(t, branch.records, "git", "push", "origin", gitkit.CurrentBranch(t, branch.records))
	}

	_, err = fabricengine.TakeOverRun(f.hub.Location, fabricengine.TakeOverRequest{
		Slug:    slug,
		Subject: "beam",
		Machine: "oslo",
		Pair:    f.pair,
		At:      time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("TakeOverRun() error = %v; want nil", err)
	}

	for _, branch := range branches {
		path := filepath.Join(branch.records, filepath.FromSlash(statusRel))
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", path, err)
		}
		if string(got) != statusAfterTakeover {
			t.Errorf("status file %s = %q; want %q", path, got, statusAfterTakeover)
		}
		// Equal blob ids mean origin's tip holds the file byte for byte.
		onOrigin := gitkit.Git(t, f.hub.RecordsBare, "rev-parse", gitkit.CurrentBranch(t, branch.records)+":"+statusRel)
		if local := gitkit.Git(t, branch.records, "hash-object", "--no-filters", path); onOrigin != local {
			t.Errorf("blob of %s at origin's tip = %s; want that of the local file, %s", statusRel, onOrigin, local)
		}
	}
}
