// armwithin_integration_test.go arms the loom verbs that act on worktree files from the worktree's records sibling.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestArm_WorktreeFileVerbsFromTheRecordsSibling arms fmt and lint-comments with the cwd at a worktree's records sibling.
// Both act on the code checkout beside it.
// fmt rewrites a checkout file named by its absolute path, and lint-comments names the checkout as its worktree.
// Armed below the anchor, fmt reads a relative path from the caller's directory.
// The steps share the repository and run in order, so the test is parallel as a whole and no step is.
func TestArm_WorktreeFileVerbsFromTheRecordsSibling(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, pairHubShape)
	root := hub.PairCodeWorktree(hubforge.TemplatePairSlug)
	sibling := hub.PairRecordsSibling(hubforge.TemplatePairSlug)
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}
	write(filepath.Join(root, "clean.go"), formattedGo)
	gitkit.Git(t, root, "add", "-A")
	gitkit.Git(t, root, "commit", "-q", "-m", "clean")
	misformatted := filepath.Join(root, "b.go")
	write(misformatted, misformattedGo)

	execute := func(t *testing.T, cwd, verb string, args ...string) (int, envelope.Envelope) {
		t.Helper()
		c := newLoomCLI()
		if _, err := c.arm(cwd, verb, args); err != nil {
			t.Fatalf("arm(%s, %q) = %v; want nil", cwd, verb, err)
		}
		cmd := c.fmtCmd()
		if verb == "lint-comments" {
			cmd = c.lintCommentsCmd()
		}
		var out bytes.Buffer
		exitCode := clihelp.Execute(cmd, &out, args)
		return exitCode, envelope.Decode(t, out.String())
	}

	t.Run("fmt rewrites a file of the checkout", func(t *testing.T) {
		exitCode, env := execute(t, sibling, "fmt", misformatted)

		if exitCode != 0 || !env.OK {
			t.Fatalf("exit code = %d, ok = %v, error = %q; want 0, true", exitCode, env.OK, env.Error)
		}
		got, err := os.ReadFile(misformatted)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", misformatted, err)
		}
		if string(got) != formattedGo {
			t.Errorf("b.go = %q; want %q", got, formattedGo)
		}
	})

	t.Run("fmt reads a relative path from the caller's directory", func(t *testing.T) {
		sub := filepath.Join(root, "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatalf("Mkdir(%s): %v", sub, err)
		}
		below := filepath.Join(sub, "a.go")
		atAnchor := filepath.Join(root, "a.go")
		write(below, misformattedGo)
		write(atAnchor, misformattedGo)

		exitCode, env := execute(t, sub, "fmt", "a.go")

		if exitCode != 0 || !env.OK {
			t.Fatalf("exit code = %d, ok = %v, error = %q; want 0, true", exitCode, env.OK, env.Error)
		}
		for path, want := range map[string]string{below: formattedGo, atAnchor: misformattedGo} {
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", path, err)
			}
			if string(got) != want {
				t.Errorf("%s = %q; want %q", path, got, want)
			}
		}
	})

	t.Run("lint-comments lints the checkout", func(t *testing.T) {
		exitCode, env := execute(t, sibling, "lint-comments")

		if exitCode != 0 || !env.OK {
			t.Fatalf("exit code = %d, ok = %v, error = %q; want 0, true", exitCode, env.OK, env.Error)
		}
		if got, _ := env.Raw["worktree"].(string); got != root {
			t.Errorf("worktree = %q; want %q", got, root)
		}
	})
}
