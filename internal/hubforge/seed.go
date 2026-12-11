// seed.go holds the helpers that override a hub's config after NewHub builds it.

package hubforge

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
)

// SeedBoltConfig writes each module's config file into h's Bolt checkout and commits it.
// The Bolt checkout's file is the prime's own tracked config,
// and every pair stacks it below its own worktree layer, so the seed loads at once in the prime and in every pair.
//
// The commit leaves the Bolt checkout clean, the state a real clone leaves it in.
// The destruction gate's dirtiness check observes the Bolt checkout,
// so an uncommitted seed would silently change the outcome of a verb under test.
func SeedBoltConfig(tb testing.TB, h *Hub, configByModule map[string]string) {
	tb.Helper()

	boardDir := h.BoardDir()
	if err := os.MkdirAll(configengine.ConfigDir(boardDir), 0o755); err != nil {
		tb.Fatalf("hubforge.SeedBoltConfig: mkdir config dir: %v", err)
	}

	for module, content := range configByModule {
		configPath := configengine.ConfigFile(boardDir, module)
		if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
			tb.Fatalf("hubforge.SeedBoltConfig: write %s: %v", configPath, err)
		}
	}

	if _, _, err := fabricengine.NewBolt(boardDir).Commit("hubforge: seed config", fabricengine.SyncOptions{}); err != nil {
		tb.Fatalf("hubforge.SeedBoltConfig: commit: %v", err)
	}
}

// SeedConfig writes a sparse worktree layer for one or more modules into h's prime weft and commits it.
// The prime loads that file only once a reconcile walk folds it into the Bolt checkout.
// A pair added after the seed forks holding it as its own worktree layer.
// So the seed fits a test that drives the fold, or one that wants later pairs to carry the layer as their own;
// a test that needs the prime to read the value at once seeds the Bolt checkout instead.
//
// It writes to h.WeftBase, the anchor-joined weft directory, never h.PrimeRecords().
// At a non-"." anchor, h.WeftBase is a subdirectory of the weft worktree root.
// Every module loader reads from the anchored path, so the layer belongs there.
// The commit runs at h.PrimeRecords(), the weft worktree root, not at h.WeftBase.
// h.WeftBase can be a subdirectory, and `git add .` must run above it to stage.
//
// The base is inferred from h, not passed in.
// A caller that guesses it from the path shape gets it silently wrong.
//
// Seeding the warp side is impossible, so this function does not offer it.
// <worktree>/_lym is a weft junction excluded from the warp's index via .git/info/exclude.
// There, `git add .` stages nothing and the commit errors.
//
// The commit uses --allow-empty because the base clone leaves the weft prime clean.
// A seeded layer byte-identical to a file the prime already holds stages nothing, and a bare `git commit` exits 1.
// That would fail the test.
// The cost is an occasional empty fixture commit that nothing observes.
func SeedConfig(tb testing.TB, h *Hub, configByModule map[string]string) {
	tb.Helper()

	configDir := configengine.ConfigDir(h.WeftBase)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		tb.Fatalf("hubforge.SeedConfig: mkdir config dir: %v", err)
	}

	for module, content := range configByModule {
		configPath := configengine.ConfigFile(h.WeftBase, module)
		if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
			tb.Fatalf("hubforge.SeedConfig: write config file %s: %v", module, err)
		}
	}

	gitkit.MustRun(tb, h.PrimeRecords(), "git", "add", ".")
	gitkit.MustRun(tb, h.PrimeRecords(), "git", "commit", "--allow-empty", "-m", "hubforge: seed config")
}

// SeedFabricConfig writes an override for the repo-wide fabric.yaml into h's Bolt checkout and commits it.
// The commit leaves the Bolt checkout in the state a real clone leaves it in.
//
// It writes to configengine.ConfigFile of the Bolt checkout, for "fabric", the repo-wide fabric config base.
//
// Leaving the seed uncommitted would be unsafe.
// The Bolt checkout is the weft:main checkout that the destruction gate's dirtiness check observes.
// An uncommitted seed would therefore silently change verb outcomes in fabric's broad engine tests.
func SeedFabricConfig(tb testing.TB, h *Hub, yaml string) {
	tb.Helper()

	boltDir := fabriclayout.BoltDir(h.Path)
	if err := os.MkdirAll(configengine.ConfigDir(boltDir), 0o755); err != nil {
		tb.Fatalf("hubforge.SeedFabricConfig: mkdir config dir: %v", err)
	}

	fabricConfigPath := configengine.ConfigFile(boltDir, "fabric")
	if err := os.WriteFile(fabricConfigPath, []byte(yaml), 0o644); err != nil {
		tb.Fatalf("hubforge.SeedFabricConfig: write %s: %v", fabricConfigPath, err)
	}

	if _, _, err := fabricengine.NewBolt(boltDir).Commit("hubforge: seed repo-wide fabric config", fabricengine.SyncOptions{}); err != nil {
		tb.Fatalf("hubforge.SeedFabricConfig: commit: %v", err)
	}
}
