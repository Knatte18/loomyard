// sandboxclear.go clears the sandbox root a removed pair's task worktree holds.

package pairteardown

import (
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// clearWorktreeSandbox runs `lym harden sandbox clear` at the slug's task worktree anchor when it holds a sandbox root,
// and it waits for the verb to end.
// A worktree with no root, or none at all, answers false and starts nothing.
func (t *Teardown) clearWorktreeSandbox(slug string) (bool, error) {
	pair, err := lymcwd.NamedWorktree(t.prime.HubPath, slug)
	if err != nil {
		return false, err
	}
	anchor := pair.AnchorPath()
	stands := fileExists(filepath.Join(anchor, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName))
	if !slices.Contains(removeSteps(removeFacts{stage: removeStageSandbox, sandboxStands: stands}), removeClearSandbox) {
		return false, nil
	}
	exe, err := t.lymBinary()
	if err != nil {
		return false, err
	}
	args := []string{"harden", "sandbox", "clear"}
	cmd := exec.Command(exe, args...)
	cmd.Dir = anchor
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		logger.Warn("pairteardown: spawn sandbox clear failed", "slug", slug, "exe", exe, "args", args, "error", err)
		return false, err
	}
	logger.Info("pairteardown: spawned sandbox clear", "slug", slug, "exe", exe, "args", args, "dir", anchor, "pid", cmd.Process.Pid)
	if err := cmd.Wait(); err != nil {
		return false, fmt.Errorf("%w: %s", err, strings.TrimSpace(output.String()))
	}
	return true, nil
}
