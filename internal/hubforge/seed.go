// seed.go holds the helpers that override the config of a built hub, and the records a hub keeps at its board dir.

package hubforge

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
)

// RecordRepoURL records url under boardDir, an existing directory, as the repository the hub works on.
// It replaces any earlier record and commits nothing.
func RecordRepoURL(tb testing.TB, boardDir, url string) {
	tb.Helper()

	if err := fabricengine.WriteHubRepoURL(boardDir, url); err != nil {
		tb.Fatalf("hubforge.RecordRepoURL: %v", err)
	}
}

// SeedBoltConfig writes each module's config file into h's Bolt checkout and commits it.
// The seed loads at once in the prime, whose own tracked config that file is,
// and in every pair, below the pair's own worktree layer.
//
// The commit leaves the seeded files clean, as a real clone does;
// an uncommitted seed would silently change the outcome of a verb under test that checks the checkout for changes.
// It holds only the seeded files, and other uncommitted files stay as they are.
// The seed waits its turn while another process writes to the Bolt checkout, so a hub with a live session can be seeded.
func SeedBoltConfig(tb testing.TB, h *Hub, configByModule map[string]string) {
	tb.Helper()

	if err := commitBoltConfig(h.BoardDir(), "hubforge: seed config", configByModule); err != nil {
		tb.Fatalf("hubforge.SeedBoltConfig: %v", err)
	}
}

// commitBoltConfig writes each module's config file into the Bolt checkout at boltDir and commits those files alone.
// It holds the board write lock for both steps.
func commitBoltConfig(boltDir, message string, configByModule map[string]string) error {
	_, _, err := fabricengine.NewBolt(boltDir).CommitWritten(message, func() ([]string, error) {
		if err := os.MkdirAll(configengine.ConfigDir(boltDir), 0o755); err != nil {
			return nil, err
		}
		var written []string
		for module, content := range configByModule {
			if err := os.WriteFile(configengine.ConfigFile(boltDir, module), []byte(content), 0o644); err != nil {
				return nil, err
			}
			written = append(written, configengine.ConfigFileRel(module))
		}
		return written, nil
	}, fabricengine.SyncOptions{})
	return err
}

// SeedConfig writes a sparse worktree layer for one or more modules into h's prime weft, under h.WeftBase, and commits it.
// The prime never loads that file, since its tracked config is the Bolt checkout's.
// A pair added after the seed forks holding it as its own worktree layer.
// So the seed fits a test that wants later pairs to carry the layer as their own;
// a test that needs the prime to read the value seeds the Bolt checkout instead.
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
// The commit leaves the seeded file clean, as a real clone does;
// an uncommitted seed would silently change the outcome of a verb under test that checks the checkout for changes.
// It holds only the seeded file, and other uncommitted files stay as they are.
// The seed waits its turn while another process writes to the Bolt checkout, so a hub with a live session can be seeded.
func SeedFabricConfig(tb testing.TB, h *Hub, yaml string) {
	tb.Helper()

	if err := commitBoltConfig(h.BoardDir(), "hubforge: seed repo-wide fabric config", map[string]string{"fabric": yaml}); err != nil {
		tb.Fatalf("hubforge.SeedFabricConfig: %v", err)
	}
}
