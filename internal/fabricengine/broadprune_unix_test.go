//go:build !windows

// broadprune_unix_test.go drives a prune over a records worktree whose directory outlives git's own removal of it.

package fabricengine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// refillAfterWorktreeRemove puts a git first on PATH that runs the real one.
// After each `git worktree remove` that succeeded, it writes a file at the worktree's path again.
func refillAfterWorktreeRemove(t *testing.T) {
	t.Helper()
	realGit, err := gitexec.RealGit()
	if err != nil {
		t.Fatalf("RealGit() error = %v", err)
	}
	script := fmt.Sprintf(`#!/bin/sh
%q "$@"
status=$?
while [ "$1" = "-c" ]; do shift 2; done
if [ "$status" = 0 ] && [ "$1 $2" = "worktree remove" ]; then
	for target; do :; done
	mkdir -p "$target" && echo late > "$target/late.txt"
fi
exit "$status"
`, realGit)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write the refilling git: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// It sets PATH, which the whole process shares, so neither the test nor its rows are parallel.
func TestPrune_FinishesARecordsWorktreeGitRemovedOnlyHalf(t *testing.T) {
	tiergate.Require(t, 1)

	tests := []struct {
		name  string
		leave func(t *testing.T, records string)
	}{
		{"GitDeregisteredItAndFailedOnAReadOnlyDirectory", func(t *testing.T, records string) {
			if os.Geteuid() == 0 {
				t.Skip("directory mode bits do not bind root")
			}
			commitFile(t, records, "scratch/cache/entry.txt", "a cached file\n")
			permkit.Chmod(t, filepath.Join(records, "scratch", "cache"), 0o555)
		}},
		{"GitSucceededAndTheDirectoryWasRefilled", func(t *testing.T, _ string) { refillAfterWorktreeRemove(t) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const slug = hubforge.TemplatePairSlug
			h := newBroadPairHub(t)
			records := h.PairRecordsSibling(slug)
			if err := os.RemoveAll(h.PairCodeWorktree(slug)); err != nil {
				t.Fatalf("remove the code worktree by hand: %v", err)
			}
			tt.leave(t, records)

			res, err := traced(t, "Prune", func() (fabricengine.PruneResult, error) {
				return h.Topology.Prune(h.Location, true, false)
			})
			if err != nil {
				t.Fatalf("Prune() error = %v", err)
			}

			if entry := findPruneEntryByWeftPath(t, res.Entries, records); !entry.Removed || entry.Error != "" {
				t.Errorf("Prune() entry = %+v; want the records worktree removed with no error", *entry)
			}
			requireStands(t, records, false)
		})
	}
}
