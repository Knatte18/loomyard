// flowrig_integration_test.go holds the hub templates and the helpers the package's broad flow tests share.
// Each template is built once per test binary, so a flow that copies one starts with its pairs made;
// a flow copies one hub and walks its steps over it, so the flows share templates rather than build their own.

package battencli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// copyHub returns a copy of shape's template.
func copyHub(t *testing.T, shape hubforge.Shape) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyHub(t, shape)
}

// copyRegistered returns a copy of registration's template.
func copyRegistered(t *testing.T, registration *hubforge.Registration) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyRegistered(t, registration)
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

// pairBranch returns the task branch of slug's pair in h, read from the pair's code worktree.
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
// A flow uses it to assert that a path is committed, not merely written:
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

// writeTestFile writes content at path, creating its directory.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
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

// wireForHub builds a *battenCLI wired for real against h's prime Location and slug:
// a real CreateWorktree and a real Teardown, both driving fabricengine's topology holder against h's hub.
// It then stubs Env.InnerRun: Spawn becomes a no-op, and a non-nil readStatus answers the status read.
//
// The Run-Shed check stats the child's status file,
// so a stubbed read moves that file into a temporary directory and also creates it when it is absent.
// A pass ends by itself, with a Yield while a stubbed child stays as it is, so no sleep or pause seam is replaced.
func wireForHub(t *testing.T, h *hubforge.Hub, slug string, readStatus func(statusPath, statusLockPath string) (shedengine.Status, bool, error)) *battenCLI {
	t.Helper()
	// The board default layer holds every Command row's command empty,
	// so a stepped row passes on and no test runs the test binary through {lym}.
	writeBoardBattenCommands(t, h, nil)
	c := &battenCLI{location: h.Location}
	if err := c.wire(h.Location, slug); err != nil {
		t.Fatalf("wire(%s): %v", slug, err)
	}
	stubInnerRun(t, c, readStatus)
	return c
}

// stubInnerRun makes c's Spawn a no-op and, for a non-nil readStatus, answers the child's status read with it.
// The child's status file then lives outside the repository.
// So the file the wait stats leaves nothing for a teardown to commit.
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

// writeBoardBattenCommands writes the hub's board default batten.yaml from battenshed's config template.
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
	writeTestFile(t, configengine.ConfigFile(h.BoardDir(), "batten"), strings.Join(lines, "\n"))
}

// ensureStatusFile creates the child's status file at path when it is absent.
// The file stands in for the one the real read decodes.
func ensureStatusFile(t *testing.T, path string) {
	t.Helper()
	if pathExists(path) {
		return
	}
	writeTestFile(t, path, "{}")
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
// Seed-Child reads that field at Call time to choose the child worktree's recipe.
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
	writeTestFile(t, shedrun.StatusFile(h.Location, slug), `{"state":"running","current_producer":"Plan"}`)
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
