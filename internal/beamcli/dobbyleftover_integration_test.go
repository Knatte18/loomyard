// dobbyleftover_integration_test.go drives the teardown of leftover pairs and the owner archive over a test hub.
// It covers landed, cancelled and halted review pairs, and the tips archived for a worktree's new owner.

package beamcli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/ideengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// It is not parallel: it installs the process-wide workspace builder.
func TestTeardownFlow(t *testing.T) {
	tiergate.Require(t, 1)

	const landed, cancelled, review, reviewed = "landed-pair", "cancelled-pair", "halted-review", "reviewed"
	boardkit.InstallReplay(t)
	h := hubforge.CopyRegistered(t, &beamHub)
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

	// A cancelled run's pair stays while a submodule of it holds a commit origin lacks.
	code := h.PairCodeWorktree(cancelled)
	gitkit.Git(t, code, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", h.CodeBare, "sub")
	gitkit.Git(t, code, "commit", "--quiet", "-m", "add a submodule")
	submodule := filepath.Join(code, "sub")
	gitkit.CommitFile(t, submodule, "work.txt", "work\n", "work only the submodule holds")
	gitkit.Git(t, code, "commit", "--quiet", "-m", "take the submodule's commit", "--", "sub")
	refused := <-tearDownLeftovers(prime, []dobbyengine.LeftoverPair{{Slug: cancelled, Kind: dobbyengine.LeftoverCancelled}}, fabricengine.ReconcileOptions{})
	var keptPair *dobbyengine.PairKeptError
	if !errors.As(refused[cancelled], &keptPair) || !strings.Contains(keptPair.Reason, "submodule sub holds 1 commit(s)") {
		t.Errorf("tearDownLeftovers() with work only its submodule holds = %v; want the pair kept over that work", refused)
	}
	if _, err := os.Stat(code); err != nil {
		t.Fatalf("stat the pair with work only its submodule holds = %v; want it left standing", err)
	}
	gitkit.Git(t, submodule, "push", "--quiet", "origin", "HEAD:refs/heads/submodule-work")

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

	// The owner archive covers a run under the prime.
	// The review pair under it holds a commit origin lacks, and no tag of that pair is pushed.
	hubforge.AddPairWith(t, h, "r", fabricengine.AddOptions{SkipPush: true})
	gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/"+reviewed, "HEAD")
	hubforge.AddPairWith(t, h, "v", fabricengine.AddOptions{OriginBranch: reviewed})
	seedBattenRun(t, prime, "r")
	gitkit.CommitFile(t, h.PairCodeWorktree("v"), "note.txt", "a note\n", "a reviewer's commit origin never gets")
	seedBattenRun(t, prime, "v")
	tips := map[string]string{
		"root": gitkit.CommitFile(t, h.PrimeWorktree(), "owner-archive.txt", "local", "local code commit"),
		"b":    gitkit.Git(t, h.PairCodeWorktree("b"), "rev-parse", "HEAD"),
		"r":    gitkit.Git(t, h.PairCodeWorktree("r"), "rev-parse", "HEAD"),
	}
	tagsOf := func(slugs ...string) []string {
		var tags []string
		for _, slug := range slugs {
			tags = append(tags, fabriclayout.OwnerArchiveTagName(slug, tips[slug]))
		}
		slices.Sort(tags)
		return tags
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		t.Fatalf("ReadIdentity() = %v; want nil", err)
	}
	archive := ownerArchiveBeforeRefusal(primeTarget(prime))

	writeBoardFile(t, h, `{"version":1,`+rootHoldJSON(here.Name)+`"entries":[]}`)
	if err := archive(); err != nil {
		t.Fatalf("archive() under this machine's hold = %v; want nil", err)
	}
	if got := archiveOwnerTagsOnCodeOrigin(t, h); len(got) != 0 {
		t.Errorf("owner archive tags under this machine's hold = %v; want none", got)
	}

	writeBoardFile(t, h, `{"version":1,"entries":[]}`)
	if err := archive(); err != nil {
		t.Fatalf("archive() with no hold = %v; want nil", err)
	}
	if got, want := archiveOwnerTagsOnCodeOrigin(t, h), tagsOf("r", "root"); !slices.Equal(got, want) {
		t.Errorf("owner archive tags after the prime archives = %v; want its own pair named root and each run under it, %v", got, want)
	}

	// The prime's tags leave the code origin before the beam archives.
	// A tag depends on the slug and tip alone, so a beam that also archived the prime's pairs would otherwise not show.
	gitkit.Git(t, h.CodeBare, append([]string{"tag", "-d"}, tagsOf("r", "root")...)...)
	if err := archiveOwnerTips(prime, battencli.NewDobbyParents(prime), "b"); err != nil {
		t.Fatalf("archiveOwnerTips(b) = %v; want nil", err)
	}
	if got, want := archiveOwnerTagsOnCodeOrigin(t, h), tagsOf("b"); !slices.Equal(got, want) {
		t.Errorf("owner archive tags after a beam archives = %v; want its own pair alone, %v", got, want)
	}
	if got := gitkit.Git(t, h.RecordsBare, "tag", "--list", fabriclayout.OwnerArchiveTagPrefix+"v/*"); got != "" {
		t.Errorf("owner archive tags of the review pair on the records origin = %q; want none", got)
	}
}
