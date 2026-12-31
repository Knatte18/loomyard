//go:build !windows

// sandboxclear_integration_test.go drives the real spawn of `lym harden sandbox clear` that a teardown makes.
// It runs over stand-in binaries that exit as the verb would.

package pairteardown

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestClearWorktreeSandbox(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// binary is the stand-in for lym: it runs with `harden sandbox clear` as its arguments, at the worktree's anchor.
		binary string
		// anchorRel is the worktree's recorded anchor; empty records none, so the anchor is the worktree root.
		anchorRel string
		// script is the shell script `harden` at the anchor.
		script      string
		wantCleared bool
	}{
		// The shell reads its script `harden` from its working directory, which only the anchor holds.
		{name: "RootAtASubfolderAnchorIsCleared", binary: "sh", anchorRel: "sub", script: "exit 0\n", wantCleared: true},
		{name: "ChildThatHoldsTheOutputIsNotWaitedFor", binary: "sh", script: "sleep 60 &\necho $! > child-pid\nexit 0\n", wantCleared: true},
		{name: "FailingVerbIsAnError", binary: "false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := &lymcwd.Location{HubPath: t.TempDir()}
			const slug = "pair"
			worktree := fabricengine.WorktreePath(prime, slug)
			if err := os.MkdirAll(worktree, 0o755); err != nil {
				t.Fatal(err)
			}
			if tt.anchorRel != "" {
				records := fabricengine.RecordsWorktreePath(prime, slug)
				if err := os.MkdirAll(records, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(records, lymcwd.AnchorFileName), []byte(tt.anchorRel+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(worktree, tt.anchorRel, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName), 0o755); err != nil {
				t.Fatal(err)
			}
			if tt.script != "" {
				if err := os.WriteFile(filepath.Join(worktree, tt.anchorRel, "harden"), []byte(tt.script), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() {
				content, _ := os.ReadFile(filepath.Join(worktree, tt.anchorRel, "child-pid"))
				if pid, err := strconv.Atoi(strings.TrimSpace(string(content))); err == nil {
					_ = proc.KillPID(pid)
				}
			})
			teardown := &Teardown{prime: prime, lymBinary: func() (string, error) { return exec.LookPath(tt.binary) }}

			start := time.Now()
			cleared, err := teardown.clearWorktreeSandbox(slug)

			if took := time.Since(start); took >= time.Minute {
				t.Errorf("clearWorktreeSandbox() returned after %v; want it ended well before the verb's child, which lives a minute", took)
			}
			if cleared != tt.wantCleared || (err == nil) != tt.wantCleared {
				t.Errorf("clearWorktreeSandbox() = %v, %v; want cleared with no error: %v", cleared, err, tt.wantCleared)
			}
		})
	}
}
