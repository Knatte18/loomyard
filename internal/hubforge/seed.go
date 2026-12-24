// seed.go holds the helpers that override the config of a built hub.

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
// The seed loads at once in the prime, whose own tracked config that file is,
// and in every pair, below the pair's own worktree layer.
//
// The commit leaves the Bolt checkout clean, as a real clone does;
// an uncommitted seed would silently change the outcome of a verb under test that checks the checkout for changes.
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

// SeedConfig writes a sparse worktree layer for one or more modules into h's prime weft, under h.WeftBase, and commits it.
// The prime loads that file only once a reconcile walk folds it into the Bolt checkout.
// A pair added after the seed forks holding it as its own worktree layer.
// So the seed fits a test that drives the fold, or one that wants later pairs to carry the layer as their own;
// a test that needs the prime to read the value at once seeds the Bolt checkout instead.
func SeedConfig(tb testing.TB, h *Hub, configByModule map[string]string) {
	tb.Helper()

	// The layer belongs on the anchored path h.WeftBase, where module config is read from;
	// at a non-"." anchor that is a subdirectory of the weft worktree root.
	// The base comes from h, because a base guessed from the path shape is silently wrong.
	// The warp side cannot be seeded: <worktree>/_lym is a weft junction that .git/info/exclude keeps
	// out of the warp's index, so `git add .` there stages nothing.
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

	// h.WeftBase can be a subdirectory, and `git add .` must run above it to stage.
	gitkit.MustRun(tb, h.PrimeRecords(), "git", "add", ".")
	// --allow-empty, because the base clone leaves the weft prime clean:
	// a layer byte-identical to a file the prime already holds stages nothing,
	// and a bare `git commit` then exits 1, which would fail the test.
	// The cost is an occasional empty fixture commit that nothing observes.
	gitkit.MustRun(tb, h.PrimeRecords(), "git", "commit", "--allow-empty", "-m", "hubforge: seed config")
}

// SeedFabricConfig writes an override for the repo-wide fabric.yaml into h's Bolt checkout and commits it.
// The Bolt checkout is the weft:main checkout.
//
// The commit leaves the Bolt checkout clean, as a real clone does;
// an uncommitted seed would silently change the outcome of a verb under test that checks the checkout for changes.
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
