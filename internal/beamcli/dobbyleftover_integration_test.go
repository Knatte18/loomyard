// dobbyleftover_integration_test.go pins tearDownLeftovers over a hubforge hub.
// It covers the teardown of a landed pair, of a cancelled pair that kept nothing and of a halted review's pair.

package beamcli

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/ideengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readHubWorkspace regenerates the hub workspace file and returns its content.
func readHubWorkspace(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	path, err := fabricengine.RegenerateHubWorkspace(fabricengine.NewMutations(h.Path), h.Location)
	if err != nil {
		t.Fatalf("RegenerateHubWorkspace() error = %v; want nil", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the hub workspace file: %v", err)
	}
	return string(content)
}

// It is not parallel: it installs the process-wide workspace builder.
func TestTearDownLeftovers_RemovesALandedACancelledAndAHaltedReviewPairAndTheirWorkspaceFolders(t *testing.T) {
	tiergate.Require(t, 1)

	const landed, cancelled, review, reviewed = "landed-pair", "cancelled-pair", "halted-review", "reviewed"
	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, landed)
	hubforge.AddPair(t, h, cancelled)
	gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/"+reviewed, "HEAD")
	hubforge.AddPairWith(t, h, review, fabricengine.AddOptions{OriginBranch: reviewed})
	t.Cleanup(fabricengine.SetWorkspaceBuilder(&ideengine.Workspace))
	prime := h.Location

	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	board := boardengine.New(cfg)
	claim := "running · Run-Shed"
	for _, entry := range []map[string]any{
		{"slug": landed, "title": landed, "kind": "task", "labels": []string{"bug"}},
		{"slug": review, "title": review, "kind": "task", "labels": []string{"bug"}, "recipe": "sampler", boardengine.OriginBranchKey: reviewed},
	} {
		slug := entry["slug"].(string)
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("seed the board entry of %s: %v", slug, err)
		}
		if err := board.SetStatus(slug, &claim); err != nil {
			t.Fatalf("claim %s on the board: %v", slug, err)
		}
	}

	if err := shedrun.WriteSeed(prime, cancelled, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the seed of %s: %v", cancelled, err)
	}
	record := shedengine.Status{
		CurrentProducer: "Run-Shed",
		State:           shedengine.StateCancelled,
		History:         []shedengine.HistoryEntry{},
		Cancel: &shedengine.CancelIntent{
			StartedAt: "2026-11-15T09:00:00Z",
			Machine:   "this-machine",
			Remove:    true,
			Finish:    &shedengine.CancelFinish{EndedAt: "2026-11-15T09:30:00Z", Remove: true},
		},
	}
	if err := os.MkdirAll(shedrun.RunDir(prime, cancelled), 0o755); err != nil {
		t.Fatalf("create the run directory of %s: %v", cancelled, err)
	}
	if err := state.WriteJSON(shedrun.StatusFile(prime, cancelled), shedrun.StatusLock(prime, cancelled), record); err != nil {
		t.Fatalf("write the record of %s: %v", cancelled, err)
	}
	// A halted review's batten record reads running at Run-Shed while its inner run is halted.
	if err := shedrun.WriteSeed(prime, review, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the seed of %s: %v", review, err)
	}
	if err := state.WriteJSON(shedrun.StatusFile(prime, review), shedrun.StatusLock(prime, review),
		shedengine.Status{CurrentProducer: "Run-Shed", State: shedengine.StateRunning, History: []shedengine.HistoryEntry{}}); err != nil {
		t.Fatalf("write the record of %s: %v", review, err)
	}
	rels := []string{
		shedrun.SeedRel(prime, cancelled), shedrun.StatusRel(prime, cancelled),
		shedrun.SeedRel(prime, review), shedrun.StatusRel(prime, review),
	}
	if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), prime, rels, "test: record the cancelled and the halted review run", fabricengine.EnvSyncOptions()); err != nil || !committed {
		t.Fatalf("commit the records of %s and %s: committed=%v err=%v", cancelled, review, committed, err)
	}
	workspace := readHubWorkspace(t, h)
	for _, slug := range []string{landed, cancelled, review} {
		if !strings.Contains(workspace, slug) {
			t.Fatalf("hub workspace before the teardown = %s; want it to list %s", workspace, slug)
		}
	}

	// A landed pair stays while origin lacks a tip of it, and then while its landing is owed.
	// Each stay is reported as kept with the reason.
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(landed))
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	tip := gitkit.CommitFile(t, h.PairCodeWorktree(landed), "ahead.txt", "ahead\n", "test: a tip origin lacks")
	setLanding := func(landings []pushledger.Landing) {
		t.Helper()
		err := pushledger.Update(h.Path, pushledger.LandingKey, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
			return pushledger.Entry{Landings: landings}, len(landings) > 0, nil
		})
		if err != nil {
			t.Fatalf("write the landing entry: %v", err)
		}
	}
	requireKept := func(kept dobbyengine.LeftoverPair, cause, wantReason string) {
		t.Helper()
		got := <-tearDownLeftovers(prime, []dobbyengine.LeftoverPair{kept}, fabricengine.ReconcileOptions{})
		want := map[string]error{kept.Slug: &dobbyengine.PairKeptError{Reason: wantReason}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("tearDownLeftovers() with %s = %v; want %v", cause, got, want)
		}
		if _, err := os.Stat(h.PairCodeWorktree(kept.Slug)); err != nil {
			t.Fatalf("stat the pair with %s = %v; want it left standing", cause, err)
		}
	}
	landedPair := dobbyengine.LeftoverPair{Slug: landed, Kind: dobbyengine.LeftoverLanded}
	requireKept(landedPair, "a tip origin lacks", "origin lacks a tip of the landed pair, so it stays until a push brings it there")
	if _, err := pairteardown.PushRun(prime, pair, landed, pairteardown.RunPush{LockWait: fabriclayout.LockWaitUnbounded}); err != nil {
		t.Fatalf("PushRun(%s): %v", landed, err)
	}
	setLanding([]pushledger.Landing{{Run: landed, Tip: tip, ParentBranch: "main", At: time.Unix(1, 0)}})
	requireKept(landedPair, "its landing entry standing", "the landed pair carries or holds a landing still owed, so it stays until that landing settles")
	setLanding(nil)

	// A halted review's pair stays while origin holds the branch it reviews.
	reviewPair := dobbyengine.LeftoverPair{Slug: review, Kind: dobbyengine.LeftoverHaltedReview}
	requireKept(reviewPair, "its reviewed branch on origin", "origin still holds the branch the halted review reviews, or its pull request is open, "+
		"so the pair stays until neither holds, or until the run is resumed or cancelled")
	gitkit.Git(t, h.CodeBare, "update-ref", "-d", "refs/heads/"+reviewed)

	got := <-tearDownLeftovers(prime, []dobbyengine.LeftoverPair{
		landedPair,
		{Slug: cancelled, Kind: dobbyengine.LeftoverCancelled},
		reviewPair,
	}, fabricengine.ReconcileOptions{})

	if want := map[string]error{landed: nil, cancelled: nil, review: nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("tearDownLeftovers() = %v; want %v", got, want)
	}
	for _, slug := range []string{landed, cancelled, review} {
		for _, dir := range []string{h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)} {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("stat %s = %v; want the pair of %s removed", dir, err, slug)
			}
		}
	}
	for _, slug := range []string{cancelled, review} {
		if _, err := os.Stat(shedrun.RunDir(prime, slug)); !os.IsNotExist(err) {
			t.Errorf("stat the run directory of %s = %v; want the batten record removed with its pair", slug, err)
		}
	}
	for _, slug := range []string{landed, review} {
		task, found, err := board.GetTask(slug)
		if err != nil || !found || task.Status == nil || *task.Status != boardengine.StatusDone {
			t.Errorf("board entry of %s = %+v, found %v, err %v; want its status done", slug, task, found, err)
		}
	}
	workspace = readHubWorkspace(t, h)
	for _, slug := range []string{landed, cancelled, review} {
		if strings.Contains(workspace, slug) {
			t.Errorf("hub workspace %s after the teardown = %s; want it to list no %s", fabricengine.HubWorkspacePath(prime), workspace, slug)
		}
	}
}
