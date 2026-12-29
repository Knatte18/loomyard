// flowrig_integration_test.go holds the hub templates, helpers and recorders the package's broad flow tests share.
// Each template is built once per test binary, so a flow that copies one starts with its pairs made.

package battencli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
)

// copyRegistered returns a copy of registration's template.
func copyRegistered(t *testing.T, registration *hubforge.Registration) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyRegistered(t, registration)
}

// bareHub is the prime-anchored hub with no pair.
var bareHub = hubforge.Registration{
	Key:  "battencli-bare",
	Base: hubforge.Shape{Anchor: "."},
}

// taskHubSlug is the slug of the pair taskHub holds.
const taskHubSlug = "task1"

// taskHub is the prime-anchored hub with the pushed task pair taskHubSlug.
var taskHub = hubforge.Registration{
	Key:  "battencli-task",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{taskHubSlug}},
}

// taskBenchHub is the prime-anchored hub with the pushed task pair "task1" and its pushed bench pair "task1-b1".
var taskBenchHub = hubforge.Registration{
	Key:  "battencli-task-bench",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"task1", "task1-b1"}},
}

// threePairHub is the prime-anchored hub with the pushed pairs "alpha", "beta" and "gamma", each a run of its own.
var threePairHub = hubforge.Registration{
	Key:  "battencli-three-pairs",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"alpha", "beta", "gamma"}},
}

// oneRepositoryHub is the prime-anchored one-repository hub with no pair.
var oneRepositoryHub = hubforge.Registration{
	Key:  "battencli-one-repository",
	Base: hubforge.Shape{Anchor: ".", OneRepository: true},
}

// beamTemplate is the prime-anchored hub with a marked beam "b", a member "m" forked from it,
// and a pair "p" forked from the prime, none of them pushed.
var beamTemplate = hubforge.Registration{
	Key:  "battencli-beam",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPairWith(tb, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
		hubforge.AddPairWith(tb, h, "m", fabricengine.AddOptions{SkipPush: true, Parent: "b"})
		hubforge.AddPairWith(tb, h, "p", fabricengine.AddOptions{SkipPush: true})
	},
}

// beamHub returns a copy of beamTemplate and the prime's worktree name.
func beamHub(t *testing.T) (h *hubforge.Hub, primeName string) {
	t.Helper()
	h = copyRegistered(t, &beamTemplate)
	primeName, err := fabricengine.PrimeName(h.Location)
	if err != nil {
		t.Fatalf("prime name: %v", err)
	}
	return h, primeName
}

// resolvePair resolves the code worktree of slug in h.
func resolvePair(t *testing.T, h *hubforge.Hub, slug string) *lymcwd.Location {
	t.Helper()
	location, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("resolve the worktree of %q: %v", slug, err)
	}
	return location
}

// pairBranch returns the task branch of slug's pair in h.
func pairBranch(t *testing.T, h *hubforge.Hub, slug string) string {
	t.Helper()
	return gitkit.CurrentBranch(t, h.PairCodeWorktree(slug))
}

// pathExists reports whether path exists on disk.
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// gitShow runs `git show <spec>` in dir and returns its stdout, and it fails the test on error.
// Use it to assert that a path is committed, not merely written:
// an uncommitted record is as lost to a fresh clone as one never written.
func gitShow(t *testing.T, dir, spec string) []byte {
	t.Helper()
	cmd := exec.Command("git", "show", spec)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git show %s (in %s): %v", spec, dir, err)
	}
	return out
}

// mustRunGit runs git with args in dir and returns its output, failing the test on an error.
func mustRunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitexec.Run(args, dir)
	if err != nil {
		t.Fatalf("git %s in %s: %v", strings.Join(args, " "), dir, err)
	}
	return out
}

// remoteBranchExists reports whether branch exists in the bare repository at bareDir.
func remoteBranchExists(bareDir, branch string) bool {
	return exec.Command("git", "-C", bareDir, "rev-parse", "--verify", "refs/heads/"+branch).Run() == nil
}

// writeHubBoard overwrites the hub board's board.json with content.
func writeHubBoard(t *testing.T, h *hubforge.Hub, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
}

// stringsOf converts a decoded JSON array of strings.
func stringsOf(t *testing.T, value any) []string {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("value %v is not a JSON array", value)
	}
	var out []string
	for _, item := range items {
		out = append(out, item.(string))
	}
	return out
}

// wireForHub builds a *battenCLI wired for real against h's prime location and slug:
// its worktree creation and teardown are real and act on h's hub.
// The child run is stubbed: its spawn does nothing, and a non-nil readStatus answers its status read.
// The origin reconcile of a resume finds nothing.
//
// With a non-nil readStatus the child's status file is in a temporary directory,
// and a status read creates it when it is absent, since the file must exist on disk.
// No sleep or pause seam is replaced: a pass ends by itself, with a Yield while a stubbed child stays as it is.
func wireForHub(t *testing.T, h *hubforge.Hub, slug string, readStatus func(statusPath, statusLockPath string) (shedengine.Status, bool, error)) *battenCLI {
	t.Helper()
	// The board default layer holds every Command row's command empty,
	// so a stepped row passes on and no test runs the test binary through {lym}.
	writeBoardBattenCommands(t, h, nil)
	c := &battenCLI{location: h.Location}
	c.reconcile = func(string) (fabriclayout.OriginReport, error) { return fabriclayout.OriginReport{}, nil }
	if err := c.wire(h.Location, slug); err != nil {
		t.Fatalf("wire(%s): %v", slug, err)
	}
	stubInnerRun(t, c, readStatus)
	return c
}

// stubInnerRun makes c's Spawn a no-op and, for a non-nil readStatus, answers the child's status read with it.
// The child's status file then lives outside the repository,
// so it leaves nothing for a teardown to commit.
func stubInnerRun(t *testing.T, c *battenCLI, readStatus func(statusPath, statusLockPath string) (shedengine.Status, bool, error)) {
	t.Helper()
	c.env.InnerRun.Spawn = func(ctx context.Context) error { return nil }
	c.env.InnerRun.ReadStatus = nil
	if readStatus == nil {
		return
	}
	childStatus := filepath.Join(t.TempDir(), "child-status.json")
	c.env.InnerRun.ResolveStatus = func() (string, string, error) { return childStatus, childStatus + ".lock", nil }
	c.env.InnerRun.ReadStatus = func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
		ensureStatusFile(t, statusPath)
		return readStatus(statusPath, statusLockPath)
	}
}

// childDone answers a stubbed child status read with a done child.
func childDone(string, string) (shedengine.Status, bool, error) {
	return shedengine.Status{State: shedengine.StateDone}, true, nil
}

// commandRowKeys are the command keys of batten.yaml's Command rows, in row order.
var commandRowKeys = []string{"open_window_command", "seed_ide_command", "open_ide_command", "close_window_command"}

// writeBoardBattenCommands writes the hub's board default batten.yaml from batten's config template.
// Each Command row's command key is set to commands[key], or to an empty string when commands lacks the key.
func writeBoardBattenCommands(t *testing.T, h *hubforge.Hub, commands map[string]string) {
	t.Helper()
	lines := strings.Split(battenshed.ConfigTemplate(), "\n")
	for i, line := range lines {
		for _, key := range commandRowKeys {
			if strings.HasPrefix(line, key+": ") {
				lines[i] = key + ": " + strconv.Quote(commands[key])
			}
		}
	}
	filekit.Write(t, configengine.ConfigFile(h.BoardDir(), "batten"), strings.Join(lines, "\n"))
}

// ensureStatusFile creates the child's status file at path when it is absent.
// The file stands in for the one the real read decodes.
func ensureStatusFile(t *testing.T, path string) {
	t.Helper()
	if pathExists(path) {
		return
	}
	filekit.Write(t, path, "{}")
}

// seedEntryStatus writes c's status file with the given CurrentProducer and State.
// A nil history becomes an empty, non-nil slice.
func seedEntryStatus(t *testing.T, c *battenCLI, producer string, rowState shedengine.State, history []shedengine.HistoryEntry) {
	t.Helper()
	if history == nil {
		history = []shedengine.HistoryEntry{}
	}
	// state.WriteJSON creates the directory of StatusPath, which is durable, but not that of StatusLockPath.
	// The lock's directory is ephemeral, and a CLI pre-run that would create it runs after the seed.
	if err := os.MkdirAll(filepath.Dir(c.shedPaths.StatusLockPath), 0o755); err != nil {
		t.Fatalf("mkdir status lock dir: %v", err)
	}
	if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{
		CurrentProducer: producer,
		State:           rowState,
		History:         history,
	}); err != nil {
		t.Fatalf("seed status: %v", err)
	}
}

// openHubBoard opens h's board, failing the test on an error.
func openHubBoard(t *testing.T, h *hubforge.Hub) *boardengine.Board {
	t.Helper()
	board, err := boardengine.OpenHub(h.Path)
	if err != nil {
		t.Fatalf("open the hub board: %v", err)
	}
	return board
}

// seedBoardTask upserts a released board task named slug carrying recipeType as its "recipe" field.
// That field chooses the child worktree's recipe.
func seedBoardTask(t *testing.T, h *hubforge.Hub, slug, recipeType string) {
	t.Helper()
	board := openHubBoard(t, h)
	if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}, "recipe": recipeType}); err != nil {
		t.Fatalf("seed board task %q: %v", slug, err)
	}
	// A new task is a draft, which a fresh run refuses.
	if err := board.SetStatus(slug, nil); err != nil {
		t.Fatalf("release board task %q: %v", slug, err)
	}
}

// seedCancelRun writes and commits a batten seed and a status for slug on h's prime.
// The status is at producer in rowState, and slug's board status is set to claim.
func seedCancelRun(t *testing.T, h *hubforge.Hub, slug, producer string, rowState shedengine.State, claim string) {
	t.Helper()
	seedBoardTask(t, h, slug, "tapestry")
	if err := openHubBoard(t, h).SetStatus(slug, &claim); err != nil {
		t.Fatalf("claim %q on the board: %v", claim, err)
	}
	seedRunRecords(t, h, slug, producer, rowState)
}

// seedRunRecords writes and commits a batten seed and a status at producer in rowState for slug on h's prime.
func seedRunRecords(t *testing.T, h *hubforge.Hub, slug, producer string, rowState shedengine.State) {
	t.Helper()
	if err := shedrun.WriteSeed(h.Location, slug, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the seed: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(shedrun.StatusLock(h.Location, slug)), 0o755); err != nil {
		t.Fatalf("mkdir the status lock dir: %v", err)
	}
	status := shedengine.Status{CurrentProducer: producer, State: rowState, History: []shedengine.HistoryEntry{}}
	if err := state.WriteJSON(shedrun.StatusFile(h.Location, slug), shedrun.StatusLock(h.Location, slug), status); err != nil {
		t.Fatalf("write the status: %v", err)
	}
	rels := []string{shedrun.SeedRel(h.Location, slug), shedrun.StatusRel(h.Location, slug)}
	if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), h.Location, rels, "test: seed the run of "+slug, fabricengine.EnvSyncOptions()); err != nil || !committed {
		t.Fatalf("commit the run records: committed=%v err=%v", committed, err)
	}
}

// plantBattenRun writes the seed and a running status of a batten run named slug under the hub's prime, uncommitted.
func plantBattenRun(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()
	if err := shedrun.WriteSeed(h.Location, slug, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("WriteSeed(%s) = %v; want nil", slug, err)
	}
	filekit.Write(t, shedrun.StatusFile(h.Location, slug), `{"state":"running","current_producer":"Plan"}`)
}

// seedBeamFlowBoard seeds h's board with the beam project b, holding tasks armed, late and left.
// It also seeds the beam project inner under b, and the grouping project g holding task grouped.
// The grouping project bgroup under b holds task nested.
// The beam project orphan sits under the beam far, which has no pair here.
// The task left is one whose local branch the caller leaves behind.
func seedBeamFlowBoard(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	board := boardengine.New(cfg)
	entries := []map[string]any{
		{"slug": "b", "kind": "project"},
		{"slug": "g", "kind": "project"},
		{"slug": "armed", "kind": "task", "project": "b"},
		{"slug": "left", "kind": "task", "project": "b"},
		{"slug": "late", "kind": "task", "project": "b"},
		{"slug": "inner", "kind": "project", "project": "b"},
		{"slug": "far", "kind": "project"},
		{"slug": "orphan", "kind": "project", "project": "far"},
		{"slug": "grouped", "kind": "task", "project": "g"},
		{"slug": "bgroup", "kind": "project", "project": "b"},
		{"slug": "nested", "kind": "task", "project": "bgroup"},
	}
	for _, entry := range entries {
		entry["title"] = entry["slug"]
		entry["labels"] = []string{"bug"}
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("seed board entry %v: %v", entry["slug"], err)
		}
		// A new task is a draft, which a fresh run refuses.
		if entry["kind"] == "task" {
			if err := board.SetStatus(entry["slug"].(string), nil); err != nil {
				t.Fatalf("release board task %v: %v", entry["slug"], err)
			}
		}
	}
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{"b", "inner", "far", "orphan"}, Beam: true}); err != nil {
		t.Fatalf("flag the beam projects: %v", err)
	}
}

// dobbyFlowWriteRun writes the seed of a batten run of slug and its status in the prime.
func dobbyFlowWriteRun(t *testing.T, h *hubforge.Hub, slug, status string) {
	t.Helper()
	filekit.Write(t, shedrun.SeedFile(h.Location, slug), `{"recipe":"batten","driver":"go"}`)
	filekit.Write(t, shedrun.StatusFile(h.Location, slug), status)
}

// dobbyFlowMakeStatusUnreadable replaces the status file of slug's run in the prime with a directory,
// so the status does not read.
func dobbyFlowMakeStatusUnreadable(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()
	path := shedrun.StatusFile(h.Location, slug)
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove(%q) = %v; want nil", path, err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", path, err)
	}
}

// dobbyFlowPair resolves the pair of slug in h.
func dobbyFlowPair(t *testing.T, h *hubforge.Hub, slug string) *lymcwd.Location {
	t.Helper()
	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatalf("resolve the pair of %q: %v", slug, err)
	}
	return pair
}

// dobbyFlowWriteHandOverMark writes this machine's hand-over mark of slug, as another machine's hand-over leaves it.
func dobbyFlowWriteHandOverMark(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()
	mark := fabriclayout.HandOverMark{Machine: "other-machine", At: "2026-11-15T09:00:00Z", Written: time.Date(2026, 11, 15, 9, 5, 0, 0, time.UTC)}
	if err := fabricengine.WriteHandOverMark(h.Path, slug, mark); err != nil {
		t.Fatalf("write the hand-over mark: %v", err)
	}
}

// dobbyFlowTakeBack puts a takeover entry of this machine into the status of slug's run on origin.
// The entry stands on the records branch of the run's pair, which fetches it.
// It is dated after the mark dobbyFlowWriteHandOverMark writes.
// Its cleanup moves origin's branch back.
func dobbyFlowTakeBack(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q) = %v; want nil", slug, err)
	}
	status, err := json.Marshal(shedengine.Status{
		State:    shedengine.StateRunning,
		Takeover: &shedengine.Takeover{Machine: machine, Subject: "root", At: "2026-11-16T09:00:00Z"},
	})
	if err != nil {
		t.Fatalf("encode the run status: %v", err)
	}
	records := h.PairRecordsSibling(slug)
	branch := gitkit.CurrentBranch(t, records)
	ref := "refs/heads/" + branch
	before := gitkit.RevParse(t, h.RecordsBare, ref)
	gitkit.CommitOnBare(t, h.RecordsBare, branch, statusRel, string(status), "takeover of "+slug)
	gitkit.Git(t, records, "fetch", "origin")
	t.Cleanup(func() {
		gitkit.Git(t, h.RecordsBare, "update-ref", ref, before)
		gitkit.Git(t, records, "fetch", "origin")
	})
}

// dobbyFlowForgetRunAtCleanup registers the removal of every record of slug's run that a reading of it leaves behind:
// the prime's run directory and scratch directory, the hand-over mark,
// and the pair's child status, wait record and batten-watched marker.
// Call it before the test takes its locks, so that the removal runs after they are released.
func dobbyFlowForgetRunAtCleanup(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()
	pair := dobbyFlowPair(t, h, slug)
	waitRecord := shedrun.DriveWaitRecord(pair, shedrun.SelfRunID)
	t.Cleanup(func() {
		for _, path := range []string{
			shedrun.RunDir(h.Location, slug), shedrun.ScratchDir(h.Location, slug),
			shedrun.StatusFile(pair, shedrun.SelfRunID), waitRecord, waitRecord + ".lock",
			shedrun.BattenWatchedMarker(pair, shedrun.SelfRunID),
		} {
			if err := os.RemoveAll(path); err != nil {
				t.Errorf("RemoveAll(%q) = %v; want nil", path, err)
			}
		}
		if err := fabricengine.DropHandOverMark(h.Path, slug); err != nil {
			t.Errorf("DropHandOverMark(%q) = %v; want nil", slug, err)
		}
	})
}

// dobbyFlowDetach puts the pair of slug on a detached HEAD that lacks the code tip slug's last transition names.
// The transition is a commit of the child status the pair holds, which names the tip of the pair's code branch.
// It is pushed to origin's records branch.
// marked leaves the detach marker a landing writes.
// Its cleanup puts the pair back on its branch and moves both records branches back.
func dobbyFlowDetach(t *testing.T, h *hubforge.Hub, slug string, marked bool) {
	t.Helper()
	pair := dobbyFlowPair(t, h, slug)
	code, records := pair.WorktreePath(), h.PairRecordsSibling(slug)
	branch := gitkit.CurrentBranch(t, code)
	recordsBranch := gitkit.CurrentBranch(t, records)
	ref := "refs/heads/" + recordsBranch
	before, localBefore := gitkit.RevParse(t, h.RecordsBare, ref), gitkit.RevParse(t, records, "HEAD")
	trailers := []fabriclayout.Trailer{{Key: fabriclayout.TransitionTrailerKey, Value: slug}}
	rels := []string{shedrun.StatusRel(pair, shedrun.SelfRunID)}
	if _, committed, err := fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(""), pair, rels, "test: transition of "+slug, trailers, fabricengine.EnvSyncOptions()); err != nil || !committed {
		t.Fatalf("commit the transition of %q: committed=%v err=%v", slug, committed, err)
	}
	gitkit.Git(t, records, "push", "origin", recordsBranch)
	if marked {
		if err := fabricengine.WriteDetachMarker(pair, branch); err != nil {
			t.Fatalf("WriteDetachMarker(%q) = %v; want nil", slug, err)
		}
	}
	other := strings.TrimSpace(gitkit.Git(t, code, "commit-tree", "HEAD^{tree}", "-m", "a commit under gate"))
	gitkit.Git(t, code, "checkout", "--detach", other)
	t.Cleanup(func() {
		gitkit.Git(t, code, "checkout", branch)
		if err := fabricengine.RemoveDetachMarker(pair); err != nil {
			t.Errorf("RemoveDetachMarker(%q) = %v; want nil", slug, err)
		}
		gitkit.Git(t, records, "reset", "--hard", localBefore)
		gitkit.Git(t, h.RecordsBare, "update-ref", ref, before)
		gitkit.Git(t, records, "fetch", "origin")
	})
}

// dobbyFlowSetPark commits the park mark of the pair at parked, or clears it with an empty parked.
func dobbyFlowSetPark(t *testing.T, pair *lymcwd.Location, parked string) {
	t.Helper()
	err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(pair), loomengine.PlanAheadRecordLockPath(pair),
		func(record loomshed.PlanAheadRecord, _ bool) (loomshed.PlanAheadRecord, error) {
			record.Parked = parked
			return record, nil
		})
	if err != nil {
		t.Fatalf("write the park mark %q: %v", parked, err)
	}
	rels := []string{loomengine.PlanAheadRecordRel()}
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), pair, rels, "test: set the park of the run", fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit the park mark %q: %v", parked, err)
	}
}

// dobbyFlowParkAtCleanup commits the park mark of the pair now and registers the commit that clears it.
func dobbyFlowParkAtCleanup(t *testing.T, pair *lymcwd.Location) {
	t.Helper()
	dobbyFlowSetPark(t, pair, loomshed.NameAheadAwait)
	t.Cleanup(func() { dobbyFlowSetPark(t, pair, "") })
}

// catchUpPushFixture is a hub whose prime and alpha pusher locks the test holds.
type catchUpPushFixture struct {
	h    *hubforge.Hub
	pair *lymcwd.Location
	// branch is the pair's records branch.
	branch  string
	started []runpusher.Target
	// onStart runs at each start, before the real start.
	onStart func(target runpusher.Target)
}

// newCatchUpPushFixture holds the pusher locks of h's prime and of its pair "alpha" until the test ends.
func newCatchUpPushFixture(t *testing.T, h *hubforge.Hub) *catchUpPushFixture {
	t.Helper()
	pair := resolvePair(t, h, "alpha")
	for _, target := range []runpusher.Target{{Location: h.Location}, {Location: pair, Slug: "alpha", Pair: true}} {
		path := runpusher.LockPath(target)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s) = %v; want nil", filepath.Dir(path), err)
		}
		held, err := lock.AcquireWriteLock(path)
		if err != nil {
			t.Fatalf("AcquireWriteLock(%s) = %v; want nil", path, err)
		}
		t.Cleanup(func() { _ = held.Release() })
	}
	return &catchUpPushFixture{h: h, pair: pair, branch: fabriclayout.RecordsBranchName(pairBranch(t, h, "alpha"))}
}

// push runs the catch-up's push step for slug through the production seams.
// It uses a short lock wait, no backoff delay and a start that records its target.
func (f *catchUpPushFixture) push(slug string) error {
	return pushOwedForCatchUp(context.Background(), f.h.Location, slug, catchUpPushSeams{
		Pair: catchUpPair,
		Held: pushledger.HeldRecordsCommit,
		Push: pairteardown.PushRun,
		Start: func(target runpusher.Target) (bool, error) {
			f.started = append(f.started, target)
			if f.onStart != nil {
				f.onStart(target)
			}
			return runpusher.Start(target)
		},
		LockWait:     5 * time.Millisecond,
		BackoffSleep: func(time.Duration) {},
	})
}

// startedSlugs returns the slug of each target started, the prime's being empty.
func (f *catchUpPushFixture) startedSlugs() []string {
	slugs := []string{}
	for _, target := range f.started {
		slugs = append(slugs, target.Slug)
	}
	return slugs
}

// accountResolution is one call of a create row's account resolution.
type accountResolution struct {
	slug    string
	keepRow bool
}

// accountResolutionRecorder records the account resolutions a wired battenCLI makes and passes each on to the real one.
// A set refusal replaces the real resolution with that error.
type accountResolutionRecorder struct {
	resolutions []accountResolution
	refusal     error
}

// wrap replaces c's account resolution with the recording one.
func (r *accountResolutionRecorder) wrap(c *battenCLI) {
	resolve := c.resolveAccount
	c.resolveAccount = func(prime *lymcwd.Location, slug string, keepRow bool) error {
		r.resolutions = append(r.resolutions, accountResolution{slug, keepRow})
		if r.refusal != nil {
			return r.refusal
		}
		return resolve(prime, slug, keepRow)
	}
}

// madeRecorder is a worktree seam that records the roots of the worktrees it was told were made.
type madeRecorder struct {
	mu    sync.Mutex
	roots []string
}

// Made records event's root.
func (r *madeRecorder) Made(event fabriclayout.WorktreeEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roots = append(r.roots, event.Root)
	return nil
}

// TookIn records nothing.
func (r *madeRecorder) TookIn(fabriclayout.WorktreeEvent) error { return nil }

// madeCount returns how many times the seam was told the worktree at root was made.
func (r *madeRecorder) madeCount(root string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, got := range r.roots {
		if filepath.Clean(got) == filepath.Clean(root) {
			count++
		}
	}
	return count
}

// failedStopRecorder counts the notices and failed-stop commits a receiver's seams were asked for.
type failedStopRecorder struct {
	notices int
	commits int
}

// armFailedStop points c at the batten status of slug under h and writes status there.
// It swaps the notice and failed-stop commit seams for recorders and returns the recorder.
func armFailedStop(t *testing.T, c *battenCLI, h *hubforge.Hub, slug string, status shedengine.Status) *failedStopRecorder {
	t.Helper()

	c.shedPaths = shedbuild.ShedPaths{
		StatusPath:     StatusFile(h.Location, slug),
		LockPath:       RunLock(h.Location, slug),
		StatusLockPath: StatusLock(h.Location, slug),
	}
	for _, path := range []string{c.shedPaths.StatusPath, c.shedPaths.StatusLockPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, status); err != nil {
		t.Fatalf("write the batten status: %v", err)
	}
	recorder := &failedStopRecorder{}
	c.readopt.Notice = func(string, string) error { recorder.notices++; return nil }
	c.readopt.CommitFailed = func(string, string) error { recorder.commits++; return nil }
	return recorder
}

// assertNoRunWritten fails the test when slug has a seed or a status file under location.
func assertNoRunWritten(t *testing.T, location *lymcwd.Location, slug string) {
	t.Helper()
	if _, found, err := shedrun.ReadSeed(location, slug); err != nil || found {
		t.Errorf("ReadSeed(%q) = (found %v, err %v); want no seed", slug, found, err)
	}
	if pathExists(shedrun.StatusFile(location, slug)) {
		t.Errorf("a status file exists for %q; want none", slug)
	}
}
