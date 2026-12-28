// hookforktarget.go implements the hidden hook-fork-target verb for a session's before-tool hook on a subagent spawn:
// it marks the forks' target before the first of the forks starts.

package shuttlecli

import (
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookForkTargetCmd builds the hidden hook-fork-target verb for a session's before-tool hook on a subagent spawn.
// It prints nothing on success, and a failure never stops the spawn.
func hookForkTargetCmd() *cobra.Command {
	return hookCommand(&cobra.Command{
		Use:   shuttleengine.ForkTargetHookVerb + " <engine> <run-dir> <target-dir>",
		Short: "mark the git state of the forks' target before the fork on standard input starts (run by the hook)",
		Long: `hook-fork-target reads the engine's before-tool hook input from standard
input. When the call is the session forking itself, it records in the run
directory what the git worktree at the target directory holds: HEAD, the index,
the working tree, the local branches, tags and stash, and the branch's head on
origin. Forks spawned before the run's next wait on its forks share the first
one's record. Any other call records nothing, a fork that a subagent or a fork
spawns included. It prints nothing on success; a failure goes to standard error,
and the exit code is always 0.`,
		Args: cobra.ExactArgs(3),
	}, func(cmd *cobra.Command, args []string) error {
		reader, payload, err := hookInput(cmd, args[0], shuttleengines.ForkSpawnReader, "fork-target hook")
		if err != nil {
			return err
		}
		forks, err := reader.IsForkSpawn(payload)
		if err != nil || !forks {
			return err
		}
		return shuttleengine.MarkForkStart(args[1], args[2])
	})
}
