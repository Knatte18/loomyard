// bench_cli_test.go holds the benchmarks of the board CLI commands `upsert`, `get` and `list`, gated to tier 1.
// They spawn git, since each one runs its command in a real repository, which `seedWikiRepo` creates.
// The tier-purity guard bans `exec.Command` from tier-0 test files, so an offline test must not use it.

package boardtest

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardcli"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// seedWikiRepo returns the root of a new git repository whose hub, its parent directory, holds a seeded board of size n.
// A bare temp dir would not do, because the CLI's config resolution requires a repository.
func seedWikiRepo(tb testing.TB, n int) string {
	tb.Helper()
	dir := seedWiki(tb, n)
	// The CLI reads the board from the hub's Bolt checkout, and the hub is the repo root's parent.
	if err := os.Rename(filepath.Join(dir, "board"), filepath.Join(filepath.Dir(dir), fabriclayout.BoltDirName)); err != nil {
		tb.Fatalf("move board to hub: %v", err)
	}
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "bench@lym.test"},
		{"config", "user.name", "bench"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			tb.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

// BenchmarkUpsert measures the `upsert` command through the CLI, updating one existing task, for each board size.
func BenchmarkUpsert(b *testing.B) {
	tiergate.Require(b, 1)
	b.Setenv("BOARD_SKIP_GIT", "1")
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			dir := seedWikiRepo(b, n)
			b.Chdir(dir)
			args := []string{"upsert", `{"slug":"task-0","title":"Updated"}`}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if code := clihelp.Execute(boardcli.Command(), io.Discard, args); code != 0 {
					b.Fatalf("Executeupsert exit %d", code)
				}
			}
		})
	}
}

// BenchmarkGet measures the `get` command through the CLI, reading one task by slug and changing nothing, for each board size.
func BenchmarkGet(b *testing.B) {
	tiergate.Require(b, 1)
	b.Setenv("BOARD_SKIP_GIT", "1")
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			dir := seedWikiRepo(b, n)
			b.Chdir(dir)
			args := []string{"get", `{"slug":"task-0"}`}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if code := clihelp.Execute(boardcli.Command(), io.Discard, args); code != 0 {
					b.Fatalf("Executeget exit %d", code)
				}
			}
		})
	}
}

// BenchmarkList measures the `list` command through the CLI, which gives the brief view of every task, for each board size.
func BenchmarkList(b *testing.B) {
	tiergate.Require(b, 1)
	b.Setenv("BOARD_SKIP_GIT", "1")
	for _, n := range benchSizes {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			dir := seedWikiRepo(b, n)
			b.Chdir(dir)
			args := []string{"list"}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if code := clihelp.Execute(boardcli.Command(), io.Discard, args); code != 0 {
					b.Fatalf("Executelist exit %d", code)
				}
			}
		})
	}
}
