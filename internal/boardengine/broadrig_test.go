// broadrig_test.go is the shared rig of the board engine's broad flows.
// It holds the builders of a board over a temp directory, the reads over a clone's commits and the hub's push ledger,
// and the write that dirties a board file.
// It builds no hub and no repository: each flow copies its own.

package boardengine_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/pushledger"
)

// newTestBoard returns a board over an empty temp directory, with git skipped, and that directory.
// Each configure edits the board's config before the board is built.
func newTestBoard(t *testing.T, configure ...func(cfg *boardengine.Config)) (*boardengine.Board, string) {
	t.Helper()
	boardPath := t.TempDir()
	cfg := boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true}
	for _, edit := range configure {
		edit(&cfg)
	}
	return boardengine.New(cfg), boardPath
}

// newProjectBoard returns a board whose config LoadConfig reads from a board.yaml under t.TempDir().
// That board.yaml names the bug and enhancement types and the Home.md output.
// configure, when non-nil, edits the loaded config before the board is built, so a test sets the seams it needs.
func newProjectBoard(t *testing.T, configure func(cfg *boardengine.Config)) *boardengine.Board {
	t.Helper()
	configDir := writeBoardConfig(t, "readme: Home.md\ndesign_prefix: proposal-\ntypes:\n  bug: Broken\n  enhancement: New\nlabels:\n  undecided: Not decided\n")
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: configDir}, "board")
	if err != nil {
		t.Fatalf("LoadConfig() error = %v; want nil", err)
	}
	cfg.Path = t.TempDir()
	cfg.SkipGit = true
	cfg.Clock = func() time.Time { return time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC) }
	if configure != nil {
		configure(&cfg)
	}
	return boardengine.New(cfg)
}

// withSketchVocabulary adds the sketch type label to the facade tests' types.
// It leaves the board label as the only plain one.
func withSketchVocabulary(cfg *boardengine.Config) {
	cfg.Types = append([]boardengine.Label{{Name: boardengine.SketchType}}, testTypes...)
	cfg.Labels = []boardengine.Label{{Name: "board"}}
}

// commitCount returns the number of commits rev reaches in the clone at dir.
// The clone's HEAD counts its local commits, and @{u} those its origin holds.
func commitCount(t *testing.T, dir, rev string) int {
	t.Helper()

	out := strings.TrimSpace(gitkit.Git(t, dir, "rev-list", "--count", rev))
	count, err := strconv.Atoi(out)
	if err != nil {
		t.Fatalf("rev-list --count %s = %q: %v", rev, out, err)
	}
	return count
}

// boardLedgerEntry returns the board's entry in the push ledger of the hub at hubPath, and whether it holds one.
func boardLedgerEntry(t *testing.T, hubPath string) (pushledger.Entry, bool) {
	t.Helper()

	entry, found, err := pushledger.Read(hubPath, pushledger.BoardKey)
	if err != nil {
		t.Fatalf("read the push ledger: %v", err)
	}
	return entry, found
}

// dirtyBoardFile creates or overwrites a file of the board at boardDir, so its working tree has a change.
func dirtyBoardFile(t *testing.T, boardDir, name, content string) {
	t.Helper()

	path := filepath.Join(boardDir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("make the directory of %s: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
