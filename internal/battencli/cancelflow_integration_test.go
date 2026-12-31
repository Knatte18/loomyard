// cancelflow_integration_test.go drives "lym batten cancel" over one three-pair hub.
// It walks a blocked run with no pair, a kept pair, a removed pair, an unfinished removal and the removal of a beam.

package battencli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runCancel runs "lym batten cancel" with args from cwd and returns its output.
func runCancel(t *testing.T, cwd string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	clihelp.ExecuteIn(Command(), cwd, &out, append([]string{"cancel"}, args...))
	return out.String()
}

// boardStatusOf reads the status of slug's board entry;
// found is false when the entry is absent.
func boardStatusOf(t *testing.T, h *hubforge.Hub, slug string) (status *string, found bool) {
	t.Helper()
	board, err := boardengine.OpenHub(h.Path)
	if err != nil {
		t.Fatalf("open the hub board: %v", err)
	}
	task, found, err := board.GetTask(slug)
	if err != nil {
		t.Fatalf("read the board entry of %q: %v", slug, err)
	}
	return task.Status, found
}

// committedRecord reads slug's batten record at the prime's records HEAD;
// found is false when the HEAD holds none.
func committedRecord(t *testing.T, h *hubforge.Hub, slug string) (record shedengine.Status, found bool) {
	t.Helper()
	data, found, err := fabricengine.CommittedAnchoredFile(h.Location, shedrun.StatusRel(h.Location, slug))
	if err != nil {
		t.Fatalf("read the committed record of %q: %v", slug, err)
	}
	if !found {
		return shedengine.Status{}, false
	}
	record, err = shedengine.ParseStatusTolerant(data)
	if err != nil {
		t.Fatalf("parse the committed record of %q: %v", slug, err)
	}
	return record, true
}

// pushPrimeRecords pushes the prime's records side to origin, which the detached push of a test binary never does.
func pushPrimeRecords(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	mustRunGit(t, h.PrimeRecords(), "push", "origin", "HEAD")
}

// originRecord reads slug's batten record from the prime's records branch on origin;
// found is false when it holds none.
func originRecord(t *testing.T, h *hubforge.Hub, slug string) (record shedengine.Status, found bool) {
	t.Helper()
	branch := strings.TrimSpace(mustRunGit(t, h.PrimeRecords(), "rev-parse", "--abbrev-ref", "HEAD"))
	rel := filepath.ToSlash(filepath.Join(h.Location.AnchorRel, shedrun.StatusRel(h.Location, slug)))
	data, err := gitexec.Run([]string{"--git-dir=.", "show", branch + ":" + rel}, h.RecordsBare)
	if err != nil {
		return shedengine.Status{}, false
	}
	record, err = shedengine.ParseStatusTolerant([]byte(data))
	if err != nil {
		t.Fatalf("parse the record of %q on origin: %v", slug, err)
	}
	return record, true
}

// overviewListsSlug reports whether the prime's dobby, which the prime's window draws, lists a run for slug.
func overviewListsSlug(t *testing.T, h *hubforge.Hub, slug string) bool {
	t.Helper()
	reader, err := NewDobbyViewReader(h.Location, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("place the prime's dobby: %v", err)
	}
	view, err := reader.Read(time.Now())
	if err != nil {
		t.Fatalf("read the prime's dobby: %v", err)
	}
	return slices.ContainsFunc(view.Runs, func(run dobbyengine.ViewRun) bool { return run.Slug == slug })
}

func TestBattenCancelFlowAcrossEveryRunShapeOverOneHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyRegistered(t, &threePairHub)
	boardkit.InstallReplay(t)

	t.Run("BlockedRunWithNoPair", func(t *testing.T) {
		const slug = "cancel-blocked"
		seedCancelRun(t, h, slug, battenrecipe.NameWorktreeCreate, shedengine.StateBlocked, "running · Worktree-Create")
		const guid = "guid-no-strand-holds"
		if err := sheddriver.WriteAttemptMarker(shedrun.TacklerMarker(h.Location, slug), sheddriver.AttemptMarker{Attempt: 1, StrandGUID: guid}); err != nil {
			t.Fatalf("write the tackler marker: %v", err)
		}
		if !overviewListsSlug(t, h, slug) {
			t.Fatal("the overview draws no line for the blocked run before the cancel; the check after it would prove nothing")
		}

		got := envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), slug))

		if got.Raw["records_removed"] != false || got.Raw["record_kept"] != true || got.Raw["claim_cleared"] != true || got.Raw["tackler_stopped"] != guid || got.Raw["end_only"] != false || got.Raw["pair_removed"] != false {
			t.Errorf("envelope = %v; want the record kept, the claim cleared, the tackler stopped and nothing end-only", got.Raw)
		}
		if got.Raw["state"] != "blocked" || got.Raw["row"] != battenrecipe.NameWorktreeCreate {
			t.Errorf("envelope state, row = %v, %v; want blocked at Worktree-Create", got.Raw["state"], got.Raw["row"])
		}
		record, found := committedRecord(t, h, slug)
		if !found || record.State != shedengine.StateCancelled || record.Cancel == nil || record.Cancel.Finish == nil || record.Cancel.Finish.Remove {
			t.Errorf("committed record = %+v, found %v; want state cancelled with a finish that kept the pair", record, found)
		}
		if status, found := boardStatusOf(t, h, slug); !found || status == nil || *status != boardengine.StatusDraft {
			t.Errorf("board entry status = %v, found %v; want the entry kept as a draft", status, found)
		}
		if reading, err := readCancelMarker(h.Location, slug); err != nil || reading.Present {
			t.Errorf("readCancelMarker() = %+v, %v; want no cancel under way after a finished cancel", reading, err)
		}

		envelope.RequireErr(t, runCancel(t, h.PrimeWorktree(), slug), "is already cancelled with its pair kept")

		got = envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), slug, "--remove"))

		if got.Raw["records_removed"] != true || got.Raw["record_kept"] != false {
			t.Errorf("envelope = %v; want the record removed and none kept", got.Raw)
		}
		if pathExists(shedrun.RunDir(h.Location, slug)) || pathExists(shedrun.TacklerMarker(h.Location, slug)) {
			t.Error("the run directory or the tackler marker survived the cancel with --remove")
		}
		if _, found := committedRecord(t, h, slug); found {
			t.Error("the committed record survived the cancel with --remove; want it gone from the records HEAD")
		}
		if overviewListsSlug(t, h, slug) {
			t.Error("the overview still draws a line for the removed run")
		}

		envelope.RequireErr(t, runCancel(t, h.PrimeWorktree(), slug), "nothing of "+slug+" is left to cancel")

		// A blocked run whose directory is committed and then deleted on disk has no pair or claim.
		// Its only outstanding step is the deletion of its records.
		const deleted = "cancel-deleted-on-disk"
		seedCancelRun(t, h, deleted, battenrecipe.NameWorktreeCreate, shedengine.StateBlocked, "running · Worktree-Create")
		board, err := boardengine.OpenHub(h.Path)
		if err != nil {
			t.Fatalf("open the hub board: %v", err)
		}
		if err := board.SetStatus(deleted, nil); err != nil {
			t.Fatalf("clear the claim of %q: %v", deleted, err)
		}
		// The run's record still stands, so a user's draft over the cleared status is refused.
		config, err := hubboard.Config(h.Location)
		if err != nil {
			t.Fatalf("load the board config: %v", err)
		}
		draft := boardengine.StatusDraft
		var draftErr *boardengine.RunDraftError
		if _, _, err := boardengine.New(config).SetStatusReleasingProject(deleted, &draft); !errors.As(err, &draftErr) {
			t.Fatalf("draft of %q under its run error = %v; want a *RunDraftError", deleted, err)
		}
		if status, found := boardStatusOf(t, h, deleted); !found || status != nil {
			t.Fatalf("board entry status = %v, found %v; want it left cleared", status, found)
		}
		if err := os.RemoveAll(shedrun.RunDir(h.Location, deleted)); err != nil {
			t.Fatalf("delete the run directory of %q: %v", deleted, err)
		}

		got = envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), deleted))

		if got.Raw["record_kept"] != false || got.Raw["pair_removed"] != false {
			t.Errorf("envelope = %v; want no record to keep and no pair", got.Raw)
		}
		if _, found := committedRecord(t, h, deleted); found {
			t.Error("the committed record of the run deleted on disk survived; want its deletion committed")
		}

		// A cancel that stops after its intent was committed leaves a cancelling run, which origin's copy of the record shows.
		const stopped = "cancel-stopped"
		seedCancelRun(t, h, stopped, battenrecipe.NameWorktreeCreate, shedengine.StateBlocked, "running · Worktree-Create")
		deps, err := hubCancelDeps(h.Location, stopped)
		if err != nil {
			t.Fatalf("hubCancelDeps(%s): %v", stopped, err)
		}
		deps.EndForCancel = func(context.Context, pairteardown.CancelRequest) (pairteardown.CancelResult, error) {
			return pairteardown.CancelResult{}, errors.New("the cancel stopped after its intent was committed")
		}
		if _, err := cancelRun(context.Background(), stopped, false, deps); err == nil {
			t.Fatal("cancelRun() error = nil; want the stopped cancel's error")
		}
		pushPrimeRecords(t, h)
		origin, found := originRecord(t, h, stopped)
		if !found {
			t.Fatalf("origin's records branch holds no record of %q; want the committed intent", stopped)
		}
		if derived := runfsm.Derive(runfsm.Records{Batten: origin, BattenFound: true}).State; derived != runfsm.Cancelling {
			t.Errorf("state derived from origin's record = %q; want %q", derived, runfsm.Cancelling)
		}

		// The run's own driver then lands the work, so another cancel drops the intent and leaves the landing to the run.
		landed := origin
		landed.CurrentProducer, landed.State = battenrecipe.NameWorktreeTeardown, shedengine.StateRunning
		if err := state.WriteJSON(shedrun.StatusFile(h.Location, stopped), shedrun.StatusLock(h.Location, stopped), landed); err != nil {
			t.Fatalf("write the landed status of %q: %v", stopped, err)
		}

		envelope.RequireErr(t, runCancel(t, h.PrimeWorktree(), stopped), `way forward: run "lym batten run `+stopped+`" to finish the landing`)

		record, found = committedRecord(t, h, stopped)
		if !found || record.Cancel != nil || record.CurrentProducer != battenrecipe.NameWorktreeTeardown || record.State != shedengine.StateRunning {
			t.Errorf("committed record = %+v, found %v; want it running at Worktree-Teardown with no cancel intent", record, found)
		}
		if err := hubStartGuard(h.Location, stopped).refuse(stopped, "run", record, found, false); err != nil {
			t.Errorf("start guard of the run = %v; want nil once the cancel dropped its intent", err)
		}

		// A cancel that stops after its finish was committed still owes the claim, which the command it names clears.
		const halfFinished = "cancel-half-finished"
		seedCancelRun(t, h, halfFinished, battenrecipe.NameWorktreeCreate, shedengine.StateBlocked, "running · Worktree-Create")
		deps, err = hubCancelDeps(h.Location, halfFinished)
		if err != nil {
			t.Fatalf("hubCancelDeps(%s): %v", halfFinished, err)
		}
		deps.ClearClaim = func() (bool, bool, error) { return false, false, errors.New("the cancel stopped here") }
		if _, err := cancelRun(context.Background(), halfFinished, false, deps); err == nil {
			t.Fatal("cancelRun() error = nil; want the stopped cancel's error")
		}

		envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), halfFinished))

		if status, _ := boardStatusOf(t, h, halfFinished); status == nil || *status != boardengine.StatusDraft {
			t.Errorf("board entry status = %v; want draft once the stopped cancel is run again", status)
		}
		if record, found := committedRecord(t, h, halfFinished); !found || record.Cancel == nil || record.Cancel.Finish == nil {
			t.Errorf("committed record = %+v, found %v; want it kept with its finish", record, found)
		}
		envelope.RequireErr(t, runCancel(t, h.PrimeWorktree(), halfFinished), "is already cancelled with its pair kept")
	})

	t.Run("RemoveTearsDownPairAndBranch", func(t *testing.T) {
		const slug = "beta"
		seedCancelRun(t, h, slug, battenrecipe.NameRunShed, shedengine.StatePaused, "running · Run-Shed")

		worktree := h.PairCodeWorktree(slug)
		branch := pairBranch(t, h, slug)
		// The branch ends with no net change against its parent, so a merge of it would change nothing.
		gitkit.CommitFile(t, worktree, "unlanded.txt", "unlanded\n", "test: unlanded task work")
		mustRunGit(t, worktree, "revert", "--no-edit", "HEAD")
		tip := strings.TrimSpace(mustRunGit(t, worktree, "rev-parse", "HEAD"))
		mustRunGit(t, worktree, "push", "origin", branch)
		if err := os.WriteFile(filepath.Join(worktree, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		pauseGeometry, err := hubgeom.PauseGeometry(h.Location)
		if err != nil {
			t.Fatalf("resolve the pause geometry: %v", err)
		}
		now := time.Now()
		if _, err := pauserecord.Update(pauseGeometry.RecordPath, now, func(record *pauserecord.Record) error {
			record.Live = append(record.Live, pauserecord.Entry{Scope: slug, Caller: "orch", PausedAt: now, GraceEnd: now.Add(time.Hour)})
			return nil
		}); err != nil {
			t.Fatalf("write the slug's pause entry: %v", err)
		}

		got := envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), slug, "--remove"))

		if got.Raw["pair_removed"] != true || got.Raw["claim_cleared"] != true || got.Raw["records_removed"] != true || got.Raw["record_kept"] != false {
			t.Errorf("envelope = %v; want the pair removed, the claim cleared and the records removed with none kept", got.Raw)
		}
		if got.Raw["snapshot_tag"] == "" {
			t.Errorf("envelope = %v; want the snapshot tag of the uncommitted file", got.Raw)
		}
		if lifted, _ := got.Raw["lifted"].([]any); len(lifted) != 1 || lifted[0] != slug {
			t.Errorf("lifted = %v; want [%s]", got.Raw["lifted"], slug)
		}
		record, err := pauserecord.Read(pauseGeometry.RecordPath)
		if err != nil {
			t.Fatalf("read the pause record: %v", err)
		}
		if len(record.Live) != 0 {
			t.Errorf("live pause entries = %v; want the slug's entry lifted", record.Live)
		}
		if _, found := committedRecord(t, h, slug); found {
			t.Error("the committed record survived the cancel with --remove; want it deleted with the pair")
		}
		if pathExists(worktree) {
			t.Error("the task worktree survived the cancel with --remove")
		}
		if gitkit.BranchExists(t, h.PrimeWorktree(), branch) || gitkit.BranchExists(t, h.CodeBare, branch) {
			t.Errorf("task branch %q survived locally or on origin", branch)
		}
		wantTag := fabriclayout.ArchiveTagPrefix + slug + "/" + tip[:12]
		if tags := strings.Fields(gitkit.Git(t, h.CodeBare, "tag", "--list", fabriclayout.ArchiveTagPrefix+slug+"/*")); !slices.Contains(tags, wantTag) {
			t.Errorf("archive tags on origin = %v; want %s", tags, wantTag)
		}
		if status, _ := boardStatusOf(t, h, slug); status == nil || *status != boardengine.StatusDraft {
			t.Errorf("board entry status = %v; want draft", status)
		}
	})

	t.Run("KeptPairJudgeOnly", func(t *testing.T) {
		const slug = "alpha"
		seedCancelRun(t, h, slug, battenrecipe.NameRunShed, shedengine.StatePaused, "running · Run-Shed")

		sibling := h.PairRecordsSibling(slug)
		branch := strings.TrimSpace(mustRunGit(t, sibling, "rev-parse", "--abbrev-ref", "HEAD"))
		if err := os.WriteFile(filepath.Join(sibling, "ahead.txt"), []byte("ahead\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustRunGit(t, sibling, "add", "ahead.txt")
		mustRunGit(t, sibling, "commit", "-m", "test: advance the records branch")
		mustRunGit(t, sibling, "push", "origin", "HEAD:refs/heads/"+branch)
		mustRunGit(t, sibling, "reset", "--hard", "HEAD~1")
		oldTip := strings.TrimSpace(mustRunGit(t, sibling, "rev-parse", "HEAD"))

		// With the run's landing standing, the cancel is refused before its intent is committed.
		setLanding := func(landings []pushledger.Landing) {
			t.Helper()
			err := pushledger.Update(h.Path, pushledger.LandingKey, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
				return pushledger.Entry{Landings: landings}, len(landings) > 0, nil
			})
			if err != nil {
				t.Fatalf("write the landing entry: %v", err)
			}
		}
		setLanding([]pushledger.Landing{{Run: slug, Tip: oldTip, ParentBranch: "main", At: time.Unix(1, 0)}})
		envelope.RequireErr(t, runCancel(t, h.PrimeWorktree(), slug), "way forward: wait for the pusher")
		if record, _ := committedRecord(t, h, slug); record.Cancel != nil {
			t.Errorf("committed record = %+v; want no cancel intent after the refusal", record)
		}
		setLanding(nil)

		got := envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), slug))

		if got.Raw["pair_removed"] != false || got.Raw["claim_cleared"] != true || got.Raw["record_kept"] != true || got.Raw["records_removed"] != false {
			t.Errorf("envelope = %v; want the pair kept, the claim cleared and the record kept", got.Raw)
		}
		if want := `run "lym batten cancel ` + slug + ` --remove" before rerunning it`; got.Raw["way_forward"] != want {
			t.Errorf("way_forward = %v; want %q", got.Raw["way_forward"], want)
		}
		if tip := strings.TrimSpace(mustRunGit(t, sibling, "rev-parse", "HEAD")); tip != oldTip {
			t.Errorf("the local records branch moved from %s to %s; want a judge-only reconcile to move no ref", oldTip, tip)
		}
		if !pathExists(h.PairCodeWorktree(slug)) {
			t.Error("the task worktree is gone after a cancel without --remove")
		}
		if status, _ := boardStatusOf(t, h, slug); status == nil || *status != boardengine.StatusDraft {
			t.Errorf("board entry status = %v; want draft", status)
		}
		record, found := committedRecord(t, h, slug)
		if !found || record.State != shedengine.StateCancelled || record.Cancel == nil || record.Cancel.Finish == nil || record.Cancel.Finish.Remove {
			t.Errorf("committed record = %+v, found %v; want state cancelled with a finish that kept the pair", record, found)
		}

		pushPrimeRecords(t, h)
		origin, found := originRecord(t, h, slug)
		if !found || origin.State != shedengine.StateCancelled || origin.Cancel == nil || origin.Cancel.Finish == nil {
			t.Errorf("record on origin's records branch = %+v, found %v; want state cancelled with its finish", origin, found)
		}
	})

	// The kept pair of the step before is brought to the state of an unfinished removal:
	// its run records are deleted and the deletion committed,
	// and only its records branch is left on origin.
	// The re-runs then finish that removal.
	t.Run("FinishesAnUnfinishedRemoval", func(t *testing.T) {
		const slug = "alpha"
		branch := pairBranch(t, h, slug)
		recordsBranch := fabriclayout.RecordsBranchName(branch)
		if err := os.RemoveAll(shedrun.RunDir(h.Location, slug)); err != nil {
			t.Fatalf("delete the run directory of %q: %v", slug, err)
		}
		rels := []string{shedrun.SeedRel(h.Location, slug), shedrun.StatusRel(h.Location, slug)}
		if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), h.Location, rels, "test: delete the run of "+slug, fabricengine.EnvSyncOptions()); err != nil || !committed {
			t.Fatalf("commit the deletion of the run records: committed=%v err=%v", committed, err)
		}
		if _, found := committedRecord(t, h, slug); found {
			t.Fatalf("the committed record of %q survived its committed deletion; the fixture needs it gone", slug)
		}
		if _, err := h.Topology.Remove(h.Location, slug, true, false, ""); err != nil {
			t.Fatalf("Remove(%s): %v", slug, err)
		}
		if gitkit.BranchExists(t, h.CodeBare, branch) {
			gitkit.MustRun(t, h.CodeBare, "git", "update-ref", "-d", "refs/heads/"+branch)
		}
		if !gitkit.BranchExists(t, h.RecordsBare, recordsBranch) {
			t.Fatalf("origin holds no %q after the local removal; the fixture needs it", recordsBranch)
		}
		// The record a removal's teardown child leaves behind when it ends before its job does.
		recordPath := filepath.Join(filepath.Dir(fabriclayout.TeardownLockPath(h.Path, slug)), slug+".pending.json")
		record := fabriclayout.PendingTeardown{Slug: slug, Kind: "remove", HandedAt: time.Now(), Worktree: h.PrimeWorktree(), Rerun: "lym batten cancel " + slug + " --remove"}
		if err := state.WriteJSON(recordPath, recordPath+".lock", record); err != nil {
			t.Fatalf("write the pending teardown record: %v", err)
		}

		envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), slug, "--remove"))

		if gitkit.BranchExists(t, h.RecordsBare, recordsBranch) {
			t.Errorf("origin still holds %q after the cancel; want it deleted", recordsBranch)
		}

		envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), slug, "--remove"))

		if pending, err := fabricengine.PendingTeardowns(h.Path); err != nil || len(pending) != 0 {
			t.Errorf("PendingTeardowns() after the cancel of a gone pair = (%+v, %v); want none", pending, err)
		}
		envelope.RequireErr(t, runCancel(t, h.PrimeWorktree(), slug, "--remove"), "nothing of "+slug+" is left to cancel")
	})

	t.Run("RemoveOfABeamLeavesAPlainProject", func(t *testing.T) {
		const lone, member = "cancel-lone-beam", "cancel-beam-member"
		const slug = "gamma"
		board, err := boardengine.OpenHub(h.Path)
		if err != nil {
			t.Fatalf("open the hub board: %v", err)
		}
		for _, entry := range []map[string]any{
			{"slug": slug, "kind": "project"},
			{"slug": lone, "kind": "project"},
			{"slug": member, "kind": "task", "project": slug},
		} {
			entry["title"] = entry["slug"]
			entry["labels"] = []string{"bug"}
			if _, err := board.UpsertTask(entry); err != nil {
				t.Fatalf("seed board entry %v: %v", entry["slug"], err)
			}
		}
		machine, err := machinename.Name()
		if err != nil {
			t.Fatalf("machine name: %v", err)
		}
		if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{slug, lone}, Beam: true}); err != nil {
			t.Fatalf("flag the beam projects: %v", err)
		}
		seedRunRecords(t, h, slug, battenrecipe.NameRunShed, shedengine.StatePaused)

		got := envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), slug, "--remove"))

		if got.Raw["beam_ended"] != true || got.Raw["pair_removed"] != true {
			t.Errorf("envelope = %v; want the pair removed and the beam ended", got.Raw)
		}
		if tags := strings.Fields(gitkit.Git(t, h.CodeBare, "tag", "--list", fabriclayout.ArchiveTagPrefix+slug+"/*")); len(tags) != 0 {
			t.Errorf("archive tags on origin = %v; want none for a tip the parent contains", tags)
		}
		if warnings, _ := got.Raw["warnings"].([]any); slices.ContainsFunc(warnings, func(warning any) bool {
			text, _ := warning.(string)
			return strings.Contains(text, "the beam's orch was not stopped")
		}) {
			t.Errorf("warnings = %v; want no orch stop attempted on an unmarked pair", warnings)
		}
		ended, found, err := board.GetTask(slug)
		if err != nil || !found {
			t.Fatalf("GetTask(%s) = found %v, %v; want the project kept", slug, found, err)
		}
		if ended.Beam || ended.Recipe != "" || ended.OwnerMachine != "" || ended.BeamColor != "" {
			t.Errorf("beam, recipe, owner, colour = %v, %q, %q, %q; want false and all empty", ended.Beam, ended.Recipe, ended.OwnerMachine, ended.BeamColor)
		}
		kept, found, err := board.GetTask(member)
		if err != nil || !found || kept.Project != slug || kept.Status == nil || *kept.Status != boardengine.StatusDraft {
			t.Errorf("member = %+v, found %v, %v; want a draft still under %s", kept, found, err, slug)
		}
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "beam": false}); err != nil {
			t.Errorf("UpsertTask(%s, beam false) error = %v; want nil once the beam is ended", slug, err)
		}

		boardFile := filepath.Join(h.BoardDir(), "board.json")
		// Each subtest makes the board unreadable partway through a cancel,
		// and its end restores it.
		t.Run("FailedFlagClearNamesTheRerunAfterThePush", func(t *testing.T) {
			seedRunRecords(t, h, lone, battenrecipe.NameRunShed, shedengine.StatePaused)
			deps, err := hubCancelDeps(h.Location, lone)
			if err != nil {
				t.Fatalf("hubCancelDeps(%s): %v", lone, err)
			}
			push, pushed := deps.PushRecords, false
			deps.PushRecords = func() (bool, error) {
				owed, err := push()
				pushed = true
				permkit.Chmod(t, boardFile, 0)
				return owed, err
			}

			_, err = cancelRun(context.Background(), lone, true, deps)

			want := "could not clear the beam flag of " + lone
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), `run "lym batten cancel `+lone+` --remove" again`) {
				t.Errorf("cancelRun() error = %v; want %q naming the re-run", err, want)
			}
			if !pushed {
				t.Error("the records were not pushed before the failed flag clear")
			}
		})

		t.Run("UnreadableBoardRefusesTheFlagAloneCancel", func(t *testing.T) {
			deps, err := hubCancelDeps(h.Location, lone)
			if err != nil {
				t.Fatalf("hubCancelDeps(%s): %v", lone, err)
			}
			list := deps.LiveRecords
			deps.LiveRecords = func() ([]runproc.Record, error) {
				permkit.Chmod(t, boardFile, 0)
				return list()
			}

			_, err = cancelRun(context.Background(), lone, true, deps)

			if want := "could not read the board entry of " + lone; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("cancelRun() error = %v; want it to contain %q", err, want)
			}
		})

		got = envelope.RequireOK(t, runCancel(t, h.PrimeWorktree(), lone, "--remove"))

		if got.Raw["beam_ended"] != true {
			t.Errorf("envelope = %v; want the flag left alone cleared", got.Raw)
		}
	})
}
