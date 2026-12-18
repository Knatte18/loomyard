// lymchild.go runs a lym verb as a waited child of the dobby and reads the envelope it prints.

package beamcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

const (
	// lymChildTimeout bounds one lym child, so a hung one does not stall the tick that waits on it.
	// It lies well past the launch allowance of an agent the child may start, which a shorter bound would cut off mid-launch.
	lymChildTimeout = 10 * time.Minute
	// lymChildPipeWait bounds the wait for the output of a child that has ended.
	// A process the child left behind can hold that output open.
	lymChildPipeWait = 10 * time.Second
)

// runLymVerb runs this binary with args at worktree's anchor and waits for it, killing it past lymChildTimeout.
// It decodes the last envelope the child prints into envelope.
// A refusal is an envelope too, so a child that exits non-zero with an envelope is no error.
// A child that prints none returns an error carrying its error output.
func runLymVerb(ctx context.Context, worktree *lymcwd.Location, envelope any, args ...string) error {
	return runLymVerbAs(ctx, worktree, "", envelope, args...)
}

// runLymVerbAs runs a lym child as runLymVerb does, with caller as the strand name its environment names.
// A lym program's verb runs so under the program's own name, in place of the session that started the dobby.
// The empty caller keeps the dobby's own environment.
func runLymVerbAs(ctx context.Context, worktree *lymcwd.Location, caller string, envelope any, args ...string) error {
	executable, err := selfexec.LymBinary()
	if err != nil {
		return fmt.Errorf("find the lym binary: %w", err)
	}
	verb := strings.Join(args[:min(len(args), 3)], " ")
	logger.Info("beamcli: running a lym child", "dir", worktree.AnchorPath(), "verb", verb, "caller", caller)
	ctx, cancel := context.WithTimeout(ctx, lymChildTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, executable, args...)
	command.Dir = worktree.AnchorPath()
	if caller != "" {
		// The last value of a key wins, so the caller replaces the strand name the dobby inherited.
		command.Env = append(os.Environ(), agentname.StrandNameEnv+"="+caller)
	}
	command.WaitDelay = lymChildPipeWait
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	runErr := command.Run()
	code := -1
	if command.ProcessState != nil {
		code = command.ProcessState.ExitCode()
	}
	logger.Info("beamcli: a lym child ended", "dir", worktree.AnchorPath(), "verb", verb, "exit", code, "error", runErr)
	lines := bytes.Split(bytes.TrimSpace(stdout.Bytes()), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if json.Unmarshal(lines[i], envelope) == nil {
			return nil
		}
	}
	return fmt.Errorf("lym %s printed no envelope: %v: %s", verb, runErr, strings.TrimSpace(stderr.String()))
}
