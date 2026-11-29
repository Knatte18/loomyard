// linttiers_integration_test.go drives the lint-tiers verb over a real repository.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLintTiersCmd_OverARepository lints one repository with an uncommitted break, then with that break committed.
// It also lints against a base commit and against a base git cannot read.
// The steps share the repository and run in order, so the test is parallel as a whole and no step is.
func TestLintTiersCmd_OverARepository(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := t.TempDir()
	gitkit.Git(t, dir, "init", "-q")
	gitkit.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	base := gitkit.Git(t, dir, "rev-parse", "HEAD")

	c := &loomCLI{env: shedrecipe.Env{WorktreeRoot: dir}}
	lint := func(args ...string) (int, envelope.Envelope) {
		t.Helper()
		var out bytes.Buffer
		exitCode := clihelp.Execute(c.lintTiersCmd(), &out, args)
		return exitCode, envelope.Decode(t, out.String())
	}
	wantFindings := []any{"bare_test.go: TestBare does not open with tiergate.Require(t, N) naming its tier"}

	if err := os.WriteFile(filepath.Join(dir, "bare_test.go"), []byte("package p\n\nimport \"testing\"\n\nfunc TestBare(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Run("an uncommitted break fails with its finding", func(t *testing.T) {
		exitCode, env := lint()
		if exitCode != 1 || env.OK {
			t.Fatalf("exit code = %d, ok = %v; want 1, false", exitCode, env.OK)
		}
		if findings, _ := env.Raw["findings"].([]any); !slices.Equal(findings, wantFindings) {
			t.Errorf("findings = %v; want %v", findings, wantFindings)
		}
	})

	gitkit.Git(t, dir, "add", "-A")
	gitkit.Git(t, dir, "commit", "-q", "-m", "break")
	t.Run("a clean tree succeeds, and --base lints the committed break", func(t *testing.T) {
		if exitCode, env := lint(); exitCode != 0 || !env.OK {
			t.Errorf("worktree form: exit code = %d, ok = %v; want 0, true for a committed tree", exitCode, env.OK)
		}
		exitCode, env := lint("--base", base)
		if exitCode != 1 || env.OK {
			t.Fatalf("--base form: exit code = %d, ok = %v; want 1, false", exitCode, env.OK)
		}
		if findings, _ := env.Raw["findings"].([]any); !slices.Equal(findings, wantFindings) {
			t.Errorf("--base findings = %v; want %v", findings, wantFindings)
		}
	})

	t.Run("a base git cannot read is an error envelope", func(t *testing.T) {
		exitCode, env := lint("--base", "no-such-revision")
		if exitCode != 1 || env.OK {
			t.Fatalf("exit code = %d, ok = %v; want 1, false", exitCode, env.OK)
		}
		const wantPrefix = "loom: lint test tiers in "
		const wantCause = "impactset: list the files changed since no-such-revision"
		if !strings.HasPrefix(env.Error, wantPrefix) || !strings.Contains(env.Error, wantCause) {
			t.Errorf("error = %q; want it to open with %q and hold %q", env.Error, wantPrefix, wantCause)
		}
	})
}
