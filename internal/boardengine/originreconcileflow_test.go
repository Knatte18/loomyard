// originreconcileflow_test.go covers the origin reconcile's flows that rest on the board:
// which runs origin's board has ended, to a Bolt pull and to a reconcile, and which entries it gives to another machine.
// Its hubs are hubforge hubs, and the other machine is a second clone of a hub's bare repositories.
// Cases that read independent entries share one hub and one reconcile, since a pair added per test is its main cost.
// The rules that judge a run ended are tier0 rows of the fabric core;
// a case here gets a pair only to show the engine reads the facts those rules take, or for a family of teardown effects.

package boardengine_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/fabrickit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOriginReconcileFlow drives the Bolt pull and the origin reconcile over runs origin's board ended or gave away.
func TestOriginReconcileFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"BoltPullsOfARunOriginPruned", endedSetRows},
		{"ReconcileOfEndedRuns", endedRunRows},
		{"ReconcileOfEntriesOwnedElsewhere", ownedElsewhereRows},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			row.run(t)
		})
	}
}

// endedSetRows drives Bolt pulls of a board whose local commit re-adds a run origin pruned.
// The rows run one after another on one hub, each on a run slug of its own;
// a row starts from the board the previous pull left level with origin.
// Each row names the engine read it alone guards.
func endedSetRows(t *testing.T) {
	const stamp = `,"created":"2026-01-02T03:04:05Z"`
	tests := []struct {
		name string
		slug string
		// added are the extra fields of the run's entry as origin first holds it.
		added string
	}{
		// The ended set is read from origin's ref: the local tip holds the run live.
		{"AnEntryPrunedOnOriginIsEndedEvenAfterLocalBoltFastForwardedPastTheRemoval", "a", stamp},
		// The run is found only by walking the ledger's history.
		{"AnEntryDoneAndThenPrunedOnOriginIsEnded", "c", stamp + `,"status":"done"`},
	}

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	boardkit.InstallReplay(t)
	board := h.BoardDir()
	branch := gitkit.CurrentBranch(t, board)
	onOrigin := func(t *testing.T, message string, entries ...string) {
		t.Helper()
		gitkit.CommitOnBare(t, h.RecordsBare, branch, boardengine.BoardFileRel(), boardkit.BoardFile(entries...), message)
	}
	var madeTags []string
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			onOrigin(t, "add the run", entryJSON(tt.slug, tt.added), entryJSON("b", ""))
			onOrigin(t, "prune the run", entryJSON("b", ""))
			gitkit.Git(t, board, "pull", "--ff-only")
			local := gitkit.CommitFile(t, board, boardengine.BoardFileRel(),
				boardkit.BoardFile(entryJSON(tt.slug, stamp), entryJSON("b", "")), "a local write of the pruned run")
			gitkit.CommitOnBare(t, h.RecordsBare, branch, "notes/up-"+tt.slug+".md", "up\n", "upstream work")

			skip, detail, err := fabricengine.NewBolt(board).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(h.Path))

			if err != nil || skip != "" {
				t.Fatalf("Pull() = %q, %q, %v; want the board brought up to date", skip, detail, err)
			}
			madeTags = append(madeTags, "set-aside/"+tt.slug+"/"+local[:12])
			want := slices.Sorted(slices.Values(madeTags))
			if got := strings.Fields(gitkit.Git(t, board, "tag", "--list", "set-aside/*")); !slices.Equal(got, want) {
				t.Errorf("set-aside tags after the %s row = %q; want %q", tt.slug, got, want)
			}
		})
	}
}

// publishBoard commits content as the local board, pushes it and returns the board's branch.
func publishBoard(t *testing.T, h *hubforge.Hub, content string) string {
	t.Helper()
	branch := gitkit.CurrentBranch(t, h.BoardDir())
	gitkit.CommitFile(t, h.BoardDir(), boardengine.BoardFileRel(), content, "base board")
	gitkit.Git(t, h.BoardDir(), "push", "origin", branch)
	return branch
}

// reconcileHub runs the origin reconcile over h, failing the test on error.
func reconcileHub(t *testing.T, h *hubforge.Hub, scope fabriclayout.ReconcileScope, seams fabricengine.OriginSeams, opts fabricengine.ReconcileOptions) fabriclayout.OriginReport {
	t.Helper()
	report, err := fabricengine.ReconcileOrigin(h.Location, scope, seams, opts)
	if err != nil {
		t.Fatalf("ReconcileOrigin(%+v) error = %v; want nil", scope, err)
	}
	return report
}

// entryOf returns the entry of slug, failing the test when the report holds none.
func entryOf(t *testing.T, report fabriclayout.OriginReport, slug string) fabriclayout.EntryOutcome {
	t.Helper()
	outcome, found := fabrickit.EntryOf(report, slug)
	if !found {
		t.Fatalf("report holds no entry %q; entries = %+v", slug, report.Entries)
	}
	return outcome
}

// branchOf returns the outcome of branch on the repository side repo, failing the test when the report holds none.
func branchOf(t *testing.T, report fabriclayout.OriginReport, repo, branch string) fabriclayout.BranchOutcome {
	t.Helper()
	outcome, found := fabrickit.BranchOf(report, repo, branch)
	if !found {
		t.Fatalf("report holds no %s branch %q; branches = %+v", repo, branch, report.Branches)
	}
	return outcome
}

// teardownRecorder records each teardown the reconcile asks for and passes it to the real teardown.
type teardownRecorder struct {
	calls []fabriclayout.EndedTeardown
}

// seams returns the hub's real origin seams with the teardown recorded.
// LivePair is left unset, so no pair reads live.
func (r *teardownRecorder) seams(tb testing.TB, h *hubforge.Hub) fabricengine.OriginSeams {
	tb.Helper()
	teardown, err := pairteardown.New(h.Location)
	if err != nil {
		tb.Fatalf("pairteardown.New: %v", err)
	}
	seams := teardown.OriginSeams(pairteardown.HubSeamOptions(h.Location))
	seams.LivePair = nil
	remove := seams.Teardown
	seams.Teardown = func(request fabriclayout.EndedTeardown) (fabriclayout.TeardownReport, error) {
		r.calls = append(r.calls, request)
		return remove(request)
	}
	return seams
}

func (r *teardownRecorder) slugsCalled() []string {
	var slugs []string
	for _, call := range r.calls {
		slugs = append(slugs, call.Slug)
	}
	return slugs
}

// callFor returns the teardown request of slug, failing the test when the recorder holds none.
func (r *teardownRecorder) callFor(t *testing.T, slug string) fabriclayout.EndedTeardown {
	t.Helper()
	for _, call := range r.calls {
		if call.Slug == slug {
			return call
		}
	}
	t.Fatalf("teardown calls = %v; want one for %s", r.slugsCalled(), slug)
	return fabriclayout.EndedTeardown{}
}

// endedRunRows covers which runs the origin reconcile reads as ended on origin's board.
// It also covers which of their pairs the reconcile tears down, in a hub scope and in a run scope.
// It covers what the reconcile sets aside on the Bolt and which failed-push records it drops.
// One hub holds a pair for each hub-scope case and one reconcile reads them all.
func endedRunRows(t *testing.T) {
	const done = `,"status":"done"`
	originBoard := func(t *testing.T, h *hubforge.Hub, entries ...string) string {
		t.Helper()
		return gitkit.CommitOnBare(t, h.RecordsBare, gitkit.CurrentBranch(t, h.BoardDir()), boardengine.BoardFileRel(), boardkit.BoardFile(entries...), "origin board")
	}
	pairStatus := func(t *testing.T, h *hubforge.Hub, slug, producer string, history ...string) {
		t.Helper()
		location, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}
		writeRunStatus(t, location, slug, producer, history...)
	}

	type endedRow struct {
		slug         string
		wantState    fabriclayout.EntryState
		wantRemoved  bool
		wantTeardown int
		wantHow      string
	}
	// requireEnded checks each row's entry in report and the teardown calls recorder holds for it.
	requireEnded := func(t *testing.T, report fabriclayout.OriginReport, recorder *teardownRecorder, rows []endedRow) {
		t.Helper()
		for _, tt := range rows {
			outcome := entryOf(t, report, tt.slug)
			if outcome.State != tt.wantState {
				t.Errorf("entry %s state = %q; want %q", tt.slug, outcome.State, tt.wantState)
			}
			if tt.wantState == fabriclayout.EntryEnded && outcome.Removed != tt.wantRemoved {
				t.Errorf("entry %s removed = %v; want %v", tt.slug, outcome.Removed, tt.wantRemoved)
			}
			if tt.wantHow != "" && outcome.How != tt.wantHow {
				t.Errorf("entry %s how = %q; want %q", tt.slug, outcome.How, tt.wantHow)
			}
			calls := slices.DeleteFunc(recorder.slugsCalled(), func(slug string) bool { return slug != tt.slug })
			if got := len(calls); got != tt.wantTeardown {
				t.Errorf("teardown calls for %s = %d; want %d", tt.slug, got, tt.wantTeardown)
			}
		}
	}

	t.Run("A hub reconcile reads each pair's own run record and tears down the pairs of entries origin's board ended", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		publishReconcilePairs(t, h, "land", "mine", "landed", "removed", "dirty", "finalize", "stopped", "plain")
		boardkit.InstallReplay(t)
		// ghost has a run record and no pair; plain has a pair and neither a run record nor a board entry.
		for _, slug := range []string{"land", "mine", "landed", "removed", "dirty", "ghost", "finalize"} {
			writeRunStatus(t, h.Location, slug, "Implementer")
		}
		writeRunStatus(t, h.Location, "stopped", "Land")
		pairStatus(t, h, "land", "Land", "Finalize")
		pairStatus(t, h, "mine", "Implementer")
		pairStatus(t, h, "finalize", "Finalize")
		// removed is published live and absent from origin's board, so only its history names it;
		// mine is in a local Bolt commit alone; stopped stays live on origin, and the other entries are marked done there.
		published, onOrigin := []string{entryJSON("removed", ""), entryJSON("stopped", "")}, []string{entryJSON("stopped", "")}
		for _, slug := range []string{"land", "landed", "dirty", "ghost", "finalize"} {
			published = append(published, entryJSON(slug, ""))
			onOrigin = append(onOrigin, entryJSON(slug, done))
		}
		publishBoard(t, h, boardkit.BoardFile(published...))
		gitkit.CommitFile(t, h.BoardDir(), boardengine.BoardFileRel(), boardkit.BoardFile(append(published, entryJSON("mine", ""))...), "mine, local only")
		originBoard(t, h, onOrigin...)

		landedCode, landedRecords := h.PairCodeWorktree("landed"), h.PairRecordsSibling("landed")
		landedCodeBranch, landedRecordsBranch := gitkit.CurrentBranch(t, landedCode), gitkit.CurrentBranch(t, landedRecords)
		landedRecordsTip := gitkit.RevParse(t, landedRecords, "HEAD")
		if err := os.WriteFile(filepath.Join(h.PairCodeWorktree("dirty"), "uncommitted.txt"), []byte("work\n"), 0o644); err != nil {
			t.Fatalf("write the uncommitted file: %v", err)
		}
		gitkit.CommitFile(t, h.PairCodeWorktree("finalize"), "feature.txt", "finalize work\n", "finalize work")
		primeBranch := gitkit.CurrentBranch(t, h.PrimeWorktree())
		gitkit.CommitOnBare(t, h.CodeBare, primeBranch, "moved.txt", "moved", "origin moved")
		gitkit.Git(t, h.PrimeRecords(), "tag", "-a", "-m", "snapshot", "set-aside/removed/abc123")
		gitkit.Git(t, h.CodeBare, "branch", "-D", gitkit.CurrentBranch(t, h.PairCodeWorktree("stopped")))
		recorder := &teardownRecorder{}
		// The two ls-remote calls run in goroutines of their own, so the counter is atomic.
		var lsRemotes atomic.Int32

		report := reconcileHub(t, h, fabriclayout.ReconcileScope{}, recorder.seams(t, h), fabricengine.ReconcileOptions{CallHook: func(args []string) {
			if args[0] == "ls-remote" {
				lsRemotes.Add(1)
			}
		}})

		requireEnded(t, report, recorder, []endedRow{
			{"land", fabriclayout.EntryActive, false, 0, ""},
			{"mine", fabriclayout.EntryActive, false, 0, ""},
			{"landed", fabriclayout.EntryEnded, true, 1, "done"},
			{"removed", fabriclayout.EntryEnded, true, 1, "removed"},
			{"dirty", fabriclayout.EntryEnded, false, 1, "done"},
			{"ghost", fabriclayout.EntryEnded, false, 0, "done"},
			{"finalize", fabriclayout.EntryEnded, true, 1, "done"},
		})

		t.Run("A done entry with a local pair is reported ended as landed and its pair removed", func(t *testing.T) {
			t.Parallel()
			outcome := entryOf(t, report, "landed")
			if outcome.State != fabriclayout.EntryEnded || outcome.How != "done" || !outcome.Local || !outcome.Removed || outcome.Busy || outcome.Error != "" {
				t.Errorf("entry = %+v; want ended as done, local and removed", outcome)
			}
			if call := recorder.callFor(t, "landed"); call.EarlierSnapshot || call.Force {
				t.Errorf("teardown request = %+v; want no earlier snapshot and no force", call)
			}
			for _, branch := range report.Branches {
				if branch.Slug == "landed" {
					t.Errorf("branch %q of the removed pair is still reported", branch.Branch)
				}
			}
			if !strings.Contains(report.Summary(), "ended: ") {
				t.Errorf("Summary = %q; want the ended entries listed", report.Summary())
			}
			pairDir, recordsDir := filepath.Base(landedCode), filepath.Base(landedRecords)
			want := []fabriclayout.Mutation{
				{Kind: fabriclayout.KindTagCreated, Target: filepath.Base(h.PrimeRecords()), Detail: "set-aside/landed/" + landedRecordsTip[:12]},
				{Kind: fabriclayout.KindLinkRemoved, Target: pairDir + "/.lym"},
				{Kind: fabriclayout.KindLinkRemoved, Target: pairDir + "/_lym"},
				{Kind: fabriclayout.KindLinkRemoved, Target: pairDir + "/.scratch"},
				{Kind: fabriclayout.KindWorktreeRemoved, Target: pairDir},
				{Kind: fabriclayout.KindWorktreeRemoved, Target: recordsDir},
				{Kind: fabriclayout.KindBranchDeleted, Target: landedRecordsBranch},
				{Kind: fabriclayout.KindBranchDeleted, Target: landedCodeBranch},
			}
			var got []fabriclayout.Mutation
			for _, mutation := range report.Mutations.Entries() {
				ofLanded := mutation.Target == pairDir || strings.HasPrefix(mutation.Target, pairDir+"/") || mutation.Target == recordsDir ||
					mutation.Target == landedRecordsBranch || mutation.Target == landedCodeBranch || strings.HasPrefix(mutation.Detail, "set-aside/landed/")
				if ofLanded {
					got = append(got, mutation)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("Mutations of the landed pair = %+v; want %+v", got, want)
			}
		})

		t.Run("A teardown that refuses the pair's uncommitted work reports its error on the entry", func(t *testing.T) {
			t.Parallel()
			outcome := entryOf(t, report, "dirty")
			if outcome.Removed || outcome.Busy || outcome.Error != "worktree has uncommitted changes; use --force" {
				t.Errorf("entry = %+v; want nothing removed, no busy flag and the removal's uncommitted-changes refusal", outcome)
			}
		})

		t.Run("An ended entry with a run record and no local pair is ended with no teardown and no error", func(t *testing.T) {
			t.Parallel()
			outcome := entryOf(t, report, "ghost")
			if outcome.State != fabriclayout.EntryEnded || outcome.Local || outcome.Removed || outcome.Busy || outcome.Error != "" {
				t.Errorf("entry = %+v; want ended with nothing local, nothing removed and no error", outcome)
			}
			if strings.Contains(report.Summary(), "ghost") {
				t.Errorf("Summary = %q; want an entry with no local pair left out", report.Summary())
			}
			if got := lsRemotes.Load(); got != 2 {
				t.Errorf("ls-remote calls = %d; want 2", got)
			}
		})

		t.Run("A hub reconcile ends a pair at Finalize before its parent merge although it fast-forwards the parent", func(t *testing.T) {
			t.Parallel()
			moved := slices.ContainsFunc(report.Branches, func(branch fabriclayout.BranchOutcome) bool {
				return branch.Repo == "code" && branch.Branch == primeBranch && branch.Moved
			})
			if !moved {
				t.Errorf("branches = %+v; want the prime code branch fast-forwarded in the same reconcile", report.Branches)
			}
		})

		t.Run("An earlier snapshot tag sets EarlierSnapshot on the request of an entry origin's board removed", func(t *testing.T) {
			t.Parallel()
			if call := recorder.callFor(t, "removed"); !call.EarlierSnapshot {
				t.Errorf("teardown request = %+v; want EarlierSnapshot set", call)
			}
		})

		t.Run("A run record's entry whose code branch origin no longer has is stopped and not torn down", func(t *testing.T) {
			t.Parallel()
			if got := entryOf(t, report, "stopped").State; got != fabriclayout.EntryStopped {
				t.Errorf("entry stopped state = %q; want %q", got, fabriclayout.EntryStopped)
			}
			if slices.Contains(recorder.slugsCalled(), "stopped") {
				t.Errorf("teardown calls = %v; want none for stopped", recorder.slugsCalled())
			}
		})

		t.Run("A pair with no run record and no board entry is never torn down", func(t *testing.T) {
			t.Parallel()
			if _, found := fabrickit.EntryOf(report, "plain"); found {
				t.Errorf("entries = %+v; want none for a pair with no run record", report.Entries)
			}
			if slices.Contains(recorder.slugsCalled(), "plain") {
				t.Errorf("teardown calls = %v; want none for plain", recorder.slugsCalled())
			}
		})
	})

	t.Run("The run scope ends its own run like any other and calls no teardown", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyRegistered(t, &reconcileTaskFinishedHub)
		boardkit.InstallReplay(t)
		// merged names the run whose parent holds its work, and unmerged the run whose parent lacks it.
		const merged, unmerged = "finished", "task"
		var published, onOrigin []string
		for _, slug := range []string{merged, unmerged} {
			writeRunStatus(t, h.Location, slug, "Implementer")
			pairStatus(t, h, slug, "Finalize")
			gitkit.CommitFile(t, h.PairCodeWorktree(slug), "feature.txt", slug+" work\n", slug+" work")
			published = append(published, entryJSON(slug, ""))
			onOrigin = append(onOrigin, entryJSON(slug, done))
		}
		publishBoard(t, h, boardkit.BoardFile(published...))
		originBoard(t, h, onOrigin...)
		// The parent holding the run's Finalize merge is the re-entry after its done mark;
		// a parent lacking the work is the landing another machine made.
		gitkit.Git(t, h.PrimeWorktree(), "merge", "--no-edit", gitkit.CurrentBranch(t, h.PairCodeWorktree(merged)))

		for _, tt := range []struct {
			slug      string
			wantEnded bool
		}{{unmerged, true}, {merged, false}} {
			recorder := &teardownRecorder{}

			report := reconcileHub(t, h, fabriclayout.ReconcileScope{Run: tt.slug}, recorder.seams(t, h), fabricengine.ReconcileOptions{})

			if len(recorder.calls) != 0 {
				t.Errorf("run %s: teardown calls = %v; want none, since the run's driver is the caller", tt.slug, recorder.slugsCalled())
			}
			if got := entryOf(t, report, tt.slug).State; (got == fabriclayout.EntryEnded) != tt.wantEnded {
				t.Errorf("run %s: entry state = %q; want ended = %v", tt.slug, got, tt.wantEnded)
			}
		}
	})

	// The judge-only reconcile and the moving one after it each read the Bolt and the failed-push records.
	t.Run("A Bolt replay sets aside the local status of an entry origin ended, and only a moving reconcile drops a failed push of a branch gone", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		publishReconcilePairs(t, h)
		boardkit.InstallReplay(t)
		board, hubPath := h.BoardDir(), h.Location.HubPath
		primeBranch := gitkit.CurrentBranch(t, h.PrimeWorktree())
		seen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		for _, branch := range []string{"vanished", primeBranch} {
			failure := fabriclayout.FailedPush{Repo: "code", RepoPath: h.PrimeWorktree(), Branch: branch, Class: fabriclayout.PushFailureTransport}
			if err := fabricengine.RecordPushFailure(hubPath, failure, seen); err != nil {
				t.Fatalf("RecordPushFailure(%s): %v", branch, err)
			}
		}
		// requireFailedPushes checks the branches the hub's failed-push records name after the reconcile called after.
		requireFailedPushes := func(t *testing.T, after string, want ...string) {
			t.Helper()
			failures, err := fabricengine.ListFailedPushes(hubPath)
			if err != nil {
				t.Fatalf("ListFailedPushes: %v", err)
			}
			var got []string
			for _, failure := range failures {
				got = append(got, failure.Branch)
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("failed-push branches after the %s reconcile = %v; want %v", after, got, want)
			}
		}
		branch := publishBoard(t, h, boardkit.BoardFile(entryJSON("neve", "")))
		running := boardkit.BoardFile(entryJSON("neve", fmt.Sprintf(`,"status":%q`, boardengine.RunStatus("running", "Implementer"))))
		local := gitkit.CommitFile(t, board, boardengine.BoardFileRel(), running, "neve runs")
		originHead := gitkit.CommitOnBare(t, h.RecordsBare, branch, boardengine.BoardFileRel(), boardkit.BoardFile(entryJSON("neve", `,"status":"done"`)), "neve done")

		judged := reconcileHub(t, h, fabriclayout.ReconcileScope{JudgeOnly: true}, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{})

		if got := branchOf(t, judged, "bolt", branch); got.State != fabriclayout.BranchNeedsReplay {
			t.Errorf("judge-only bolt outcome = %+v; want needs_replay", got)
		}
		if judged.Summary() != "" {
			t.Errorf("judge-only Summary() = %q; want a branch that needs a replay left out", judged.Summary())
		}
		requireFailedPushes(t, "judge-only", primeBranch, "vanished")

		// The two ls-remote calls run in goroutines of their own, so the counter is atomic.
		var lsRemotes atomic.Int32
		report, err := fabricengine.ReconcileOrigin(h.Location, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{CallHook: func(args []string) {
			if args[0] == "ls-remote" {
				lsRemotes.Add(1)
			}
		}})

		if err != nil {
			t.Fatalf("ReconcileOrigin() error = %v; want nil", err)
		}
		if got := branchOf(t, report, "bolt", branch); got.State != fabriclayout.BranchLevel || !got.Moved || gitkit.RevParse(t, board, "HEAD") != originHead {
			t.Errorf("bolt outcome = %+v, HEAD = %q; want the local commit set aside and Bolt at origin's head %q", got, gitkit.RevParse(t, board, "HEAD"), originHead)
		}
		if got := gitkit.Git(t, board, "tag", "--list", "set-aside/neve/*"); got != "set-aside/neve/"+local[:12] {
			t.Errorf("set-aside tags = %q; want one for %s", got, local)
		}
		tagged := 0
		for _, mutation := range report.Mutations.Entries() {
			if mutation.Kind == fabriclayout.KindTagCreated {
				tagged++
			}
		}
		if tagged != 1 {
			t.Errorf("tag_created entries = %d; want one per set-aside tag", tagged)
		}
		advanced := fabriclayout.Mutation{Kind: fabriclayout.KindRepoAdvanced, Target: filepath.Base(board), Detail: originHead}
		if !slices.Contains(report.Mutations.Entries(), advanced) {
			t.Errorf("Mutations = %+v; want %+v", report.Mutations.Entries(), advanced)
		}
		if got := lsRemotes.Load(); got != 2 {
			t.Errorf("ls-remote calls = %d; want 2", got)
		}
		requireFailedPushes(t, "moving", primeBranch)
	})
}

// ownedElsewhereRows covers the entries origin's board gives to another machine.
// It also covers what a Bolt that origin moved does to them, and how a run scope reads a run whose pair is absent.
func ownedElsewhereRows(t *testing.T) {
	// ownedByRoot is a board whose prime owner is another machine, which every root entry reads.
	ownedByRoot := func(entries ...string) string {
		return strings.Replace(boardkit.BoardFile(entries...), `{`, `{"prime_owner":"other-machine",`, 1)
	}
	// ownerOf is the real owner reader as the machine this-machine, naming each entry's parent as h records it.
	ownerOf := func(h *hubforge.Hub) fabricengine.OwnerReader {
		return pairteardown.OwnerReader(
			func() (machinename.Identity, error) { return machinename.Identity{Name: "this-machine"}, nil },
			func(_, slug string) (string, error) { return hubgeom.ParentOf(h.Location, slug) },
		)
	}
	reconcile := func(t *testing.T, h *hubforge.Hub, scope fabriclayout.ReconcileScope, seams fabricengine.OriginSeams) fabriclayout.OriginReport {
		t.Helper()
		return reconcileHub(t, h, scope, seams, fabricengine.ReconcileOptions{})
	}
	// assertOwnedElsewhere reconciles the entry task of h in a run scope and a judge-only hub scope.
	// It expects it owned elsewhere by other-machine, adoptable through subject.
	assertOwnedElsewhere := func(t *testing.T, h *hubforge.Hub, subject string) {
		t.Helper()
		wantWayForward := "`lym adopt " + subject + "` from this machine's prime takes it over"
		wantLine := "owned elsewhere: task by other-machine; `lym adopt " + subject + "` takes it over"
		for _, scope := range []fabriclayout.ReconcileScope{{Run: "task"}, {JudgeOnly: true}} {
			var asked []string
			read := ownerOf(h)
			report := reconcile(t, h, scope, fabricengine.OriginSeams{OwnerOf: func(hubPath string, boardJSON []byte, slug string) (string, string, bool, error) {
				asked = append(asked, slug)
				return read(hubPath, boardJSON, slug)
			}})

			if !slices.Equal(asked, []string{"task"}) {
				t.Errorf("scope %+v: OwnerOf asked about %v; want one question for task", scope, asked)
			}
			outcome := entryOf(t, report, "task")
			if outcome.State != fabriclayout.EntryOwnedElsewhere || outcome.Owner != "other-machine" || outcome.AdoptSubject != subject || outcome.WayForward != wantWayForward {
				t.Errorf("scope %+v: entry = %+v; want owned elsewhere by other-machine, subject %q and way forward %q", scope, outcome, subject, wantWayForward)
			}
			if !strings.Contains(report.Summary(), wantLine) {
				t.Errorf("scope %+v: Summary() = %q; want the line %q", scope, report.Summary(), wantLine)
			}
		}
	}

	t.Run("A task member of a beam names the beam", func(t *testing.T) {
		t.Parallel()
		beam := `{"slug":"beam","title":"beam","kind":"project","beam":true,"owner_machine":"other-machine","labels":[],"issues":[],"depends_on":[]}`
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		publishReconcilePairs(t, h, "beam")
		boardkit.InstallReplay(t)
		addPublishedPair(t, h, "task", "beam")
		writeRunStatus(t, h.Location, "task", "Land")
		publishBoard(t, h, boardkit.BoardFile(entryJSON("task", ""), beam))

		assertOwnedElsewhere(t, h, "beam")
	})

	t.Run("A hub whose root-owned board gives its entries to another machine", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyRegistered(t, &reconcileTaskFinishedHub)
		boardkit.InstallReplay(t)
		writeRunStatus(t, h.Location, "task", "Land")
		branch := publishBoard(t, h, ownedByRoot(entryJSON("task", ""), entryJSON("finished", "")))

		t.Run("A root task names root, in a run and a judge-only hub scope", func(t *testing.T) {
			assertOwnedElsewhere(t, h, "root")
		})

		t.Run("A records branch both sides moved stays unmoved for an entry owned elsewhere while its fast-forwards move, and its pair is never torn down", func(t *testing.T) {
			code, records := h.PairCodeWorktree("task"), h.PairRecordsSibling("task")
			codeBranch, recordsBranch := gitkit.CurrentBranch(t, code), gitkit.CurrentBranch(t, records)
			localRecords := gitkit.CommitFile(t, records, "notes/local.md", "local\n", "local note")
			gitkit.CommitOnBare(t, h.RecordsBare, recordsBranch, "notes/origin.md", "origin\n", "origin note")
			originCode := gitkit.CommitOnBare(t, h.CodeBare, codeBranch, "moved.txt", "moved", "origin moved")
			recorder := &teardownRecorder{}
			seams := recorder.seams(t, h)
			seams.OwnerOf = ownerOf(h)

			report := reconcile(t, h, fabriclayout.ReconcileScope{}, seams)

			outcome := branchOf(t, report, "records", recordsBranch)
			if outcome.State != fabriclayout.BranchNeedsReplay || outcome.Moved || gitkit.RevParse(t, records, "HEAD") != localRecords {
				t.Errorf("records outcome = %+v, HEAD = %q; want it unreplayed at %q", outcome, gitkit.RevParse(t, records, "HEAD"), localRecords)
			}
			if got := branchOf(t, report, "code", codeBranch); got.State != fabriclayout.BranchLevel || !got.Moved || gitkit.RevParse(t, code, "HEAD") != originCode {
				t.Errorf("code outcome = %+v; want the fast-forward moved to %q", got, originCode)
			}
			if got := entryOf(t, report, "task"); got.State != fabriclayout.EntryOwnedElsewhere {
				t.Errorf("entry = %+v; want owned elsewhere", got)
			}
			if len(recorder.calls) != 0 {
				t.Errorf("teardown calls = %v; want none for an entry owned elsewhere", recorder.slugsCalled())
			}
		})

		t.Run("An ended entry owned elsewhere reports ended", func(t *testing.T) {
			writeRunStatus(t, h.Location, "finished", "Implementer")
			gitkit.CommitOnBare(t, h.RecordsBare, branch, boardengine.BoardFileRel(), ownedByRoot(entryJSON("task", ""), entryJSON("finished", `,"status":"done"`)), "finished done")
			recorder := &teardownRecorder{}
			seams := recorder.seams(t, h)
			seams.OwnerOf = ownerOf(h)

			report := reconcile(t, h, fabriclayout.ReconcileScope{}, seams)

			if got := entryOf(t, report, "finished"); got.State != fabriclayout.EntryEnded {
				t.Errorf("entry finished = %+v; want ended", got)
			}
			if got := recorder.slugsCalled(); !slices.Equal(got, []string{"finished"}) {
				t.Errorf("teardown calls = %v; want one call for finished and none for the entry owned elsewhere", got)
			}
		})
	})

	t.Run("A nil OwnerOf reads the entry active and an owner read's error is the reconcile's error", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyRegistered(t, &reconcileTaskHub)
		boardkit.InstallReplay(t)
		writeRunStatus(t, h.Location, "task", "Land")
		branch := publishBoard(t, h, ownedByRoot(entryJSON("task", "")))
		if got := entryOf(t, reconcile(t, h, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{}), "task"); got.State != fabriclayout.EntryActive {
			t.Errorf("entry with a nil OwnerOf = %+v; want active", got)
		}

		gitkit.CommitOnBare(t, h.RecordsBare, branch, boardengine.BoardFileRel(), "not a board", "broken board")
		_, err := fabricengine.ReconcileOrigin(h.Location, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{OwnerOf: ownerOf(h)}, fabricengine.ReconcileOptions{})
		if err == nil || !strings.Contains(err.Error(), "read the board's owners") {
			t.Errorf("ReconcileOrigin error = %v; want the owner reader's error", err)
		}
	})

	t.Run("A hub with no Bolt origin head asks for no owner", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyRegistered(t, &reconcileTaskHub)
		boardkit.InstallReplay(t)
		writeRunStatus(t, h.Location, "task", "Land")
		gitkit.Git(t, h.BoardDir(), "update-ref", "-d", "refs/remotes/origin/"+gitkit.CurrentBranch(t, h.BoardDir()))
		asked := 0
		read := ownerOf(h)

		reconcile(t, h, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{OwnerOf: func(hubPath string, boardJSON []byte, slug string) (string, string, bool, error) {
			asked++
			return read(hubPath, boardJSON, slug)
		}})

		if asked != 0 {
			t.Errorf("OwnerOf was asked %d times on a hub with no Bolt origin head; want no question", asked)
		}
	})

	// reconcileAbsent reconciles the run slug of h with its pair allowed absent.
	// It expects the entry in state want with PairAbsent, no teardown, and no branch but Bolt's judged.
	reconcileAbsent := func(t *testing.T, h *hubforge.Hub, slug string, want fabriclayout.EntryState) {
		t.Helper()
		recorder := &teardownRecorder{}
		seams := recorder.seams(t, h)
		seams.OwnerOf = ownerOf(h)

		report := reconcile(t, h, fabriclayout.ReconcileScope{Run: slug, PairMayBeAbsent: true}, seams)

		if len(recorder.calls) != 0 {
			t.Errorf("teardown calls = %v; want none for the run scope's own run", recorder.slugsCalled())
		}
		if got := entryOf(t, report, slug); got.State != want || !got.PairAbsent {
			t.Errorf("entry = %+v; want state %q with PairAbsent", got, want)
		}
		for _, branch := range report.Branches {
			if branch.Repo != "bolt" {
				t.Errorf("judged %s branch %q; want Bolt alone, with no branch of the absent pair or its parent", branch.Repo, branch.Branch)
			}
		}
		if !strings.Contains(report.Summary(), "pair absent: "+slug) {
			t.Errorf("Summary() = %q; want the pair absent mark", report.Summary())
		}
	}

	t.Run("A run scope that may find its pair absent judges the run's entry from a root-owned board and refuses without the option", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyRegistered(t, &reconcileTaskFinishedHub)
		boardkit.InstallReplay(t)
		for _, slug := range []string{"task", "finished"} {
			writeRunStatus(t, h.Location, slug, "Implementer")
		}
		publishBoard(t, h, ownedByRoot(entryJSON("task", ""), entryJSON("finished", "")))
		// task's worktree is removed through git; finished's directory is deleted and its registration is left for prune.
		gitkit.Git(t, h.PrimeWorktree(), "worktree", "remove", "--force", h.PairCodeWorktree("task"))
		if err := os.RemoveAll(h.PairCodeWorktree("finished")); err != nil {
			t.Fatalf("delete the finished worktree directory: %v", err)
		}

		t.Run("An entry origin's board gives to another machine", func(t *testing.T) {
			reconcileAbsent(t, h, "task", fabriclayout.EntryOwnedElsewhere)
		})
		t.Run("An entry origin's board gives to another machine, its worktree directory deleted without a prune", func(t *testing.T) {
			reconcileAbsent(t, h, "finished", fabriclayout.EntryOwnedElsewhere)
		})
		t.Run("A run scope without the option refuses an absent pair and reads a pair whose directory only is gone", func(t *testing.T) {
			_, err := fabricengine.ReconcileOrigin(h.Location, fabriclayout.ReconcileScope{Run: "task"}, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{})
			var refusal *fabriccore.Refusal
			if !errors.As(err, &refusal) {
				t.Errorf("ReconcileOrigin() without the option error = %v; want a *fabriccore.Refusal", err)
			}
			reconcile(t, h, fabriclayout.ReconcileScope{Run: "finished"}, fabricengine.OriginSeams{})
		})
	})

	t.Run("A run scope that may find its pair absent judges an active and an ended entry from origin's board", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyRegistered(t, &reconcileTaskFinishedHub)
		boardkit.InstallReplay(t)
		for _, slug := range []string{"task", "finished"} {
			writeRunStatus(t, h.Location, slug, "Implementer")
		}
		branch := publishBoard(t, h, boardkit.BoardFile(entryJSON("task", ""), entryJSON("finished", "")))
		gitkit.CommitOnBare(t, h.RecordsBare, branch, boardengine.BoardFileRel(), boardkit.BoardFile(entryJSON("task", ""), entryJSON("finished", `,"status":"done"`)), "origin board")
		for _, slug := range []string{"task", "finished"} {
			gitkit.Git(t, h.PrimeWorktree(), "worktree", "remove", "--force", h.PairCodeWorktree(slug))
		}

		t.Run("An active entry", func(t *testing.T) {
			reconcileAbsent(t, h, "task", fabriclayout.EntryActive)
		})
		t.Run("An entry origin's board marks done", func(t *testing.T) {
			reconcileAbsent(t, h, "finished", fabriclayout.EntryEnded)
		})
	})

}
