// spawn_scenario_integration_test.go runs Spawn as named steps over one hubforge hub per anchor.
// A hub is built once per anchor, and the task and beam steps share one pair, not one each.
// Steps run serially: each swaps the package-level CodeLauncher, and the driven steps swap the logger output.

package ideengine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// spawnStepRunner returns a runner of named steps over h.
// Each step starts with the repo-wide info/exclude restored to its state in a fresh hub.
// Spawn appends to that file, so an earlier step's lines would otherwise satisfy a later step's exclude assertions.
func spawnStepRunner(t *testing.T, h *hubforge.Hub) func(name string, step func(t *testing.T)) bool {
	t.Helper()
	excludePath := sharedExcludePath(t, fabricengine.WorktreePath(h.Location, primeOf(t, h)))
	baseline, _ := os.ReadFile(excludePath)
	return func(name string, step func(t *testing.T)) bool {
		return t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(excludePath, baseline, 0o644); err != nil {
				t.Fatalf("restore info/exclude: %v", err)
			}
			step(t)
		})
	}
}

// TestSpawnScenario drives every Spawn check against a hub at the repo root, then against one anchored in a subdirectory.
// At the repo root every task and beam step runs on one pair, so each step builds on the state the steps before it left.
// The task steps run first, then the pair turns beam for the beam steps, which leave its origin record unreadable.
// The prime-touching steps follow.
// The tracked-tasks.json commits on the pair and on the prime are last: each leaves that worktree's tasks.json tracked.
func TestSpawnScenario(t *testing.T) {
	tiergate.Require(t, 1)

	t.Run("RepoRootAnchor", func(t *testing.T) {
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		step := spawnStepRunner(t, h)
		const slug = "shared-pair"
		hubforge.AddPair(t, h, slug)

		if !step("task pair stays clean through exclude with an unrelated gitignore", func(t *testing.T) {
			checkTaskPairStaysClean(t, h, slug, "build/\n", true)
		}) {
			return
		}
		if !step("task pair stays clean when the repo already ignores .vscode", func(t *testing.T) {
			checkTaskPairStaysClean(t, h, slug, ".vscode/\n", false)
		}) {
			return
		}
		if !step("spawn overwrites tasks and keeps settings", func(t *testing.T) {
			checkOverwritesTasksKeepsSettings(t, h, slug)
		}) {
			return
		}
		if !step("task slug opens the bare folder", func(t *testing.T) {
			checkTaskSlugOpensBareFolder(t, h, slug)
		}) {
			return
		}
		if !step("window command follows a launch and never a failed one", func(t *testing.T) {
			checkWindowCommandFollowsALaunch(t, h, slug)
		}) {
			return
		}
		if !step("prime name failure opens the bare folder", func(t *testing.T) {
			checkPrimeNameFailureOpensBareFolder(t, h, slug)
		}) {
			return
		}
		if !step("beam opens the beam workspace", func(t *testing.T) {
			checkBeamOpensBeamWorkspace(t, h, slug)
		}) {
			return
		}
		if !step("beam without a readable origin record opens the bare folder", func(t *testing.T) {
			checkBeamWithoutReadableOriginOpensBareFolder(t, h, slug)
		}) {
			return
		}
		if !step("prime writes the hub workspace", func(t *testing.T) {
			checkPrimeWritesHubWorkspace(t, h)
		}) {
			return
		}
		if !step("prime seed writes the hub workspace with its own look", func(t *testing.T) {
			checkPrimeSeedWritesHubWorkspace(t, h)
		}) {
			return
		}
		if !step("prime splices settings and regenerates", func(t *testing.T) {
			checkPrimeSplicesSettingsAndRegenerates(t, h)
		}) {
			return
		}
		if !step("prime settings read failure", func(t *testing.T) {
			checkPrimeSettingsReadFailure(t, h)
		}) {
			return
		}
		if !step("prime workspace write failure", func(t *testing.T) {
			checkPrimeWriteFailure(t, h)
		}) {
			return
		}
		if !step("spawn skips a tracked .vscode on the pair the beam steps left", func(t *testing.T) {
			checkSkipsTrackedVSCode(t, h, slug, false)
		}) {
			return
		}
		step("spawn skips a tracked .vscode on the prime", func(t *testing.T) {
			checkSkipsTrackedVSCode(t, h, "", true)
		})
	})

	t.Run("SubdirectoryAnchor", func(t *testing.T) {
		h := hubforge.NewHub(t, "wts/some-task")
		step := spawnStepRunner(t, h)

		if !step("prime writes the hub workspace", func(t *testing.T) {
			checkPrimeWritesHubWorkspace(t, h)
		}) {
			return
		}
		step("task at its own anchor is seeded and opened there", func(t *testing.T) {
			const slug = "own-anchor"
			const taskAnchor = "other"
			launched := recordLauncher(t)
			hubforge.AddPair(t, h, slug)
			hubforge.ReanchorPair(t, h, slug, taskAnchor)
			anchorDir := filepath.Join(fabricengine.WorktreePath(h.Location, slug), taskAnchor)

			if _, err := Seed(h.Location, slug); err != nil {
				t.Fatalf("Seed: %v", err)
			}
			assertWorktreeTasks(t, anchorDir)
			if err := OpenTask(h.Location, slug); err != nil {
				t.Fatalf("OpenTask: %v", err)
			}

			if len(*launched) != 1 || (*launched)[0] != anchorDir {
				t.Errorf("CodeLauncher calls = %v, want [%s]", *launched, anchorDir)
			}
		})
	})
}
