// hookforktarget.go implements the hidden hook-fork-target verb for a session's before-tool hook on a subagent spawn:
// it marks the forks' target before the first of the forks starts.

package shuttlecli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookForkTargetCmd builds the hidden hook-fork-target verb for a session's before-tool hook on a subagent spawn.
// It prints nothing on success;
// a failure goes to standard error and the exit code is 0 either way, so the hook never stops the spawn.
func hookForkTargetCmd() *cobra.Command {
	return &cobra.Command{
		Use:    shuttleengine.ForkTargetHookVerb + " <engine> <run-dir> <target-dir>",
		Short:  "mark the git state of the forks' target before the fork on standard input starts (run by the hook)",
		Hidden: true,
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:        clihelp.AudienceInternal,
			clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		},
		Long: `hook-fork-target reads the engine's before-tool hook input from standard
input. When the call is the session forking itself, it records in the run
directory what the git worktree at the target directory holds: HEAD, the index,
the working tree, the local branches, tags and stash, and the branch's head on
origin. Forks spawned before the run's next wait on its forks share the first
one's record. Any other call records nothing, a fork that a subagent or a fork
spawns included. It prints nothing on success; a failure goes to standard error,
and the exit code is always 0.`,
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			if err := hookForkTarget(cmd, args[0], args[1], args[2]); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "shuttle: "+err.Error())
			}
			return nil
		},
	}
}

// hookForkTarget marks the worktree at targetDir in runDir when the command's standard input describes a fork's spawn.
// The named engine reads that input.
func hookForkTarget(cmd *cobra.Command, engine, runDir, targetDir string) error {
	reader, ok := shuttleengines.ForkSpawnReader(engine)
	if !ok {
		return fmt.Errorf("the engine %q has no fork-target hook; the registered engines: %s", engine, strings.Join(shuttleengines.Names(), ", "))
	}
	payload, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return fmt.Errorf("could not read the hook input: %w", err)
	}
	forks, err := reader.IsForkSpawn(payload)
	if err != nil || !forks {
		return err
	}
	return shuttleengine.MarkForkStart(runDir, targetDir)
}
