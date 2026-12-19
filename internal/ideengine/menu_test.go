// menu_test.go covers worktree discovery, which excludes the main worktree and requires a `_lym/` directory.
// It also covers board-facade titles, numeric selection, the zero-worktree path, and the missing-board hard error.

package ideengine

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func mustRunMenu(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir

	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("command failed: %v; output: %s", err, output)
	}
}

func newTestGitRepoWithWorktrees(t *testing.T) (string, string) {
	t.Helper()

	container := t.TempDir()
	mainWorktreePath := filepath.Join(container, "main")

	if err := os.Mkdir(mainWorktreePath, 0o755); err != nil {
		t.Fatalf("failed to create main worktree: %v", err)
	}

	mustRunMenu(t, mainWorktreePath, "git", "init", "-b", "main")
	mustRunMenu(t, mainWorktreePath, "git", "config", "user.email", "test@test.com")
	mustRunMenu(t, mainWorktreePath, "git", "config", "user.name", "Test")

	readmeFile := filepath.Join(mainWorktreePath, "README")
	if err := os.WriteFile(readmeFile, []byte("test"), 0o644); err != nil {
		t.Fatalf("failed to write README: %v", err)
	}

	mustRunMenu(t, mainWorktreePath, "git", "add", ".")
	mustRunMenu(t, mainWorktreePath, "git", "commit", "-m", "initial")

	if err := os.MkdirAll(filepath.Join(mainWorktreePath, lymdirs.LymDirName), 0o755); err != nil {
		t.Fatalf("failed to create main _lym: %v", err)
	}

	return container, mainWorktreePath
}

// addChildWorktree adds a worktree named name next to the main one, on a branch of its own.
// It goes with the test's temp directory, so it needs no removal.
func addChildWorktree(t *testing.T, container, mainWorktreePath, name string) {
	t.Helper()

	mustRunMenu(t, mainWorktreePath, "git", "worktree", "add", "-b", name+"-branch", filepath.Join(container, name))
}

// writeBoard writes the board config and a board.json holding the comma-joined entriesJSON under the hub at container.
func writeBoard(t *testing.T, container, entriesJSON string) {
	t.Helper()

	configDir := configengine.ConfigDir(fabriclayout.BoardDir(container))
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}
	boardConfigPath := configengine.ConfigFile(fabriclayout.BoardDir(container), "board")
	boardConfig := "path: ../" + fabriclayout.BoltDirName + "\nreadme: Home.md\ndesign_prefix: proposal-\n"
	if err := os.WriteFile(boardConfigPath, []byte(boardConfig), 0o644); err != nil {
		t.Fatalf("failed to write board.yaml: %v", err)
	}

	boardDir := fabriclayout.BoltDir(container)
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatalf("failed to create board dir: %v", err)
	}
	boardJSON := `{"version":1,"entries":[` + entriesJSON + `]}`
	if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(boardJSON), 0o644); err != nil {
		t.Fatalf("failed to write board.json: %v", err)
	}
}

// TestMenuScenario drives `Menu` over one git repo in steps, each building on the worktrees the steps before it left.
// The first step expects a hard error while no board config exists.
// Once a board is written, the later steps check worktree discovery and numeric selection.
// Discovery excludes main and requires a `_lym/` directory, at the root or at the worktree's own anchor.
// It runs serially: it sets `BOARD_SKIP_GIT` in the process environment and swaps the package-level `CodeLauncher`.
func TestMenuScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("BOARD_SKIP_GIT", "1")

	container, mainWorktreePath := newTestGitRepoWithWorktrees(t)
	layout := &lymcwd.Location{HubPath: container, WorktreeName: filepath.Base(mainWorktreePath), AnchorRel: "."}
	var launched []string
	originalLauncher := CodeLauncher
	t.Cleanup(func() { CodeLauncher = originalLauncher })
	CodeLauncher = func(path string, _ ...string) error {
		launched = append(launched, path)
		return nil
	}

	if !t.Run("hard error on missing board", func(t *testing.T) {
		var out bytes.Buffer

		err := Menu(layout, strings.NewReader(""), &out)
		if err == nil {
			t.Fatalf("expected hard error when board config cannot be loaded, got nil")
		}

		if !strings.Contains(err.Error(), "load board config") && !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected load config error, got: %v", err)
		}
	}) {
		return
	}

	// The steps below rely on this board config, which exists only from this line on.
	writeBoard(t, container, "")

	if !t.Run("requires lym dir", func(t *testing.T) {
		addChildWorktree(t, container, mainWorktreePath, "child")

		var out bytes.Buffer

		if err := Menu(layout, strings.NewReader(""), &out); err != nil {
			t.Fatalf("Menu failed: %v", err)
		}

		if output := out.String(); !strings.Contains(output, "no active worktrees") {
			t.Fatalf("expected 'no active worktrees', got: %q", output)
		}
	}) {
		return
	}

	if !t.Run("excludes main", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(container, "child", lymdirs.LymDirName), 0o755); err != nil {
			t.Fatalf("failed to create child _lym: %v", err)
		}

		var out bytes.Buffer

		if err := Menu(layout, strings.NewReader("q\n"), &out); err != nil {
			t.Fatalf("Menu failed: %v", err)
		}

		if output := out.String(); output != "1) child\n" {
			t.Fatalf("Menu output = %q; want only the child listed", output)
		}
	}) {
		return
	}

	if !t.Run("probes each worktree at its own anchor", func(t *testing.T) {
		addChildWorktree(t, container, mainWorktreePath, "anchored")
		sibling := fabricengine.RecordsWorktreePath(layout, "anchored")
		if err := os.MkdirAll(sibling, 0o755); err != nil {
			t.Fatalf("failed to create the records sibling: %v", err)
		}
		if err := os.WriteFile(filepath.Join(sibling, lymcwd.AnchorFileName), []byte("sub\n"), 0o644); err != nil {
			t.Fatalf("failed to write the anchor marker: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(container, "anchored", "sub", lymdirs.LymDirName), 0o755); err != nil {
			t.Fatalf("failed to create the anchored _lym: %v", err)
		}

		var out bytes.Buffer

		if err := Menu(layout, strings.NewReader("q\n"), &out); err != nil {
			t.Fatalf("Menu failed: %v", err)
		}

		if output := out.String(); !strings.Contains(output, "1) anchored") {
			t.Fatalf("expected the worktree whose _lym sits at its own anchor, got: %q", output)
		}
	}) {
		return
	}

	t.Run("numeric selection", func(t *testing.T) {
		writeBoard(t, container, `{"id":0,"slug":"anchored","title":"Task 1","kind":"task"},{"id":1,"slug":"child","title":"Task 2","kind":"task"}`)

		var out bytes.Buffer

		if err := Menu(layout, strings.NewReader("2\n"), &out); err != nil {
			t.Fatalf("Menu failed: %v", err)
		}

		if output := out.String(); !strings.Contains(output, "2) child — Task 2") {
			t.Errorf("Menu output = %q; want the child listed second with its board title", output)
		}
		if want := filepath.Join(container, "child"); len(launched) != 1 || launched[0] != want {
			t.Errorf("CodeLauncher calls = %v; want one, for %s", launched, want)
		}
	})
}
