// sandboxclear.go clears the sandbox root a removed pair's task worktree holds.

package pairteardown

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

const (
	// sandboxClearTimeout bounds one `lym harden sandbox clear`, so a hung one does not hold the teardown.
	sandboxClearTimeout = 10 * time.Minute
	// sandboxClearPipeWait bounds the wait for the verb's output once it has ended.
	sandboxClearPipeWait = 2 * time.Second
)

// clearWorktreeSandbox runs `lym harden sandbox clear` at the slug's task worktree anchor when it holds a sandbox root,
// and it waits for the verb to end, killing it past a time limit.
// A worktree with no root, or none at all, answers false and starts nothing.
func (t *Teardown) clearWorktreeSandbox(slug string) (bool, error) {
	pair, err := lymcwd.NamedWorktree(t.prime.HubPath, slug)
	if err != nil {
		return false, err
	}
	anchor := pair.AnchorPath()
	if !fileExists(filepath.Join(anchor, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName)) {
		return false, nil
	}
	exe, err := t.lymBinary()
	if err != nil {
		return false, err
	}
	args := []string{"harden", "sandbox", "clear"}
	ctx, cancel := context.WithTimeout(context.Background(), sandboxClearTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = anchor
	cmd.WaitDelay = sandboxClearPipeWait
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		logger.Warn("pairteardown: spawn sandbox clear failed", "slug", slug, "exe", exe, "args", args, "error", err)
		return false, err
	}
	logger.Info("pairteardown: spawned sandbox clear", "slug", slug, "exe", exe, "args", args, "dir", anchor, "pid", cmd.Process.Pid)
	err = cmd.Wait()
	logger.Info("pairteardown: sandbox clear ended", "slug", slug, "pid", cmd.Process.Pid, "error", err)
	if ctx.Err() != nil {
		return false, fmt.Errorf("killed after %s: %w: %s", sandboxClearTimeout, ctx.Err(), strings.TrimSpace(output.String()))
	}
	// ErrWaitDelay means the verb exited 0 and only a program it left behind still held the output.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return false, fmt.Errorf("%w: %s", err, strings.TrimSpace(output.String()))
	}
	return true, nil
}
