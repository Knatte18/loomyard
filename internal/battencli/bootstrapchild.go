// bootstrapchild.go runs the child that bootstraps the run of a task worktree.
// Under a pass run in process that child is a registered process of the run.

package battencli

import (
	"bytes"
	"context"
	"os/exec"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// runBootstrapChild runs cmd, the bootstrap child of the run slug, and waits for it.
// Under a pass in a process of its own it is an ordinary child, which an end of the run's processes reaches through it.
// Under a pass run in process no end signals the host,
// so the child leads its own group and is registered in runProcDir while it runs.
// Such a pass starts no child once a cancel of the run has begun, since the cancel's end may already be past.
// A failed child returns an error carrying its captured output.
func (c *battenCLI) runBootstrapChild(ctx context.Context, cmd *exec.Cmd, runProcDir, slug string) error {
	// Captured, not discarded: the child's own envelope is the only diagnosis there is for a failed bootstrap.
	var childOutput bytes.Buffer
	cmd.Stdout = &childOutput
	cmd.Stderr = &childOutput
	// A process the child leaves behind may hold the output open after the child has ended.
	cmd.WaitDelay = 5 * time.Second
	logger.Debug("battencli: spawning loom session", "slug", slug, "dir", cmd.Dir)
	if c.inProcess == nil {
		runErr := cmd.Run()
		logger.Debug("battencli: loom session wait complete", "slug", slug, "dir", cmd.Dir)
		return childSpawnError(runErr, childOutput.String())
	}

	// The child leads its own group, as its run-process record says.
	proc.Detach(cmd)
	// The watch reads the cancel lock at intervals, so the lock is read once more here.
	c.endPassOnCancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return childSpawnError(err, "")
	}
	record := runproc.ChildRecord(cmd.Process.Pid, runproc.RoleBootstrap, cmd.Args)
	if err := runproc.Register(runProcDir, slug, record); err != nil {
		logger.Warn("battencli: could not register the loom bootstrap child", "slug", slug, "error", err.Error())
	}
	runErr := cmd.Wait()
	if err := runproc.Remove(runProcDir, slug, record); err != nil {
		logger.Warn("battencli: could not remove the loom bootstrap child's record", "slug", slug, "error", err.Error())
	}
	logger.Debug("battencli: loom session wait complete", "slug", slug, "dir", cmd.Dir)
	return childSpawnError(runErr, childOutput.String())
}
