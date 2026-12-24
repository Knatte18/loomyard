// `seedwiki_helper_test.go` holds `seedWiki` and `benchSizes`.
// It has no build tag, so every test binary of the package compiles it.

package boardtest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// `benchSizes` lists the board sizes, as numbers of tasks in `board.json`.
var benchSizes = []int{10, 100, 1000}

// `seedWiki` returns a fresh temp dir holding `board/board.json` with n tasks that have no dependencies.
// The dir also holds `_lym/config/board.yaml`, which sets `path: board`.
// Callers must turn git off, through `BOARD_SKIP_GIT=1` or `Config.SkipGit`, so only board logic and file I/O run.
func seedWiki(tb testing.TB, n int) string {
	tb.Helper()

	dir := tb.TempDir()

	lymDir := filepath.Join(dir, lymdirs.LymDirName)
	if err := os.MkdirAll(lymDir, 0o755); err != nil {
		tb.Fatalf("mkdir _lym: %v", err)
	}
	configDir := configengine.ConfigDir(dir)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		tb.Fatalf("mkdir _lym/config: %v", err)
	}
	configPath := configengine.ConfigFile(dir, "board")
	if err := os.WriteFile(configPath, []byte("path: board\nreadme: Home.md\ndesign_prefix: proposal-\ntypes: [bug, enhancement]\nlabels: [undecided]\n"), 0o644); err != nil {
		tb.Fatalf("write board.yaml: %v", err)
	}

	boardDir := filepath.Join(dir, "board")
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		tb.Fatalf("mkdir board: %v", err)
	}

	tasks := make([]boardengine.Task, n)
	for i := range tasks {
		tasks[i] = boardengine.Task{
			ID:        i,
			Slug:      "task-" + strconv.Itoa(i),
			Title:     "Task " + strconv.Itoa(i),
			Kind:      boardengine.KindTask,
			Labels:    []string{"enhancement"},
			DependsOn: []string{},
			Brief:     "brief for task " + strconv.Itoa(i),
		}
	}

	data, err := json.MarshalIndent(map[string]any{"version": 1, "entries": tasks}, "", "  ")
	if err != nil {
		tb.Fatalf("marshal seed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(boardDir, "board.json"), data, 0o644); err != nil {
		tb.Fatalf("write seed: %v", err)
	}
	return dir
}
